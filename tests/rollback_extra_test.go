package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-11"
)

func newExtraArbiter() *impl.RollbackInputArbiter {
	return impl.NewRollbackInputArbiter(impl.RollbackConfig{
		MaxPlayers:        4,
		InputWindow:       4,
		MaxRollbackFrames: 8,
		MaxAdvanceFrames:  10,
	})
}

// Identical concurrent submissions for the same tick must all succeed and
// leave exactly one actual record behind.
func TestExtraConcurrentIdenticalSubmitSingleRecord(t *testing.T) {
	a := newExtraArbiter()
	if err := a.Join("p1"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	const workers = 64
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	in := impl.FrameInput{Player: "p1", Tick: 2, Action: "run", Sequence: 7}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Submit(in)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("identical concurrent Submit error = %v, want nil", err)
		}
	}
	got, ok := a.EffectiveInput(2, "p1")
	if !ok || !got.Present || got.Predicted || got.Input != in {
		t.Fatalf("EffectiveInput(2,p1) = %+v, %v; want one actual record", got, ok)
	}
	if pending := a.PendingPlayers(2); len(pending) != 0 {
		t.Fatalf("PendingPlayers(2) = %v, want empty", pending)
	}
	if a.RollbackCount() != 0 {
		t.Fatalf("RollbackCount = %d, want 0", a.RollbackCount())
	}
}

// A late differing input must replay every later predicted frame so that the
// prediction chain follows the new actual input.
func TestExtraRollbackRePredictsLaterFrames(t *testing.T) {
	a := newExtraArbiter()
	if err := a.Join("p1"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	if res := mustAdvance(t, a, 4); !reflect.DeepEqual(res.PredictedTicks, []int{2, 3, 4}) {
		t.Fatalf("PredictedTicks = %v, want [2 3 4]", res.PredictedTicks)
	}
	// Before the late input, ticks 2..4 all repeat action "a".
	for tick := 2; tick <= 4; tick++ {
		st, ok := a.EffectiveInput(tick, "p1")
		if !ok || st.Present || !st.Predicted || st.Input.Action != "a" {
			t.Fatalf("pre-rollback tick %d = %+v, want predicted a", tick, st)
		}
	}
	res := mustSubmit(t, a, frame("p1", 2, "b", 2))
	if !res.Rollback || res.RollbackFrom != 2 {
		t.Fatalf("late Submit = %+v, want rollback from 2", res)
	}
	if a.RollbackCount() != 1 {
		t.Fatalf("RollbackCount = %d, want 1", a.RollbackCount())
	}
	// Tick 2 is now actual; ticks 3 and 4 must re-predict from the new input.
	want := map[int]string{2: "b", 3: "b", 4: "b"}
	for tick, action := range want {
		st, ok := a.EffectiveInput(tick, "p1")
		if !ok || st.Predicted != (tick != 2) || st.Present != (tick == 2) || st.Input.Action != action {
			t.Fatalf("post-rollback tick %d = %+v, want %q", tick, st, action)
		}
	}
}

// Rejected rollback over budget must be atomic: no input is stored and the
// prediction timeline is unchanged.
func TestExtraRollbackBudgetLeavesNoPartialInput(t *testing.T) {
	a := impl.NewRollbackInputArbiter(impl.RollbackConfig{
		MaxPlayers:        2,
		InputWindow:       6,
		MaxRollbackFrames: 2,
		MaxAdvanceFrames:  10,
	})
	mustJoin(t, a, "p1")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	mustAdvance(t, a, 5)
	if _, err := a.Submit(frame("p1", 2, "z", 2)); !errors.Is(err, impl.ErrRollbackBudget) {
		t.Fatalf("over-budget error = %v, want ErrRollbackBudget", err)
	}
	st, ok := a.EffectiveInput(2, "p1")
	if !ok || st.Present || st.Input.Action != "a" {
		t.Fatalf("tick 2 after rejected rollback = %+v, want unchanged predicted a", st)
	}
	if a.RollbackCount() != 0 || a.SimulatedTick() != 5 {
		t.Fatalf("state changed after rejected rollback: rolls=%d sim=%d", a.RollbackCount(), a.SimulatedTick())
	}
}

// Restore keeps confirmed ticks protected and never lowers the rollback count.
func TestExtraRestoreKeepsConfirmedAndMonotonicRollbacks(t *testing.T) {
	a := newExtraArbiter()
	mustJoin(t, a, "p1")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	mustAdvance(t, a, 3)
	mustSubmit(t, a, frame("p1", 2, "b", 2))

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newExtraArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.ConfirmedTick() != 2 {
		t.Fatalf("restored confirmed = %d, want 2", restored.ConfirmedTick())
	}
	if _, err := restored.Submit(frame("p1", 2, "other", 9)); !errors.Is(err, impl.ErrConfirmedConflict) {
		t.Fatalf("confirmed rewrite after restore = %v, want ErrConfirmedConflict", err)
	}
	if restored.RollbackCount() != 1 {
		t.Fatalf("restored rollbacks = %d, want 1", restored.RollbackCount())
	}
	// Restoring the same snapshot must not decrease an already higher counter.
	if err := restored.Restore(data); err != nil {
		t.Fatalf("second Restore: %v", err)
	}
	if restored.RollbackCount() != 1 {
		t.Fatalf("rollback count after re-restore = %d, want 1", restored.RollbackCount())
	}
}

// Malformed snapshots preserve the original state.
func TestExtraBadSnapshotPreservesState(t *testing.T) {
	a := newExtraArbiter()
	mustJoin(t, a, "p1")
	mustSubmit(t, a, frame("p1", 1, "a", 1))
	for _, bad := range [][]byte{nil, []byte("{not json"), []byte(`{"Players":["p1"]}`)} {
		if err := a.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%s) error = %v, want ErrBadSnapshot", bad, err)
		}
	}
	if got := a.Players(); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("Players after bad restores = %v, want [p1]", got)
	}
	st, ok := a.EffectiveInput(1, "p1")
	if !ok || !st.Present || st.Input.Action != "a" {
		t.Fatalf("input after bad restores = %+v, want actual a", st)
	}
}
