package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the draft arbiter.
var (
	ErrInvalidEntry     = errors.New("invalid pool entry")
	ErrPoolDuplicate    = errors.New("duplicate pool entry")
	ErrPoolBudget       = errors.New("pool entry budget exceeded")
	ErrDraftStarted     = errors.New("draft already started")
	ErrDraftNotStarted  = errors.New("draft not started")
	ErrDraftCompleted   = errors.New("draft already completed")
	ErrInvalidPlan      = errors.New("invalid turn plan")
	ErrTurnExpired      = errors.New("turn deadline passed")
	ErrWrongTeam        = errors.New("action team does not own the turn")
	ErrWrongKind        = errors.New("action kind does not match the turn")
	ErrEntryUnavailable = errors.New("entry unavailable")
	ErrActionExists     = errors.New("action already applied")
	ErrNotDue           = errors.New("turn deadline not reached")
	ErrUnknownTeam      = errors.New("unknown team")
	ErrPoolExhausted    = errors.New("pool exhausted")
	ErrBadSnapshot      = errors.New("malformed draft snapshot")
)

// Draft status values.
const (
	DraftPending   = "pending"
	DraftActive    = "active"
	DraftCompleted = "completed"
)

// Turn kind values.
const (
	TurnBan  = "ban"
	TurnPick = "pick"
)

// DraftConfig carries slot counts, turn budget and pool budget.
type DraftConfig struct {
	PickSlotsPerTeam int
	BanSlotsPerTeam  int
	TurnBudget       time.Duration
	MaxPoolEntries   int
}

// PoolEntry is one selectable character.
type PoolEntry struct {
	EntryID string
}

// DraftTurn is one planned ban or pick.
type DraftTurn struct {
	TeamID string
	Kind   string
}

// DraftAction is one submitted ban or pick.
type DraftAction struct {
	ActionID string
	TeamID   string
	Kind     string
	EntryID  string
}

// DraftProgress is the state returned after each advance.
type DraftProgress struct {
	Status       string
	TurnIndex    int
	TotalTurns   int
	CurrentTeam  string
	CurrentKind  string
	Deadline     time.Time
	AutoCount    int
	LastActionID string
}

// TurnView is the current turn shown to callers.
type TurnView struct {
	Index    int
	TeamID   string
	Kind     string
	Deadline time.Time
}

// DraftPickArbiter owns the frozen turn plan, pool and rosters.
type DraftPickArbiter struct {
	cfg DraftConfig
	now time.Time
	mu  sync.Mutex
}

// NewDraftPickArbiter builds an empty draft arbiter.
func NewDraftPickArbiter(cfg DraftConfig) *DraftPickArbiter {
	return &DraftPickArbiter{cfg: cfg}
}

// Config returns the configuration the arbiter was built with.
func (a *DraftPickArbiter) Config() DraftConfig {
	return a.cfg
}

// SetNow moves the module clock used for deadlines.
func (a *DraftPickArbiter) SetNow(now time.Time) {
	a.now = now
}

// LoadPool installs the selectable entries before the draft starts.
func (a *DraftPickArbiter) LoadPool(entries []PoolEntry) error {
	return errNotImplemented
}

// StartDraft freezes one valid turn plan and opens the first turn.
func (a *DraftPickArbiter) StartDraft(plan []DraftTurn) error {
	return errNotImplemented
}

// Submit applies one ban or pick.
func (a *DraftPickArbiter) Submit(action DraftAction) (DraftProgress, error) {
	return DraftProgress{}, errNotImplemented
}

// AutoAdvance fills the current turn after its deadline.
func (a *DraftPickArbiter) AutoAdvance(now time.Time) (DraftProgress, error) {
	return DraftProgress{}, errNotImplemented
}

// CurrentTurn returns the current turn while the draft is active.
func (a *DraftPickArbiter) CurrentTurn() (TurnView, bool) {
	return TurnView{}, false
}

// Roster returns the picked entries of one team in pick order.
func (a *DraftPickArbiter) Roster(teamID string) ([]string, error) {
	return nil, errNotImplemented
}

// Status returns the draft status.
func (a *DraftPickArbiter) Status() string {
	return ""
}

// AvailableCount returns the number of unused pool entries.
func (a *DraftPickArbiter) AvailableCount() int {
	return 0
}

// Snapshot exports pool, plan, rosters, deadlines and used action IDs.
func (a *DraftPickArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole draft state from a snapshot.
func (a *DraftPickArbiter) Restore(data []byte) error {
	return errNotImplemented
}
