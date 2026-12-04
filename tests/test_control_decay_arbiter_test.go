package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-08"
)

func newArbiter() *impl.ControlDecayArbiter {
	return impl.NewControlDecayArbiter(impl.DiminishConfig{
		MaxTargets:       4,
		StagePercents:    []int64{100, 50, 25, 0},
		ResetWindowTicks: 10,
	})
}

func mustTarget(t *testing.T, a *impl.ControlDecayArbiter, id string) {
	t.Helper()
	if err := a.RegisterTarget(id); err != nil {
		t.Fatalf("RegisterTarget(%q) failed: %v", id, err)
	}
}

func mustApply(t *testing.T, a *impl.ControlDecayArbiter, target, category string, base uint64) impl.ControlResult {
	t.Helper()
	result, err := a.ApplyControl(target, category, base)
	if err != nil {
		t.Fatalf("ApplyControl(%q, %q, %d) failed: %v", target, category, base, err)
	}
	return result
}

func TestRegisterTargetValidationAndLimit(t *testing.T) {
	a := impl.NewControlDecayArbiter(impl.DiminishConfig{
		MaxTargets:       1,
		StagePercents:    []int64{100, 50, 0},
		ResetWindowTicks: 10,
	})
	if err := a.RegisterTarget(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	mustTarget(t, a, "target-1")
	if err := a.RegisterTarget("target-1"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	if err := a.RegisterTarget("target-2"); !errors.Is(err, impl.ErrTargetLimit) {
		t.Fatalf("over limit error = %v, want ErrTargetLimit", err)
	}
	if got := a.TargetCount(); got != 1 {
		t.Fatalf("target count = %d, want 1", got)
	}
}

func TestApplyRejectsUnknownTargetCategoryAndBase(t *testing.T) {
	a := newArbiter()
	if _, err := a.ApplyControl("missing", impl.ControlStun, 100); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target error = %v, want ErrTargetNotFound", err)
	}
	mustTarget(t, a, "target-1")
	if _, err := a.ApplyControl("target-1", "", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank category error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.ApplyControl("target-1", ":fear", 100); !errors.Is(err, impl.ErrUnknownCategory) {
		t.Fatalf("unknown category error = %v, want ErrUnknownCategory", err)
	}
	if _, err := a.ApplyControl("target-1", impl.ControlStun, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero base error = %v, want ErrInvalidRequest", err)
	}
	empty := impl.NewControlDecayArbiter(impl.DiminishConfig{StagePercents: []int64{}, ResetWindowTicks: 10})
	if err := empty.RegisterTarget("target-1"); err != nil {
		t.Fatalf("register target failed: %v", err)
	}
	if _, err := empty.ApplyControl("target-1", impl.ControlStun, 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty ladder error = %v, want ErrInvalidRequest", err)
	}
}

func TestApplyStageLadderDurations(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	first := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if first.Stage != 0 || first.EffectiveTicks != 100 || first.Immune {
		t.Fatalf("first result = %+v, want stage 0 effective 100", first)
	}
	second := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if second.Stage != 1 || second.EffectiveTicks != 50 || second.Immune {
		t.Fatalf("second result = %+v, want stage 1 effective 50", second)
	}
	third := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if third.Stage != 2 || third.EffectiveTicks != 25 || third.Immune {
		t.Fatalf("third result = %+v, want stage 2 effective 25", third)
	}
	fourth := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if fourth.Stage != 3 || fourth.EffectiveTicks != 0 || !fourth.Immune {
		t.Fatalf("fourth result = %+v, want stage 3 immune", fourth)
	}
	if got, ok := a.StageOf("target-1", impl.ControlStun); !ok || got != 3 {
		t.Fatalf("stage = %d, %v; want 3, true", got, ok)
	}
}

func TestStageSaturatesAtLast(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	for i := 0; i < 4; i++ {
		mustApply(t, a, "target-1", impl.ControlStun, 100)
	}
	fifth := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if fifth.Stage != 3 || !fifth.Immune || fifth.EffectiveTicks != 0 {
		t.Fatalf("fifth result = %+v, want stage 3 immune", fifth)
	}
	if got := a.ImmuneCount("target-1"); got != 2 {
		t.Fatalf("immune count = %d, want 2", got)
	}
}

func TestResetWindowRestoresFirstStage(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	first := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if first.Stage != 0 {
		t.Fatalf("first stage = %d, want 0", first.Stage)
	}
	if err := a.Advance(10); err != nil {
		t.Fatalf("Advance(10) failed: %v", err)
	}
	reset := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if reset.Stage != 0 || reset.EffectiveTicks != 100 {
		t.Fatalf("reset result = %+v, want stage 0 effective 100", reset)
	}
}

func TestImmuneDoesNotRefreshResetWindow(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	if err := a.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	if err := a.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	if err := a.Advance(3); err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	immune := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if !immune.Immune || immune.Stage != 3 {
		t.Fatalf("immune result = %+v, want stage 3 immune", immune)
	}
	again := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if !again.Immune || again.Stage != 3 {
		t.Fatalf("second immune result = %+v, want stage 3 immune", again)
	}
	if got := a.ImmuneCount("target-1"); got != 2 {
		t.Fatalf("immune count = %d, want 2", got)
	}
}

func TestActiveEffectReplacementSameCategory(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	active, ok := a.ActiveEffect("target-1", impl.ControlStun)
	if !ok || active.Stage != 0 || active.StartTick != 0 || active.EndTick != 100 {
		t.Fatalf("first active = %+v, %v; want stage 0 ticks 0-100", active, ok)
	}
	if err := a.Advance(9); err != nil {
		t.Fatalf("Advance(9) failed: %v", err)
	}
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	active, ok = a.ActiveEffect("target-1", impl.ControlStun)
	if !ok || active.Stage != 1 || active.StartTick != 9 || active.EndTick != 59 || active.EffectiveTicks != 50 {
		t.Fatalf("replaced active = %+v, %v; want stage 1 ticks 9-59", active, ok)
	}
}

func TestDifferentCategoriesIndependent(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	stun := mustApply(t, a, "target-1", impl.ControlStun, 100)
	root := mustApply(t, a, "target-1", impl.ControlRoot, 100)
	if stun.Stage != 0 || root.Stage != 0 {
		t.Fatalf("stage stun/root = %d/%d, want 0/0", stun.Stage, root.Stage)
	}
	if _, ok := a.ActiveEffect("target-1", impl.ControlStun); !ok {
		t.Fatal("stun effect missing")
	}
	if _, ok := a.ActiveEffect("target-1", impl.ControlRoot); !ok {
		t.Fatal("root effect missing")
	}
	second := mustApply(t, a, "target-1", impl.ControlStun, 100)
	if second.Stage != 1 {
		t.Fatalf("second stun stage = %d, want 1", second.Stage)
	}
	if got, _ := a.StageOf("target-1", impl.ControlRoot); got != 1 {
		t.Fatalf("root stage after stun = %d, want 1", got)
	}
}

func TestActiveEffectExpiresAndSweeps(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	mustApply(t, a, "target-1", impl.ControlSilence, 20)
	if err := a.Advance(19); err != nil {
		t.Fatalf("Advance(19) failed: %v", err)
	}
	if _, ok := a.ActiveEffect("target-1", impl.ControlSilence); !ok {
		t.Fatal("effect expired before end tick")
	}
	if got := a.ExpireEffects(); got != 0 {
		t.Fatalf("ExpireEffects before end = %d, want 0", got)
	}
	if err := a.Advance(20); err != nil {
		t.Fatalf("Advance(20) failed: %v", err)
	}
	if _, ok := a.ActiveEffect("target-1", impl.ControlSilence); ok {
		t.Fatal("effect still active at end tick")
	}
	if got := a.ExpireEffects(); got != 1 {
		t.Fatalf("ExpireEffects at end = %d, want 1", got)
	}
	if got := a.ExpireEffects(); got != 0 {
		t.Fatalf("second ExpireEffects = %d, want 0", got)
	}
}

func TestResetTargetClearsStageAndEffects(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	if !a.ResetTarget("target-1") {
		t.Fatal("ResetTarget = false, want true")
	}
	if got, ok := a.StageOf("target-1", impl.ControlStun); !ok || got != 0 {
		t.Fatalf("stage after reset = %d, %v; want 0, true", got, ok)
	}
	if _, ok := a.ActiveEffect("target-1", impl.ControlStun); ok {
		t.Fatal("effect survived reset")
	}
	if a.ResetTarget("target-1") {
		t.Fatal("second ResetTarget = true, want false")
	}
	if a.ResetTarget("missing") {
		t.Fatal("ResetTarget(missing) = true, want false")
	}
}

func TestConcurrentApplySameCategory(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	const workers = 2
	var wg sync.WaitGroup
	results := make(chan impl.ControlResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := a.ApplyControl("target-1", impl.ControlStun, 100)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent apply error = %v", err)
		}
	}
	stages := map[int]bool{}
	for result := range results {
		stages[result.Stage] = true
	}
	if !stages[0] || !stages[1] || len(stages) != 2 {
		t.Fatalf("concurrent stages = %+v, want 0 and 1", stages)
	}
	if got, _ := a.StageOf("target-1", impl.ControlStun); got != 2 {
		t.Fatalf("stage after race = %d, want 2", got)
	}
	active, ok := a.ActiveEffect("target-1", impl.ControlStun)
	if !ok || active.Stage != 1 || active.EffectiveTicks != 50 {
		t.Fatalf("active after race = %+v, %v; want stage 1 effective 50", active, ok)
	}
}

func TestAdvanceRejectsTickRegression(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	if err := a.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if err := a.Advance(5); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("equal tick error = %v, want ErrTickRegression", err)
	}
	if err := a.Advance(4); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("lower tick error = %v, want ErrTickRegression", err)
	}
	if err := a.Advance(6); err != nil {
		t.Fatalf("Advance(6) failed: %v", err)
	}
}

