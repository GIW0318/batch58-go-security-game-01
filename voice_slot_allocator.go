package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

const snapshotVersion = 1

// Sentinel errors reported while allocating, releasing and promoting voices.
var (
	ErrInvalidConfig   = errors.New("invalid config")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrVoiceExists     = errors.New("voice already exists")
	ErrVoiceNotFound   = errors.New("voice not found")
	ErrVoiceNotPlaying = errors.New("voice is not playing")
	ErrVoiceQueueFull  = errors.New("virtual voice limit reached")
	ErrBadSnapshot     = errors.New("malformed mixer snapshot")
)

// VoiceConfig carries the slot, group, release and virtual queue limits.
type VoiceConfig struct {
	MaxVoices     int
	MaxPerGroup   int
	MaxVirtual    int
	ReleaseFrames int
}

// VoiceState is the lifecycle state of one mixer voice.
type VoiceState string

const (
	VoicePlaying   VoiceState = "playing"
	VoiceReleasing VoiceState = "releasing"
	VoiceVirtual   VoiceState = "virtual"
	VoiceStopped   VoiceState = "stopped"
)

// VoiceRequest asks for one voice to be started in a group.
type VoiceRequest struct {
	VoiceID  string
	Group    string
	Priority int
}

// Voice is one mixer voice and its slot assignment.
type Voice struct {
	VoiceID      string
	Group        string
	Priority     int
	State        VoiceState
	Slot         int
	StartFrame   int64
	PlayedFrames int64
	ReleaseLeft  int
	Sequence     int64
}

// AdvanceResult reports the voices freed and promoted by one frame advance.
type AdvanceResult struct {
	Frame    int64
	Freed    []string
	Promoted []Voice
}

// VoiceStats summarizes current voice occupancy and cumulative counters.
type VoiceStats struct {
	Playing       int
	Releasing     int
	Virtual       int
	OccupiedSlots int
	TotalStarted  int64
	TotalSteals   int64
	TotalPromoted int64
}

type snapshotDocument struct {
	Version       int         `json:"version"`
	Config        VoiceConfig `json:"config"`
	Frame         int64       `json:"frame"`
	NextSequence  int64       `json:"next_sequence"`
	TotalStarted  int64       `json:"total_started"`
	TotalSteals   int64       `json:"total_steals"`
	TotalPromoted int64       `json:"total_promoted"`
	Slots         []string    `json:"slots"`
	Queue         []string    `json:"queue"`
	Voices        []Voice     `json:"voices"`
}

// VoiceSlotAllocator owns mixer slots and the virtual voice queue.
type VoiceSlotAllocator struct {
	cfg           VoiceConfig
	mu            sync.Mutex
	frame         int64
	nextSequence  int64
	totalStarted  int64
	totalSteals   int64
	totalPromoted int64
	voices        map[string]*Voice
	slots         []string
	queue         []string
}

