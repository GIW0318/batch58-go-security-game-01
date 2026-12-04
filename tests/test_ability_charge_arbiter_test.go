package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-18"
)

func newChargeArbiter() *impl.AbilityChargeArbiter {
	return impl.NewAbilityChargeArbiter(impl.ArbiterConfig{
		MaxAbilities:         8,
		MaxChargesPerAbility: 4,
		MaxRate:              8,
		EventLogLimit:        64,
	})
}

func abilityDef(player, ability string, maxCharges, initial int, recharge uint64) impl.AbilityDef {
	return impl.AbilityDef{
		PlayerID:       player,
		AbilityID:      ability,
		MaxCharges:     maxCharges,
		RechargeTicks:  recharge,
		InitialCharges: initial,
	}
}

func mustRegisterAbility(t *testing.T, a *impl.AbilityChargeArbiter, def impl.AbilityDef) {
	t.Helper()
	if err := a.Register(def); err != nil {
		t.Fatalf("Register(%+v) failed: %v", def, err)
	}
}

func mustCast(t *testing.T, a *impl.AbilityChargeArbiter, frame uint64, order uint32) impl.CastResult {
	t.Helper()
	results, err := a.CastBatch(frame, []impl.CastIntent{{
		Order:     order,
		PlayerID:  "p1",
		AbilityID: "fireball",
	}})
	if err != nil {
		t.Fatalf("CastBatch(frame=%d, order=%d) failed: %v", frame, order, err)
	}
	if len(results) != 1 {
		t.Fatalf("CastBatch(frame=%d, order=%d) results = %d, want 1", frame, order, len(results))
	}
	return results[0]
}

func mustCharges(t *testing.T, a *impl.AbilityChargeArbiter, player, ability string) impl.ChargeState {
	t.Helper()
	state, ok := a.Charges(player, ability)
	if !ok {
		t.Fatalf("Charges(%q, %q) not found", player, ability)
	}
	return state
}

func TestRegisterRejectsInvalidDefinitionAndDuplicate(t *testing.T) {
	a := newChargeArbiter()
	bad := []impl.AbilityDef{
		abilityDef("", "fireball", 2, 1, 3),
		abilityDef("p1", "", 2, 1, 3),
		abilityDef("p1", "fireball", 0, 0, 3),
		abilityDef("p1", "fireball", 5, 1, 3),
		abilityDef("p1", "fireball", 2, 0, 0),
		abilityDef("p1", "fireball", 2, 3, 3),
	}
	for _, def := range bad {
		if err := a.Register(def); !errors.Is(err, impl.ErrInvalidDefinition) {
			t.Fatalf("Register(%+v) error = %v, want ErrInvalidDefinition", def, err)
		}
	}
	valid := abilityDef("p1", "fireball", 2, 1, 3)
	mustRegisterAbility(t, a, valid)
	if got := a.AbilityCount(); got != 1 {
		t.Fatalf("AbilityCount = %d, want 1", got)
	}
	if err := a.Register(valid); !errors.Is(err, impl.ErrAbilityExists) {
		t.Fatalf("duplicate Register error = %v, want ErrAbilityExists", err)
	}
}

func TestRegisterEnforcesAbilityLimit(t *testing.T) {
	a := impl.NewAbilityChargeArbiter(impl.ArbiterConfig{
		MaxAbilities:         2,
		MaxChargesPerAbility: 4,
		MaxRate:              8,
		EventLogLimit:        32,
	})
	mustRegisterAbility(t, a, abilityDef("p1", "dash", 1, 1, 2))
	mustRegisterAbility(t, a, abilityDef("p1", "heal", 2, 2, 4))
	if err := a.Register(abilityDef("p1", "shield", 1, 1, 2)); !errors.Is(err, impl.ErrAbilityLimit) {
		t.Fatalf("over-limit Register error = %v, want ErrAbilityLimit", err)
	}
	if got := a.AbilityCount(); got != 2 {
		t.Fatalf("AbilityCount = %d, want 2", got)
	}
}