func TestImmuneCountAccumulatesAndResets(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	for i := 0; i < 4; i++ {
		mustApply(t, a, "target-1", impl.ControlRoot, 100)
	}
	if got := a.ImmuneCount("target-1"); got != 1 {
		t.Fatalf("immune count = %d, want 1", got)
	}
	mustApply(t, a, "target-1", impl.ControlRoot, 100)
	if got := a.ImmuneCount("target-1"); got != 2 {
		t.Fatalf("immune count = %d, want 2", got)
	}
	if !a.ResetTarget("target-1") {
		t.Fatal("ResetTarget = false, want true")
	}
	if got := a.ImmuneCount("target-1"); got != 0 {
		t.Fatalf("immune count after reset = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesStagesAndActive(t *testing.T) {
	a := newArbiter()
	mustTarget(t, a, "target-1")
	mustTarget(t, a, "target-2")
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	if err := a.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	mustApply(t, a, "target-1", impl.ControlStun, 100)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.TargetCount(); got != 2 {
		t.Fatalf("restored target count = %d, want 2", got)
	}
	if got, ok := restored.StageOf("target-1", impl.ControlStun); !ok || got != 3 {
		t.Fatalf("restored stage = %d, %v; want 3, true", got, ok)
	}
	active, ok := restored.ActiveEffect("target-1", impl.ControlStun)
	if !ok || active.Stage != 2 || active.StartTick != 5 || active.EndTick != 30 || active.EffectiveTicks != 25 {
		t.Fatalf("restored active = %+v, %v; want stage 2 ticks 5-30", active, ok)
	}
	if err := restored.Advance(5); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("restored tick error = %v, want ErrTickRegression", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got, _ := restored.StageOf("target-1", impl.ControlStun); got != 3 {
		t.Fatalf("stage after bad restore = %d, want 3", got)
	}
}

func TestStageAndEffectLookupsForUnknown(t *testing.T) {
	a := newArbiter()
	if _, ok := a.StageOf("missing", impl.ControlStun); ok {
		t.Fatal("StageOf(missing) = found, want missing")
	}
	if _, ok := a.ActiveEffect("missing", impl.ControlStun); ok {
		t.Fatal("ActiveEffect(missing) = found, want missing")
	}
	if got := a.ImmuneCount("missing"); got != 0 {
		t.Fatalf("ImmuneCount(missing) = %d, want 0", got)
	}
	mustTarget(t, a, "target-1")
	if got, ok := a.StageOf("target-1", impl.ControlSilence); !ok || got != 0 {
		t.Fatalf("untouched stage = %d, %v; want 0, true", got, ok)
	}
	if got := a.TargetCount(); got != 1 {
		t.Fatalf("target count = %d, want 1", got)
	}
}
