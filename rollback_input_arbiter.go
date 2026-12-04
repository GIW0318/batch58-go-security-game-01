package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the rollback input arbiter.
var (
	ErrInvalidPlayer     = errors.New("invalid player")
	ErrPlayerExists      = errors.New("player already joined")
	ErrPlayerLimit       = errors.New("player limit reached")
	ErrJoinClosed        = errors.New("joining is closed")
	ErrUnknownPlayer     = errors.New("player not joined")
	ErrInvalidFrame      = errors.New("invalid frame input")
	ErrTickOutOfWindow   = errors.New("tick outside input window")
	ErrConfirmedConflict = errors.New("confirmed tick cannot be rewritten")
	ErrInputConflict     = errors.New("input already recorded for tick")
	ErrRollbackBudget    = errors.New("rollback budget exceeded")
	ErrAdvanceBudget     = errors.New("advance budget exceeded")
	ErrBackwardAdvance   = errors.New("advance target is behind simulated tick")
	ErrBadSnapshot       = errors.New("malformed input snapshot")
)

// RollbackConfig carries the player, window and resimulation limits.
type RollbackConfig struct {
	MaxPlayers        int
	InputWindow       int
	MaxRollbackFrames int
	MaxAdvanceFrames  int
}

// FrameInput is one player action submitted for one simulation tick.
type FrameInput struct {
	Player   string
	Tick     int
	Action   string
	Sequence int
}

// SubmitResult reports whether a submitted input forced a rollback.
type SubmitResult struct {
	Accepted     bool
	Rollback     bool
	RollbackFrom int
}

// AdvanceResult reports how far the simulation advanced and which ticks were
// simulated with predicted input.
type AdvanceResult struct {
	SimulatedTo    int
	PredictedTicks []int
}

// InputStatus is the effective input of one player at one tick.
type InputStatus struct {
	Input     FrameInput
	Predicted bool
	Present   bool
}

// ArbiterStats summarises the timeline state.
type ArbiterStats struct {
	Players   int
	Simulated int
	Confirmed int
	Rollbacks int
}

// RollbackInputArbiter owns the deterministic input timeline and its simulated
// and confirmed watermarks.
type RollbackInputArbiter struct {
	cfg RollbackConfig
	mu  sync.Mutex
}

// NewRollbackInputArbiter builds an empty timeline.
func NewRollbackInputArbiter(cfg RollbackConfig) *RollbackInputArbiter {
	return &RollbackInputArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *RollbackInputArbiter) Config() RollbackConfig {
	return a.cfg
}

// Join adds one player before the first simulated tick.
func (a *RollbackInputArbiter) Join(player string) error {
	return errNotImplemented
}

// Players returns the joined players in sorted order.
func (a *RollbackInputArbiter) Players() []string {
	return nil
}

// Submit records one frame input and reports any forced rollback.
func (a *RollbackInputArbiter) Submit(in FrameInput) (SubmitResult, error) {
	return SubmitResult{}, errNotImplemented
}

// AdvanceTo simulates forward to the target tick using actual or predicted input.
func (a *RollbackInputArbiter) AdvanceTo(tick int) (AdvanceResult, error) {
	return AdvanceResult{}, errNotImplemented
}

// SimulatedTick returns the highest simulated tick.
func (a *RollbackInputArbiter) SimulatedTick() int {
	return 0
}

// ConfirmedTick returns the highest tick whose inputs are all actual.
func (a *RollbackInputArbiter) ConfirmedTick() int {
	return 0
}

// PendingPlayers returns the joined players without actual input at one tick.
func (a *RollbackInputArbiter) PendingPlayers(tick int) []string {
	return nil
}

// EffectiveInput returns the actual or predicted input of one player at one tick.
func (a *RollbackInputArbiter) EffectiveInput(tick int, player string) (InputStatus, bool) {
	return InputStatus{}, false
}

// RollbackCount returns how many submissions forced a rollback.
func (a *RollbackInputArbiter) RollbackCount() int {
	return 0
}

// Stats returns a summary of the timeline state.
func (a *RollbackInputArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot exports players, inputs and both watermarks.
func (a *RollbackInputArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole timeline from a snapshot.
func (a *RollbackInputArbiter) Restore(data []byte) error {
	return errNotImplemented
}
