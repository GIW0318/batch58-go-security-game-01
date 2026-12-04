package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-game-dev-17"
)

var draftNow = time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)

func newDraftArbiter() *impl.DraftPickArbiter {
	a := impl.NewDraftPickArbiter(impl.DraftConfig{
		PickSlotsPerTeam: 3,
		BanSlotsPerTeam:  2,
		TurnBudget:       30 * time.Second,
		MaxPoolEntries:   10,
	})
	a.SetNow(draftNow)
	return a
}

func poolEntries(n int) []impl.PoolEntry {
	entries := make([]impl.PoolEntry, n)
	for i := 0; i < n; i++ {
		entries[i] = impl.PoolEntry{EntryID: "e" + string(rune('0'+(i+1)/10)) + string(rune('0'+(i+1)%10))}
	}
	return entries
}

func validDraftPlan() []impl.DraftTurn {
	return []impl.DraftTurn{
		{TeamID: "alpha", Kind: impl.TurnBan},
		{TeamID: "beta", Kind: impl.TurnBan},
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "beta", Kind: impl.TurnPick},
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "beta", Kind: impl.TurnPick},
		{TeamID: "alpha", Kind: impl.TurnBan},
		{TeamID: "beta", Kind: impl.TurnBan},
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "beta", Kind: impl.TurnPick},
	}
}

func loadDraftPool(t *testing.T, a *impl.DraftPickArbiter, n int) {
	t.Helper()
	if err := a.LoadPool(poolEntries(n)); err != nil {
		t.Fatalf("LoadPool(%d) failed: %v", n, err)
	}
}

func startDraft(t *testing.T, a *impl.DraftPickArbiter) {
	t.Helper()
	if err := a.StartDraft(validDraftPlan()); err != nil {
		t.Fatalf("StartDraft failed: %v", err)
	}
}

func submitAction(t *testing.T, a *impl.DraftPickArbiter, actionID, team, kind, entry string) impl.DraftProgress {
	t.Helper()
	p, err := a.Submit(impl.DraftAction{ActionID: actionID, TeamID: team, Kind: kind, EntryID: entry})
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", actionID, err)
	}
	return p
}

func TestLoadPoolValidatesEntries(t *testing.T) {
	a := newDraftArbiter()
	if err := a.LoadPool([]impl.PoolEntry{{EntryID: ""}}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry error = %v, want ErrInvalidEntry", err)
	}
	if err := a.LoadPool([]impl.PoolEntry{{EntryID: "e01"}, {EntryID: "e01"}}); !errors.Is(err, impl.ErrPoolDuplicate) {
		t.Fatalf("duplicate entry error = %v, want ErrPoolDuplicate", err)
	}
	loadDraftPool(t, a, 10)
	if got := a.AvailableCount(); got != 10 {
		t.Fatalf("AvailableCount = %d, want 10", got)
	}
	if got := a.Status(); got != impl.DraftPending {
		t.Fatalf("Status = %q, want pending", got)
	}
}

func TestLoadPoolBudget(t *testing.T) {
	a := newDraftArbiter()
	if err := a.LoadPool(poolEntries(11)); !errors.Is(err, impl.ErrPoolBudget) {
		t.Fatalf("pool budget error = %v, want ErrPoolBudget", err)
	}
	if got := a.AvailableCount(); got != 0 {
		t.Fatalf("AvailableCount after rejected pool = %d, want 0", got)
	}
}

func TestStartDraftValidatesPlanAndLocksPool(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	oneTeam := []impl.DraftTurn{
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "alpha", Kind: impl.TurnPick},
	}
	if err := a.StartDraft(oneTeam); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("one team plan error = %v, want ErrInvalidPlan", err)
	}
	shortPicks := []impl.DraftTurn{
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "beta", Kind: impl.TurnPick},
		{TeamID: "alpha", Kind: impl.TurnPick},
		{TeamID: "beta", Kind: impl.TurnPick},
		{TeamID: "alpha", Kind: impl.TurnPick},
	}
	if err := a.StartDraft(shortPicks); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("short picks plan error = %v, want ErrInvalidPlan", err)
	}
	startDraft(t, a)
	if err := a.StartDraft(validDraftPlan()); !errors.Is(err, impl.ErrDraftStarted) {
		t.Fatalf("second start error = %v, want ErrDraftStarted", err)
	}
	if err := a.LoadPool(poolEntries(10)); !errors.Is(err, impl.ErrDraftStarted) {
		t.Fatalf("load after start error = %v, want ErrDraftStarted", err)
	}
}

