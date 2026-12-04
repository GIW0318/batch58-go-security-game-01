package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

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

const draftSnapshotVersion = 1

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

	mu          sync.Mutex
	status      string
	poolLoaded  bool
	pool        []string
	available   map[string]struct{}
	usedEntries map[string]struct{}
	plan        []DraftTurn
	turnIndex   int
	deadline    time.Time
	rosters     map[string][]string
	autoCount   int
	actionIDs   map[string]struct{}
}

// NewDraftPickArbiter builds an empty draft arbiter.
func NewDraftPickArbiter(cfg DraftConfig) *DraftPickArbiter {
	return &DraftPickArbiter{
		cfg:       cfg,
		status:    DraftPending,
		rosters:   make(map[string][]string),
		actionIDs: make(map[string]struct{}),
	}
}

// Config returns the configuration the arbiter was built with.
func (a *DraftPickArbiter) Config() DraftConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for deadlines.
func (a *DraftPickArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// LoadPool installs the selectable entries before the draft starts.
func (a *DraftPickArbiter) LoadPool(entries []PoolEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.poolLoaded || a.statusLocked() != DraftPending {
		return ErrDraftStarted
	}
	if len(entries) > a.cfg.MaxPoolEntries {
		return ErrPoolBudget
	}

	pool := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.EntryID == "" {
			return ErrInvalidEntry
		}
		if _, ok := seen[entry.EntryID]; ok {
			return ErrPoolDuplicate
		}
		seen[entry.EntryID] = struct{}{}
		pool = append(pool, entry.EntryID)
	}

	available := make(map[string]struct{}, len(pool))
	for _, entryID := range pool {
		available[entryID] = struct{}{}
	}
	a.pool = pool
	a.available = available
	a.usedEntries = make(map[string]struct{})
	a.poolLoaded = true
	return nil
}

// StartDraft freezes one valid turn plan and opens the first turn.
func (a *DraftPickArbiter) StartDraft(plan []DraftTurn) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.statusLocked() != DraftPending {
		return ErrDraftStarted
	}
	if !a.poolLoaded || !validDraftPlan(plan, a.cfg, len(a.pool)) {
		return ErrInvalidPlan
	}

	teams := make(map[string]struct{}, 2)
	frozenPlan := make([]DraftTurn, len(plan))
	copy(frozenPlan, plan)
	for _, turn := range frozenPlan {
		teams[turn.TeamID] = struct{}{}
	}

	rosters := make(map[string][]string, len(teams))
	for teamID := range teams {
		rosters[teamID] = make([]string, 0)
	}

	a.plan = frozenPlan
	a.turnIndex = 0
	a.deadline = a.now.Add(a.cfg.TurnBudget)
	a.rosters = rosters
	a.autoCount = 0
	a.actionIDs = make(map[string]struct{})
	a.usedEntries = make(map[string]struct{})
	a.status = DraftActive
	return nil
}

// Submit applies one ban or pick.
func (a *DraftPickArbiter) Submit(action DraftAction) (DraftProgress, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	switch a.statusLocked() {
	case DraftCompleted:
		return DraftProgress{}, ErrDraftCompleted
	case DraftActive:
	default:
		return DraftProgress{}, ErrDraftNotStarted
	}

	if _, exists := a.actionIDs[action.ActionID]; exists {
		return DraftProgress{}, ErrActionExists
	}
	if !a.now.Before(a.deadline) {
		return DraftProgress{}, ErrTurnExpired
	}

	turn := a.plan[a.turnIndex]
	if action.TeamID != turn.TeamID {
		return DraftProgress{}, ErrWrongTeam
	}
	if action.Kind != turn.Kind {
		return DraftProgress{}, ErrWrongKind
	}
	if _, ok := a.available[action.EntryID]; !ok {
		return DraftProgress{}, ErrEntryUnavailable
	}

	delete(a.available, action.EntryID)
	a.usedEntries[action.EntryID] = struct{}{}
	if turn.Kind == TurnPick {
		a.rosters[turn.TeamID] = append(a.rosters[turn.TeamID], action.EntryID)
	}
	a.actionIDs[action.ActionID] = struct{}{}
	a.advanceLocked()
	return a.progressLocked(action.ActionID), nil
}

