package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while admitting, attaching and revoking programs.
var (
	ErrInvalidProgram      = errors.New("invalid program request")
	ErrInvalidAttach       = errors.New("invalid attach request")
	ErrUnsupportedType     = errors.New("unsupported program type")
	ErrLicenseRejected     = errors.New("license rejected")
	ErrProgramExists       = errors.New("program identifier already registered")
	ErrProgramNotFound     = errors.New("program not found")
	ErrProgramRevoked      = errors.New("program identifier is a retired tombstone")
	ErrProgramBudget       = errors.New("active program budget exhausted")
	ErrHookMismatch        = errors.New("program type is not compatible with hook")
	ErrTargetBusy          = errors.New("target hook already has an attachment")
	ErrProgramAttachBudget = errors.New("per-program attachment budget exhausted")
	ErrTargetAttachBudget  = errors.New("per-target attachment budget exhausted")
	ErrAttachmentNotFound  = errors.New("attachment not found")
	ErrBadSnapshot         = errors.New("malformed program warden snapshot")
)

// Program states kept by the warden.
const (
	ProgramLoaded   = "loaded"
	ProgramAttached = "attached"
	ProgramRevoked  = "revoked"
)

const snapshotVersion = 1

var acceptedProgramTypes = map[string]struct{}{
	"socket_filter": {},
	"xdp":           {},
	"tracepoint":    {},
	"cgroup_skb":    {},
}

var acceptedLicenses = map[string]struct{}{
	"GPL":          {},
	"Dual BSD/GPL": {},
	"Dual MIT/GPL": {},
}

// BpfConfig carries the program and attachment budgets.
type BpfConfig struct {
	MaxPrograms              int
	MaxAttachmentsPerProgram int
	MaxAttachmentsPerTarget  int
}

// BpfProgramRequest asks to register one program.
type BpfProgramRequest struct {
	ProgramID    string
	ProgramType  string
	License      string
	BytecodeHash string
}

// BpfProgram is one admitted program.
type BpfProgram struct {
	ProgramID    string
	ProgramType  string
	License      string
	BytecodeHash string
	State        string
	LoadedAt     time.Time
}

// BpfAttachRequest asks to attach one program to a target hook.
type BpfAttachRequest struct {
	ProgramID string
	TargetID  string
	Hook      string
}

// BpfAttachment is one active program-to-target relationship.
type BpfAttachment struct {
	ProgramID  string
	TargetID   string
	Hook       string
	Generation int
	AttachedAt time.Time
}

// BpfStats reports active programs, tombstones and cumulative operations.
type BpfStats struct {
	ActivePrograms  int
	RevokedPrograms int
	Attachments     int
	Registered      int
	Attached        int
	Detached        int
	Rejected        int
}

type attachmentKey struct {
	targetID string
	hook     string
}

type snapshotGeneration struct {
	TargetID   string `json:"target_id"`
	Hook       string `json:"hook"`
	Generation int    `json:"generation"`
}

type wardenSnapshot struct {
	Version     int                  `json:"version"`
	Now         time.Time            `json:"now"`
	Programs    []BpfProgram         `json:"programs"`
	Attachments []BpfAttachment      `json:"attachments"`
	Generations []snapshotGeneration `json:"generations"`
	Stats       BpfStats             `json:"stats"`
}

// BpfProgramWarden owns programs, attachments and retired identifiers.
type BpfProgramWarden struct {
	cfg BpfConfig

	mu               sync.Mutex
	now              time.Time
	programs         map[string]BpfProgram
	attachments      map[attachmentKey]BpfAttachment
	programAttachNum map[string]int
	targetAttachNum  map[string]int
	hookGenerations  map[attachmentKey]int
	stats            BpfStats
}

// NewBpfProgramWarden builds an empty warden with the given limits.
func NewBpfProgramWarden(cfg BpfConfig) *BpfProgramWarden {
	return &BpfProgramWarden{
		cfg:              cfg,
		programs:         make(map[string]BpfProgram),
		attachments:      make(map[attachmentKey]BpfAttachment),
		programAttachNum: make(map[string]int),
		targetAttachNum:  make(map[string]int),
		hookGenerations:  make(map[attachmentKey]int),
	}
}

// Config returns the limits the warden was built with.
func (w *BpfProgramWarden) Config() BpfConfig {
	return w.cfg
}

// SetNow moves the module clock recorded on programs and attachments.
func (w *BpfProgramWarden) SetNow(now time.Time) {
	w.mu.Lock()
	w.now = now
	w.mu.Unlock()
}

