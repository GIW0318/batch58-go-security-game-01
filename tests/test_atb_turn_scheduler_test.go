package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-06"
)

func defaultAtbConfig() impl.AtbConfig {
	return impl.AtbConfig{Threshold: 1000, GaugeCap: 4000, MaxTicksPerAdvance: 50}
}

func newScheduler(t *testing.T, cfg impl.AtbConfig) *impl.AtbTurnScheduler {
	t.Helper()
	s, err := impl.NewAtbTurnScheduler(cfg)
	if err != nil {
		t.Fatalf("NewAtbTurnScheduler(%+v) failed: %v", cfg, err)
	}
	return s
}

func mustAdd(t *testing.T, s *impl.AtbTurnScheduler, id string, speed int) {
	t.Helper()
	if err := s.Add(id, speed); err != nil {
		t.Fatalf("Add(%q, %d) failed: %v", id, speed, err)
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.AtbConfig{
		{Threshold: 0, GaugeCap: 1000, MaxTicksPerAdvance: 5},
		{Threshold: 1000, GaugeCap: 500, MaxTicksPerAdvance: 5},
		{Threshold: 1000, GaugeCap: 2000, MaxTicksPerAdvance: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewAtbTurnScheduler(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewAtbTurnScheduler(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestAddRejectsInvalidAndDuplicate(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	if err := s.Add(" ", 100); !errors.Is(err, impl.ErrInvalidCombatant) {
		t.Fatalf("blank id error = %v, want ErrInvalidCombatant", err)
	}
	if err := s.Add("a", 0); !errors.Is(err, impl.ErrInvalidCombatant) {
		t.Fatalf("zero speed error = %v, want ErrInvalidCombatant", err)
	}
	mustAdd(t, s, "a", 100)
	if err := s.Add("a", 200); !errors.Is(err, impl.ErrDuplicateID) {
		t.Fatalf("duplicate id error = %v, want ErrDuplicateID", err)
	}
	if got := s.Stats().Combatants; got != 1 {
		t.Fatalf("combatants = %d, want 1", got)
	}
}

func TestAddStartsAtZeroGauge(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "rookie", 150)
	gauge, ok := s.Gauge("rookie")
	if !ok || gauge != 0 {
		t.Fatalf("Gauge(rookie) = %d, %v; want 0, true", gauge, ok)
	}
	stats := s.Stats()
	if stats.Combatants != 1 || stats.Alive != 1 || stats.Ready != 0 || stats.TotalActs != 0 {
		t.Fatalf("stats = %+v, want one alive waiting combatant", stats)
	}
	if _, ok := s.Gauge("missing"); ok {
		t.Fatal("Gauge(missing) = found, want missing")
	}
}

func TestAdvanceAccumulatesPerTick(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "scout", 120)
	ticks, err := s.Advance(5)
	if err != nil || ticks != 5 {
		t.Fatalf("Advance(5) = %d, %v; want 5, nil", ticks, err)
	}
	gauge, _ := s.Gauge("scout")
	if gauge != 600 {
		t.Fatalf("gauge after 5 ticks = %d, want 600", gauge)
	}
	if _, err := s.Advance(0); err != nil {
		t.Fatalf("Advance(0) failed: %v", err)
	}
}

func TestAdvanceRejectsNegativeAndOverBudget(t *testing.T) {
	s := newScheduler(t, impl.AtbConfig{Threshold: 100, GaugeCap: 1000, MaxTicksPerAdvance: 3})
	mustAdd(t, s, "a", 10)
	if _, err := s.Advance(-1); !errors.Is(err, impl.ErrTicksBudget) {
		t.Fatalf("Advance(-1) error = %v, want ErrTicksBudget", err)
	}
	if _, err := s.Advance(4); !errors.Is(err, impl.ErrTicksBudget) {
		t.Fatalf("Advance(4) error = %v, want ErrTicksBudget", err)
	}
	gauge, _ := s.Gauge("a")
	if gauge != 0 {
		t.Fatalf("gauge after rejected advances = %d, want 0", gauge)
	}
}

func TestReadyOrdersByGaugeThenID(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "z-slow", 300)
	mustAdd(t, s, "a-tie", 300)
	mustAdd(t, s, "m-fast", 500)
	if _, err := s.Advance(4); err != nil {
		t.Fatalf("Advance(4) failed: %v", err)
	}
	ready := s.Ready()
	if len(ready) != 3 {
		t.Fatalf("ready count = %d, want 3", len(ready))
	}
	want := []string{"m-fast", "a-tie", "z-slow"}
	for i, id := range want {
		if ready[i].ID != id {
			t.Fatalf("ready[%d] = %q, want %q (order %v)", i, ready[i].ID, id, ready)
		}
	}
	if got := s.Stats().Ready; got != 3 {
		t.Fatalf("stats ready = %d, want 3", got)
	}
}

func TestNextPicksHighestReady(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	if _, ok := s.Next(); ok {
		t.Fatal("Next() on empty scheduler = ok, want none")
	}
	mustAdd(t, s, "front", 700)
	mustAdd(t, s, "back", 300)
	if _, err := s.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	next, ok := s.Next()
	if !ok || next.ID != "front" {
		t.Fatalf("Next() = %+v, %v; want front", next, ok)
	}
}

func TestActConsumesThresholdAndCarriesOverflow(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "charger", 700)
	if _, err := s.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	remaining, err := s.Act("charger")
	if err != nil {
		t.Fatalf("Act(charger) failed: %v", err)
	}
	if remaining != 400 {
		t.Fatalf("remaining gauge = %d, want 400", remaining)
	}
	gauge, _ := s.Gauge("charger")
	if gauge != 400 {
		t.Fatalf("stored gauge = %d, want 400", gauge)
	}
	if _, err := s.Act("charger"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("second Act error = %v, want ErrNotReady", err)
	}
	if got := s.Stats().TotalActs; got != 1 {
		t.Fatalf("total acts = %d, want 1", got)
	}
}

func TestActRejectsNotReadyUnknownAndDown(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "half", 500)
	if _, err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if _, err := s.Act("half"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("Act(half) error = %v, want ErrNotReady", err)
	}
	if _, err := s.Act("ghost"); !errors.Is(err, impl.ErrUnknownID) {
		t.Fatalf("Act(ghost) error = %v, want ErrUnknownID", err)
	}
	mustAdd(t, s, "fallen", 1200)
	if _, err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if err := s.Down("fallen"); err != nil {
		t.Fatalf("Down(fallen) failed: %v", err)
	}
	if _, err := s.Act("fallen"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("Act(fallen) error = %v, want ErrNotReady", err)
	}
}

func TestDelayLowersGaugeFloorZero(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "runner", 1200)
	if _, err := s.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if err := s.Delay("runner", 500); err != nil {
		t.Fatalf("Delay(500) failed: %v", err)
	}
	if gauge, _ := s.Gauge("runner"); gauge != 1900 {
		t.Fatalf("gauge after delay = %d, want 1900", gauge)
	}
	if err := s.Delay("runner", 99999); err != nil {
		t.Fatalf("large Delay failed: %v", err)
	}
	if gauge, _ := s.Gauge("runner"); gauge != 0 {
		t.Fatalf("gauge floor = %d, want 0", gauge)
	}
	if err := s.Delay("runner", -1); !errors.Is(err, impl.ErrInvalidCombatant) {
		t.Fatalf("negative Delay error = %v, want ErrInvalidCombatant", err)
	}
	if err := s.Delay("ghost", 1); !errors.Is(err, impl.ErrUnknownID) {
		t.Fatalf("Delay(ghost) error = %v, want ErrUnknownID", err)
	}
}

