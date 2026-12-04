package task

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

// companionCfg returns the standard training-range configuration used by the
// behaviour tests below.
func companionCfg() MagazineConfig {
	return MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       3,
		MaxShotsPerTick:   4,
		MaxReservePerType: 20,
		MaxReserveTotal:   30,
	}
}

func companionNew(t *testing.T, cfg MagazineConfig) *MagazineCycleGuard {
	t.Helper()
	guard, err := NewMagazineCycleGuard(cfg)
	if err != nil {
		t.Fatalf("NewMagazineCycleGuard(%+v) error = %v", cfg, err)
	}
	return guard
}

func companionLoad(t *testing.T, guard *MagazineCycleGuard, ammoType string, rounds int) {
	t.Helper()
	if err := guard.Load(ammoType, rounds); err != nil {
		t.Fatalf("Load(%q, %d) error = %v", ammoType, rounds, err)
	}
}

func companionSelect(t *testing.T, guard *MagazineCycleGuard, ammoType string) {
	t.Helper()
	if err := guard.SelectAmmo(ammoType); err != nil {
		t.Fatalf("SelectAmmo(%q) error = %v", ammoType, err)
	}
}

// companionReload drives a full BeginReload + Advance(ticks) cycle.
func companionReload(t *testing.T, guard *MagazineCycleGuard, ticks int) {
	t.Helper()
	if err := guard.BeginReload(); err != nil {
		t.Fatalf("BeginReload error = %v", err)
	}
	if err := guard.Advance(ticks); err != nil {
		t.Fatalf("Advance(%d) error = %v", ticks, err)
	}
}

// companionConservation asserts the no-drift identity:
// reserve rounds + chambered + magazine == cumulative Loaded - cumulative Fired.
// Reload transfers and chamber cycling move rounds inside that total, while
// Advance never touches ammunition.
func companionConservation(t *testing.T, guard *MagazineCycleGuard) {
	t.Helper()
	state := guard.State()
	stats := guard.Stats()
	reserveTotal := 0
	for _, count := range state.Reserve {
		reserveTotal += count
	}
	weaponTotal := state.Chambered + state.Magazine
	want := stats.Loaded - stats.Fired
	if got := reserveTotal + weaponTotal; got != want {
		t.Fatalf("ammo total drifted: reserve=%d weapon=%d sum=%d but Loaded=%d Fired=%d (want %d); state=%+v stats=%+v",
			reserveTotal, weaponTotal, got, stats.Loaded, stats.Fired, want, state, stats)
	}
	cfg := guard.Config()
	if state.Chambered < 0 || state.Chambered > 1 {
		t.Fatalf("chambered out of range: %d", state.Chambered)
	}
	if state.Magazine < 0 || state.Magazine > cfg.MagazineSize {
		t.Fatalf("magazine out of range: %d for size %d", state.Magazine, cfg.MagazineSize)
	}
	if state.ShotsThisTick < 0 || state.ShotsThisTick > cfg.MaxShotsPerTick {
		t.Fatalf("shotsThisTick out of range: %d for cap %d", state.ShotsThisTick, cfg.MaxShotsPerTick)
	}
}

func TestCompanionConfigValidation(t *testing.T) {
	invalid := []MagazineConfig{
		{MagazineSize: 0, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 0, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 0, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 0, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 0},
		{MagazineSize: -2, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1},
		{MagazineSize: 1, ReloadTicks: -7, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1},
	}
	for i, cfg := range invalid {
		guard, err := NewMagazineCycleGuard(cfg)
		if guard != nil || !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("invalid config %d: guard=%v err=%v, want nil guard and ErrInvalidConfig", i, guard, err)
		}
	}
	cfg := MagazineConfig{MagazineSize: 1, ReloadTicks: 1, MaxShotsPerTick: 1, MaxReservePerType: 1, MaxReserveTotal: 1}
	guard := companionNew(t, cfg)
	if got := guard.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if guard.Tick() != 0 {
		t.Fatalf("initial Tick() = %d, want 0", guard.Tick())
	}
}

