package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Sentinel errors reported by the save conflict arbiter.
var (
	ErrInvalidConfig    = errors.New("invalid config")
	ErrInvalidRequest   = errors.New("invalid request")
	ErrSlotLimit        = errors.New("slot limit reached")
	ErrDuplicateVersion = errors.New("duplicate save version")
	ErrStaleVersion     = errors.New("stale save version")
	ErrConflictOpen     = errors.New("unresolved save conflict")
	ErrConflictNotFound = errors.New("save conflict not found")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// SaveConfig carries the slot and version retention limits.
type SaveConfig struct {
	MaxSlots           int
	MaxVersionsPerSlot int
}

// VersionVector counts committed saves per device.
type VersionVector map[string]int

// SaveVersion is one uploaded save snapshot.
type SaveVersion struct {
	SlotID        string
	DeviceID      string
	Generation    int
	Vector        VersionVector
	ContentDigest string
}

// PendingConflict is one unresolved concurrent save fork.
type PendingConflict struct {
	ConflictID string
	SlotID     string
	Base       SaveVersion
	Challenger SaveVersion
}

// UploadResult is the outcome of one save upload.
type UploadResult struct {
	Accepted   bool
	Generation int
	Conflict   *PendingConflict
}

// ResolveResult is the outcome of one explicit conflict resolution.
type ResolveResult struct {
	SlotID     string
	Generation int
	Chosen     SaveVersion
	Discarded  SaveVersion
}

type slotState struct {
	current  SaveVersion
	archived []SaveVersion
	pending  *PendingConflict
}

const snapshotFormat = "gsb-save-conflict-arbiter-v1"

type snapshotDocument struct {
	Format           string         `json:"format"`
	ConflictSequence uint64         `json:"conflict_sequence"`
	Slots            []snapshotSlot `json:"slots"`
}

type snapshotSlot struct {
	SlotID   string           `json:"slot_id"`
	Current  SaveVersion      `json:"current"`
	Archived []SaveVersion    `json:"archived"`
	Pending  *PendingConflict `json:"pending,omitempty"`
}

// SaveConflictArbiter owns save slots, version vectors and pending conflicts.
type SaveConflictArbiter struct {
	cfg              SaveConfig
	mu               sync.Mutex
	slots            map[string]*slotState
	conflictSequence uint64
}

// NewSaveConflictArbiter validates the config and builds an empty arbiter.
func NewSaveConflictArbiter(cfg SaveConfig) (*SaveConflictArbiter, error) {
	if cfg.MaxSlots <= 0 || cfg.MaxVersionsPerSlot <= 0 {
		return nil, ErrInvalidConfig
	}
	return &SaveConflictArbiter{
		cfg:   cfg,
		slots: make(map[string]*slotState),
	}, nil
}

// Config returns the validated configuration.
func (a *SaveConflictArbiter) Config() SaveConfig {
	return a.cfg
}

// Upload compares one save version with the slot's current version.
func (a *SaveConflictArbiter) Upload(version SaveVersion) (UploadResult, error) {
	if !validUploadVersion(version) {
		return UploadResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	slot, exists := a.slots[version.SlotID]
	if exists && slot.pending != nil {
		return UploadResult{}, ErrConflictOpen
	}

	if !exists {
		if len(a.slots) >= a.cfg.MaxSlots {
			return UploadResult{}, ErrSlotLimit
		}
		accepted := cloneVersion(version)
		accepted.Generation = 1
		a.slots[version.SlotID] = &slotState{current: accepted}
		return UploadResult{Accepted: true, Generation: accepted.Generation}, nil
	}

	current := slot.current
	switch compareVectors(version.Vector, current.Vector) {
	case vectorsEqual:
		if version.ContentDigest == current.ContentDigest {
			return UploadResult{}, ErrDuplicateVersion
		}
		return a.openConflict(slot, current, version), nil
	case incomingDominates:
		accepted := cloneVersion(version)
		accepted.Generation = current.Generation + 1
		slot.archived = append(slot.archived, cloneVersion(current))
		slot.current = accepted
		a.trimArchived(slot)
		return UploadResult{Accepted: true, Generation: accepted.Generation}, nil
	case currentDominates:
		return UploadResult{}, ErrStaleVersion
	default:
		return a.openConflict(slot, current, version), nil
	}
}

// Current returns the current committed version of one slot.
func (a *SaveConflictArbiter) Current(slotID string) (SaveVersion, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok {
		return SaveVersion{}, false
	}
	return cloneVersion(slot.current), true
}

// Pending returns the unresolved conflict of one slot.
func (a *SaveConflictArbiter) Pending(slotID string) (PendingConflict, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok || slot.pending == nil {
		return PendingConflict{}, false
	}
	return cloneConflict(*slot.pending), true
}

// Resolve closes one conflict by explicitly choosing base or challenger.
func (a *SaveConflictArbiter) Resolve(slotID string, conflictID string, chooseChallenger bool) (ResolveResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok || slot.pending == nil || slot.pending.ConflictID != conflictID {
		return ResolveResult{}, ErrConflictNotFound
	}

	conflict := slot.pending
	var chosen SaveVersion
	var discarded SaveVersion
	if chooseChallenger {
		chosen = cloneVersion(conflict.Challenger)
		discarded = cloneVersion(conflict.Base)
	} else {
		chosen = cloneVersion(conflict.Base)
		discarded = cloneVersion(conflict.Challenger)
	}
	chosen.Generation = slot.current.Generation + 1
	chosen.Vector = maxVector(conflict.Base.Vector, conflict.Challenger.Vector)

	slot.archived = append(slot.archived, discarded)
	slot.current = chosen
	slot.pending = nil
	a.trimArchived(slot)

	return ResolveResult{
		SlotID:     slotID,
		Generation: chosen.Generation,
		Chosen:     cloneVersion(chosen),
		Discarded:  cloneVersion(discarded),
	}, nil
}

// Abort closes one conflict by keeping the base version.
func (a *SaveConflictArbiter) Abort(slotID string, conflictID string) (SaveVersion, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok || slot.pending == nil || slot.pending.ConflictID != conflictID {
		return SaveVersion{}, ErrConflictNotFound
	}

	slot.archived = append(slot.archived, cloneVersion(slot.pending.Challenger))
	slot.pending = nil
	a.trimArchived(slot)
	return cloneVersion(slot.current), nil
}

// History returns the retained versions of one slot in generation order.
func (a *SaveConflictArbiter) History(slotID string) ([]SaveVersion, error) {
	if slotID == "" {
		return nil, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok {
		return nil, ErrInvalidRequest
	}

	history := make([]SaveVersion, 0, len(slot.archived)+1)
	for _, version := range slot.archived {
		history = append(history, cloneVersion(version))
	}
	history = append(history, cloneVersion(slot.current))
	sort.SliceStable(history, func(i, j int) bool {
		return history[i].Generation < history[j].Generation
	})
	return history, nil
}

// SlotCount returns the number of known save slots.
func (a *SaveConflictArbiter) SlotCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.slots)
}

// Snapshot exports slots, current versions, history and pending conflicts.
func (a *SaveConflictArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	document := snapshotDocument{
		Format:           snapshotFormat,
		ConflictSequence: a.conflictSequence,
		Slots:            make([]snapshotSlot, 0, len(a.slots)),
	}

	slotIDs := make([]string, 0, len(a.slots))
	for slotID := range a.slots {
		slotIDs = append(slotIDs, slotID)
	}
	sort.Strings(slotIDs)
	for _, slotID := range slotIDs {
		slot := a.slots[slotID]
		entry := snapshotSlot{
			SlotID:  slotID,
			Current: cloneVersion(slot.current),
		}
		if len(slot.archived) > 0 {
			entry.Archived = make([]SaveVersion, 0, len(slot.archived))
			for _, version := range slot.archived {
				entry.Archived = append(entry.Archived, cloneVersion(version))
			}
		}
		if slot.pending != nil {
			pending := cloneConflict(*slot.pending)
			entry.Pending = &pending
		}
		document.Slots = append(document.Slots, entry)
	}

	data, err := json.Marshal(document)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SaveConflictArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var document snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if document.Format != snapshotFormat || document.Slots == nil || len(document.Slots) > a.cfg.MaxSlots {
		return ErrBadSnapshot
	}

	slots := make(map[string]*slotState, len(document.Slots))
	conflictIDs := make(map[string]struct{})
	for _, entry := range document.Slots {
		if !validStoredVersion(entry.SlotID, entry.Current) {
			return ErrBadSnapshot
		}
		if _, duplicate := slots[entry.SlotID]; duplicate {
			return ErrBadSnapshot
		}
		if len(entry.Archived) > a.cfg.MaxVersionsPerSlot-1 {
			return ErrBadSnapshot
		}

		slot := &slotState{current: cloneVersion(entry.Current)}
		for _, version := range entry.Archived {
			if !validStoredVersion(entry.SlotID, version) {
				return ErrBadSnapshot
			}
			slot.archived = append(slot.archived, cloneVersion(version))
		}

		if entry.Pending != nil {
			pending := cloneConflict(*entry.Pending)
			if pending.ConflictID == "" || pending.SlotID != entry.SlotID {
				return ErrBadSnapshot
			}
			if !validStoredVersion(entry.SlotID, pending.Base) || !validStoredVersion(entry.SlotID, pending.Challenger) {
				return ErrBadSnapshot
			}
			if !saveVersionsEqual(pending.Base, entry.Current) || pending.Challenger.Generation != entry.Current.Generation+1 {
				return ErrBadSnapshot
			}
			if _, duplicate := conflictIDs[pending.ConflictID]; duplicate {
				return ErrBadSnapshot
			}
			conflictIDs[pending.ConflictID] = struct{}{}
			slot.pending = &pending
		}
		slots[entry.SlotID] = slot
	}

	if len(conflictIDs) > 0 && document.ConflictSequence == 0 {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.slots = slots
	a.conflictSequence = document.ConflictSequence
	return nil
}

type vectorRelation int

const (
	vectorsEqual vectorRelation = iota
	incomingDominates
	currentDominates
	vectorsDivergent
)

func validUploadVersion(version SaveVersion) bool {
	if version.SlotID == "" || version.DeviceID == "" || version.ContentDigest == "" || len(version.Vector) == 0 {
		return false
	}
	for key, count := range version.Vector {
		if key == "" || count <= 0 {
			return false
		}
	}
	return true
}

func validStoredVersion(slotID string, version SaveVersion) bool {
	return version.SlotID == slotID && version.Generation > 0 && validUploadVersion(version)
}

func compareVectors(incoming VersionVector, current VersionVector) vectorRelation {
	incomingWins := true
	currentWins := true
	different := false

	for key, incomingCount := range incoming {
		currentCount := current[key]
		if incomingCount < currentCount {
			incomingWins = false
		}
		if incomingCount > currentCount {
			currentWins = false
			different = true
		}
	}
	for key, currentCount := range current {
		incomingCount := incoming[key]
		if currentCount < incomingCount {
			currentWins = false
		}
		if currentCount > incomingCount {
			incomingWins = false
			different = true
		}
	}

	switch {
	case !different:
		return vectorsEqual
	case incomingWins:
		return incomingDominates
	case currentWins:
		return currentDominates
	default:
		return vectorsDivergent
	}
}

func (a *SaveConflictArbiter) openConflict(slot *slotState, current SaveVersion, challenger SaveVersion) UploadResult {
	a.conflictSequence++
	conflict := PendingConflict{
		ConflictID: fmt.Sprintf("conflict-%d", a.conflictSequence),
		SlotID:     current.SlotID,
		Base:       cloneVersion(current),
		Challenger: cloneVersion(challenger),
	}
	conflict.Challenger.Generation = current.Generation + 1
	slot.pending = &conflict

	copied := cloneConflict(conflict)
	return UploadResult{Accepted: false, Conflict: &copied}
}

func (a *SaveConflictArbiter) trimArchived(slot *slotState) {
	sort.SliceStable(slot.archived, func(i, j int) bool {
		return slot.archived[i].Generation < slot.archived[j].Generation
	})
	maxArchived := a.cfg.MaxVersionsPerSlot - 1
	if len(slot.archived) <= maxArchived {
		return
	}
	excess := len(slot.archived) - maxArchived
	slot.archived = append([]SaveVersion(nil), slot.archived[excess:]...)
}

func maxVector(first VersionVector, second VersionVector) VersionVector {
	result := make(VersionVector, len(first)+len(second))
	for key, count := range first {
		result[key] = count
	}
	for key, count := range second {
		if existing, ok := result[key]; !ok || count > existing {
			result[key] = count
		}
	}
	return result
}

func cloneVersion(version SaveVersion) SaveVersion {
	version.Vector = cloneVector(version.Vector)
	return version
}

func cloneVector(vector VersionVector) VersionVector {
	if vector == nil {
		return nil
	}
	copied := make(VersionVector, len(vector))
	for key, count := range vector {
		copied[key] = count
	}
	return copied
}

func cloneConflict(conflict PendingConflict) PendingConflict {
	conflict.Base = cloneVersion(conflict.Base)
	conflict.Challenger = cloneVersion(conflict.Challenger)
	return conflict
}

func saveVersionsEqual(first SaveVersion, second SaveVersion) bool {
	if first.SlotID != second.SlotID || first.DeviceID != second.DeviceID ||
		first.Generation != second.Generation || first.ContentDigest != second.ContentDigest ||
		len(first.Vector) != len(second.Vector) {
		return false
	}
	for key, count := range first.Vector {
		if second.Vector[key] != count {
			return false
		}
	}
	return true
}
