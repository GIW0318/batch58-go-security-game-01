package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the playtime meter.
var (
	ErrInvalidConfig = errors.New("invalid playtime config")
	ErrInvalidPlayer = errors.New("invalid player id")
	ErrInvalidTicks  = errors.New("invalid tick amount")
	ErrInvalidDay    = errors.New("invalid logical day")
	ErrDayNotSet     = errors.New("logical day not set")
	ErrDayRegress    = errors.New("logical day moved backwards")
	ErrDayExhausted  = errors.New("daily playtime budget is exhausted")
	ErrPlayerLimit   = errors.New("player limit reached")
	ErrSessionActive = errors.New("session already in progress")
	ErrNoSession     = errors.New("no session for player")
	ErrSessionPaused = errors.New("session is paused")
	ErrBadSnapshot   = errors.New("malformed playtime snapshot")
)

// Session status values.
const (
	SessionActive = "active"
	SessionPaused = "paused"
	SessionEnded  = "ended"
)

// Session end reasons.
const (
	EndReasonSessionBudget = "session_budget"
	EndReasonDailyBudget   = "daily_budget"
	EndReasonPlayerEnd     = "player_end"
	EndReasonDayRollover   = "day_rollover"
)

// PlaytimeConfig carries the daily budget, the per-session budget, the warning
// thresholds and the player limit.
type PlaytimeConfig struct {
	DailyBudgetTicks   int64
	SessionBudgetTicks int64
	WarningAtTicks     []int64
	MaxPlayers         int
}

// PlaySession is the latest session of one player.
type PlaySession struct {
	PlayerID     string
	Day          int64
	ChargedTicks int64
	Status       string
	EndReason    string
}

// ChargeResult is the conclusion of one playtime charge.
type ChargeResult struct {
	RequestedTicks int64
	ChargedTicks   int64
	RemainingTicks int64
	Warnings       []int64
	SessionEnded   bool
	EndReason      string
}

// PlaytimeBudgetMeter accounts playtime against a daily budget and a
// per-session budget.
type PlaytimeBudgetMeter struct {
	cfg PlaytimeConfig
}

// NewPlaytimeBudgetMeter builds an empty meter.
func NewPlaytimeBudgetMeter(cfg PlaytimeConfig) *PlaytimeBudgetMeter {
	return &PlaytimeBudgetMeter{cfg: cfg}
}

// Config returns the meter configuration.
func (m *PlaytimeBudgetMeter) Config() PlaytimeConfig {
	return PlaytimeConfig{}
}

// SetDay moves the logical day forward and resets the daily counters.
func (m *PlaytimeBudgetMeter) SetDay(day int64) error {
	return errNotImplemented
}

// BeginSession opens a session for one player on the current logical day.
func (m *PlaytimeBudgetMeter) BeginSession(playerID string) (PlaySession, error) {
	return PlaySession{}, errNotImplemented
}

// Charge consumes ticks from the active session of one player.
func (m *PlaytimeBudgetMeter) Charge(playerID string, ticks int64) (ChargeResult, error) {
	return ChargeResult{}, errNotImplemented
}

// PauseSession pauses the active session of one player.
func (m *PlaytimeBudgetMeter) PauseSession(playerID string) (PlaySession, error) {
	return PlaySession{}, errNotImplemented
}

// ResumeSession resumes a paused session.
func (m *PlaytimeBudgetMeter) ResumeSession(playerID string) (PlaySession, error) {
	return PlaySession{}, errNotImplemented
}

// EndSession ends the current session on player request.
func (m *PlaytimeBudgetMeter) EndSession(playerID string) (PlaySession, error) {
	return PlaySession{}, errNotImplemented
}

// SessionOf returns the latest session of one player.
func (m *PlaytimeBudgetMeter) SessionOf(playerID string) (PlaySession, bool) {
	return PlaySession{}, false
}

// UsageOf returns the ticks consumed on the current logical day.
func (m *PlaytimeBudgetMeter) UsageOf(playerID string) (int64, bool) {
	return 0, false
}

// RemainingOf returns the daily budget left for one player.
func (m *PlaytimeBudgetMeter) RemainingOf(playerID string) (int64, bool) {
	return 0, false
}

// PlayerCount returns how many players have a recorded budget.
func (m *PlaytimeBudgetMeter) PlayerCount() int {
	return 0
}

// Snapshot exports the whole meter state.
func (m *PlaytimeBudgetMeter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole meter state from a snapshot.
func (m *PlaytimeBudgetMeter) Restore(data []byte) error {
	return errNotImplemented
}