func validateVoiceConfig(cfg VoiceConfig) error {
	if cfg.MaxVoices <= 0 || cfg.MaxPerGroup <= 0 || cfg.ReleaseFrames <= 0 || cfg.MaxVirtual < 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validateVoiceRequest(req VoiceRequest) error {
	if strings.TrimSpace(req.VoiceID) == "" || strings.TrimSpace(req.Group) == "" {
		return ErrInvalidRequest
	}
	return nil
}

// NewVoiceSlotAllocator validates the config and builds an empty allocator.
func NewVoiceSlotAllocator(cfg VoiceConfig) (*VoiceSlotAllocator, error) {
	if err := validateVoiceConfig(cfg); err != nil {
		return nil, err
	}
	return &VoiceSlotAllocator{
		cfg:          cfg,
		nextSequence: 1,
		voices:       make(map[string]*Voice),
		slots:        make([]string, cfg.MaxVoices),
		queue:        make([]string, 0, cfg.MaxVirtual),
	}, nil
}

// Config returns the validated configuration.
func (a *VoiceSlotAllocator) Config() VoiceConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Frame returns the current logical frame.
func (a *VoiceSlotAllocator) Frame() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// StartVoice admits one voice, stealing a lower-priority playing voice when
// allowed and queueing it as virtual when no slot can be taken.
func (a *VoiceSlotAllocator) StartVoice(req VoiceRequest) (Voice, error) {
	if err := validateVoiceRequest(req); err != nil {
		return Voice{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.voices[req.VoiceID]; exists {
		return Voice{}, ErrVoiceExists
	}

	occupied := a.occupiedSlotsLocked()
	groupUsed := a.groupVoiceCountLocked(req.Group)

	if occupied < a.cfg.MaxVoices && groupUsed < a.cfg.MaxPerGroup {
		slot := a.minFreeSlotLocked()
		voice := a.newVoiceLocked(req, slot, VoicePlaying, a.frame)
		a.voices[req.VoiceID] = voice
		a.slots[slot] = req.VoiceID
		return *voice, nil
	}

	var victim *Voice
	switch {
	case groupUsed >= a.cfg.MaxPerGroup:
		victim = a.selectPreemptionLocked(req, req.Group)
	case occupied >= a.cfg.MaxVoices:
		victim = a.selectPreemptionLocked(req, "")
	}

	if victim != nil {
		return a.commitPreemptionLocked(req, victim), nil
	}

	if len(a.queue) >= a.cfg.MaxVirtual {
		return Voice{}, ErrVoiceQueueFull
	}

	voice := a.newVoiceLocked(req, -1, VoiceVirtual, a.frame)
	a.voices[req.VoiceID] = voice
	a.queue = append(a.queue, req.VoiceID)
	sort.SliceStable(a.queue, func(i, j int) bool {
		return comparePromotionVoice(a.voices[a.queue[i]], a.voices[a.queue[j]]) < 0
	})
	return *voice, nil
}

// StopVoice moves a playing voice to its release tail, cancels a virtual
// voice, and rejects a voice that is already releasing.
func (a *VoiceSlotAllocator) StopVoice(voiceID string) (Voice, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	voice, ok := a.voices[voiceID]
	if !ok {
		return Voice{}, ErrVoiceNotFound
	}

	switch voice.State {
	case VoicePlaying:
		voice.State = VoiceReleasing
		voice.ReleaseLeft = a.cfg.ReleaseFrames
		return *voice, nil
	case VoiceVirtual:
		canceled := *voice
		canceled.State = VoiceStopped
		a.removeQueueIDLocked(voiceID)
		delete(a.voices, voiceID)
		return canceled, nil
	case VoiceReleasing:
		return Voice{}, ErrVoiceNotPlaying
	default:
		return Voice{}, ErrVoiceNotPlaying
	}
}

// ResumeVoice rolls a releasing voice back to playing before its tail ends.
func (a *VoiceSlotAllocator) ResumeVoice(voiceID string) (Voice, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	voice, ok := a.voices[voiceID]
	if !ok {
		return Voice{}, ErrVoiceNotFound
	}
	if voice.State != VoiceReleasing {
		return Voice{}, ErrVoiceNotPlaying
	}

	voice.State = VoicePlaying
	voice.ReleaseLeft = 0
	return *voice, nil
}

// Advance moves the logical frame and all voice progress, freeing slots and
// promoting virtual voices in deterministic order.
func (a *VoiceSlotAllocator) Advance(frames int) (AdvanceResult, error) {
	if frames < 0 {
		return AdvanceResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if frames == 0 {
		return AdvanceResult{
			Frame:    a.frame,
			Freed:    []string{},
			Promoted: []Voice{},
		}, nil
	}

	a.frame += int64(frames)
	expiredIDs := make([]string, 0)
	for _, ownerID := range a.slots {
		if ownerID == "" {
			continue
		}
		voice := a.voices[ownerID]
		if voice == nil {
			continue
		}

		voice.PlayedFrames += int64(frames)
		if voice.State == VoiceReleasing {
			voice.ReleaseLeft -= frames
			if voice.ReleaseLeft <= 0 {
				expiredIDs = append(expiredIDs, ownerID)
			}
		}
	}

	freed := make([]string, 0, len(expiredIDs))
	for _, voiceID := range expiredIDs {
		voice := a.voices[voiceID]
		if voice == nil {
			continue
		}
		slot := voice.Slot
		delete(a.voices, voiceID)
		if slot >= 0 && slot < len(a.slots) && a.slots[slot] == voiceID {
			a.slots[slot] = ""
		}
		freed = append(freed, voiceID)
	}

	promoted := a.promoteLocked()
	return AdvanceResult{Frame: a.frame, Freed: freed, Promoted: promoted}, nil
}

// VoiceInfo returns one stored voice copy.
func (a *VoiceSlotAllocator) VoiceInfo(voiceID string) (Voice, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	voice, ok := a.voices[voiceID]
	if !ok {
		return Voice{}, false
	}
	return *voice, true
}

// Voices returns playing and releasing voices ordered by slot.
func (a *VoiceSlotAllocator) Voices() []Voice {
	a.mu.Lock()
	defer a.mu.Unlock()

	voices := make([]Voice, 0, a.occupiedSlotsLocked())
	for _, ownerID := range a.slots {
		if ownerID == "" {
			continue
		}
		voice := a.voices[ownerID]
		if voice == nil || (voice.State != VoicePlaying && voice.State != VoiceReleasing) {
			continue
		}
		voices = append(voices, *voice)
	}
	return voices
}

// VirtualVoices returns queued voices in promotion order.
func (a *VoiceSlotAllocator) VirtualVoices() []Voice {
	a.mu.Lock()
	defer a.mu.Unlock()

	voices := make([]Voice, 0, len(a.queue))
	for _, voiceID := range a.queue {
		voice, ok := a.voices[voiceID]
		if !ok || voice.State != VoiceVirtual {
			continue
		}
		voices = append(voices, *voice)
	}
	return voices
}

// SlotCount returns the number of occupied slots.
func (a *VoiceSlotAllocator) SlotCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.occupiedSlotsLocked()
}

// Stats reports voice occupancy and cumulative counters.
func (a *VoiceSlotAllocator) Stats() VoiceStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := VoiceStats{
		OccupiedSlots: a.occupiedSlotsLocked(),
		TotalStarted:  a.totalStarted,
		TotalSteals:   a.totalSteals,
		TotalPromoted: a.totalPromoted,
	}
	for _, voice := range a.voices {
		switch voice.State {
		case VoicePlaying:
			stats.Playing++
		case VoiceReleasing:
			stats.Releasing++
		case VoiceVirtual:
			stats.Virtual++
		}
	}
	return stats
}

// Snapshot exports slots, voices, release tails and the virtual queue.
func (a *VoiceSlotAllocator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := snapshotDocument{
		Version:       snapshotVersion,
		Config:        a.cfg,
		Frame:         a.frame,
		NextSequence:  a.nextSequence,
		TotalStarted:  a.totalStarted,
		TotalSteals:   a.totalSteals,
		TotalPromoted: a.totalPromoted,
		Slots:         append([]string(nil), a.slots...),
		Queue:         append([]string(nil), a.queue...),
		Voices:        make([]Voice, 0, len(a.voices)),
	}
	for _, voice := range a.voices {
		doc.Voices = append(doc.Voices, *voice)
	}
	sort.Slice(doc.Voices, func(i, j int) bool {
		return doc.Voices[i].VoiceID < doc.Voices[j].VoiceID
	})

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole allocator state from a snapshot.
func (a *VoiceSlotAllocator) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotDocument(&doc); err != nil {
		return ErrBadSnapshot
	}

	voices := make(map[string]*Voice, len(doc.Voices))
	for i := range doc.Voices {
		voice := doc.Voices[i]
		voices[voice.VoiceID] = &voice
	}

	a.cfg = doc.Config
	a.frame = doc.Frame
	a.nextSequence = doc.NextSequence
	a.totalStarted = doc.TotalStarted
	a.totalSteals = doc.TotalSteals
	a.totalPromoted = doc.TotalPromoted
	a.voices = voices
	a.slots = append([]string(nil), doc.Slots...)
	a.queue = append([]string(nil), doc.Queue...)
	return nil
}

func (a *VoiceSlotAllocator) newVoiceLocked(req VoiceRequest, slot int, state VoiceState, startFrame int64) *Voice {
	voice := &Voice{
		VoiceID:    req.VoiceID,
		Group:      req.Group,
		Priority:   req.Priority,
		State:      state,
		Slot:       slot,
		StartFrame: startFrame,
		Sequence:   a.nextSequence,
	}
	a.nextSequence++
	a.totalStarted++
	return voice
}

func (a *VoiceSlotAllocator) occupiedSlotsLocked() int {
	count := 0
	for _, ownerID := range a.slots {
		if ownerID != "" {
			count++
		}
	}
	return count
}

func (a *VoiceSlotAllocator) groupVoiceCountLocked(group string) int {
	count := 0
	for _, ownerID := range a.slots {
		if ownerID == "" {
			continue
		}
		if voice := a.voices[ownerID]; voice != nil && voice.Group == group {
			count++
		}
	}
	return count
}

func (a *VoiceSlotAllocator) minFreeSlotLocked() int {
	for slot, ownerID := range a.slots {
		if ownerID == "" {
			return slot
		}
	}
	return -1
}

func (a *VoiceSlotAllocator) removeQueueIDLocked(voiceID string) {
	for index, queuedID := range a.queue {
		if queuedID == voiceID {
			a.queue = append(a.queue[:index], a.queue[index+1:]...)
			return
		}
	}
}

func (a *VoiceSlotAllocator) selectPreemptionLocked(req VoiceRequest, group string) *Voice {
	var selected *Voice
	for _, ownerID := range a.slots {
		if ownerID == "" {
			continue
		}
		candidate := a.voices[ownerID]
		if candidate == nil || candidate.State != VoicePlaying {
			continue
		}
		if group != "" && candidate.Group != group {
			continue
		}
		if candidate.Priority >= req.Priority {
			continue
		}
		if selected == nil || comparePreemptionCandidate(candidate, selected) < 0 {
			selected = candidate
		}
	}
	return selected
}

func (a *VoiceSlotAllocator) commitPreemptionLocked(req VoiceRequest, victim *Voice) Voice {
	slot := victim.Slot
	victimID := victim.VoiceID

	voice := a.newVoiceLocked(req, slot, VoicePlaying, a.frame)
	delete(a.voices, victimID)
	a.voices[req.VoiceID] = voice
	a.slots[slot] = req.VoiceID
	a.totalSteals++
	return *voice
}

func (a *VoiceSlotAllocator) promoteLocked() []Voice {
	promoted := make([]Voice, 0)

	for a.occupiedSlotsLocked() < a.cfg.MaxVoices {
		queueIndex := -1
		for index, voiceID := range a.queue {
			voice := a.voices[voiceID]
			if voice == nil || voice.State != VoiceVirtual {
				continue
			}
			if a.groupVoiceCountLocked(voice.Group) >= a.cfg.MaxPerGroup {
				continue
			}
			queueIndex = index
			break
		}

		if queueIndex < 0 {
			break
		}

		voiceID := a.queue[queueIndex]
		voice := a.voices[voiceID]
		slot := a.minFreeSlotLocked()
		if slot < 0 {
			break
		}

		a.queue = append(a.queue[:queueIndex], a.queue[queueIndex+1:]...)
		voice.State = VoicePlaying
		voice.Slot = slot
		voice.StartFrame = a.frame
		voice.PlayedFrames = 0
		voice.ReleaseLeft = 0
		a.slots[slot] = voiceID
		a.totalPromoted++
		promoted = append(promoted, *voice)
	}

	return promoted
}

func comparePreemptionCandidate(left, right *Voice) int {
	if left.Priority != right.Priority {
		if left.Priority < right.Priority {
			return -1
		}
		return 1
	}
	if left.StartFrame != right.StartFrame {
		if left.StartFrame < right.StartFrame {
			return -1
		}
		return 1
	}
	return strings.Compare(left.VoiceID, right.VoiceID)
}

func comparePromotionVoice(left, right *Voice) int {
	if left.Priority != right.Priority {
		if left.Priority > right.Priority {
			return -1
		}
		return 1
	}
	if left.Sequence != right.Sequence {
		if left.Sequence < right.Sequence {
			return -1
		}
		return 1
	}
	return strings.Compare(left.VoiceID, right.VoiceID)
}

func validateSnapshotDocument(doc *snapshotDocument) error {
	if doc.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if validateVoiceConfig(doc.Config) != nil {
		return errors.New("invalid snapshot config")
	}
	if doc.Frame < 0 || doc.NextSequence <= 0 ||
		doc.TotalStarted < 0 || doc.TotalSteals < 0 || doc.TotalPromoted < 0 {
		return errors.New("invalid snapshot counters")
	}
	if doc.TotalStarted != doc.NextSequence-1 {
		return errors.New("invalid sequence counter")
	}
	if len(doc.Slots) != doc.Config.MaxVoices {
		return errors.New("invalid snapshot slot array")
	}

	voices := make(map[string]*Voice, len(doc.Voices))
	for i := range doc.Voices {
		voice := &doc.Voices[i]
		if strings.TrimSpace(voice.VoiceID) == "" || strings.TrimSpace(voice.Group) == "" {
			return errors.New("invalid snapshot voice identity")
		}
		if _, exists := voices[voice.VoiceID]; exists {
			return errors.New("duplicate snapshot voice")
		}
		if voice.Sequence <= 0 || voice.Sequence >= doc.NextSequence {
			return errors.New("invalid snapshot sequence")
		}
		if voice.StartFrame < 0 || voice.StartFrame > doc.Frame || voice.PlayedFrames < 0 {
			return errors.New("invalid snapshot frame progress")
		}

		switch voice.State {
		case VoicePlaying:
			if voice.Slot < 0 || voice.Slot >= len(doc.Slots) || voice.ReleaseLeft != 0 {
				return errors.New("invalid playing snapshot voice")
			}
		case VoiceReleasing:
			if voice.Slot < 0 || voice.Slot >= len(doc.Slots) ||
				voice.ReleaseLeft <= 0 || voice.ReleaseLeft > doc.Config.ReleaseFrames {
				return errors.New("invalid releasing snapshot voice")
			}
		case VoiceVirtual:
			if voice.Slot != -1 || voice.ReleaseLeft != 0 || voice.PlayedFrames != 0 {
				return errors.New("invalid virtual snapshot voice")
			}
		default:
			return errors.New("unknown snapshot voice state")
		}
		voices[voice.VoiceID] = voice
	}

	groupCounts := make(map[string]int)
	for slot, ownerID := range doc.Slots {
		if ownerID == "" {
			continue
		}
		voice, ok := voices[ownerID]
		if !ok {
			return errors.New("snapshot slot has unknown owner")
		}
		if voice.State != VoicePlaying && voice.State != VoiceReleasing {
			return errors.New("snapshot slot owns non-slot voice")
		}
		if voice.Slot != slot || doc.Slots[voice.Slot] != voice.VoiceID {
			return errors.New("snapshot slot assignment mismatch")
		}
		groupCounts[voice.Group]++
		if groupCounts[voice.Group] > doc.Config.MaxPerGroup {
			return errors.New("snapshot group limit exceeded")
		}
	}

	if len(doc.Queue) > doc.Config.MaxVirtual {
		return errors.New("snapshot queue limit exceeded")
	}

	queued := make(map[string]bool, len(doc.Queue))
	var previous *Voice
	for _, voiceID := range doc.Queue {
		if voiceID == "" || queued[voiceID] {
			return errors.New("invalid snapshot queue entry")
		}
		queued[voiceID] = true
		voice, ok := voices[voiceID]
		if !ok || voice.State != VoiceVirtual {
			return errors.New("snapshot queue contains non-virtual voice")
		}
		if previous != nil && comparePromotionVoice(previous, voice) > 0 {
			return errors.New("snapshot queue order is inconsistent")
		}
		previous = voice
	}

	virtualCount := 0
	for _, voice := range doc.Voices {
		if voice.State != VoiceVirtual {
			continue
		}
		virtualCount++
		if !queued[voice.VoiceID] {
			return errors.New("virtual voice missing from snapshot queue")
		}
	}
	if virtualCount != len(doc.Queue) {
		return errors.New("snapshot queue and voices disagree")
	}

	return nil
}