func TestCompanionLoadValidatesAndRejectsOverCapAtomically(t *testing.T) {
	cfg := MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       2,
		MaxShotsPerTick:   4,
		MaxReservePerType: 10,
		MaxReserveTotal:   12,
	}
	guard := companionNew(t, cfg)

	if err := guard.Load("", 1); !errors.Is(err, ErrInvalidAmmo) {
		t.Fatalf("Load empty type err=%v, want ErrInvalidAmmo", err)
	}
	if err := guard.Load("rifle", 0); !errors.Is(err, ErrInvalidAmmo) {
		t.Fatalf("Load zero rounds err=%v, want ErrInvalidAmmo", err)
	}
	if err := guard.Load("rifle", -4); !errors.Is(err, ErrInvalidAmmo) {
		t.Fatalf("Load negative rounds err=%v, want ErrInvalidAmmo", err)
	}
	if guard.Stats().Loaded != 0 {
		t.Fatalf("invalid Load mutated Loaded counter to %d", guard.Stats().Loaded)
	}

	companionLoad(t, guard, "rifle", 9)
	// Per-type room is 1 while total room is 3: the smaller room governs.
	// A 5-round request must be rejected as a whole, never topped up by 1.
	if err := guard.Load("rifle", 5); !errors.Is(err, ErrReserveLimit) {
		t.Fatalf("Load over combined room err=%v, want ErrReserveLimit", err)
	}
	if got := guard.State().Reserve["rifle"]; got != 9 {
		t.Fatalf("rifle reserve after rejected load = %d, want 9 (partial write)", got)
	}

	companionLoad(t, guard, "rifle", 1)
	if got := guard.State().Reserve["rifle"]; got != 10 {
		t.Fatalf("rifle reserve = %d, want 10", got)
	}
	if err := guard.Load("rifle", 1); !errors.Is(err, ErrReserveLimit) {
		t.Fatalf("per-type cap breach err=%v, want ErrReserveLimit", err)
	}

	// Total cap is now the binding constraint (10/12 used).
	companionLoad(t, guard, "shotgun", 2)
	if got := guard.State().Reserve["shotgun"]; got != 2 {
		t.Fatalf("shotgun reserve = %d, want 2", got)
	}
	if err := guard.Load("shotgun", 1); !errors.Is(err, ErrReserveLimit) {
		t.Fatalf("total cap breach (same type) err=%v, want ErrReserveLimit", err)
	}
	if err := guard.Load("newtype", 1); !errors.Is(err, ErrReserveLimit) {
		t.Fatalf("total cap breach (new type) err=%v, want ErrReserveLimit", err)
	}
	state := guard.State()
	if state.Reserve["shotgun"] != 2 {
		t.Fatalf("shotgun reserve changed after rejection: %d", state.Reserve["shotgun"])
	}
	if _, exists := state.Reserve["newtype"]; exists {
		t.Fatal("rejected Load created a reserve entry for newtype")
	}
	if guard.Stats().Loaded != 12 {
		t.Fatalf("Loaded = %d, want 12", guard.Stats().Loaded)
	}
	companionConservation(t, guard)
}

func TestCompanionSelectAmmoLockAndReserve(t *testing.T) {
	guard := companionNew(t, companionCfg())
	companionLoad(t, guard, "rifle", 10)
	companionLoad(t, guard, "shotgun", 5)
	companionSelect(t, guard, "rifle")
	if got := guard.State().AmmoType; got != "rifle" {
		t.Fatalf("AmmoType = %q, want rifle", got)
	}

	empty := companionNew(t, companionCfg())
	companionLoad(t, empty, "rifle", 1)
	if err := empty.SelectAmmo("missing"); !errors.Is(err, ErrNoReserve) {
		t.Fatalf("select missing type err=%v, want ErrNoReserve", err)
	}
	if got := empty.State().AmmoType; got != "" {
		t.Fatalf("AmmoType after failed select = %q, want empty", got)
	}

	companionReload(t, guard, 3)
	if _, err := guard.Fire(1); err != nil {
		t.Fatalf("Fire(1) after reload: %v", err)
	}
	if err := guard.SelectAmmo("shotgun"); !errors.Is(err, ErrAmmoLocked) {
		t.Fatalf("select with rounds present err=%v, want ErrAmmoLocked", err)
	}
	if got := guard.State().AmmoType; got != "rifle" {
		t.Fatalf("AmmoType changed to %q after locked select", got)
	}

	reloading := companionNew(t, companionCfg())
	companionLoad(t, reloading, "rifle", 20)
	companionLoad(t, reloading, "shotgun", 5)
	companionSelect(t, reloading, "rifle")
	if err := reloading.BeginReload(); err != nil {
		t.Fatalf("BeginReload: %v", err)
	}
	if err := reloading.SelectAmmo("shotgun"); !errors.Is(err, ErrReloading) {
		t.Fatalf("select during reload err=%v, want ErrReloading", err)
	}
	if got := reloading.State().AmmoType; got != "rifle" {
		t.Fatalf("AmmoType during reload = %q, want rifle", got)
	}
}

