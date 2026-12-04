package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-11"
)

func newRollbackArbiter() *impl.RollbackInputArbiter {
	return impl.NewRollbackInputArbiter(impl.RollbackConfig{
		MaxPlayers:        4,
		InputWindow:       3,
		MaxRollbackFrames: 8,
		MaxAdvanceFrames:  10,
	})
}

func mustJoin(t *testing.T, a *impl.RollbackInputArbiter, player string) {
	t.Helper()
	if err := a.Join(player); err != nil {
		t.Fatalf("Join(%q) failed: %v", player, err)
	}
}

func frame(player string, tick int, action string, sequence int) impl.FrameInput {
	return impl.FrameInput{Player: player, Tick: tick, Action: action, Sequence: sequence}
}

func mustSubmit(t *testing.T, a *impl.RollbackInputArbiter, in impl.FrameInput) impl.SubmitResult {
	t.Helper()
	res, err := a.Submit(in)
	if err != nil {
		t.Fatalf("Submit(%+v) failed: %v", in, err)
	}
	return res
}

func mustAdvance(t *testing.T, a *impl.RollbackInputArbiter, tick int) impl.AdvanceResult {
	t.Helper()
	res, err := a.AdvanceTo(tick)
	if err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", tick, err)
	}
	return res
}

func TestJoinValidatesPlayersAndLimit(t *testing.T) {
	a := impl.NewRollbackInputArbiter(impl.RollbackConfig{
		MaxPlayers:        2,
		InputWindow:       3,
		MaxRollbackFrames: 8,
		MaxAdvanceFrames:  10,
	})
	if err := a.Join(" "); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank Join error = %v, want ErrInvalidPlayer", err)
	}
	mustJoin(t, a, "p1")
	if err := a.Join("p1"); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate Join error = %v, want ErrPlayerExists", err)
	}
	mustJoin(t, a, "p2")
	if err := a.Join("p3"); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("third Join error = %v, want ErrPlayerLimit", err)
	}
	if got := a.Players(); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Fatalf("Players() = %v, want [p1 p2]", got)
	}
}

func TestJoinClosesAfterSimulationStarts(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustAdvance(t, a, 1)
	if err := a.Join("p2"); !errors.Is(err, impl.ErrJoinClosed) {
		t.Fatalf("Join after advance error = %v, want ErrJoinClosed", err)
	}
	if got := a.Players(); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("Players() = %v, want [p1]", got)
	}
}

func TestSubmitRejectsInvalidInput(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	if _, err := a.Submit(frame("", 1, "move", 1)); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := a.Submit(frame("ghost", 1, "move", 1)); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("unknown player error = %v, want ErrUnknownPlayer", err)
	}
	if _, err := a.Submit(frame("p1", 0, "move", 1)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero tick error = %v, want ErrInvalidFrame", err)
	}
	if _, err := a.Submit(frame("p1", 1, "move", 0)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidFrame", err)
	}
}

func TestSubmitRejectsTickOutsideWindow(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	if _, err := a.Submit(frame("p1", 4, "move", 1)); !errors.Is(err, impl.ErrTickOutOfWindow) {
		t.Fatalf("far tick error = %v, want ErrTickOutOfWindow", err)
	}
	mustSubmit(t, a, frame("p1", 3, "move", 1))
}

func TestSubmitDuplicateAndConflict(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	first := mustSubmit(t, a, frame("p1", 3, "move", 1))
	if !first.Accepted || first.Rollback {
		t.Fatalf("first Submit = %+v, want accepted without rollback", first)
	}
	again := mustSubmit(t, a, frame("p1", 3, "move", 1))
	if !again.Accepted || again.Rollback {
		t.Fatalf("duplicate Submit = %+v, want accepted without rollback", again)
	}
	if _, err := a.Submit(frame("p1", 3, "jump", 2)); !errors.Is(err, impl.ErrInputConflict) {
		t.Fatalf("conflicting Submit error = %v, want ErrInputConflict", err)
	}
}