func TestInitialChargeState(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 3, 2, 4))
	state := mustCharges(t, a, "p1", "fireball")
	if state.Charges != 2 || state.MaxCharges != 3 {
		t.Fatalf("initial charges = %d/%d, want 2/3", state.Charges, state.MaxCharges)
	}
	if state.RechargeTicks != 4 || state.Recharging {
		t.Fatalf("initial recharge state = %+v, want idle with 4 ticks per charge", state)
	}
	if state.Rate != 1 {
		t.Fatalf("default rate = %d, want 1", state.Rate)
	}
	if _, ok := a.Charges("p1", "missing"); ok {
		t.Fatal("Charges(p1, missing) = found, want missing")
	}
}

func TestCastConsumesChargeAndStartsRecharge(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 3, 3, 4))
	result := mustCast(t, a, 1, 1)
	if !result.Accepted || result.Outcome != impl.CastAccepted || result.ChargesAfter != 2 {
		t.Fatalf("first cast result = %+v, want accepted with 2 charges", result)
	}
	state := mustCharges(t, a, "p1", "fireball")
	if state.Charges != 2 || !state.Recharging || state.RechargeRemaining != 4 {
		t.Fatalf("state after cast = %+v, want 2 charges and 4 remaining ticks", state)
	}
}

func TestCastWithoutChargeIsRejected(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 1, 1, 4))
	first := mustCast(t, a, 1, 1)
	if !first.Accepted {
		t.Fatalf("first cast = %+v, want accepted", first)
	}
	second := mustCast(t, a, 1, 2)
	if second.Accepted || second.Outcome != impl.CastNoCharge || second.ChargesAfter != 0 {
		t.Fatalf("second cast = %+v, want no_charge with 0 charges", second)
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 0 {
		t.Fatalf("charges after rejected cast = %d, want 0", state.Charges)
	}
}

func TestCastUnknownAbilityDoesNotChangeState(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 1, 1, 4))
	results, err := a.CastBatch(1, []impl.CastIntent{{
		Order:     1,
		PlayerID:  "p1",
		AbilityID: "missing",
	}})
	if err != nil {
		t.Fatalf("CastBatch unknown ability failed: %v", err)
	}
	if len(results) != 1 || results[0].Accepted || results[0].Outcome != impl.CastUnknownAbility {
		t.Fatalf("unknown ability results = %+v, want one unknown_ability verdict", results)
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 1 {
		t.Fatalf("registered ability charges = %d after unknown cast, want 1", state.Charges)
	}
	if got := mustCast(t, a, 1, 2); !got.Accepted || got.ChargesAfter != 0 {
		t.Fatalf("cast after unknown intent = %+v, want accepted with 0 charges", got)
	}
}

