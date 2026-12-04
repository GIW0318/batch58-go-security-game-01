package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-13"
)

func newMagazineGuard(t *testing.T) *impl.MagazineCycleGuard {
	t.Helper()
	g, err := impl.NewMagazineCycleGuard(impl.MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       3,
		MaxShotsPerTick:   4,
		MaxReservePerType: 20,
		MaxReserveTotal:   30,
	})
	if err != nil {
		t.Fatalf("NewMagazineCycleGuard failed: %v", err)
	}
	return g
}

func mustLoadAmmo(t *testing.T, g *impl.MagazineCycleGuard, ammoType string, rounds int) {
	t.Helper()
	if err := g.Load(ammoType, rounds); err != nil {
		t.Fatalf("Load(%q, %d) failed: %v", ammoType, rounds, err)
	}
}

func mustSelectAmmo(t *testing.T, g *impl.MagazineCycleGuard, ammoType string) {
	t.Helper()
	if err := g.SelectAmmo(ammoType); err != nil {
		t.Fatalf("SelectAmmo(%q) failed: %v", ammoType, err)
	}
}

func reloadFully(t *testing.T, g *impl.MagazineCycleGuard, ammoType string) {
	t.Helper()
	mustSelectAmmo(t, g, ammoType)
	if err := g.BeginReload(); err != nil {
		t.Fatalf("BeginReload failed: %v", err)
	}
	if err := g.Advance(3); err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
}

func TestNewRejectsInvalidConfiguration(t *testing.T) {
	invalid := []impl.MagazineConfig{
		{MagazineSize: 0, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 0, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 0, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 0, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 0},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewMagazineCycleGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	g := newMagazineGuard(t)
	if got := g.Config(); got.MagazineSize != 6 || got.ReloadTicks != 3 {
		t.Fatalf("Config = %+v, want size 6 and reload 3", got)
	}
}

func TestLoadValidatesAndEnforcesReserveLimits(t *testing.T) {
	g := newMagazineGuard(t)
	if err := g.Load("", 5); !errors.Is(err, impl.ErrInvalidAmmo) {
		t.Fatalf("blank ammo error = %v, want ErrInvalidAmmo", err)
	}
	if err := g.Load("rifle", 0); !errors.Is(err, impl.ErrInvalidAmmo) {
		t.Fatalf("zero rounds error = %v, want ErrInvalidAmmo", err)
	}
	if err := g.Load("rifle", -2); !errors.Is(err, impl.ErrInvalidAmmo) {
		t.Fatalf("negative rounds error = %v, want ErrInvalidAmmo", err)
	}
	mustLoadAmmo(t, g, "rifle", 18)
	if err := g.Load("rifle", 3); !errors.Is(err, impl.ErrReserveLimit) {
		t.Fatalf("per-type over limit error = %v, want ErrReserveLimit", err)
	}
	if got := g.State().Reserve["rifle"]; got != 18 {
		t.Fatalf("reserve after rejected load = %d, want 18", got)
	}
	mustLoadAmmo(t, g, "shotgun", 10)
	if err := g.Load("shotgun", 3); !errors.Is(err, impl.ErrReserveLimit) {
		t.Fatalf("total over limit error = %v, want ErrReserveLimit", err)
	}
	if got := g.State().Reserve["shotgun"]; got != 10 {
		t.Fatalf("shotgun reserve after rejected load = %d, want 10", got)
	}
}

func TestSelectAmmoRequiresEmptyWeapon(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 10)
	mustLoadAmmo(t, g, "shotgun", 5)
	mustSelectAmmo(t, g, "rifle")
	if got := g.State().AmmoType; got != "rifle" {
		t.Fatalf("selected ammo = %q, want rifle", got)
	}
	reloadFully(t, g, "rifle")
	if _, err := g.Fire(1); err != nil {
		t.Fatalf("Fire(1) failed: %v", err)
	}
	if err := g.SelectAmmo("shotgun"); !errors.Is(err, impl.ErrAmmoLocked) {
		t.Fatalf("select with rounds error = %v, want ErrAmmoLocked", err)
	}
	empty := newMagazineGuard(t)
	mustLoadAmmo(t, empty, "rifle", 1)
	if err := empty.SelectAmmo("missing"); !errors.Is(err, impl.ErrNoReserve) {
		t.Fatalf("select without reserve error = %v, want ErrNoReserve", err)
	}
}

func TestFireConsumesChamberThenMagazine(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	reloadFully(t, g, "rifle")
	result, err := g.Fire(3)
	if err != nil {
		t.Fatalf("Fire(3) failed: %v", err)
	}
	if result.Fired != 3 || result.Remaining != 3 || result.Empty {
		t.Fatalf("result = %+v, want 3 fired, 3 remaining, not empty", result)
	}
	state := g.State()
	if state.Chambered != 1 || state.Magazine != 2 || state.ShotsThisTick != 3 {
		t.Fatalf("state = %+v, want chambered 1, magazine 2, shots 3", state)
	}
	if got := g.Stats().Fired; got != 3 {
		t.Fatalf("total fired = %d, want 3", got)
	}
}