func TestStartDraftOpensFirstTurn(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	if got := a.Status(); got != impl.DraftActive {
		t.Fatalf("Status = %q, want active", got)
	}
	turn, ok := a.CurrentTurn()
	if !ok || turn.Index != 0 || turn.TeamID != "alpha" || turn.Kind != impl.TurnBan {
		t.Fatalf("first turn = %+v, %v; want alpha ban at index 0", turn, ok)
	}
	if !turn.Deadline.Equal(draftNow.Add(30 * time.Second)) {
		t.Fatalf("deadline = %v, want %v", turn.Deadline, draftNow.Add(30*time.Second))
	}
	if got := a.AvailableCount(); got != 10 {
		t.Fatalf("AvailableCount = %d, want 10", got)
	}
}

func TestSubmitRejectsWrongTeam(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	if _, err := a.Submit(impl.DraftAction{ActionID: "act-1", TeamID: "beta", Kind: impl.TurnBan, EntryID: "e01"}); !errors.Is(err, impl.ErrWrongTeam) {
		t.Fatalf("wrong team error = %v, want ErrWrongTeam", err)
	}
	if turn, _ := a.CurrentTurn(); turn.Index != 0 {
		t.Fatalf("turn index after wrong team = %d, want 0", turn.Index)
	}
}

func TestSubmitRejectsWrongKind(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	if _, err := a.Submit(impl.DraftAction{ActionID: "act-1", TeamID: "alpha", Kind: impl.TurnPick, EntryID: "e01"}); !errors.Is(err, impl.ErrWrongKind) {
		t.Fatalf("wrong kind error = %v, want ErrWrongKind", err)
	}
}

func TestSubmitRejectsUnavailableEntry(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	if _, err := a.Submit(impl.DraftAction{ActionID: "act-1", TeamID: "alpha", Kind: impl.TurnBan, EntryID: "missing"}); !errors.Is(err, impl.ErrEntryUnavailable) {
		t.Fatalf("missing entry error = %v, want ErrEntryUnavailable", err)
	}
	submitAction(t, a, "act-2", "alpha", impl.TurnBan, "e01")
	if _, err := a.Submit(impl.DraftAction{ActionID: "act-3", TeamID: "beta", Kind: impl.TurnBan, EntryID: "e01"}); !errors.Is(err, impl.ErrEntryUnavailable) {
		t.Fatalf("used entry error = %v, want ErrEntryUnavailable", err)
	}
}

func TestSubmitPickFillsRoster(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	submitAction(t, a, "act-1", "alpha", impl.TurnBan, "e01")
	submitAction(t, a, "act-2", "beta", impl.TurnBan, "e02")
	p := submitAction(t, a, "act-3", "alpha", impl.TurnPick, "e03")
	if p.TurnIndex != 3 {
		t.Fatalf("TurnIndex = %d, want 3", p.TurnIndex)
	}
	roster, err := a.Roster("alpha")
	if err != nil {
		t.Fatalf("Roster failed: %v", err)
	}
	if len(roster) != 1 || roster[0] != "e03" {
		t.Fatalf("alpha roster = %v, want [e03]", roster)
	}
	if got := a.AvailableCount(); got != 7 {
		t.Fatalf("AvailableCount = %d, want 7", got)
	}
}

func TestSubmitBanDoesNotFillRoster(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	submitAction(t, a, "act-1", "alpha", impl.TurnBan, "e01")
	roster, err := a.Roster("alpha")
	if err != nil {
		t.Fatalf("Roster failed: %v", err)
	}
	if len(roster) != 0 {
		t.Fatalf("alpha roster after ban = %v, want empty", roster)
	}
	if got := a.AvailableCount(); got != 9 {
		t.Fatalf("AvailableCount = %d, want 9", got)
	}
}

func TestDuplicateActionIDConcurrentSingleWinner(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Submit(impl.DraftAction{ActionID: "race-1", TeamID: "alpha", Kind: impl.TurnBan, EntryID: "e01"})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrActionExists):
		default:
			t.Fatalf("concurrent submit error = %v, want nil or ErrActionExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted actions = %d, want exactly 1", accepted)
	}
	turn, _ := a.CurrentTurn()
	if turn.Index != 1 {
		t.Fatalf("turn index after race = %d, want 1", turn.Index)
	}
	if _, err := a.Submit(impl.DraftAction{ActionID: "race-1", TeamID: "alpha", Kind: impl.TurnBan, EntryID: "e01"}); !errors.Is(err, impl.ErrActionExists) {
		t.Fatalf("duplicate action error = %v, want ErrActionExists", err)
	}
	if got := a.AvailableCount(); got != 9 {
		t.Fatalf("AvailableCount after duplicate = %d, want 9", got)
	}
}

