package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-03"
)

func newControlArbiter(t *testing.T) *impl.ControlDiminishArbiter {
	t.Helper()
	a := impl.NewControlDiminishArbiter(impl.DiminishConfig{
		WindowTicks:       100,
		ImmunityTicks:     50,
		MaxSteps:          3,
		FactorNumerator:   1,
		FactorDenominator: 2,
		IdleTicks:         500,
		MaxTrackedTargets: 4,
	})
	if err := a.AdvanceTick(1000); err != nil {
		t.Fatalf("AdvanceTick(1000) failed: %v", err)
	}
	return a
}

func controlApp(id, target, category string, duration int64) impl.ControlApplication {
	return impl.ControlApplication{
		ApplicationID: id,
		TargetID:      target,
		Category:      category,
		DurationTicks: duration,
	}
}

func mustApply(t *testing.T, a *impl.ControlDiminishArbiter, app impl.ControlApplication) impl.ControlResult {
	t.Helper()
	res, err := a.Apply(app)
	if err != nil {
		t.Fatalf("Apply(%q) failed: %v", app.ApplicationID, err)
	}
	return res
}

func TestApplyRejectsBlankAndNonPositiveDuration(t *testing.T) {
	a := newControlArbiter(t)
	cases := []impl.ControlApplication{
		controlApp("", "target-1", "stun", 100),
		controlApp("app-1", "", "stun", 100),
		controlApp("app-1", "target-1", "", 100),
		controlApp("app-1", "target-1", "stun", 0),
		controlApp("app-1", "target-1", "stun", -5),
	}
	for i, app := range cases {
		if _, err := a.Apply(app); !errors.Is(err, impl.ErrInvalidApplication) {
			t.Fatalf("case %d error = %v, want ErrInvalidApplication", i, err)
		}
	}
}

func TestAdvanceTickRejectsBackward(t *testing.T) {
	a := newControlArbiter(t)
	if err := a.AdvanceTick(999); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("backward tick error = %v, want ErrTickOrder", err)
	}
	if err := a.AdvanceTick(1000); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("same tick error = %v, want ErrTickOrder", err)
	}
	if err := a.AdvanceTick(1001); err != nil {
		t.Fatalf("forward tick failed: %v", err)
	}
	if got := a.Tick(); got != 1001 {
		t.Fatalf("tick = %d, want 1001", got)
	}
}

func TestFirstApplicationFullDuration(t *testing.T) {
	a := newControlArbiter(t)
	res := mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if res.EffectiveTicks != 100 || res.Step != 0 || res.Immune || res.Status != impl.ControlApplied {
		t.Fatalf("first result = %+v, want full 100 at step 0", res)
	}
	state, ok := a.State("target-1", "stun")
	if !ok || state.Step != 0 || state.LastTick != 1000 || state.ImmuneUntil != 0 {
		t.Fatalf("state = %+v, %v; want step 0 last tick 1000", state, ok)
	}
}

func TestSecondApplicationHalved(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if err := a.AdvanceTick(1020); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	res := mustApply(t, a, controlApp("app-2", "target-1", "stun", 100))
	if res.EffectiveTicks != 50 || res.Step != 1 || res.Status != impl.ControlReduced {
		t.Fatalf("second result = %+v, want 50 at step 1", res)
	}
}

func TestThirdApplicationQuarter(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if err := a.AdvanceTick(1020); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	mustApply(t, a, controlApp("app-2", "target-1", "stun", 100))
	if err := a.AdvanceTick(1040); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	res := mustApply(t, a, controlApp("app-3", "target-1", "stun", 100))
	if res.EffectiveTicks != 25 || res.Step != 2 || res.Status != impl.ControlReduced {
		t.Fatalf("third result = %+v, want 25 at step 2", res)
	}
}

func TestFourthApplicationImmune(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if err := a.AdvanceTick(1020); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	mustApply(t, a, controlApp("app-2", "target-1", "stun", 100))
	if err := a.AdvanceTick(1040); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	mustApply(t, a, controlApp("app-3", "target-1", "stun", 100))
	if err := a.AdvanceTick(1060); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	res := mustApply(t, a, controlApp("app-4", "target-1", "stun", 100))
	if res.EffectiveTicks != 0 || !res.Immune || res.Status != impl.ControlImmune {
		t.Fatalf("fourth result = %+v, want immune", res)
	}
	state, ok := a.State("target-1", "stun")
	if !ok || state.ImmuneUntil != 1110 {
		t.Fatalf("state after immune = %+v, %v; want immune until 1110", state, ok)
	}
}

func TestImmunityRepeatsWithoutExtending(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	for i := 2; i <= 4; i++ {
		if err := a.AdvanceTick(int64(1000 + 20*(i-1))); err != nil {
			t.Fatalf("AdvanceTick failed: %v", err)
		}
		mustApply(t, a, controlApp("app-"+string(rune('0'+i)), "target-1", "stun", 100))
	}
	if err := a.AdvanceTick(1080); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	res := mustApply(t, a, controlApp("app-repeat", "target-1", "stun", 100))
	if res.EffectiveTicks != 0 || !res.Immune {
		t.Fatalf("repeat during immunity = %+v, want immune", res)
	}
	state, ok := a.State("target-1", "stun")
	if !ok || state.ImmuneUntil != 1110 {
		t.Fatalf("state after repeat = %+v, %v; want immune until 1110", state, ok)
	}
}

