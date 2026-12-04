package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the target lock arbiter.
var (
	ErrInvalidPlayer      = errors.New("invalid player")
	ErrNoCandidate        = errors.New("no eligible candidate")
	ErrCandidateBudget    = errors.New("candidate budget exceeded")
	ErrDuplicateCandidate = errors.New("duplicate candidate")
	ErrAlreadyLocked      = errors.New("player already has a lock")
	ErrNoLock             = errors.New("player has no lock")
	ErrTargetNotEligible  = errors.New("target not eligible")
	ErrSwitchCooldown     = errors.New("switch cooldown active")
	ErrLockLost           = errors.New("lock lost")
	ErrBadSnapshot        = errors.New("malformed lock snapshot")
)

// Lock status values.
const (
	LockNone  = "none"
	LockHeld  = "held"
	LockGrace = "grace"
)

// LockConfig carries range, grace, cooldown and candidate budget.
type LockConfig struct {
	MaxRange            int
	GraceTicks          uint64
	SwitchCooldownTicks uint64
	MaxCandidates       int
}

// Candidate is one entity offered during a lock refresh.
type Candidate struct {
	EntityID string
	Distance int
	Alive    bool
	Visible  bool
	Stealth  bool
}

// LockView is the visible lock state of one player.
type LockView struct {
	PlayerID       string
	TargetID       string
	Status         string
	SinceTick      uint64
	GraceUntilTick uint64
	LastSwitchTick uint64
	HasSwitched    bool
}

// TargetLockArbiter owns per-player target locks and grace windows.
type TargetLockArbiter struct {
	cfg LockConfig
	mu  sync.Mutex
}

// NewTargetLockArbiter builds an empty lock arbiter.
func NewTargetLockArbiter(cfg LockConfig) *TargetLockArbiter {
	return &TargetLockArbiter{cfg: cfg}
}

// Config returns the configuration the arbiter was built with.
func (a *TargetLockArbiter) Config() LockConfig {
	return a.cfg
}

// Acquire establishes the deterministic nearest eligible lock.
func (a *TargetLockArbiter) Acquire(playerID string, tick uint64, candidates []Candidate) (LockView, error) {
	return LockView{}, errNotImplemented
}

// Refresh advances one lock at the given tick.
func (a *TargetLockArbiter) Refresh(playerID string, tick uint64, candidates []Candidate) (LockView, error) {
	return LockView{}, errNotImplemented
}

// Switch changes the locked target under the cooldown rule.
func (a *TargetLockArbiter) Switch(playerID, targetID string, tick uint64) (LockView, error) {
	return LockView{}, errNotImplemented
}

// Release clears one existing lock.
func (a *TargetLockArbiter) Release(playerID string) error {
	return errNotImplemented
}

// InspectLock returns the current lock state of one player.
func (a *TargetLockArbiter) InspectLock(playerID string) (LockView, bool) {
	return LockView{}, false
}

// ResetPlayer clears one player idempotently.
func (a *TargetLockArbiter) ResetPlayer(playerID string) error {
	return errNotImplemented
}

// ActiveCount returns the number of held or grace locks.
func (a *TargetLockArbiter) ActiveCount() int {
	return 0
}

// PlayerCount returns the number of tracked players.
func (a *TargetLockArbiter) PlayerCount() int {
	return 0
}

// Snapshot exports every lock, grace deadline and candidate snapshot.
func (a *TargetLockArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *TargetLockArbiter) Restore(data []byte) error {
	return errNotImplemented
}