// AutoAdvance fills the current turn after its deadline.
func (a *DraftPickArbiter) AutoAdvance(now time.Time) (DraftProgress, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	switch a.statusLocked() {
	case DraftCompleted:
		return DraftProgress{}, ErrDraftCompleted
	case DraftActive:
	default:
		return DraftProgress{}, ErrDraftNotStarted
	}
	if now.Before(a.deadline) {
		return DraftProgress{}, ErrNotDue
	}
	if len(a.available) == 0 {
		return DraftProgress{}, ErrPoolExhausted
	}

	entryID := lexicographicallySmallest(a.available)
	turn := a.plan[a.turnIndex]
	delete(a.available, entryID)
	a.usedEntries[entryID] = struct{}{}
	if turn.Kind == TurnPick {
		a.rosters[turn.TeamID] = append(a.rosters[turn.TeamID], entryID)
	}
	a.autoCount++
	a.now = now
	a.advanceLocked()
	return a.progressLocked(""), nil
}

// CurrentTurn returns the current turn while the draft is active.
func (a *DraftPickArbiter) CurrentTurn() (TurnView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.statusLocked() != DraftActive || a.turnIndex < 0 || a.turnIndex >= len(a.plan) {
		return TurnView{}, false
	}
	turn := a.plan[a.turnIndex]
	return TurnView{
		Index:    a.turnIndex,
		TeamID:   turn.TeamID,
		Kind:     turn.Kind,
		Deadline: a.deadline,
	}, true
}

// Roster returns the picked entries of one team in pick order.
func (a *DraftPickArbiter) Roster(teamID string) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.knownTeamLocked(teamID) {
		return nil, ErrUnknownTeam
	}
	roster := a.rosters[teamID]
	result := make([]string, len(roster))
	copy(result, roster)
	return result, nil
}

// Status returns the draft status.
func (a *DraftPickArbiter) Status() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusLocked()
}

// AvailableCount returns the number of unused pool entries.
func (a *DraftPickArbiter) AvailableCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.available)
}

type draftSnapshot struct {
	Version     int                 `json:"version"`
	Status      string              `json:"status"`
	Config      DraftConfig         `json:"config"`
	Now         time.Time           `json:"now"`
	PoolLoaded  bool                `json:"pool_loaded"`
	Pool        []string            `json:"pool"`
	UsedEntries []string            `json:"used_entries"`
	Plan        []DraftTurn         `json:"plan"`
	TurnIndex   int                 `json:"turn_index"`
	Rosters     map[string][]string `json:"rosters"`
	Deadline    time.Time           `json:"deadline"`
	AutoCount   int                 `json:"auto_count"`
	ActionIDs   []string            `json:"action_ids"`
}

