package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the threat table.
var (
	ErrInvalidActor       = errors.New("invalid actor")
	ErrActorExists        = errors.New("actor already in encounter")
	ErrActorLimit         = errors.New("actor limit reached")
	ErrActorNotFound      = errors.New("actor not in encounter")
	ErrInvalidAmount      = errors.New("invalid threat amount")
	ErrInvalidPercent     = errors.New("invalid threat percentage")
	ErrInsufficientThreat = errors.New("insufficient threat to transfer")
	ErrSameActor          = errors.New("source and target actor are the same")
	ErrTauntActive        = errors.New("another taunt is active")
	ErrInvalidTaunt       = errors.New("invalid taunt duration")
	ErrBadSnapshot        = errors.New("malformed threat snapshot")
)

// ThreatConfig carries the participant ceiling, personal cap and switch ratio.
type ThreatConfig struct {
	MaxActors         int
	MaxThreatPerActor int64
	SwitchPercent     int64
}

// ThreatEntry is one row of the ordered threat table.
type ThreatEntry struct {
	ActorID  string
	Threat   int64
	JoinSeq  int
	Taunting bool
}

// ThreatTableArbiter owns one encounter's threat table.
type ThreatTableArbiter struct {
	cfg ThreatConfig

	mu  sync.Mutex
	now time.Time
}

// NewThreatTableArbiter builds an empty encounter.
func NewThreatTableArbiter(cfg ThreatConfig) *ThreatTableArbiter {
	return &ThreatTableArbiter{cfg: cfg}
}

// Config returns the encounter configuration.
func (t *ThreatTableArbiter) Config() ThreatConfig {
	return t.cfg
}

// SetNow moves the module clock used for taunt expiry.
func (t *ThreatTableArbiter) SetNow(now time.Time) {
	t.now = now
}

// JoinEncounter adds one participant with zero threat.
func (t *ThreatTableArbiter) JoinEncounter(actorID string) error {
	return errNotImplemented
}

// LeaveEncounter removes one participant and repairs the target.
func (t *ThreatTableArbiter) LeaveEncounter(actorID string) error {
	return errNotImplemented
}

// AddThreat adds threat with the personal cap applied.
func (t *ThreatTableArbiter) AddThreat(actorID string, amount int64) error {
	return errNotImplemented
}

// DropThreat reduces the actor's threat by a whole percentage.
func (t *ThreatTableArbiter) DropThreat(actorID string, percent int) error {
	return errNotImplemented
}

// TransferThreat moves threat atomically between two participants.
func (t *ThreatTableArbiter) TransferThreat(fromID, toID string, amount int64) error {
	return errNotImplemented
}

// Taunt forces the target for the given duration.
func (t *ThreatTableArbiter) Taunt(actorID string, duration time.Duration) error {
	return errNotImplemented
}

// CurrentTarget returns the actor the encounter is currently attacking.
func (t *ThreatTableArbiter) CurrentTarget() string {
	return ""
}

// ThreatOf returns one actor's current threat.
func (t *ThreatTableArbiter) ThreatOf(actorID string) (int64, bool) {
	return 0, false
}

// Table returns the deterministic threat ordering.
func (t *ThreatTableArbiter) Table() []ThreatEntry {
	return nil
}

// Reset clears the whole encounter and returns the removed participant count.
func (t *ThreatTableArbiter) Reset() int {
	return 0
}

// Snapshot exports participants, threats, join order and taunt expiry.
func (t *ThreatTableArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole encounter from a snapshot.
func (t *ThreatTableArbiter) Restore(data []byte) error {
	return errNotImplemented
}