func TestCategoriesAreIndependent(t *testing.T) {
	a := newControlArbiter(t)
	stun := mustApply(t, a, controlApp("app-stun", "target-1", "stun", 100))
	root := mustApply(t, a, controlApp("app-root", "target-1", "root", 100))
	if stun.EffectiveTicks != 100 || root.EffectiveTicks != 100 {
		t.Fatalf("category results = %d/%d, want both full 100", stun.EffectiveTicks, root.EffectiveTicks)
	}
	if got := a.CategoryCount("target-1"); got != 2 {
		t.Fatalf("category count = %d, want 2", got)
	}
	rootState, ok := a.State("target-1", "root")
	if !ok || rootState.Step != 0 {
		t.Fatalf("root state = %+v, %v; want step 0", rootState, ok)
	}
}

func TestIdempotentReplaySameApplication(t *testing.T) {
	a := newControlArbiter(t)
	first := mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	replay := mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if replay.Status != impl.ControlReplayed || replay.EffectiveTicks != first.EffectiveTicks || replay.Tick != first.Tick {
		t.Fatalf("replay = %+v, want original outcome %+v", replay, first)
	}
	state, ok := a.State("target-1", "stun")
	if !ok || state.Step != 0 {
		t.Fatalf("state after replay = %+v, %v; want step 0", state, ok)
	}
	if got := a.Stats().Replayed; got != 1 {
		t.Fatalf("replayed stat = %d, want 1", got)
	}
}

func TestApplicationIDConflictRejected(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if _, err := a.Apply(controlApp("app-1", "target-1", "stun", 50)); !errors.Is(err, impl.ErrApplicationConflict) {
		t.Fatalf("conflicting application error = %v, want ErrApplicationConflict", err)
	}
	if _, err := a.Apply(controlApp("app-1", "target-2", "stun", 100)); !errors.Is(err, impl.ErrApplicationConflict) {
		t.Fatalf("conflicting target error = %v, want ErrApplicationConflict", err)
	}
}

func TestResetAndResetTarget(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-stun", "target-1", "stun", 100))
	mustApply(t, a, controlApp("app-root", "target-1", "root", 100))
	mustApply(t, a, controlApp("app-other", "target-2", "stun", 100))
	if err := a.Reset("target-1", "stun"); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if _, ok := a.State("target-1", "stun"); ok {
		t.Fatal("State(target-1, stun) = present, want missing")
	}
	if got := a.CategoryCount("target-1"); got != 1 {
		t.Fatalf("category count = %d, want 1", got)
	}
	if got := a.ResetTarget("target-1"); got != 1 {
		t.Fatalf("ResetTarget = %d, want 1", got)
	}
	if got := a.ResetTarget("target-1"); got != 0 {
		t.Fatalf("second ResetTarget = %d, want 0", got)
	}
	if err := a.Reset("target-1", "stun"); !errors.Is(err, impl.ErrStateNotFound) {
		t.Fatalf("reset missing error = %v, want ErrStateNotFound", err)
	}
}

func TestTargetCapacityLimit(t *testing.T) {
	a := impl.NewControlDiminishArbiter(impl.DiminishConfig{
		WindowTicks:       100,
		ImmunityTicks:     50,
		MaxSteps:          3,
		FactorNumerator:   1,
		FactorDenominator: 2,
		IdleTicks:         500,
		MaxTrackedTargets: 1,
	})
	if err := a.AdvanceTick(1000); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if _, err := a.Apply(controlApp("app-2", "target-2", "stun", 100)); !errors.Is(err, impl.ErrTargetCapacity) {
		t.Fatalf("target capacity error = %v, want ErrTargetCapacity", err)
	}
}

func TestSweepIdleReleasesStates(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if err := a.AdvanceTick(1600); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	if got := a.SweepIdle(); got != 1 {
		t.Fatalf("SweepIdle = %d, want 1", got)
	}
	if got := a.ActiveCount(); got != 0 {
		t.Fatalf("active count = %d, want 0", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	a := newControlArbiter(t)
	mustApply(t, a, controlApp("app-1", "target-1", "stun", 100))
	if err := a.AdvanceTick(1020); err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	mustApply(t, a, controlApp("app-2", "target-1", "stun", 100))
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewControlDiminishArbiter(a.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Tick(); got != 1020 {
		t.Fatalf("restored tick = %d, want 1020", got)
	}
	state, ok := restored.State("target-1", "stun")
	if !ok || state.Step != 1 || state.LastTick != 1020 {
		t.Fatalf("restored state = %+v, %v; want step 1 at tick 1020", state, ok)
	}
	res := mustApply(t, restored, controlApp("app-3", "target-1", "stun", 100))
	if res.EffectiveTicks != 25 {
		t.Fatalf("restored third application = %d, want 25", res.EffectiveTicks)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.ActiveCount(); got != 1 {
		t.Fatalf("active count after bad restore = %d, want 1", got)
	}
}

func TestConcurrentApplicationsSerialize(t *testing.T) {
	a := newControlArbiter(t)
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan impl.ControlResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			res, err := a.Apply(controlApp("app-race-"+string(rune('a'+n)), "target-1", "stun", 100))
			results <- res
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent apply error = %v, want nil", err)
		}
	}
	counts := map[int64]int{}
	for res := range results {
		counts[res.EffectiveTicks]++
	}
	if counts[100] != 1 || counts[50] != 1 || counts[25] != 1 || counts[0] != workers-3 {
		t.Fatalf("effective duration counts = %v, want one 100, one 50, one 25, rest immune", counts)
	}
}
