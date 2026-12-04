package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the turn scheduler.
var (
	ErrInvalidConfig    = errors.New("invalid scheduler config")
	ErrInvalidCombatant = errors.New("invalid combatant")
	ErrDuplicateID      = errors.New("combatant already registered")
	ErrUnknownID        = errors.New("combatant not found")
	ErrNotReady         = errors.New("combatant not ready")
	ErrTicksBudget      = errors.New("tick budget exceeded")
	ErrBadSnapshot      = errors.New("malformed scheduler snapshot")
)

// Combatant status values.
const (
	CombatantWaiting = "waiting"
	CombatantReady   = "ready"
	CombatantDown    = "down"
)

// AtbConfig carries the action threshold, the gauge ceiling and the tick budget.
type AtbConfig struct {
	Threshold          int
	GaugeCap           int
	MaxTicksPerAdvance int
}

// Combatant is one battle participant tracked by the scheduler.
type Combatant struct {
	ID    string
	Speed int
	Gauge int
	Alive bool
	Acts  int
}

// AtbStats is a read-only summary of the scheduler.
type AtbStats struct {
	Combatants int
	Alive      int
	Ready      int
	TotalActs  int
}

type atbUnit struct {
	combatant Combatant
}

// AtbTurnScheduler owns the gauge accumulation and deterministic action order.
type AtbTurnScheduler struct {
	cfg AtbConfig
	mu  sync.Mutex
}

// NewAtbTurnScheduler validates the configuration and builds an empty scheduler.
func NewAtbTurnScheduler(cfg AtbConfig) (*AtbTurnScheduler, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the scheduler was built with.
func (s *AtbTurnScheduler) Config() AtbConfig {
	return AtbConfig{}
}

// Add registers one living combatant with a positive speed and a zero gauge.
func (s *AtbTurnScheduler) Add(id string, speed int) error {
	return errNotImplemented
}

// Advance moves the logical clock and accumulates every living gauge.
func (s *AtbTurnScheduler) Advance(ticks int) (int, error) {
	return 0, errNotImplemented
}

// Ready returns the ready combatants ordered by descending gauge, then by ID.
func (s *AtbTurnScheduler) Ready() []Combatant {
	return nil
}

// Next returns the combatant that would act first.
func (s *AtbTurnScheduler) Next() (Combatant, bool) {
	return Combatant{}, false
}

// Act consumes one threshold of gauge from a ready combatant and returns the rest.
func (s *AtbTurnScheduler) Act(id string) (int, error) {
	return 0, errNotImplemented
}

// Delay lowers one living combatant's gauge without going below zero.
func (s *AtbTurnScheduler) Delay(id string, amount int) error {
	return errNotImplemented
}

// SetSpeed changes the speed applied by later advances.
func (s *AtbTurnScheduler) SetSpeed(id string, speed int) error {
	return errNotImplemented
}

// Down removes one combatant from the ready set; repeated calls are idempotent.
func (s *AtbTurnScheduler) Down(id string) error {
	return errNotImplemented
}

// Revive returns one combatant to the living set; repeated calls are idempotent.
func (s *AtbTurnScheduler) Revive(id string) error {
	return errNotImplemented
}

// Gauge returns the current action gauge of one combatant.
func (s *AtbTurnScheduler) Gauge(id string) (int, bool) {
	return 0, false
}

// Stats returns the current counts of the scheduler.
func (s *AtbTurnScheduler) Stats() AtbStats {
	return AtbStats{}
}

// Snapshot exports the configuration, every combatant and the action count.
func (s *AtbTurnScheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scheduler state from a snapshot.
func (s *AtbTurnScheduler) Restore(data []byte) error {
	return errNotImplemented
}

type atbSnapshot struct {
	Config     AtbConfig
	Combatants []Combatant
	TotalActs  int
}