func TestFirePartialVolleyEmptiesWeapon(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	reloadFully(t, g, "rifle")
	if _, err := g.Fire(4); err != nil {
		t.Fatalf("first Fire(4) failed: %v", err)
	}
	if _, err := g.Fire(4); !errors.Is(err, impl.ErrFireBudget) {
		t.Fatalf("over-budget error = %v, want ErrFireBudget", err)
	}
	if err := g.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	result, err := g.Fire(4)
	if err != nil {
		t.Fatalf("partial Fire(4) failed: %v", err)
	}
	if result.Fired != 2 || result.Remaining != 0 || !result.Empty {
		t.Fatalf("partial result = %+v, want 2 fired and empty", result)
	}
	if _, err := g.Fire(1); !errors.Is(err, impl.ErrEmpty) {
		t.Fatalf("empty fire error = %v, want ErrEmpty", err)
	}
	if got := g.Stats().DryFires; got != 1 {
		t.Fatalf("dry fires = %d, want 1", got)
	}
}

func TestFireBudgetPerTick(t *testing.T) {
	g, err := impl.NewMagazineCycleGuard(impl.MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       2,
		MaxShotsPerTick:   2,
		MaxReservePerType: 20,
		MaxReserveTotal:   30,
	})
	if err != nil {
		t.Fatalf("NewMagazineCycleGuard failed: %v", err)
	}
	mustLoadAmmo(t, g, "rifle", 20)
	reloadFully(t, g, "rifle")
	if result, err := g.Fire(2); err != nil || result.Fired != 2 {
		t.Fatalf("Fire(2) = %+v, %v; want two fired", result, err)
	}
	if _, err := g.Fire(1); !errors.Is(err, impl.ErrFireBudget) {
		t.Fatalf("over-budget error = %v, want ErrFireBudget", err)
	}
	if got := g.State().ShotsThisTick; got != 2 {
		t.Fatalf("shots this tick = %d, want 2", got)
	}
	if err := g.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if result, err := g.Fire(1); err != nil || result.Fired != 1 {
		t.Fatalf("Fire after advance = %+v, %v; want one fired", result, err)
	}
}

func TestReloadProgressAndCompletion(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	mustSelectAmmo(t, g, "rifle")
	if err := g.BeginReload(); err != nil {
		t.Fatalf("BeginReload failed: %v", err)
	}
	state := g.State()
	if !state.Reloading || state.ReloadRemaining != 3 || state.Magazine != 0 {
		t.Fatalf("state after BeginReload = %+v, want reloading with 3 ticks left", state)
	}
	if err := g.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	state = g.State()
	if !state.Reloading || state.ReloadRemaining != 1 || state.Reserve["rifle"] != 20 {
		t.Fatalf("mid reload state = %+v, want 1 tick left and reserve untouched", state)
	}
	if err := g.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	state = g.State()
	if state.Reloading || state.Magazine != 6 || state.Reserve["rifle"] != 14 {
		t.Fatalf("completed state = %+v, want full magazine and 14 reserve", state)
	}
	if got := g.Stats().Reloads; got != 1 {
		t.Fatalf("reload count = %d, want 1", got)
	}
}

func TestBeginReloadValidatesState(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	reloadFully(t, g, "rifle")
	if err := g.BeginReload(); !errors.Is(err, impl.ErrMagazineFull) {
		t.Fatalf("full magazine error = %v, want ErrMagazineFull", err)
	}
	emptyType := newMagazineGuard(t)
	if err := emptyType.BeginReload(); !errors.Is(err, impl.ErrNoAmmoType) {
		t.Fatalf("no ammo type error = %v, want ErrNoAmmoType", err)
	}
	low := newMagazineGuard(t)
	mustLoadAmmo(t, low, "light", 1)
	reloadFully(t, low, "light")
	if err := low.BeginReload(); !errors.Is(err, impl.ErrNoReserve) {
		t.Fatalf("no reserve error = %v, want ErrNoReserve", err)
	}
}

func TestFireDuringReloadIsRejected(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	mustSelectAmmo(t, g, "rifle")
	if err := g.BeginReload(); err != nil {
		t.Fatalf("BeginReload failed: %v", err)
	}
	if _, err := g.Fire(1); !errors.Is(err, impl.ErrReloading) {
		t.Fatalf("fire during reload error = %v, want ErrReloading", err)
	}
	state := g.State()
	if state.Magazine != 0 || state.Reserve["rifle"] != 20 || state.ShotsThisTick != 0 {
		t.Fatalf("state after rejected fire = %+v, want untouched weapon", state)
	}
}