func TestCompanionReloadDeductsReserveOnlyAtCompletion(t *testing.T) {
	guard := companionNew(t, companionCfg())
	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")

	if err := guard.BeginReload(); err != nil {
		t.Fatalf("BeginReload: %v", err)
	}
	state := guard.State()
	if !state.Reloading || state.ReloadRemaining != 3 || state.Magazine != 0 ||
		state.Chambered != 0 || state.Reserve["rifle"] != 20 {
		t.Fatalf("state immediately after BeginReload = %+v", state)
	}
	if guard.Stats().Reloads != 0 {
		t.Fatalf("Reloads after Begin = %d, want 0", guard.Stats().Reloads)
	}

	checkMid := func(advance, wantRemaining, wantTick int64) {
		t.Helper()
		if err := guard.Advance(int(advance)); err != nil {
			t.Fatalf("Advance(%d): %v", advance, err)
		}
		state := guard.State()
		if state.Reloading != true || state.ReloadRemaining != int(wantRemaining) ||
			state.Tick != wantTick || state.Magazine != 0 || state.Reserve["rifle"] != 20 {
			t.Fatalf("mid-reload after Advance(%d) = %+v, want reloading rem=%d tick=%d mag0 reserve20",
				advance, state, wantRemaining, wantTick)
		}
	}
	checkMid(1, 2, 1)
	checkMid(1, 1, 2)

	if err := guard.Advance(1); err != nil {
		t.Fatalf("final Advance(1): %v", err)
	}
	state = guard.State()
	if state.Reloading || state.ReloadRemaining != 0 || state.Magazine != 6 ||
		state.Reserve["rifle"] != 14 || state.Tick != 3 {
		t.Fatalf("completed state = %+v, want not-reloading mag6 reserve14 tick3", state)
	}
	if guard.Stats().Reloads != 1 {
		t.Fatalf("Reloads = %d, want 1", guard.Stats().Reloads)
	}
	companionConservation(t, guard)
}

func TestCompanionAdvanceMultipleTicksSettlesAtMostOneReload(t *testing.T) {
	cfg := companionCfg()
	cfg.ReloadTicks = 2
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")
	if err := guard.BeginReload(); err != nil {
		t.Fatalf("BeginReload: %v", err)
	}
	if err := guard.Advance(7); err != nil {
		t.Fatalf("Advance(7): %v", err)
	}
	state := guard.State()
	if state.Tick != 7 || state.Reloading || state.ReloadRemaining != 0 ||
		state.Magazine != 6 || state.Reserve["rifle"] != 14 {
		t.Fatalf("state after big advance = %+v", state)
	}
	if guard.Stats().Reloads != 1 {
		t.Fatalf("Reloads = %d, want exactly 1", guard.Stats().Reloads)
	}
	if err := guard.BeginReload(); !errors.Is(err, ErrMagazineFull) {
		t.Fatalf("BeginReload on full magazine err=%v, want ErrMagazineFull", err)
	}
}

func TestCompanionReloadFillsOnlyAvailableReserve(t *testing.T) {
	cfg := companionCfg()
	cfg.ReloadTicks = 1
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "light", 2)
	companionSelect(t, guard, "light")
	companionReload(t, guard, 1)

	state := guard.State()
	if state.Reloading || state.Magazine != 2 || state.Reserve["light"] != 0 {
		t.Fatalf("partial completion state = %+v, want mag2 reserve0", state)
	}
	if err := guard.BeginReload(); !errors.Is(err, ErrNoReserve) {
		t.Fatalf("second BeginReload err=%v, want ErrNoReserve", err)
	}
	companionConservation(t, guard)
}