func TestSetSpeedAppliesToFutureTicks(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "walker", 100)
	if _, err := s.Advance(3); err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	if err := s.SetSpeed("walker", 200); err != nil {
		t.Fatalf("SetSpeed(200) failed: %v", err)
	}
	if _, err := s.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if gauge, _ := s.Gauge("walker"); gauge != 700 {
		t.Fatalf("gauge after speed change = %d, want 700", gauge)
	}
	if err := s.SetSpeed("walker", 0); !errors.Is(err, impl.ErrInvalidCombatant) {
		t.Fatalf("zero speed error = %v, want ErrInvalidCombatant", err)
	}
	if err := s.SetSpeed("ghost", 10); !errors.Is(err, impl.ErrUnknownID) {
		t.Fatalf("SetSpeed(ghost) error = %v, want ErrUnknownID", err)
	}
}

func TestDownRemovesReadyAndIsIdempotent(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "tank", 1200)
	if _, err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if len(s.Ready()) != 1 {
		t.Fatalf("ready before down = %d, want 1", len(s.Ready()))
	}
	if err := s.Down("tank"); err != nil {
		t.Fatalf("Down(tank) failed: %v", err)
	}
	if len(s.Ready()) != 0 {
		t.Fatalf("ready after down = %d, want 0", len(s.Ready()))
	}
	if err := s.Down("tank"); err != nil {
		t.Fatalf("repeated Down failed: %v", err)
	}
	if got := s.Stats().Alive; got != 0 {
		t.Fatalf("alive = %d, want 0", got)
	}
	if err := s.Down("ghost"); !errors.Is(err, impl.ErrUnknownID) {
		t.Fatalf("Down(ghost) error = %v, want ErrUnknownID", err)
	}
}