// Snapshot exports pool, plan, rosters, deadlines and used action IDs.
func (a *DraftPickArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	usedEntries := make([]string, 0, len(a.usedEntries))
	for entryID := range a.usedEntries {
		usedEntries = append(usedEntries, entryID)
	}
	sort.Strings(usedEntries)

	actionIDs := make([]string, 0, len(a.actionIDs))
	for actionID := range a.actionIDs {
		actionIDs = append(actionIDs, actionID)
	}
	sort.Strings(actionIDs)

	pool := make([]string, len(a.pool))
	copy(pool, a.pool)
	plan := make([]DraftTurn, len(a.plan))
	copy(plan, a.plan)
	rosters := make(map[string][]string, len(a.rosters))
	for teamID, roster := range a.rosters {
		rosterCopy := make([]string, len(roster))
		copy(rosterCopy, roster)
		rosters[teamID] = rosterCopy
	}

	data, err := json.Marshal(draftSnapshot{
		Version:     draftSnapshotVersion,
		Status:      a.statusLocked(),
		Config:      a.cfg,
		Now:         a.now,
		PoolLoaded:  a.poolLoaded,
		Pool:        pool,
		UsedEntries: usedEntries,
		Plan:        plan,
		TurnIndex:   a.turnIndex,
		Rosters:     rosters,
		Deadline:    a.deadline,
		AutoCount:   a.autoCount,
		ActionIDs:   actionIDs,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole draft state from a snapshot.
func (a *DraftPickArbiter) Restore(data []byte) error {
	var snapshot draftSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	restored, ok := snapshotState(snapshot)
	if !ok {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = restored.cfg
	a.now = restored.now
	a.status = restored.status
	a.poolLoaded = restored.poolLoaded
	a.pool = restored.pool
	a.available = restored.available
	a.usedEntries = restored.usedEntries
	a.plan = restored.plan
	a.turnIndex = restored.turnIndex
	a.deadline = restored.deadline
	a.rosters = restored.rosters
	a.autoCount = restored.autoCount
	a.actionIDs = restored.actionIDs
	return nil
}

type restoredDraftState struct {
	cfg         DraftConfig
	now         time.Time
	status      string
	poolLoaded  bool
	pool        []string
	available   map[string]struct{}
	usedEntries map[string]struct{}
	plan        []DraftTurn
	turnIndex   int
	deadline    time.Time
	rosters     map[string][]string
	autoCount   int
	actionIDs   map[string]struct{}
}

func snapshotState(snapshot draftSnapshot) (restoredDraftState, bool) {
	var state restoredDraftState
	if snapshot.Version != draftSnapshotVersion {
		return state, false
	}
	switch snapshot.Status {
	case DraftPending, DraftActive, DraftCompleted:
	default:
		return state, false
	}
	if snapshot.TurnIndex < 0 || snapshot.AutoCount < 0 {
		return state, false
	}

	pool := make([]string, 0, len(snapshot.Pool))
	poolSet := make(map[string]struct{}, len(snapshot.Pool))
	for _, entryID := range snapshot.Pool {
		if entryID == "" {
			return state, false
		}
		if _, exists := poolSet[entryID]; exists {
			return state, false
		}
		poolSet[entryID] = struct{}{}
		pool = append(pool, entryID)
	}
	if len(pool) > snapshot.Config.MaxPoolEntries {
		return state, false
	}

	usedEntries := make(map[string]struct{}, len(snapshot.UsedEntries))
	for _, entryID := range snapshot.UsedEntries {
		if _, exists := usedEntries[entryID]; exists {
			return state, false
		}
		if _, exists := poolSet[entryID]; !exists {
			return state, false
		}
		usedEntries[entryID] = struct{}{}
	}

	actionIDs := make(map[string]struct{}, len(snapshot.ActionIDs))
	for _, actionID := range snapshot.ActionIDs {
		if _, exists := actionIDs[actionID]; exists {
			return state, false
		}
		actionIDs[actionID] = struct{}{}
	}

	plan := make([]DraftTurn, len(snapshot.Plan))
	copy(plan, snapshot.Plan)
	teams := make(map[string]struct{}, 2)

	switch snapshot.Status {
	case DraftPending:
		if snapshot.TurnIndex != 0 || snapshot.AutoCount != 0 || len(usedEntries) != 0 || len(actionIDs) != 0 {
			return state, false
		}
		if len(plan) != 0 || len(snapshot.Rosters) != 0 || !snapshot.Deadline.IsZero() {
			return state, false
		}
		if !snapshot.PoolLoaded && len(pool) != 0 {
			return state, false
		}
	case DraftActive, DraftCompleted:
		if !snapshot.PoolLoaded || !validDraftPlan(plan, snapshot.Config, len(pool)) {
			return state, false
		}
		for _, turn := range plan {
			teams[turn.TeamID] = struct{}{}
		}
		if len(usedEntries) != snapshot.TurnIndex {
			return state, false
		}
		if len(actionIDs)+snapshot.AutoCount != snapshot.TurnIndex {
			return state, false
		}
		if snapshot.Status == DraftActive {
			if snapshot.TurnIndex >= len(plan) {
				return state, false
			}
		} else if snapshot.TurnIndex != len(plan) || !snapshot.Deadline.IsZero() {
			return state, false
		}
		if len(snapshot.Rosters) != len(teams) {
			return state, false
		}
	}

	rosters := make(map[string][]string)
	if snapshot.Status == DraftActive || snapshot.Status == DraftCompleted {
		expectedPicks := make(map[string]int, len(teams))
		completedTurns := plan[:snapshot.TurnIndex]
		for _, turn := range completedTurns {
			if turn.Kind == TurnPick {
				expectedPicks[turn.TeamID]++
			}
		}
		for teamID := range teams {
			roster, exists := snapshot.Rosters[teamID]
			if !exists || len(roster) != expectedPicks[teamID] {
				return state, false
			}
			rosterCopy := make([]string, len(roster))
			for i, entryID := range roster {
				if _, used := usedEntries[entryID]; !used {
					return state, false
				}
				rosterCopy[i] = entryID
			}
			rosters[teamID] = rosterCopy
		}
	}

	available := make(map[string]struct{}, len(pool))
	for _, entryID := range pool {
		if _, used := usedEntries[entryID]; !used {
			available[entryID] = struct{}{}
		}
	}

	state = restoredDraftState{
		cfg:         snapshot.Config,
		now:         snapshot.Now,
		status:      snapshot.Status,
		poolLoaded:  snapshot.PoolLoaded,
		pool:        pool,
		available:   available,
		usedEntries: usedEntries,
		plan:        plan,
		turnIndex:   snapshot.TurnIndex,
		deadline:    snapshot.Deadline,
		rosters:     rosters,
		autoCount:   snapshot.AutoCount,
		actionIDs:   actionIDs,
	}
	return state, true
}

func validDraftPlan(plan []DraftTurn, cfg DraftConfig, poolSize int) bool {
	if len(plan) == 0 || len(plan) > poolSize {
		return false
	}

	teams := make(map[string]struct{}, 2)
	picks := make(map[string]int)
	bans := make(map[string]int)
	for _, turn := range plan {
		if turn.TeamID == "" {
			return false
		}
		switch turn.Kind {
		case TurnPick:
			picks[turn.TeamID]++
		case TurnBan:
			bans[turn.TeamID]++
		default:
			return false
		}
		teams[turn.TeamID] = struct{}{}
	}
	if len(teams) != 2 {
		return false
	}
	for teamID := range teams {
		if picks[teamID] != cfg.PickSlotsPerTeam {
			return false
		}
		if bans[teamID] > cfg.BanSlotsPerTeam {
			return false
		}
	}
	return true
}

func (a *DraftPickArbiter) statusLocked() string {
	if a.status == "" {
		return DraftPending
	}
	return a.status
}

func (a *DraftPickArbiter) knownTeamLocked(teamID string) bool {
	for _, turn := range a.plan {
		if turn.TeamID == teamID {
			return true
		}
	}
	return false
}

func (a *DraftPickArbiter) advanceLocked() {
	a.turnIndex++
	if a.turnIndex >= len(a.plan) {
		a.status = DraftCompleted
		a.turnIndex = len(a.plan)
		a.deadline = time.Time{}
		return
	}
	a.deadline = a.now.Add(a.cfg.TurnBudget)
}

func (a *DraftPickArbiter) progressLocked(lastActionID string) DraftProgress {
	progress := DraftProgress{
		Status:       a.statusLocked(),
		TurnIndex:    a.turnIndex,
		TotalTurns:   len(a.plan),
		AutoCount:    a.autoCount,
		LastActionID: lastActionID,
	}
	if a.statusLocked() == DraftActive && a.turnIndex >= 0 && a.turnIndex < len(a.plan) {
		turn := a.plan[a.turnIndex]
		progress.CurrentTeam = turn.TeamID
		progress.CurrentKind = turn.Kind
		progress.Deadline = a.deadline
	}
	return progress
}

func lexicographicallySmallest(entries map[string]struct{}) string {
	first := true
	var smallest string
	for entryID := range entries {
		if first || entryID < smallest {
			smallest = entryID
			first = false
		}
	}
	return smallest
}
