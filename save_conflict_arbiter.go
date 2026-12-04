package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// SaveConflictArbiter owns save slots, version vectors and pending conflicts.
type SaveConflictArbiter struct {
	cfg SaveConfig
	mu  sync.Mutex
}

// NewSaveConflictArbiter validates the config and builds an empty arbiter.
func NewSaveConflictArbiter(cfg SaveConfig) (*SaveConflictArbiter, error) {
	return nil, errNotImplemented
}

// Config returns the validated configuration.
func (a *SaveConflictArbiter) Config() SaveConfig {
	return a.cfg
}

// Upload compares one save version with the slot's current version.
func (a *SaveConflictArbiter) Upload(version SaveVersion) (UploadResult, error) {
	return UploadResult{}, errNotImplemented
}

// Current returns the current committed version of one slot.
func (a *SaveConflictArbiter) Current(slotID string) (SaveVersion, bool) {
	return SaveVersion{}, false
}

// Pending returns the unresolved conflict of one slot.
func (a *SaveConflictArbiter) Pending(slotID string) (PendingConflict, bool) {
	return PendingConflict{}, false
}

// Resolve closes one conflict by explicitly choosing base or challenger.
func (a *SaveConflictArbiter) Resolve(slotID string, conflictID string, chooseChallenger bool) (ResolveResult, error) {
	return ResolveResult{}, errNotImplemented
}

// Abort closes one conflict by keeping the base version.
func (a *SaveConflictArbiter) Abort(slotID string, conflictID string) (SaveVersion, error) {
	return SaveVersion{}, errNotImplemented
}

// History returns the retained versions of one slot in generation order.
func (a *SaveConflictArbiter) History(slotID string) ([]SaveVersion, error) {
	return nil, errNotImplemented
}

// SlotCount returns the number of known save slots.
func (a *SaveConflictArbiter) SlotCount() int {
	return 0
}

// Snapshot exports slots, current versions, history and pending conflicts.
func (a *SaveConflictArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SaveConflictArbiter) Restore(data []byte) error {
	return errNotImplemented
}