func TestCompanionFireChamberCycleAndEmptyAccounting(t *testing.T) {
	cfg := companionCfg()
	cfg.MaxShotsPerTick = 10
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 3)

	first, err := guard.Fire(1)
	if err != nil {
		t.Fatalf("Fire(1): %v", err)
	}
	if first.Fired != 1 || first.Remaining != 5 || first.Empty || first.Tick != 3 {
		t.Fatalf("Fire(1) result = %+v, want fired1 remaining5 tick3", first)
	}
	state := guard.State()
	if state.Chambered != 1 || state.Magazine != 4 || state.ShotsThisTick != 1 {
		t.Fatalf("after Fire(1) state = %+v, want chamber1 mag4 shots1", state)
	}

	second, err := guard.Fire(2)
	if err != nil {
		t.Fatalf("Fire(2): %v", err)
	}
	if second.Fired != 2 || second.Remaining != 3 || second.Empty {
		t.Fatalf("Fire(2) result = %+v, want fired2 remaining3", second)
	}
	state = guard.State()
	if state.Chambered != 1 || state.Magazine != 2 || state.ShotsThisTick != 3 {
		t.Fatalf("after Fire(2) state = %+v, want chamber1 mag2 shots3", state)
	}

	last, err := guard.Fire(3)
	if err != nil {
		t.Fatalf("Fire(3) emptying volley: %v", err)
	}
	if last.Fired != 3 || last.Remaining != 0 || !last.Empty {
		t.Fatalf("emptying Fire(3) = %+v, want fired3 remaining0 empty", last)
	}
	state = guard.State()
	if state.Chambered != 0 || state.Magazine != 0 || state.ShotsThisTick != 6 {
		t.Fatalf("after empty volley state = %+v, want all zero shots6", state)
	}

	if _, err := guard.Fire(1); !errors.Is(err, ErrEmpty) {
		t.Fatalf("dry Fire(1) err = %v, want ErrEmpty", err)
	}
	if got := guard.Stats().DryFires; got != 1 {
		t.Fatalf("DryFires = %d, want 1", got)
	}
	if got := guard.State().ShotsThisTick; got != 6 {
		t.Fatalf("dry fire consumed budget: ShotsThisTick = %d, want 6", got)
	}
	if got := guard.Stats().Fired; got != 6 {
		t.Fatalf("Stats.Fired = %d, want 6", got)
	}
	companionConservation(t, guard)
}

func TestCompanionEmptyVolleyDoesNotSwallowTickBudget(t *testing.T) {
	guard := companionNew(t, companionCfg())
	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 3)

	if _, err := guard.Fire(4); err != nil {
		t.Fatalf("first Fire(4): %v", err)
	}
	if got := guard.State().ShotsThisTick; got != 4 {
		t.Fatalf("ShotsThisTick = %d, want 4", got)
	}
	if _, err := guard.Fire(1); !errors.Is(err, ErrFireBudget) {
		t.Fatalf("over-budget Fire(1) err = %v, want ErrFireBudget", err)
	}
	if got := guard.State().ShotsThisTick; got != 4 {
		t.Fatalf("budget rejection changed ShotsThisTick to %d", got)
	}

	if err := guard.Advance(1); err != nil {
		t.Fatalf("Advance(1): %v", err)
	}
	// Only two rounds remain; the oversized request fires all of them.
	result, err := guard.Fire(4)
	if err != nil {
		t.Fatalf("partial Fire(4): %v", err)
	}
	if result.Fired != 2 || result.Remaining != 0 || !result.Empty {
		t.Fatalf("partial volley result = %+v, want fired2 remaining0 empty", result)
	}
	if got := guard.State().ShotsThisTick; got != 2 {
		t.Fatalf("ShotsThisTick after partial volley = %d, want only actual fired 2", got)
	}
	if _, err := guard.Fire(1); !errors.Is(err, ErrEmpty) {
		t.Fatalf("post-empty Fire(1) err = %v, want ErrEmpty", err)
	}
	if got := guard.State().ShotsThisTick; got != 2 {
		t.Fatalf("dry fire swallowed budget: ShotsThisTick = %d, want 2", got)
	}
	if got := guard.Stats().DryFires; got != 1 {
		t.Fatalf("DryFires = %d, want 1", got)
	}
}

func TestCompanionBudgetRejectsOversizeRequestWithoutPartialFire(t *testing.T) {
	cfg := companionCfg()
	cfg.MaxShotsPerTick = 3
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 3)

	before := guard.State()
	if _, err := guard.Fire(4); !errors.Is(err, ErrFireBudget) {
		t.Fatalf("Fire(4) err = %v, want ErrFireBudget", err)
	}
	after := guard.State()
	if after.ShotsThisTick != 0 || after.Chambered != before.Chambered || after.Magazine != before.Magazine {
		t.Fatalf("rejected over-budget fire mutated state: before=%+v after=%+v", before, after)
	}
	if guard.Stats().Fired != 0 {
		t.Fatalf("Stats.Fired = %d after rejected fire, want 0", guard.Stats().Fired)
	}

	result, err := guard.Fire(3)
	if err != nil || result.Fired != 3 {
		t.Fatalf("Fire(3) = %+v, err=%v; want 3 fired", result, err)
	}
	if got := guard.State().ShotsThisTick; got != 3 {
		t.Fatalf("ShotsThisTick = %d, want 3", got)
	}
	if _, err := guard.Fire(1); !errors.Is(err, ErrFireBudget) {
		t.Fatalf("second over-budget fire err = %v, want ErrFireBudget", err)
	}
	if err := guard.Advance(1); err != nil {
		t.Fatalf("Advance(1): %v", err)
	}
	if got := guard.State().ShotsThisTick; got != 0 {
		t.Fatalf("ShotsThisTick after advance = %d, want 0", got)
	}
	if result, err := guard.Fire(1); err != nil || result.Fired != 1 {
		t.Fatalf("Fire(1) after advance = %+v err=%v; want one fired", result, err)
	}
}