func TestCastBatchResolvesIntentsByOrder(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 2, 2, 10))
	results, err := a.CastBatch(1, []impl.CastIntent{
		{Order: 3, PlayerID: "p1", AbilityID: "fireball"},
		{Order: 1, PlayerID: "p1", AbilityID: "fireball"},
		{Order: 2, PlayerID: "p1", AbilityID: "fireball"},
	})
	if err != nil {
		t.Fatalf("CastBatch failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
	wantOrders := []uint32{1, 2, 3}
	wantOutcomes := []string{impl.CastAccepted, impl.CastAccepted, impl.CastNoCharge}
	for i := range results {
		if results[i].Order != wantOrders[i] || results[i].Outcome != wantOutcomes[i] {
			t.Fatalf("results[%d] = %+v, want order %d outcome %q", i, results[i], wantOrders[i], wantOutcomes[i])
		}
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 0 {
		t.Fatalf("charges after ordered batch = %d, want 0", state.Charges)
	}
}

func TestDuplicateOrderRejectsWholeBatch(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 2, 2, 10))
	_, err := a.CastBatch(1, []impl.CastIntent{
		{Order: 1, PlayerID: "p1", AbilityID: "fireball"},
		{Order: 1, PlayerID: "p1", AbilityID: "fireball"},
	})
	if !errors.Is(err, impl.ErrDuplicateOrder) {
		t.Fatalf("duplicate order error = %v, want ErrDuplicateOrder", err)
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 2 {
		t.Fatalf("charges after duplicate order = %d, want 2", state.Charges)
	}
	if got := mustCast(t, a, 1, 1); !got.Accepted || got.ChargesAfter != 1 {
		t.Fatalf("cast after duplicate rejection = %+v, want accepted with 1 charge", got)
	}
}

func TestStaleFrameIsRejected(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 2, 2, 10))
	if got := mustCast(t, a, 5, 1); !got.Accepted || got.ChargesAfter != 1 {
		t.Fatalf("frame 5 cast = %+v, want accepted with 1 charge", got)
	}
	if _, err := a.CastBatch(4, []impl.CastIntent{{Order: 2, PlayerID: "p1", AbilityID: "fireball"}}); !errors.Is(err, impl.ErrStaleFrame) {
		t.Fatalf("stale frame error = %v, want ErrStaleFrame", err)
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 1 {
		t.Fatalf("charges after stale frame = %d, want 1", state.Charges)
	}
	if got := mustCast(t, a, 5, 2); !got.Accepted || got.ChargesAfter != 0 {
		t.Fatalf("same-frame cast = %+v, want accepted with 0 charges", got)
	}
}

func TestAdvanceRejectsTickRegression(t *testing.T) {
	a := newChargeArbiter()
	if _, err := a.AdvanceTo(10); err != nil {
		t.Fatalf("AdvanceTo(10) failed: %v", err)
	}
	if _, err := a.AdvanceTo(9); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("AdvanceTo(9) error = %v, want ErrTickRegression", err)
	}
	if got := a.Tick(); got != 10 {
		t.Fatalf("Tick = %d, want 10", got)
	}
	events, err := a.AdvanceTo(10)
	if err != nil {
		t.Fatalf("AdvanceTo(10) again failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events at unchanged tick = %d, want 0", len(events))
	}
}

func TestRechargeCompletesAtExactTick(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 1, 1, 3))
	if got := mustCast(t, a, 1, 1); !got.Accepted || got.ChargesAfter != 0 {
		t.Fatalf("cast before recharge = %+v, want accepted with 0 charges", got)
	}
	events, err := a.AdvanceTo(2)
	if err != nil {
		t.Fatalf("AdvanceTo(2) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events before recharge = %d, want 0", len(events))
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 0 {
		t.Fatalf("charges at tick 2 = %d, want 0", state.Charges)
	}
	events, err = a.AdvanceTo(3)
	if err != nil {
		t.Fatalf("AdvanceTo(3) failed: %v", err)
	}
	if len(events) != 1 || events[0].Tick != 3 || events[0].ChargesAfter != 1 {
		t.Fatalf("events at tick 3 = %+v, want one event with 1 charge", events)
	}
	state := mustCharges(t, a, "p1", "fireball")
	if state.Charges != 1 || state.Recharging {
		t.Fatalf("state at tick 3 = %+v, want full charge and idle timer", state)
	}
}

func TestSequentialRechargeFillsOneChargeAtATime(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 3, 3, 3))
	for order := uint32(1); order <= 3; order++ {
		if got := mustCast(t, a, 1, order); !got.Accepted || got.ChargesAfter != 3-int(order) {
			t.Fatalf("cast %d = %+v, want accepted with %d charges", order, got, 3-int(order))
		}
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 0 {
		t.Fatalf("charges after three casts = %d, want 0", state.Charges)
	}
	steps := []struct {
		tick uint64
		want int
	}{
		{3, 1},
		{5, 1},
		{6, 2},
		{9, 3},
	}
	for _, step := range steps {
		if _, err := a.AdvanceTo(step.tick); err != nil {
			t.Fatalf("AdvanceTo(%d) failed: %v", step.tick, err)
		}
		state := mustCharges(t, a, "p1", "fireball")
		if state.Charges != step.want {
			t.Fatalf("charges at tick %d = %d, want %d", step.tick, state.Charges, step.want)
		}
	}
	state := mustCharges(t, a, "p1", "fireball")
	if state.Recharging {
		t.Fatalf("full ability still recharging: %+v", state)
	}
}