func TestSelectDuringReloadIsRejected(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	mustLoadAmmo(t, g, "shotgun", 5)
	mustSelectAmmo(t, g, "rifle")
	if err := g.BeginReload(); err != nil {
		t.Fatalf("BeginReload failed: %v", err)
	}
	if err := g.SelectAmmo("shotgun"); !errors.Is(err, impl.ErrReloading) {
		t.Fatalf("select during reload error = %v, want ErrReloading", err)
	}
	if got := g.State().AmmoType; got != "rifle" {
		t.Fatalf("ammo type during reload = %q, want rifle", got)
	}
}

func TestAdvanceRequiresPositiveTicks(t *testing.T) {
	g := newMagazineGuard(t)
	if err := g.Advance(0); !errors.Is(err, impl.ErrTickNotAdvanced) {
		t.Fatalf("zero advance error = %v, want ErrTickNotAdvanced", err)
	}
	if err := g.Advance(-2); !errors.Is(err, impl.ErrTickNotAdvanced) {
		t.Fatalf("negative advance error = %v, want ErrTickNotAdvanced", err)
	}
	if got := g.Tick(); got != 0 {
		t.Fatalf("tick after rejected advances = %d, want 0", got)
	}
	if err := g.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if err := g.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if got := g.Tick(); got != 3 {
		t.Fatalf("tick = %d, want 3", got)
	}
}

func TestConcurrentFireHonoursBudgetAndAmmo(t *testing.T) {
	g, err := impl.NewMagazineCycleGuard(impl.MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       1,
		MaxShotsPerTick:   5,
		MaxReservePerType: 20,
		MaxReserveTotal:   30,
	})
	if err != nil {
		t.Fatalf("NewMagazineCycleGuard failed: %v", err)
	}
	mustLoadAmmo(t, g, "rifle", 20)
	reloadFully(t, g, "rifle")
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	fired := 0
	budgetErr := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.Fire(1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				fired += result.Fired
			case errors.Is(err, impl.ErrFireBudget):
				budgetErr++
			default:
				t.Errorf("concurrent Fire error = %v, want nil or ErrFireBudget", err)
			}
		}()
	}
	wg.Wait()
	if fired != 5 {
		t.Fatalf("total fired = %d, want exactly 5", fired)
	}
	if budgetErr != workers-5 {
		t.Fatalf("budget errors = %d, want %d", budgetErr, workers-5)
	}
	if got := g.Stats().Fired; got != 5 {
		t.Fatalf("stats fired = %d, want 5", got)
	}
}

func TestConcurrentLoadStopsAtReserveLimit(t *testing.T) {
	g, err := impl.NewMagazineCycleGuard(impl.MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       1,
		MaxShotsPerTick:   2,
		MaxReservePerType: 5,
		MaxReserveTotal:   10,
	})
	if err != nil {
		t.Fatalf("NewMagazineCycleGuard failed: %v", err)
	}
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	rejected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := g.Load("rifle", 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrReserveLimit):
				rejected++
			default:
				t.Errorf("concurrent Load error = %v, want nil or ErrReserveLimit", err)
			}
		}()
	}
	wg.Wait()
	if accepted != 5 {
		t.Fatalf("accepted loads = %d, want exactly 5", accepted)
	}
	if rejected != workers-5 {
		t.Fatalf("rejected loads = %d, want %d", rejected, workers-5)
	}
	if got := g.State().Reserve["rifle"]; got != 5 {
		t.Fatalf("reserve = %d, want 5", got)
	}
}

func TestSnapshotRestoreContinuesReload(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 20)
	mustSelectAmmo(t, g, "rifle")
	if err := g.BeginReload(); err != nil {
		t.Fatalf("BeginReload failed: %v", err)
	}
	if err := g.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMagazineGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.State()
	if !state.Reloading || state.ReloadRemaining != 2 || state.Reserve["rifle"] != 20 || state.Tick != 1 {
		t.Fatalf("restored state = %+v, want reloading with 2 ticks left at tick 1", state)
	}
	if err := restored.Advance(2); err != nil {
		t.Fatalf("restored Advance(2) failed: %v", err)
	}
	state = restored.State()
	if state.Reloading || state.Magazine != 6 || state.Reserve["rifle"] != 14 {
		t.Fatalf("restored completion state = %+v, want full magazine and 14 reserve", state)
	}
	original := g.State()
	if !original.Reloading || original.Magazine != 0 || original.Reserve["rifle"] != 20 {
		t.Fatalf("original state after restored run = %+v, want independent reload", original)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newMagazineGuard(t)
	mustLoadAmmo(t, g, "rifle", 10)
	mustSelectAmmo(t, g, "rifle")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	state := g.State()
	if state.AmmoType != "rifle" || state.Reserve["rifle"] != 10 || state.Magazine != 0 {
		t.Fatalf("state after bad restore = %+v, want loaded rifle reserve kept", state)
	}
}