func TestAdvancePredictsMissingInputs(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustJoin(t, a, "p2")
	mustSubmit(t, a, frame("p1", 1, "run", 1))
	res := mustAdvance(t, a, 2)
	if res.SimulatedTo != 2 {
		t.Fatalf("AdvanceTo(2).SimulatedTo = %d, want 2", res.SimulatedTo)
	}
	if !reflect.DeepEqual(res.PredictedTicks, []int{1, 2}) {
		t.Fatalf("PredictedTicks = %v, want [1 2]", res.PredictedTicks)
	}
	first, ok := a.EffectiveInput(1, "p1")
	if !ok || !first.Present || first.Predicted || first.Input.Action != "run" {
		t.Fatalf("EffectiveInput(1,p1) = %+v, %v; want actual run", first, ok)
	}
	second, ok := a.EffectiveInput(2, "p1")
	if !ok || second.Present || !second.Predicted || second.Input.Action != "run" || second.Input.Tick != 2 {
		t.Fatalf("EffectiveInput(2,p1) = %+v, %v; want predicted run at tick 2", second, ok)
	}
	idle, ok := a.EffectiveInput(1, "p2")
	if !ok || idle.Present || !idle.Predicted || idle.Input.Action != "idle" {
		t.Fatalf("EffectiveInput(1,p2) = %+v, %v; want predicted idle", idle, ok)
	}
}

func TestAdvanceRejectsBackwardAndBudget(t *testing.T) {
	a := impl.NewRollbackInputArbiter(impl.RollbackConfig{
		MaxPlayers:        4,
		InputWindow:       3,
		MaxRollbackFrames: 8,
		MaxAdvanceFrames:  3,
	})
	mustJoin(t, a, "p1")
	if _, err := a.AdvanceTo(5); !errors.Is(err, impl.ErrAdvanceBudget) {
		t.Fatalf("far AdvanceTo error = %v, want ErrAdvanceBudget", err)
	}
	if got := a.SimulatedTick(); got != 0 {
		t.Fatalf("SimulatedTick() after budget error = %d, want 0", got)
	}
	mustAdvance(t, a, 3)
	if _, err := a.AdvanceTo(2); !errors.Is(err, impl.ErrBackwardAdvance) {
		t.Fatalf("backward AdvanceTo error = %v, want ErrBackwardAdvance", err)
	}
}

func TestConfirmedTickAndPendingPlayers(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustJoin(t, a, "p2")
	mustSubmit(t, a, frame("p1", 1, "left", 1))
	mustSubmit(t, a, frame("p2", 1, "right", 1))
	if got := a.ConfirmedTick(); got != 1 {
		t.Fatalf("ConfirmedTick() = %d, want 1", got)
	}
	if got := a.PendingPlayers(2); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Fatalf("PendingPlayers(2) = %v, want [p1 p2]", got)
	}
	mustSubmit(t, a, frame("p2", 2, "right", 2))
	if got := a.PendingPlayers(2); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("PendingPlayers(2) = %v, want [p1]", got)
	}
	if got := a.ConfirmedTick(); got != 1 {
		t.Fatalf("ConfirmedTick() = %d, want 1 before tick 2 completes", got)
	}
}

func TestLateDifferingInputRollsBack(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustJoin(t, a, "p2")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	mustSubmit(t, a, frame("p2", 1, "b", 1))
	mustAdvance(t, a, 3)
	res := mustSubmit(t, a, frame("p2", 2, "c", 2))
	if !res.Accepted || !res.Rollback || res.RollbackFrom != 2 {
		t.Fatalf("late Submit = %+v, want accepted rollback from 2", res)
	}
	if got := a.RollbackCount(); got != 1 {
		t.Fatalf("RollbackCount() = %d, want 1", got)
	}
	status, ok := a.EffectiveInput(2, "p2")
	if !ok || !status.Present || status.Predicted || status.Input.Action != "c" {
		t.Fatalf("EffectiveInput(2,p2) = %+v, %v; want actual c", status, ok)
	}
}