func TestCompanionAdvanceIsStrictAndPreservesAmmunition(t *testing.T) {
	guard := companionNew(t, companionCfg())
	if err := guard.Advance(0); !errors.Is(err, ErrTickNotAdvanced) {
		t.Fatalf("Advance(0) err = %v, want ErrTickNotAdvanced", err)
	}
	if err := guard.Advance(-1); !errors.Is(err, ErrTickNotAdvanced) {
		t.Fatalf("Advance(-1) err = %v, want ErrTickNotAdvanced", err)
	}
	if guard.Tick() != 0 {
		t.Fatalf("Tick after rejected advances = %d, want 0", guard.Tick())
	}

	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 3)
	if _, err := guard.Fire(2); err != nil {
		t.Fatalf("Fire(2): %v", err)
	}
	before := guard.State()
	if err := guard.Advance(5); err != nil {
		t.Fatalf("Advance(5): %v", err)
	}
	after := guard.State()
	if after.Tick != 8 || after.ShotsThisTick != 0 {
		t.Fatalf("post-advance tick=%d shots=%d, want tick 8 and shots 0", after.Tick, after.ShotsThisTick)
	}
	if after.Chambered != before.Chambered || after.Magazine != before.Magazine ||
		after.Reserve["rifle"] != before.Reserve["rifle"] || after.AmmoType != before.AmmoType {
		t.Fatalf("Advance changed ammunition/type: before=%+v after=%+v", before, after)
	}
	companionConservation(t, guard)
}

func TestCompanionBeginReloadValidationMatrix(t *testing.T) {
	full := companionNew(t, companionCfg())
	companionLoad(t, full, "rifle", 20)
	companionSelect(t, full, "rifle")
	companionReload(t, full, 3)
	if err := full.BeginReload(); !errors.Is(err, ErrMagazineFull) {
		t.Fatalf("full magazine BeginReload err=%v, want ErrMagazineFull", err)
	}

	noType := companionNew(t, companionCfg())
	if err := noType.BeginReload(); !errors.Is(err, ErrNoAmmoType) {
		t.Fatalf("no ammo type BeginReload err=%v, want ErrNoAmmoType", err)
	}

	noReserve := companionNew(t, companionCfg())
	companionLoad(t, noReserve, "light", 1)
	companionSelect(t, noReserve, "light")
	companionReload(t, noReserve, 3)
	if err := noReserve.BeginReload(); !errors.Is(err, ErrNoReserve) {
		t.Fatalf("empty reserve BeginReload err=%v, want ErrNoReserve", err)
	}

	reloading := companionNew(t, companionCfg())
	companionLoad(t, reloading, "rifle", 20)
	companionLoad(t, reloading, "shotgun", 5)
	companionSelect(t, reloading, "rifle")
	if err := reloading.BeginReload(); err != nil {
		t.Fatalf("first BeginReload: %v", err)
	}
	if err := reloading.BeginReload(); !errors.Is(err, ErrReloading) {
		t.Fatalf("double BeginReload err=%v, want ErrReloading", err)
	}
	if _, err := reloading.Fire(1); !errors.Is(err, ErrReloading) {
		t.Fatalf("Fire during reload err=%v, want ErrReloading", err)
	}
	if err := reloading.SelectAmmo("shotgun"); !errors.Is(err, ErrReloading) {
		t.Fatalf("Select during reload err=%v, want ErrReloading", err)
	}
	state := reloading.State()
	if !state.Reloading || state.ReloadRemaining != 3 || state.Magazine != 0 ||
		state.Reserve["rifle"] != 20 || state.ShotsThisTick != 0 || state.AmmoType != "rifle" {
		t.Fatalf("reload-in-progress state mutated by rejected calls: %+v", state)
	}
	stats := reloading.Stats()
	if stats.Fired != 0 || stats.Reloads != 0 || stats.DryFires != 0 {
		t.Fatalf("counters mutated during reload: %+v", stats)
	}
}