// RegisterProgram admits one program after type, license and identifier checks.
func (w *BpfProgramWarden) RegisterProgram(req BpfProgramRequest) (BpfProgram, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if blank(req.ProgramID) || blank(req.ProgramType) || blank(req.License) || blank(req.BytecodeHash) {
		return BpfProgram{}, w.rejectLocked(ErrInvalidProgram)
	}
	if _, ok := acceptedProgramTypes[req.ProgramType]; !ok {
		return BpfProgram{}, w.rejectLocked(ErrUnsupportedType)
	}
	if _, ok := acceptedLicenses[req.License]; !ok {
		return BpfProgram{}, w.rejectLocked(ErrLicenseRejected)
	}

	if existing, ok := w.programs[req.ProgramID]; ok {
		if existing.State == ProgramRevoked {
			return BpfProgram{}, w.rejectLocked(ErrProgramRevoked)
		}
		return BpfProgram{}, w.rejectLocked(ErrProgramExists)
	}
	if w.activeProgramsLocked() >= w.cfg.MaxPrograms {
		return BpfProgram{}, w.rejectLocked(ErrProgramBudget)
	}

	program := BpfProgram{
		ProgramID:    req.ProgramID,
		ProgramType:  req.ProgramType,
		License:      req.License,
		BytecodeHash: req.BytecodeHash,
		State:        ProgramLoaded,
		LoadedAt:     w.now,
	}
	w.programs[program.ProgramID] = program
	w.stats.Registered++
	return program, nil
}

// RevokeProgram removes every attachment of one program and retires its ID.
func (w *BpfProgramWarden) RevokeProgram(programID string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	program, ok := w.programs[programID]
	if !ok {
		return 0, w.rejectLocked(ErrProgramNotFound)
	}
	if program.State == ProgramRevoked {
		return 0, w.rejectLocked(ErrProgramRevoked)
	}

	removed := 0
	for key, attachment := range w.attachments {
		if attachment.ProgramID != programID {
			continue
		}
		delete(w.attachments, key)
		w.decrementAttachmentCountsLocked(attachment)
		removed++
	}

	program.State = ProgramRevoked
	w.programs[programID] = program
	w.stats.Detached += removed
	return removed, nil
}

// Attach binds one admitted program to a target hook.
func (w *BpfProgramWarden) Attach(req BpfAttachRequest) (BpfAttachment, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if blank(req.ProgramID) || blank(req.TargetID) || blank(req.Hook) {
		return BpfAttachment{}, w.rejectLocked(ErrInvalidAttach)
	}
	program, ok := w.programs[req.ProgramID]
	if !ok {
		return BpfAttachment{}, w.rejectLocked(ErrProgramNotFound)
	}
	if program.State == ProgramRevoked {
		return BpfAttachment{}, w.rejectLocked(ErrProgramRevoked)
	}
	if !hookCompatible(program.ProgramType, req.Hook) {
		return BpfAttachment{}, w.rejectLocked(ErrHookMismatch)
	}

	key := attachmentKey{targetID: req.TargetID, hook: req.Hook}
	if _, busy := w.attachments[key]; busy {
		return BpfAttachment{}, w.rejectLocked(ErrTargetBusy)
	}
	if w.programAttachNum[req.ProgramID] >= w.cfg.MaxAttachmentsPerProgram {
		return BpfAttachment{}, w.rejectLocked(ErrProgramAttachBudget)
	}
	if w.targetAttachNum[req.TargetID] >= w.cfg.MaxAttachmentsPerTarget {
		return BpfAttachment{}, w.rejectLocked(ErrTargetAttachBudget)
	}

	w.hookGenerations[key]++
	attachment := BpfAttachment{
		ProgramID:  req.ProgramID,
		TargetID:   req.TargetID,
		Hook:       req.Hook,
		Generation: w.hookGenerations[key],
		AttachedAt: w.now,
	}
	w.attachments[key] = attachment
	w.programAttachNum[req.ProgramID]++
	w.targetAttachNum[req.TargetID]++
	program.State = ProgramAttached
	w.programs[req.ProgramID] = program
	w.stats.Attached++
	return attachment, nil
}

// Detach removes one program from a target hook.
func (w *BpfProgramWarden) Detach(req BpfAttachRequest) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	key := attachmentKey{targetID: req.TargetID, hook: req.Hook}
	attachment, ok := w.attachments[key]
	if !ok || attachment.ProgramID != req.ProgramID {
		return w.rejectLocked(ErrAttachmentNotFound)
	}

	delete(w.attachments, key)
	w.decrementAttachmentCountsLocked(attachment)
	if program, exists := w.programs[req.ProgramID]; exists && w.programAttachNum[req.ProgramID] == 0 {
		program.State = ProgramLoaded
		w.programs[req.ProgramID] = program
	}
	w.stats.Detached++
	return nil
}

