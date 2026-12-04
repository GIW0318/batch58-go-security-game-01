package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-14"
)

func newChargeLedger() *impl.SkillChargeLedger {
	return impl.NewSkillChargeLedger(impl.ChargeConfig{
		MaxChargesPerSkill:   5,
		MinRechargeFrames:    1,
		GlobalCooldownFrames: 0,
	})
}

func registerSkill(t *testing.T, l *impl.SkillChargeLedger, id string, maxCharges int, rechargeFrames int64) {
	t.Helper()
	if err := l.RegisterSkill(impl.SkillSpec{SkillID: id, MaxCharges: maxCharges, RechargeFrames: rechargeFrames}); err != nil {
		t.Fatalf("RegisterSkill(%q) failed: %v", id, err)
	}
}

func mustChargeState(t *testing.T, l *impl.SkillChargeLedger, id string) impl.SkillState {
	t.Helper()
	state, ok := l.Lookup(id)
	if !ok {
		t.Fatalf("Lookup(%q) not found", id)
	}
	return state
}

func mustConsume(t *testing.T, l *impl.SkillChargeLedger, id, action string) impl.ConsumeResult {
	t.Helper()
	result, err := l.Consume(id, action)
	if err != nil {
		t.Fatalf("Consume(%q, %q) failed: %v", id, action, err)
	}
	return result
}

func TestRegisterRejectsInvalidSpec(t *testing.T) {
	l := newChargeLedger()
	if err := l.RegisterSkill(impl.SkillSpec{SkillID: "", MaxCharges: 2, RechargeFrames: 5}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("blank skill error = %v, want ErrInvalidSkill", err)
	}
	if err := l.RegisterSkill(impl.SkillSpec{SkillID: "dash", MaxCharges: 0, RechargeFrames: 5}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("zero charges error = %v, want ErrInvalidSkill", err)
	}
	if err := l.RegisterSkill(impl.SkillSpec{SkillID: "dash", MaxCharges: 6, RechargeFrames: 5}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("over cap error = %v, want ErrInvalidSkill", err)
	}
	if err := l.RegisterSkill(impl.SkillSpec{SkillID: "dash", MaxCharges: 2, RechargeFrames: 0}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("under recharge floor error = %v, want ErrInvalidSkill", err)
	}
	broken := impl.NewSkillChargeLedger(impl.ChargeConfig{MaxChargesPerSkill: 0, MinRechargeFrames: 1})
	if err := broken.RegisterSkill(impl.SkillSpec{SkillID: "dash", MaxCharges: 1, RechargeFrames: 1}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("broken config error = %v, want ErrInvalidConfig", err)
	}
}

func TestRegisterDuplicateSkill(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "blink", 2, 8)
	if err := l.RegisterSkill(impl.SkillSpec{SkillID: "blink", MaxCharges: 2, RechargeFrames: 8}); !errors.Is(err, impl.ErrSkillExists) {
		t.Fatalf("duplicate skill error = %v, want ErrSkillExists", err)
	}
	if got := l.SkillCount(); got != 1 {
		t.Fatalf("skill count = %d, want 1", got)
	}
}

func TestRegisterStartsFull(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "guard", 3, 12)
	state := mustChargeState(t, l, "guard")
	if state.Charges != 3 || state.MaxCharges != 3 {
		t.Fatalf("state charges = %d/%d, want 3/3", state.Charges, state.MaxCharges)
	}
	if state.NextChargeFrame != 0 || state.LockedUntil != 0 {
		t.Fatalf("state timers = %d/%d, want zero", state.NextChargeFrame, state.LockedUntil)
	}
	if got, err := l.Charges("guard"); err != nil || got != 3 {
		t.Fatalf("Charges = %d, %v; want 3, nil", got, err)
	}
}

func TestConsumeDecrementsAndStartsRecharge(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "shot", 3, 10)
	result := mustConsume(t, l, "shot", "action-1")
	if result.ChargesLeft != 2 || result.NextChargeFrame != 10 || result.Frame != 0 || result.Replay {
		t.Fatalf("consume result = %+v, want 2 left and next charge at 10", result)
	}
	state := mustChargeState(t, l, "shot")
	if state.Charges != 2 || state.NextChargeFrame != 10 {
		t.Fatalf("state after consume = %+v, want charges 2 next 10", state)
	}
	if !l.GlobalReady() {
		t.Fatal("GlobalReady = false with zero global cooldown")
	}
}