func TestCompanionSnapshotRestorePreservesBudgetAndReload(t *testing.T) {
	cfg := companionCfg()
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "rifle", 20)
	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 3)
	if _, err := guard.Fire(2); err != nil {
		t.Fatalf("Fire(2): %v", err)
	}
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("snapshot is not JSON: %v", err)
	}
	for _, key := range []string{
		"version", "tick", "chambered", "magazine", "ammoType", "reloading",
		"reloadRemaining", "reserve", "shotsThisTick", "loaded", "fired", "reloads", "dryFires",
	} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("snapshot missing required key %q", key)
		}
	}

	restored := companionNew(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	state := restored.State()
	if state.Tick != 3 || state.ShotsThisTick != 2 || state.Chambered != 1 || state.Magazine != 3 ||
		state.AmmoType != "rifle" || state.Reserve["rifle"] != 14 {
		t.Fatalf("restored state = %+v", state)
	}
	if stats := restored.Stats(); stats.Fired != 2 || stats.Loaded != 20 || stats.Reloads != 1 {
		t.Fatalf("restored stats = %+v", stats)
	}
	// The per-tick budget must survive restore: 2 of 4 already used.
	if _, err := restored.Fire(3); !errors.Is(err, ErrFireBudget) {
		t.Fatalf("Fire(3) after restore err=%v, want ErrFireBudget (budget was reset)", err)
	}
	if got := restored.State().ShotsThisTick; got != 2 {
		t.Fatalf("rejected post-restore fire changed ShotsThisTick to %d", got)
	}
	if result, err := restored.Fire(2); err != nil || result.Fired != 2 {
		t.Fatalf("Fire(2) after restore = %+v err=%v; want two fired within remaining budget", result, err)
	}
	if got := restored.State().ShotsThisTick; got != 4 {
		t.Fatalf("ShotsThisTick after restored firing = %d, want 4", got)
	}

	// Reload remaining ticks continue after restore and settle once.
	mid := companionNew(t, cfg)
	companionLoad(t, mid, "rifle", 20)
	companionSelect(t, mid, "rifle")
	if err := mid.BeginReload(); err != nil {
		t.Fatalf("BeginReload: %v", err)
	}
	if err := mid.Advance(1); err != nil {
		t.Fatalf("Advance(1): %v", err)
	}
	midData, err := mid.Snapshot()
	if err != nil {
		t.Fatalf("mid Snapshot: %v", err)
	}
	restoredReload := companionNew(t, cfg)
	if err := restoredReload.Restore(midData); err != nil {
		t.Fatalf("Restore mid-reload: %v", err)
	}
	if err := restoredReload.Advance(2); err != nil {
		t.Fatalf("restored Advance(2): %v", err)
	}
	state = restoredReload.State()
	if state.Reloading || state.Magazine != 6 || state.Reserve["rifle"] != 14 || state.Tick != 3 {
		t.Fatalf("restored reload completion = %+v", state)
	}
	companionConservation(t, restoredReload)

	// Malformed snapshots are rejected and leave the live state untouched.
	populated := companionNew(t, cfg)
	companionLoad(t, populated, "rifle", 10)
	companionSelect(t, populated, "rifle")
	badPayloads := [][]byte{
		nil,
		{},
		[]byte(""),
		[]byte("not-a-snapshot"),
		[]byte("null"),
		[]byte(`{"version":99}`),
		[]byte(`{"version":1,"tick":-1}`),
		[]byte(`{"version":1,"chambered":5}`),
		[]byte(`{"version":1,"magazine":99}`),
		[]byte(`{"version":1,"shotsThisTick":99}`),
		[]byte(`{"version":1,"reloadRemaining":2,"reloading":false}`),
		[]byte(`{"version":1,"reserve":{"":3}}`),
		[]byte(`{"version":1,"reserve":{"rifle":99}}`),
	}
	for i, payload := range badPayloads {
		if err := populated.Restore(payload); !errors.Is(err, ErrBadSnapshot) {
			t.Fatalf("bad payload %d (%q) err = %v, want ErrBadSnapshot", i, payload, err)
		}
	}
	state = populated.State()
	if state.AmmoType != "rifle" || state.Reserve["rifle"] != 10 || state.Magazine != 0 || state.Tick != 0 {
		t.Fatalf("state changed after rejected restores: %+v", state)
	}
}