// LookupProgram returns one program copy, including retired tombstones.
func (w *BpfProgramWarden) LookupProgram(programID string) (BpfProgram, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	program, ok := w.programs[programID]
	return program, ok
}

// Attachments lists the attachments of one target ordered by hook.
func (w *BpfProgramWarden) Attachments(targetID string) []BpfAttachment {
	w.mu.Lock()
	defer w.mu.Unlock()

	result := make([]BpfAttachment, 0)
	for _, attachment := range w.attachments {
		if attachment.TargetID == targetID {
			result = append(result, attachment)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Hook < result[j].Hook
	})
	return result
}

// ProgramCount returns the number of active programs, excluding tombstones.
func (w *BpfProgramWarden) ProgramCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.activeProgramsLocked()
}

// Stats reports active programs, tombstones and cumulative operations.
func (w *BpfProgramWarden) Stats() BpfStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.statsLocked()
}

// Snapshot exports programs, attachments, tombstones and counters.
func (w *BpfProgramWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()

	snapshot := wardenSnapshot{
		Version: snapshotVersion,
		Now:     w.now,
		Stats:   w.statsLocked(),
	}
	snapshot.Programs = make([]BpfProgram, 0, len(w.programs))
	for _, program := range w.programs {
		snapshot.Programs = append(snapshot.Programs, program)
	}
	sort.Slice(snapshot.Programs, func(i, j int) bool {
		return snapshot.Programs[i].ProgramID < snapshot.Programs[j].ProgramID
	})

	snapshot.Attachments = make([]BpfAttachment, 0, len(w.attachments))
	for _, attachment := range w.attachments {
		snapshot.Attachments = append(snapshot.Attachments, attachment)
	}
	sort.Slice(snapshot.Attachments, func(i, j int) bool {
		if snapshot.Attachments[i].TargetID != snapshot.Attachments[j].TargetID {
			return snapshot.Attachments[i].TargetID < snapshot.Attachments[j].TargetID
		}
		return snapshot.Attachments[i].Hook < snapshot.Attachments[j].Hook
	})

	snapshot.Generations = make([]snapshotGeneration, 0, len(w.hookGenerations))
	for key, generation := range w.hookGenerations {
		snapshot.Generations = append(snapshot.Generations, snapshotGeneration{
			TargetID:   key.targetID,
			Hook:       key.hook,
			Generation: generation,
		})
	}
	sort.Slice(snapshot.Generations, func(i, j int) bool {
		if snapshot.Generations[i].TargetID != snapshot.Generations[j].TargetID {
			return snapshot.Generations[i].TargetID < snapshot.Generations[j].TargetID
		}
		return snapshot.Generations[i].Hook < snapshot.Generations[j].Hook
	})

	w.mu.Unlock()
	return json.Marshal(snapshot)
}

// Restore replaces the whole warden state from a snapshot.
func (w *BpfProgramWarden) Restore(data []byte) error {
	var snapshot wardenSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !w.validSnapshot(snapshot) {
		return ErrBadSnapshot
	}

	programs := make(map[string]BpfProgram, len(snapshot.Programs))
	for _, program := range snapshot.Programs {
		programs[program.ProgramID] = program
	}
	attachments := make(map[attachmentKey]BpfAttachment, len(snapshot.Attachments))
	programAttachNum := make(map[string]int)
	targetAttachNum := make(map[string]int)
	for _, attachment := range snapshot.Attachments {
		key := attachmentKey{targetID: attachment.TargetID, hook: attachment.Hook}
		attachments[key] = attachment
		programAttachNum[attachment.ProgramID]++
		targetAttachNum[attachment.TargetID]++
	}
	hookGenerations := make(map[attachmentKey]int, len(snapshot.Generations))
	for _, generation := range snapshot.Generations {
		hookGenerations[attachmentKey{targetID: generation.TargetID, hook: generation.Hook}] = generation.Generation
	}

	w.mu.Lock()
	w.now = snapshot.Now
	w.programs = programs
	w.attachments = attachments
	w.programAttachNum = programAttachNum
	w.targetAttachNum = targetAttachNum
	w.hookGenerations = hookGenerations
	w.stats = snapshot.Stats
	w.mu.Unlock()
	return nil
}