func TestRechargeRestoresAtDueFrame(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "shot", 3, 10)
	mustConsume(t, l, "shot", "action-1")
	report, err := l.AdvanceTo(10)
	if err != nil {
		t.Fatalf("AdvanceTo(10) failed: %v", err)
	}
	if report.FromFrame != 0 || report.ToFrame != 10 || len(report.Gains) != 1 {
		t.Fatalf("advance report = %+v, want gain from 0 to 10", report)
	}
	if report.Gains[0].SkillID != "shot" || report.Gains[0].Gained != 1 {
		t.Fatalf("gain = %+v, want shot +1", report.Gains[0])
	}
	state := mustChargeState(t, l, "shot")
	if state.Charges != 3 || state.NextChargeFrame != 0 {
		t.Fatalf("state at due frame = %+v, want full with zero timer", state)
	}
}

func TestRechargeBelowFullContinues(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "dash", 3, 10)
	mustConsume(t, l, "dash", "action-1")
	mustConsume(t, l, "dash", "action-2")
	mustConsume(t, l, "dash", "action-3")
	state := mustChargeState(t, l, "dash")
	if state.Charges != 0 || state.NextChargeFrame != 10 {
		t.Fatalf("state after three consumes = %+v, want empty with next 10", state)
	}
	if _, err := l.AdvanceTo(10); err != nil {
		t.Fatalf("AdvanceTo(10) failed: %v", err)
	}
	state = mustChargeState(t, l, "dash")
	if state.Charges != 1 || state.NextChargeFrame != 20 {
		t.Fatalf("state after first recharge = %+v, want 1 charge next 20", state)
	}
	if _, err := l.AdvanceTo(20); err != nil {
		t.Fatalf("AdvanceTo(20) failed: %v", err)
	}
	state = mustChargeState(t, l, "dash")
	if state.Charges != 2 || state.NextChargeFrame != 30 {
		t.Fatalf("state after second recharge = %+v, want 2 charges next 30", state)
	}
	if _, err := l.AdvanceTo(30); err != nil {
		t.Fatalf("AdvanceTo(30) failed: %v", err)
	}
	state = mustChargeState(t, l, "dash")
	if state.Charges != 3 || state.NextChargeFrame != 0 {
		t.Fatalf("state after third recharge = %+v, want full with zero timer", state)
	}
}

func TestConsumeWithoutCharges(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "roll", 2, 10)
	mustConsume(t, l, "roll", "action-1")
	mustConsume(t, l, "roll", "action-2")
	if _, err := l.Consume("roll", "action-3"); !errors.Is(err, impl.ErrNoCharges) {
		t.Fatalf("empty consume error = %v, want ErrNoCharges", err)
	}
	if got := mustChargeState(t, l, "roll").Charges; got != 0 {
		t.Fatalf("charges after rejected consume = %d, want 0", got)
	}
}

func TestGlobalCooldownBlocks(t *testing.T) {
	l := impl.NewSkillChargeLedger(impl.ChargeConfig{
		MaxChargesPerSkill:   3,
		MinRechargeFrames:    1,
		GlobalCooldownFrames: 5,
	})
	registerSkill(t, l, "strike", 2, 10)
	mustConsume(t, l, "strike", "action-1")
	if _, err := l.Consume("strike", "action-2"); !errors.Is(err, impl.ErrGlobalCooldown) {
		t.Fatalf("cooldown consume error = %v, want ErrGlobalCooldown", err)
	}
	if l.GlobalReady() {
		t.Fatal("GlobalReady = true inside global cooldown")
	}
	if _, err := l.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	if !l.GlobalReady() {
		t.Fatal("GlobalReady = false at cooldown end frame")
	}
	mustConsume(t, l, "strike", "action-2")
}

func TestLockBlocksConsumeButRechargeContinues(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "charge", 2, 5)
	if err := l.LockUntil("charge", 3); err != nil {
		t.Fatalf("LockUntil failed: %v", err)
	}
	if _, err := l.Consume("charge", "action-1"); !errors.Is(err, impl.ErrSkillLocked) {
		t.Fatalf("locked consume error = %v, want ErrSkillLocked", err)
	}
	if _, err := l.AdvanceTo(2); err != nil {
		t.Fatalf("AdvanceTo(2) failed: %v", err)
	}
	if _, err := l.Consume("charge", "action-1"); !errors.Is(err, impl.ErrSkillLocked) {
		t.Fatalf("consume before lock end error = %v, want ErrSkillLocked", err)
	}
	if _, err := l.AdvanceTo(3); err != nil {
		t.Fatalf("AdvanceTo(3) failed: %v", err)
	}
	result := mustConsume(t, l, "charge", "action-1")
	if result.ChargesLeft != 1 {
		t.Fatalf("charges left at lock end = %d, want 1", result.ChargesLeft)
	}
}