func TestRechargeRateChangesAndBounds(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 1, 1, 4))
	if got := mustCast(t, a, 1, 1); !got.Accepted || got.ChargesAfter != 0 {
		t.Fatalf("cast before rate change = %+v, want accepted with 0 charges", got)
	}
	if err := a.SetRate("p1", 2); err != nil {
		t.Fatalf("SetRate(p1, 2) failed: %v", err)
	}
	if _, err := a.AdvanceTo(2); err != nil {
		t.Fatalf("AdvanceTo(2) failed: %v", err)
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 1 || state.Rate != 2 {
		t.Fatalf("state after rate 2 = %+v, want 1 charge at rate 2", state)
	}
	for _, rate := range []uint64{0, 99} {
		if err := a.SetRate("p1", rate); !errors.Is(err, impl.ErrBadRate) {
			t.Fatalf("SetRate(p1, %d) error = %v, want ErrBadRate", rate, err)
		}
	}
	if err := a.SetRate(" ", 1); !errors.Is(err, impl.ErrBadRate) {
		t.Fatalf("SetRate(blank) error = %v, want ErrBadRate", err)
	}
}

func TestConcurrentCastKeepsSingleCharge(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 1, 1, 4))
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	results := make(chan []impl.CastResult, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(order uint32) {
			defer wg.Done()
			res, err := a.CastBatch(1, []impl.CastIntent{{
				Order:     order,
				PlayerID:  "p1",
				AbilityID: "fireball",
			}})
			errs <- err
			results <- res
		}(uint32(i))
	}
	wg.Wait()
	close(errs)
	close(results)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent CastBatch error = %v, want nil", err)
		}
	}
	accepted := 0
	for res := range results {
		if len(res) != 1 {
			t.Fatalf("concurrent result length = %d, want 1", len(res))
		}
		if res[0].Accepted {
			accepted++
		} else if res[0].Outcome != impl.CastNoCharge {
			t.Fatalf("concurrent verdict = %+v, want no_charge", res[0])
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted casts = %d, want exactly 1", accepted)
	}
	if state := mustCharges(t, a, "p1", "fireball"); state.Charges != 0 {
		t.Fatalf("charges after race = %d, want 0", state.Charges)
	}
}

func TestSnapshotRestorePreservesProgress(t *testing.T) {
	a := newChargeArbiter()
	mustRegisterAbility(t, a, abilityDef("p1", "fireball", 2, 1, 5))
	if got := mustCast(t, a, 1, 1); !got.Accepted || got.ChargesAfter != 0 {
		t.Fatalf("cast before snapshot = %+v, want accepted with 0 charges", got)
	}
	if _, err := a.AdvanceTo(2); err != nil {
		t.Fatalf("AdvanceTo(2) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newChargeArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := mustCharges(t, restored, "p1", "fireball")
	if state.Charges != 0 || !state.Recharging || state.RechargeRemaining != 3 {
		t.Fatalf("restored state = %+v, want 0 charges with 3 remaining ticks", state)
	}
	if got := restored.Tick(); got != 2 {
		t.Fatalf("restored tick = %d, want 2", got)
	}
	if _, err := restored.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) after restore failed: %v", err)
	}
	if state := mustCharges(t, restored, "p1", "fireball"); state.Charges != 1 {
		t.Fatalf("charges after restored recharge = %d, want 1", state.Charges)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if state := mustCharges(t, restored, "p1", "fireball"); state.Charges != 1 {
		t.Fatalf("charges after bad restore = %d, want 1", state.Charges)
	}
}