func (w *BpfProgramWarden) validSnapshot(snapshot wardenSnapshot) bool {
	programs := make(map[string]BpfProgram, len(snapshot.Programs))
	activePrograms := 0
	revokedPrograms := 0
	for _, program := range snapshot.Programs {
		if blank(program.ProgramID) || blank(program.ProgramType) || blank(program.License) || blank(program.BytecodeHash) {
			return false
		}
		if _, ok := acceptedProgramTypes[program.ProgramType]; !ok {
			return false
		}
		if _, ok := acceptedLicenses[program.License]; !ok {
			return false
		}
		switch program.State {
		case ProgramLoaded, ProgramAttached:
			activePrograms++
		case ProgramRevoked:
			revokedPrograms++
		default:
			return false
		}
		if _, exists := programs[program.ProgramID]; exists {
			return false
		}
		programs[program.ProgramID] = program
	}
	if activePrograms > w.cfg.MaxPrograms {
		return false
	}

	programAttachNum := make(map[string]int)
	targetAttachNum := make(map[string]int)
	attachmentGenerations := make(map[attachmentKey]int, len(snapshot.Attachments))
	for _, attachment := range snapshot.Attachments {
		if blank(attachment.ProgramID) || blank(attachment.TargetID) || blank(attachment.Hook) || attachment.Generation <= 0 {
			return false
		}
		program, ok := programs[attachment.ProgramID]
		if !ok || program.State == ProgramRevoked || !hookCompatible(program.ProgramType, attachment.Hook) {
			return false
		}
		key := attachmentKey{targetID: attachment.TargetID, hook: attachment.Hook}
		if _, exists := attachmentGenerations[key]; exists {
			return false
		}
		attachmentGenerations[key] = attachment.Generation
		programAttachNum[attachment.ProgramID]++
		targetAttachNum[attachment.TargetID]++
	}

	for _, program := range programs {
		count := programAttachNum[program.ProgramID]
		switch program.State {
		case ProgramRevoked:
			if count != 0 {
				return false
			}
		case ProgramAttached:
			if count == 0 {
				return false
			}
		case ProgramLoaded:
			if count != 0 {
				return false
			}
		}
		if count > w.cfg.MaxAttachmentsPerProgram {
			return false
		}
	}
	for _, count := range targetAttachNum {
		if count > w.cfg.MaxAttachmentsPerTarget {
			return false
		}
	}

	generations := make(map[attachmentKey]int, len(snapshot.Generations))
	for _, generation := range snapshot.Generations {
		if blank(generation.TargetID) || blank(generation.Hook) || generation.Generation <= 0 {
			return false
		}
		key := attachmentKey{targetID: generation.TargetID, hook: generation.Hook}
		if _, exists := generations[key]; exists {
			return false
		}
		generations[key] = generation.Generation
	}
	for key, attachmentGeneration := range attachmentGenerations {
		generation, ok := generations[key]
		if !ok || generation < attachmentGeneration {
			return false
		}
	}

	stats := snapshot.Stats
	if stats.ActivePrograms != activePrograms ||
		stats.RevokedPrograms != revokedPrograms ||
		stats.Attachments != len(snapshot.Attachments) ||
		stats.Registered != len(programs) ||
		stats.Attached != stats.Detached+len(snapshot.Attachments) ||
		stats.Registered < 0 || stats.Attached < 0 || stats.Detached < 0 || stats.Rejected < 0 {
		return false
	}
	return true
}

func hookCompatible(programType, hook string) bool {
	switch programType {
	case "xdp":
		return hook == "xdp"
	case "tracepoint":
		return strings.HasPrefix(hook, "tracepoint/")
	case "cgroup_skb":
		return strings.HasPrefix(hook, "cgroup/")
	case "socket_filter":
		return strings.HasPrefix(hook, "socket/")
	default:
		return false
	}
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (w *BpfProgramWarden) activeProgramsLocked() int {
	count := 0
	for _, program := range w.programs {
		if program.State != ProgramRevoked {
			count++
		}
	}
	return count
}

func (w *BpfProgramWarden) revokedProgramsLocked() int {
	count := 0
	for _, program := range w.programs {
		if program.State == ProgramRevoked {
			count++
		}
	}
	return count
}

func (w *BpfProgramWarden) statsLocked() BpfStats {
	stats := w.stats
	stats.ActivePrograms = w.activeProgramsLocked()
	stats.RevokedPrograms = w.revokedProgramsLocked()
	stats.Attachments = len(w.attachments)
	return stats
}

func (w *BpfProgramWarden) rejectLocked(err error) error {
	w.stats.Rejected++
	return err
}

func (w *BpfProgramWarden) decrementAttachmentCountsLocked(attachment BpfAttachment) {
	if count := w.programAttachNum[attachment.ProgramID]; count <= 1 {
		delete(w.programAttachNum, attachment.ProgramID)
	} else {
		w.programAttachNum[attachment.ProgramID] = count - 1
	}
	if count := w.targetAttachNum[attachment.TargetID]; count <= 1 {
		delete(w.targetAttachNum, attachment.TargetID)
	} else {
		w.targetAttachNum[attachment.TargetID] = count - 1
	}
}