func TestDuplicateActionIDIsIdempotent(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "shot", 3, 10)
	first := mustConsume(t, l, "shot", "action-1")
	if _, err := l.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	again, err := l.Consume("shot", "action-1")
	if err != nil {
		t.Fatalf("replayed consume failed: %v", err)
	}
	if !again.Replay || again.Frame != first.Frame || again.ChargesLeft != first.ChargesLeft || again.NextChargeFrame != first.NextChargeFrame {
		t.Fatalf("replayed result = %+v, want first receipt %+v", again, first)
	}
	state := mustChargeState(t, l, "shot")
	if state.Charges != 2 {
		t.Fatalf("charges after replay = %d, want 2", state.Charges)
	}
	second := mustConsume(t, l, "shot", "action-2")
	if second.Replay || second.ChargesLeft != 1 {
		t.Fatalf("second action result = %+v, want fresh consume with 1 left", second)
	}
}

func TestUnknownSkillErrors(t *testing.T) {
	l := newChargeLedger()
	if _, err := l.Consume("ghost", "action-1"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("Consume unknown error = %v, want ErrSkillNotFound", err)
	}
	if _, err := l.Charges("ghost"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("Charges unknown error = %v, want ErrSkillNotFound", err)
	}
	if _, err := l.Ready("ghost"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("Ready unknown error = %v, want ErrSkillNotFound", err)
	}
	if _, err := l.NextChargeFrame("ghost"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("NextChargeFrame unknown error = %v, want ErrSkillNotFound", err)
	}
	if err := l.LockUntil("ghost", 5); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("LockUntil unknown error = %v, want ErrSkillNotFound", err)
	}
}

func TestAdvanceToRejectsRegression(t *testing.T) {
	l := newChargeLedger()
	if _, err := l.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	if _, err := l.AdvanceTo(4); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("regression error = %v, want ErrFrameRegression", err)
	}
	if got := l.Frame(); got != 5 {
		t.Fatalf("frame after regression = %d, want 5", got)
	}
}

func TestConcurrentConsumeSingleCharge(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "strike", 1, 10)
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := l.Consume("strike", "action-"+string(rune('a'+n%26))+"-"+string(rune('a'+n/26)))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	empty := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrNoCharges):
			empty++
		default:
			t.Fatalf("concurrent consume error = %v, want nil or ErrNoCharges", err)
		}
	}
	if success != 1 || empty != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d empty, want 1 / %d", success, empty, workers-1)
	}
	if got, err := l.Charges("strike"); err != nil || got != 0 {
		t.Fatalf("charges after concurrent consume = %d, %v; want 0, nil", got, err)
	}
}

func TestSnapshotRestorePreservesCharges(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "shot", 3, 10)
	mustConsume(t, l, "shot", "action-1")
	if err := l.LockUntil("shot", 20); err != nil {
		t.Fatalf("LockUntil failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newChargeLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := mustChargeState(t, restored, "shot")
	if state.Charges != 2 || state.NextChargeFrame != 10 || state.LockedUntil != 20 {
		t.Fatalf("restored state = %+v, want charges 2 next 10 locked until 20", state)
	}
	if _, err := restored.AdvanceTo(10); err != nil {
		t.Fatalf("restored AdvanceTo(10) failed: %v", err)
	}
	state = mustChargeState(t, restored, "shot")
	if state.Charges != 3 || state.NextChargeFrame != 0 {
		t.Fatalf("state after restored recharge = %+v, want full with zero timer", state)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	l := newChargeLedger()
	registerSkill(t, l, "shot", 3, 10)
	mustConsume(t, l, "shot", "action-1")
	if err := l.Restore([]byte("not-a-charge-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	state := mustChargeState(t, l, "shot")
	if state.Charges != 2 || state.NextChargeFrame != 10 {
		t.Fatalf("state after bad restore = %+v, want charges 2 next 10", state)
	}
}