func TestReviveRestoresAliveAndIsIdempotent(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "healer", 400)
	if err := s.Down("healer"); err != nil {
		t.Fatalf("Down(healer) failed: %v", err)
	}
	if err := s.Revive("healer"); err != nil {
		t.Fatalf("Revive(healer) failed: %v", err)
	}
	if got := s.Stats().Alive; got != 1 {
		t.Fatalf("alive after revive = %d, want 1", got)
	}
	if err := s.Revive("healer"); err != nil {
		t.Fatalf("repeated Revive failed: %v", err)
	}
	if err := s.Revive("ghost"); !errors.Is(err, impl.ErrUnknownID) {
		t.Fatalf("Revive(ghost) error = %v, want ErrUnknownID", err)
	}
}

func TestConcurrentActSingleWinner(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "duelist", 1200)
	if _, err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Act("duelist")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrNotReady):
		default:
			t.Fatalf("concurrent Act error = %v, want nil or ErrNotReady", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted acts = %d, want exactly 1", accepted)
	}
	if gauge, _ := s.Gauge("duelist"); gauge != 200 {
		t.Fatalf("gauge after race = %d, want 200", gauge)
	}
	if got := s.Stats().TotalActs; got != 1 {
		t.Fatalf("total acts after race = %d, want 1", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	s := newScheduler(t, defaultAtbConfig())
	mustAdd(t, s, "alpha", 700)
	mustAdd(t, s, "beta", 300)
	if _, err := s.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if _, err := s.Act("alpha"); err != nil {
		t.Fatalf("Act(alpha) failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScheduler(t, impl.AtbConfig{Threshold: 10, GaugeCap: 20, MaxTicksPerAdvance: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, id := range []string{"alpha", "beta"} {
		want, _ := s.Gauge(id)
		got, ok := restored.Gauge(id)
		if !ok || got != want {
			t.Fatalf("restored Gauge(%q) = %d, %v; want %d", id, got, ok, want)
		}
	}
	if got, want := restored.Stats(), s.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	if ready := restored.Ready(); len(ready) != 0 {
		t.Fatalf("restored ready = %+v, want empty", ready)
	}
	before, _ := restored.Gauge("beta")
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	after, _ := restored.Gauge("beta")
	if after != before {
		t.Fatalf("gauge changed after bad restore: %d -> %d", before, after)
	}
}