func TestLateInputMatchingPredictionDoesNotRollBack(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	mustAdvance(t, a, 3)
	res := mustSubmit(t, a, frame("p1", 2, "a", 2))
	if !res.Accepted || res.Rollback || res.RollbackFrom != 0 {
		t.Fatalf("matching late Submit = %+v, want accepted without rollback", res)
	}
	if got := a.RollbackCount(); got != 0 {
		t.Fatalf("RollbackCount() = %d, want 0", got)
	}
	status, ok := a.EffectiveInput(2, "p1")
	if !ok || !status.Present || status.Predicted {
		t.Fatalf("EffectiveInput(2,p1) = %+v, %v; want actual input", status, ok)
	}
}

func TestConfirmedTickRejectsDifferentInput(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustJoin(t, a, "p2")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	mustSubmit(t, a, frame("p2", 1, "b", 1))
	mustAdvance(t, a, 1)
	if _, err := a.Submit(frame("p1", 1, "other", 2)); !errors.Is(err, impl.ErrConfirmedConflict) {
		t.Fatalf("confirmed rewrite error = %v, want ErrConfirmedConflict", err)
	}
	mustSubmit(t, a, frame("p1", 1, "a", 1))
}

func TestRollbackBudgetRejectsSubmit(t *testing.T) {
	a := impl.NewRollbackInputArbiter(impl.RollbackConfig{
		MaxPlayers:        4,
		InputWindow:       3,
		MaxRollbackFrames: 2,
		MaxAdvanceFrames:  8,
	})
	mustJoin(t, a, "p1")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	mustAdvance(t, a, 5)
	if _, err := a.Submit(frame("p1", 2, "z", 2)); !errors.Is(err, impl.ErrRollbackBudget) {
		t.Fatalf("over-budget Submit error = %v, want ErrRollbackBudget", err)
	}
	if got := a.RollbackCount(); got != 0 {
		t.Fatalf("RollbackCount() = %d, want 0", got)
	}
}

func TestConcurrentConflictingSubmitKeepsOne(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := a.Submit(impl.FrameInput{
				Player:   "p1",
				Tick:     3,
				Action:   "action",
				Sequence: idx + 1,
			})
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	conflicts := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrInputConflict):
			conflicts++
		default:
			t.Fatalf("concurrent Submit error = %v, want nil or ErrInputConflict", err)
		}
	}
	if accepted != 1 || conflicts != workers-1 {
		t.Fatalf("accepted = %d, conflicts = %d; want 1 and %d", accepted, conflicts, workers-1)
	}
}

func TestSnapshotRestorePreservesTimeline(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	mustJoin(t, a, "p2")
	mustSubmit(t, a, frame("p1", 1, "run", 1))
	mustSubmit(t, a, frame("p2", 1, "hold", 1))
	mustAdvance(t, a, 2)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRollbackArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.SimulatedTick(); got != 2 {
		t.Fatalf("restored SimulatedTick() = %d, want 2", got)
	}
	if got := restored.ConfirmedTick(); got != 1 {
		t.Fatalf("restored ConfirmedTick() = %d, want 1", got)
	}
	status, ok := restored.EffectiveInput(2, "p1")
	if !ok || !status.Predicted || status.Input.Action != "run" {
		t.Fatalf("restored EffectiveInput(2,p1) = %+v, %v; want predicted run", status, ok)
	}
	if got := restored.Players(); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Fatalf("restored Players() = %v, want [p1 p2]", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newRollbackArbiter()
	mustJoin(t, a, "p1")
	if err := a.Restore([]byte("not-a-timeline")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := a.SimulatedTick(); got != 0 {
		t.Fatalf("SimulatedTick() after bad restore = %d, want 0", got)
	}
	if got := a.ConfirmedTick(); got != 0 {
		t.Fatalf("ConfirmedTick() after bad restore = %d, want 0", got)
	}
	if got := a.Players(); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("Players() after bad restore = %v, want [p1]", got)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
}
