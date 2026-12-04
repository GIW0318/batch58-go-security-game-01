package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the movement warden.
var (
	ErrInvalidConfig    = errors.New("invalid warden config")
	ErrInvalidPlayer    = errors.New("invalid player id")
	ErrPlayerExists     = errors.New("player already joined")
	ErrPlayerLimit      = errors.New("player limit reached")
	ErrUnknownPlayer    = errors.New("unknown player")
	ErrTickOrder        = errors.New("tick order violation")
	ErrStaleTick        = errors.New("stale move tick")
	ErrTickGap          = errors.New("move tick gap too large")
	ErrInvalidMove      = errors.New("invalid move payload")
	ErrOverBudget       = errors.New("movement budget exceeded")
	ErrTeleportRequired = errors.New("teleport grant required")
	ErrTeleportExpired  = errors.New("teleport grant expired")
	ErrTeleportTarget   = errors.New("teleport target mismatch")
	ErrBadSnapshot      = errors.New("malformed warden snapshot")
)

// Config carries the hard limits of one authoritative warden.
type Config struct {
	MaxPlayers          int
	UnitsPerTick        float64
	BurstTicks          int
	MaxTickGap          uint64
	TeleportWindowTicks uint64
}

// MoveInput is one position update reported by a client.
type MoveInput struct {
	PlayerID        string
	Tick            uint64
	X               float64
	Y               float64
	Teleport        bool
	TeleportGrantID string
}

// MoveResult is the verdict of one position update.
type MoveResult struct {
	Accepted        bool
	X               float64
	Y               float64
	Tick            uint64
	RemainingBudget float64
	CorrectionX     float64
	CorrectionY     float64
	TeleportUsed    bool
}

// Position is the authoritative state of one player.
type Position struct {
	PlayerID        string
	X               float64
	Y               float64
	Tick            uint64
	RemainingBudget float64
}

// TeleportGrant is one server-issued jump permission.
type TeleportGrant struct {
	ID          string
	PlayerID    string
	TargetX     float64
	TargetY     float64
	ExpiresTick uint64
}

// WardenStats summarizes accepted and rejected traffic.
type WardenStats struct {
	Players     int
	Accepted    int
	Rejected    int
	Teleports   int
	CurrentTick uint64
}

// MovementBudgetWarden is the authoritative movement arbiter.
type MovementBudgetWarden struct {
	mu  sync.Mutex
	cfg Config
}

// NewMovementBudgetWarden creates an empty warden.
func NewMovementBudgetWarden(cfg Config) *MovementBudgetWarden {
	return &MovementBudgetWarden{cfg: cfg}
}

// Config returns the configured limits.
func (w *MovementBudgetWarden) Config() Config {
	return w.cfg
}

// SetTick advances the logical tick.
func (w *MovementBudgetWarden) SetTick(tick uint64) error {
	return errNotImplemented
}

// CurrentTick returns the logical tick.
func (w *MovementBudgetWarden) CurrentTick() uint64 {
	return 0
}

// JoinPlayer registers a player at an authoritative position.
func (w *MovementBudgetWarden) JoinPlayer(playerID string, x, y float64, tick uint64) error {
	return errNotImplemented
}

// LeavePlayer removes a player and any outstanding grant.
func (w *MovementBudgetWarden) LeavePlayer(playerID string) error {
	return errNotImplemented
}

// GrantTeleport issues a one-shot teleport permission.
func (w *MovementBudgetWarden) GrantTeleport(playerID string, x, y float64) (TeleportGrant, error) {
	return TeleportGrant{}, errNotImplemented
}

// SubmitMove validates one reported position update.
func (w *MovementBudgetWarden) SubmitMove(in MoveInput) (MoveResult, error) {
	return MoveResult{}, errNotImplemented
}

// Position returns the authoritative position of a player.
func (w *MovementBudgetWarden) Position(playerID string) (Position, bool) {
	return Position{}, false
}

// CorrectPoint returns the last accepted point used for rubber-banding.
func (w *MovementBudgetWarden) CorrectPoint(playerID string) (Position, bool) {
	return Position{}, false
}

// Stats returns counters for the current session.
func (w *MovementBudgetWarden) Stats() WardenStats {
	return WardenStats{}
}

// Snapshot serializes the whole warden state.
func (w *MovementBudgetWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *MovementBudgetWarden) Restore(data []byte) error {
	return errNotImplemented
}