func TestSubmitAtDeadlineExpired(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	a.SetNow(draftNow.Add(30 * time.Second))
	if _, err := a.Submit(impl.DraftAction{ActionID: "late-1", TeamID: "alpha", Kind: impl.TurnBan, EntryID: "e01"}); !errors.Is(err, impl.ErrTurnExpired) {
		t.Fatalf("late submit error = %v, want ErrTurnExpired", err)
	}
	if turn, _ := a.CurrentTurn(); turn.Index != 0 {
		t.Fatalf("turn index after late submit = %d, want 0", turn.Index)
	}
}

func TestAutoAdvanceBeforeDeadlineRejected(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	if _, err := a.AutoAdvance(draftNow.Add(29 * time.Second)); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("early auto advance error = %v, want ErrNotDue", err)
	}
	if got := a.AvailableCount(); got != 10 {
		t.Fatalf("AvailableCount after early auto = %d, want 10", got)
	}
}

func TestAutoAdvancePicksLexicographicEntry(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	p, err := a.AutoAdvance(draftNow.Add(30 * time.Second))
	if err != nil {
		t.Fatalf("AutoAdvance failed: %v", err)
	}
	if p.TurnIndex != 1 || p.AutoCount != 1 {
		t.Fatalf("progress = %+v, want turn 1 with one auto action", p)
	}
	if turn, _ := a.CurrentTurn(); turn.TeamID != "beta" || turn.Kind != impl.TurnBan {
		t.Fatalf("next turn = %+v, want beta ban", turn)
	}
	if _, err := a.Submit(impl.DraftAction{ActionID: "act-1", TeamID: "beta", Kind: impl.TurnBan, EntryID: "e01"}); !errors.Is(err, impl.ErrEntryUnavailable) {
		t.Fatalf("auto-used entry error = %v, want ErrEntryUnavailable", err)
	}
}

func TestAutoAdvanceCompletesDraft(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	for i := 0; i < 10; i++ {
		at := draftNow.Add(time.Duration(i+1) * 30 * time.Second)
		a.SetNow(at)
		if _, err := a.AutoAdvance(at); err != nil {
			t.Fatalf("AutoAdvance %d failed: %v", i, err)
		}
	}
	if got := a.Status(); got != impl.DraftCompleted {
		t.Fatalf("Status = %q, want completed", got)
	}
	if _, ok := a.CurrentTurn(); ok {
		t.Fatal("CurrentTurn still present after completion")
	}
	alpha, err := a.Roster("alpha")
	if err != nil {
		t.Fatalf("Roster alpha failed: %v", err)
	}
	beta, err := a.Roster("beta")
	if err != nil {
		t.Fatalf("Roster beta failed: %v", err)
	}
	if len(alpha) != 3 || len(beta) != 3 {
		t.Fatalf("roster sizes = %d/%d, want 3/3", len(alpha), len(beta))
	}
	wantAlpha := []string{"e03", "e05", "e09"}
	wantBeta := []string{"e04", "e06", "e10"}
	for i := range wantAlpha {
		if alpha[i] != wantAlpha[i] {
			t.Fatalf("alpha roster = %v, want %v", alpha, wantAlpha)
		}
		if beta[i] != wantBeta[i] {
			t.Fatalf("beta roster = %v, want %v", beta, wantBeta)
		}
	}
	if got := a.AvailableCount(); got != 0 {
		t.Fatalf("AvailableCount = %d, want 0", got)
	}
}

func TestSnapshotRestoreMidDraft(t *testing.T) {
	a := newDraftArbiter()
	loadDraftPool(t, a, 10)
	startDraft(t, a)
	submitAction(t, a, "act-1", "alpha", impl.TurnBan, "e01")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDraftArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(draftNow)
	turn, ok := restored.CurrentTurn()
	if !ok || turn.Index != 1 || turn.TeamID != "beta" || turn.Kind != impl.TurnBan {
		t.Fatalf("restored turn = %+v, %v; want beta ban at index 1", turn, ok)
	}
	if got := restored.AvailableCount(); got != 9 {
		t.Fatalf("restored AvailableCount = %d, want 9", got)
	}
	submitAction(t, restored, "act-2", "beta", impl.TurnBan, "e02")
	if err := restored.Restore([]byte("bad-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	turn, ok = restored.CurrentTurn()
	if !ok || turn.Index != 2 {
		t.Fatalf("state lost after bad restore: %+v, %v", turn, ok)
	}
}