func TestCompanionSnapshotRoundTripFreshAndStateCopy(t *testing.T) {
	guard := companionNew(t, companionCfg())
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot fresh: %v", err)
	}
	restored := companionNew(t, companionCfg())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore fresh snapshot: %v", err)
	}
	state := restored.State()
	if state.Tick != 0 || state.AmmoType != "" || len(state.Reserve) != 0 || state.ShotsThisTick != 0 {
		t.Fatalf("fresh round-trip state = %+v", state)
	}

	withAmmo := companionNew(t, companionCfg())
	companionLoad(t, withAmmo, "rifle", 5)
	copyState := withAmmo.State()
	copyState.Reserve["rifle"] = 999
	copyState.Reserve["hack"] = 1
	if got := withAmmo.State().Reserve["rifle"]; got != 5 {
		t.Fatalf("State reserve aliases internal map: rifle = %d, want 5", got)
	}
	if _, exists := withAmmo.State().Reserve["hack"]; exists {
		t.Fatal("mutating State().Reserve leaked into guard")
	}
}

func TestCompanionTotalAmmoNeverDriftsAcrossLifecycle(t *testing.T) {
	cfg := MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       2,
		MaxShotsPerTick:   3,
		MaxReservePerType: 20,
		MaxReserveTotal:   50,
	}
	guard := companionNew(t, cfg)

	companionLoad(t, guard, "rifle", 20)
	companionLoad(t, guard, "shotgun", 10)
	companionConservation(t, guard)

	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 2)
	companionConservation(t, guard)

	if result, err := guard.Fire(3); err != nil || result.Fired != 3 {
		t.Fatalf("Fire(3) = %+v, err=%v; want 3 fired", result, err)
	}
	companionConservation(t, guard)

	if err := guard.Advance(1); err != nil {
		t.Fatalf("Advance(1): %v", err)
	}
	companionConservation(t, guard)

	if result, err := guard.Fire(2); err != nil || result.Fired != 2 {
		t.Fatalf("Fire(2) = %+v, err=%v; want 2 fired", result, err)
	}
	state := guard.State()
	if state.Chambered != 1 || state.Magazine != 0 {
		t.Fatalf("after Fire(2) state = %+v, want chambered 1 magazine 0", state)
	}
	companionConservation(t, guard)

	if err := guard.BeginReload(); err != nil {
		t.Fatalf("BeginReload after partial magazine: %v", err)
	}
	if err := guard.Advance(2); err != nil {
		t.Fatalf("Advance(2) completing second reload: %v", err)
	}
	state = guard.State()
	if state.Magazine != 6 || state.Chambered != 1 ||
		state.Reserve["rifle"] != 8 || state.Reserve["shotgun"] != 10 {
		t.Fatalf("second reload state = %+v", state)
	}
	companionConservation(t, guard)

	if result, err := guard.Fire(1); err != nil || result.Fired != 1 {
		t.Fatalf("Fire(1) = %+v, err=%v; want 1 fired", result, err)
	}
	state = guard.State()
	if state.Chambered != 1 || state.Magazine != 5 {
		t.Fatalf("post-cycle state = %+v, want chambered 1 magazine 5", state)
	}
	companionConservation(t, guard)

	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := companionNew(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	companionConservation(t, restored)
	if got := restored.Stats().Fired; got != 6 {
		t.Fatalf("restored Fired = %d, want 6", got)
	}
}

func TestCompanionConcurrentFireNeverExceedsTickBudget(t *testing.T) {
	cfg := MagazineConfig{
		MagazineSize:      60,
		ReloadTicks:       1,
		MaxShotsPerTick:   7,
		MaxReservePerType: 100,
		MaxReserveTotal:   200,
	}
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "rifle", 100)
	companionSelect(t, guard, "rifle")
	companionReload(t, guard, 1)

	const workers = 40
	var wg sync.WaitGroup
	var reportMu sync.Mutex
	fired := 0
	budgetErrors := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			shots := 1
			if worker%3 == 0 {
				shots = 2
			}
			result, err := guard.Fire(shots)
			reportMu.Lock()
			defer reportMu.Unlock()
			switch {
			case err == nil:
				fired += result.Fired
			case errors.Is(err, ErrFireBudget):
				budgetErrors++
			default:
				t.Errorf("concurrent Fire(%d) unexpected error = %v", shots, err)
			}
		}(i)
	}
	wg.Wait()

	if fired != cfg.MaxShotsPerTick {
		t.Fatalf("concurrent total fired = %d, want exactly budget %d", fired, cfg.MaxShotsPerTick)
	}
	if got := guard.Stats().Fired; got != cfg.MaxShotsPerTick {
		t.Fatalf("Stats.Fired = %d, want %d", got, cfg.MaxShotsPerTick)
	}
	if got := guard.State().ShotsThisTick; got != cfg.MaxShotsPerTick {
		t.Fatalf("ShotsThisTick = %d, want %d", got, cfg.MaxShotsPerTick)
	}
	if budgetErrors == 0 {
		t.Fatal("expected some workers to receive ErrFireBudget")
	}
	companionConservation(t, guard)
}

func TestCompanionConcurrentLoadStopsAtTotalLimit(t *testing.T) {
	cfg := MagazineConfig{
		MagazineSize:      6,
		ReloadTicks:       1,
		MaxShotsPerTick:   2,
		MaxReservePerType: 8,
		MaxReserveTotal:   12,
	}
	guard := companionNew(t, cfg)

	const workers = 30
	var wg sync.WaitGroup
	var reportMu sync.Mutex
	acceptedRifle := 0
	acceptedShotgun := 0
	rejected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			ammoType := "rifle"
			if worker%2 == 0 {
				ammoType = "shotgun"
			}
			err := guard.Load(ammoType, 1)
			reportMu.Lock()
			defer reportMu.Unlock()
			switch {
			case err == nil && ammoType == "rifle":
				acceptedRifle++
			case err == nil && ammoType == "shotgun":
				acceptedShotgun++
			case errors.Is(err, ErrReserveLimit):
				rejected++
			default:
				t.Errorf("concurrent Load(%s) unexpected error = %v", ammoType, err)
			}
		}(i)
	}
	wg.Wait()

	state := guard.State()
	total := state.Reserve["rifle"] + state.Reserve["shotgun"]
	if total != cfg.MaxReserveTotal {
		t.Fatalf("concurrent reserve total = %d, want cap %d (rifle=%d shotgun=%d accepted r=%d s=%d rejected=%d)",
			total, cfg.MaxReserveTotal, state.Reserve["rifle"], state.Reserve["shotgun"],
			acceptedRifle, acceptedShotgun, rejected)
	}
	if state.Reserve["rifle"] > cfg.MaxReservePerType || state.Reserve["shotgun"] > cfg.MaxReservePerType {
		t.Fatalf("per-type cap violated: %+v", state.Reserve)
	}
	if acceptedRifle+acceptedShotgun != cfg.MaxReserveTotal {
		t.Fatalf("accepted loads = %d, want %d", acceptedRifle+acceptedShotgun, cfg.MaxReserveTotal)
	}
	if rejected != workers-cfg.MaxReserveTotal {
		t.Fatalf("rejected loads = %d, want %d", rejected, workers-cfg.MaxReserveTotal)
	}
	companionConservation(t, guard)
}

func TestCompanionMixedConcurrentOperationsKeepInvariants(t *testing.T) {
	cfg := MagazineConfig{
		MagazineSize:      5,
		ReloadTicks:       2,
		MaxShotsPerTick:   3,
		MaxReservePerType: 12,
		MaxReserveTotal:   20,
	}
	guard := companionNew(t, cfg)
	companionLoad(t, guard, "rifle", 12)
	companionLoad(t, guard, "shotgun", 8)
	companionSelect(t, guard, "rifle")

	const workers = 12
	const iterations = 80
	var wg sync.WaitGroup

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			seed := uint64(workerID*1009 + 17)
			nextRandom := func() int {
				seed = seed*6364136223846793005 + 1442695040888963407
				return int(seed>>33) % 100
			}
			for i := 0; i < iterations; i++ {
				switch nextRandom() % 7 {
				case 0, 1:
					_ = guard.Load("rifle", 1)
				case 2:
					_ = guard.Load("shotgun", 1)
				case 3:
					_, _ = guard.Fire(1 + nextRandom()%2)
				case 4:
					_ = guard.BeginReload()
				case 5:
					_ = guard.Advance(1 + nextRandom()%3)
				case 6:
					_ = guard.SelectAmmo("rifle")
				}
			}
		}(worker)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			if _, err := guard.Snapshot(); err != nil {
				t.Errorf("concurrent Snapshot error = %v", err)
			}
		}
	}()

	wg.Wait()
	companionConservation(t, guard)
	state := guard.State()
	if state.Tick <= 0 {
		t.Fatalf("Tick after mixed stress = %d, want strictly advanced", state.Tick)
	}
}
