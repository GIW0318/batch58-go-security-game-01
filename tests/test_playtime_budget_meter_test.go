package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-other-03"
)

func playConfig() impl.PlaytimeConfig {
	return impl.PlaytimeConfig{
		DailyBudgetTicks:   100,
		SessionBudgetTicks: 40,
		WarningAtTicks:     []int64{20, 10},
		MaxPlayers:         3,
	}
}

func newPlayMeter(t *testing.T) *impl.PlaytimeBudgetMeter {
	t.Helper()
	m := impl.NewPlaytimeBudgetMeter(playConfig())
	if err := m.SetDay(1); err != nil {
		t.Fatalf("SetDay(1) failed: %v", err)
	}
	return m
}

func mustBegin(t *testing.T, m *impl.PlaytimeBudgetMeter, player string) impl.PlaySession {
	t.Helper()
	session, err := m.BeginSession(player)
	if err != nil {
		t.Fatalf("BeginSession(%q) failed: %v", player, err)
	}
	return session
}

func mustCharge(t *testing.T, m *impl.PlaytimeBudgetMeter, player string, ticks int64) impl.ChargeResult {
	t.Helper()
	result, err := m.Charge(player, ticks)
	if err != nil {
		t.Fatalf("Charge(%q, %d) failed: %v", player, ticks, err)
	}
	return result
}

func TestConfigValidationAndDayOrder(t *testing.T) {
	cases := []impl.PlaytimeConfig{
		{DailyBudgetTicks: 0, SessionBudgetTicks: 10, MaxPlayers: 1},
		{DailyBudgetTicks: 100, SessionBudgetTicks: 0, MaxPlayers: 1},
		{DailyBudgetTicks: 100, SessionBudgetTicks: 10, MaxPlayers: 0},
		{DailyBudgetTicks: 100, SessionBudgetTicks: 10, WarningAtTicks: []int64{10, 20}, MaxPlayers: 1},
		{DailyBudgetTicks: 100, SessionBudgetTicks: 10, WarningAtTicks: []int64{0}, MaxPlayers: 1},
		{DailyBudgetTicks: 100, SessionBudgetTicks: 10, WarningAtTicks: []int64{100}, MaxPlayers: 1},
	}
	for i, cfg := range cases {
		m := impl.NewPlaytimeBudgetMeter(cfg)
		if err := m.SetDay(1); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: error = %v, want ErrInvalidConfig", i, err)
		}
	}
	fresh := impl.NewPlaytimeBudgetMeter(playConfig())
	if _, err := fresh.BeginSession("p1"); !errors.Is(err, impl.ErrDayNotSet) {
		t.Fatalf("Begin before day error = %v, want ErrDayNotSet", err)
	}
	if err := fresh.SetDay(-1); !errors.Is(err, impl.ErrInvalidDay) {
		t.Fatalf("SetDay(-1) error = %v, want ErrInvalidDay", err)
	}
	if err := fresh.SetDay(1); err != nil {
		t.Fatalf("SetDay(1) failed: %v", err)
	}
	if err := fresh.SetDay(0); !errors.Is(err, impl.ErrDayRegress) {
		t.Fatalf("SetDay(0) error = %v, want ErrDayRegress", err)
	}
	if err := fresh.SetDay(1); err != nil {
		t.Fatalf("repeated SetDay(1) failed: %v", err)
	}
}

func TestBeginSessionValidation(t *testing.T) {
	m := newPlayMeter(t)
	if _, err := m.BeginSession(""); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if _, err := m.BeginSession("   "); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("spaces player error = %v, want ErrInvalidPlayer", err)
	}
	session := mustBegin(t, m, "p1")
	if session.Status != impl.SessionActive || session.Day != 1 || session.ChargedTicks != 0 {
		t.Fatalf("session = %+v, want active day 1 with zero ticks", session)
	}
	if _, err := m.BeginSession("p1"); !errors.Is(err, impl.ErrSessionActive) {
		t.Fatalf("duplicate session error = %v, want ErrSessionActive", err)
	}
	mustBegin(t, m, "p2")
	mustBegin(t, m, "p3")
	if _, err := m.BeginSession("p4"); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("fourth player error = %v, want ErrPlayerLimit", err)
	}
}

func TestBeginRejectedAfterDailyBudgetExhausted(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 40)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 40)
	mustBegin(t, m, "p1")
	result := mustCharge(t, m, "p1", 100)
	if result.ChargedTicks != 20 || result.RemainingTicks != 0 || result.EndReason != impl.EndReasonDailyBudget {
		t.Fatalf("charge result = %+v, want 20 charged and daily end", result)
	}
	if _, err := m.BeginSession("p1"); !errors.Is(err, impl.ErrDayExhausted) {
		t.Fatalf("begin after exhaustion error = %v, want ErrDayExhausted", err)
	}
}

func TestChargeAccumulatesAndReportsRemaining(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	first := mustCharge(t, m, "p1", 10)
	if first.ChargedTicks != 10 || first.RemainingTicks != 90 || len(first.Warnings) != 0 {
		t.Fatalf("first charge = %+v, want 10 charged, 90 left, no warning", first)
	}
	second := mustCharge(t, m, "p1", 5)
	if second.ChargedTicks != 5 || second.RemainingTicks != 85 {
		t.Fatalf("second charge = %+v, want 5 charged, 85 left", second)
	}
	if usage, ok := m.UsageOf("p1"); !ok || usage != 15 {
		t.Fatalf("usage = %d/%v, want 15/true", usage, ok)
	}
	if session, ok := m.SessionOf("p1"); !ok || session.ChargedTicks != 15 || session.Status != impl.SessionActive {
		t.Fatalf("session = %+v/%v, want active with 15 ticks", session, ok)
	}
}

func TestPauseResumeAndEnd(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 6)
	paused, err := m.PauseSession("p1")
	if err != nil {
		t.Fatalf("PauseSession failed: %v", err)
	}
	if paused.Status != impl.SessionPaused {
		t.Fatalf("paused status = %q, want paused", paused.Status)
	}
	if _, err := m.Charge("p1", 1); !errors.Is(err, impl.ErrSessionPaused) {
		t.Fatalf("charge while paused error = %v, want ErrSessionPaused", err)
	}
	if _, err := m.PauseSession("p1"); !errors.Is(err, impl.ErrSessionPaused) {
		t.Fatalf("second pause error = %v, want ErrSessionPaused", err)
	}
	if _, err := m.ResumeSession("p1"); err != nil {
		t.Fatalf("ResumeSession failed: %v", err)
	}
	mustCharge(t, m, "p1", 4)
	if usage, _ := m.UsageOf("p1"); usage != 10 {
		t.Fatalf("usage after resume = %d, want 10", usage)
	}
	if _, err := m.ResumeSession("p1"); !errors.Is(err, impl.ErrSessionActive) {
		t.Fatalf("resume active error = %v, want ErrSessionActive", err)
	}
	ended, err := m.EndSession("p1")
	if err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	if ended.Status != impl.SessionEnded || ended.EndReason != impl.EndReasonPlayerEnd {
		t.Fatalf("ended session = %+v, want player_end", ended)
	}
	if _, err := m.Charge("p1", 1); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("charge after end error = %v, want ErrNoSession", err)
	}
}

func TestSessionBudgetEndsSessionPartially(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	result := mustCharge(t, m, "p1", 50)
	if result.ChargedTicks != 40 || result.RemainingTicks != 60 {
		t.Fatalf("result = %+v, want 40 charged and 60 left", result)
	}
	if !result.SessionEnded || result.EndReason != impl.EndReasonSessionBudget {
		t.Fatalf("result = %+v, want session_budget end", result)
	}
	session, ok := m.SessionOf("p1")
	if !ok || session.Status != impl.SessionEnded || session.ChargedTicks != 40 {
		t.Fatalf("session = %+v/%v, want ended with 40", session, ok)
	}
	if _, err := m.Charge("p1", 1); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("charge after session end error = %v, want ErrNoSession", err)
	}
}

func TestDailyBudgetEndsSessionAtBoundary(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 40)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 40)
	mustBegin(t, m, "p1")
	result := mustCharge(t, m, "p1", 50)
	if result.ChargedTicks != 20 || !result.SessionEnded || result.EndReason != impl.EndReasonDailyBudget {
		t.Fatalf("result = %+v, want 20 charged with daily end", result)
	}
	if remaining, _ := m.RemainingOf("p1"); remaining != 0 {
		t.Fatalf("remaining = %d, want 0", remaining)
	}
}

func TestWarningThresholdFiresOncePerDay(t *testing.T) {
	cfg := playConfig()
	cfg.DailyBudgetTicks = 20
	cfg.SessionBudgetTicks = 20
	cfg.WarningAtTicks = []int64{15, 5}
	cfg.MaxPlayers = 1
	m := impl.NewPlaytimeBudgetMeter(cfg)
	if err := m.SetDay(1); err != nil {
		t.Fatalf("SetDay failed: %v", err)
	}
	mustBegin(t, m, "p1")
	first := mustCharge(t, m, "p1", 6)
	if !reflect.DeepEqual(first.Warnings, []int64{15}) {
		t.Fatalf("first warnings = %v, want [15]", first.Warnings)
	}
	second := mustCharge(t, m, "p1", 8)
	if len(second.Warnings) != 0 {
		t.Fatalf("second warnings = %v, want none", second.Warnings)
	}
	third := mustCharge(t, m, "p1", 1)
	if !reflect.DeepEqual(third.Warnings, []int64{5}) {
		t.Fatalf("third warnings = %v, want [5]", third.Warnings)
	}
	fourth := mustCharge(t, m, "p1", 1)
	if len(fourth.Warnings) != 0 {
		t.Fatalf("fourth warnings = %v, want none", fourth.Warnings)
	}
}

func TestWarningStatePersistsAcrossSessions(t *testing.T) {
	cfg := playConfig()
	cfg.DailyBudgetTicks = 100
	cfg.SessionBudgetTicks = 25
	cfg.WarningAtTicks = []int64{15}
	cfg.MaxPlayers = 1
	m := impl.NewPlaytimeBudgetMeter(cfg)
	if err := m.SetDay(1); err != nil {
		t.Fatalf("SetDay failed: %v", err)
	}
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 25)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 25)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 25)
	mustBegin(t, m, "p1")
	result := mustCharge(t, m, "p1", 20)
	if !reflect.DeepEqual(result.Warnings, []int64{15}) {
		t.Fatalf("warnings = %v, want [15]", result.Warnings)
	}
	mustCharge(t, m, "p1", 1)
	if _, err := m.EndSession("p1"); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	mustBegin(t, m, "p1")
	last := mustCharge(t, m, "p1", 1)
	if len(last.Warnings) != 0 {
		t.Fatalf("warning repeated after new session: %v", last.Warnings)
	}
}

func TestDayRolloverEndsSessionsAndResetsCounters(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 10)
	if err := m.SetDay(2); err != nil {
		t.Fatalf("SetDay(2) failed: %v", err)
	}
	session, ok := m.SessionOf("p1")
	if !ok || session.Status != impl.SessionEnded {
		t.Fatalf("session after rollover = %+v/%v, want ended", session, ok)
	}
	if usage, _ := m.UsageOf("p1"); usage != 0 {
		t.Fatalf("usage after rollover = %d, want 0", usage)
	}
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 40)
	mustBegin(t, m, "p1")
	result := mustCharge(t, m, "p1", 40)
	if !reflect.DeepEqual(result.Warnings, []int64{20}) {
		t.Fatalf("warnings after rollover = %v, want [20]", result.Warnings)
	}
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 1)
	if err := m.SetDay(3); err != nil {
		t.Fatalf("SetDay(3) failed: %v", err)
	}
	session, _ = m.SessionOf("p1")
	if session.Status != impl.SessionEnded {
		t.Fatalf("active session survived second rollover: %+v", session)
	}
}

func TestConcurrentChargeAddsUpAtomically(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	const workers = 40
	var wg sync.WaitGroup
	results := make(chan impl.ChargeResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := m.Charge("p1", 1)
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent charge error = %v", err)
	}
	var total int64
	ended := 0
	for result := range results {
		total += result.ChargedTicks
		if result.SessionEnded {
			ended++
		}
	}
	if total != 40 {
		t.Fatalf("total charged = %d, want 40", total)
	}
	if ended != 1 {
		t.Fatalf("session ended count = %d, want 1", ended)
	}
	if usage, _ := m.UsageOf("p1"); usage != 40 {
		t.Fatalf("usage = %d, want 40", usage)
	}
}

func TestSnapshotRestoreKeepsBudgetsAndSessions(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 10)
	if _, err := m.PauseSession("p1"); err != nil {
		t.Fatalf("PauseSession failed: %v", err)
	}
	mustBegin(t, m, "p2")
	mustCharge(t, m, "p2", 5)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPlaytimeBudgetMeter(playConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if count := restored.PlayerCount(); count != 2 {
		t.Fatalf("player count = %d, want 2", count)
	}
	if usage, _ := restored.UsageOf("p1"); usage != 10 {
		t.Fatalf("restored usage = %d, want 10", usage)
	}
	session, ok := restored.SessionOf("p1")
	if !ok || session.Status != impl.SessionPaused || session.ChargedTicks != 10 {
		t.Fatalf("restored session = %+v/%v, want paused with 10", session, ok)
	}
	if _, err := restored.ResumeSession("p1"); err != nil {
		t.Fatalf("resume after restore failed: %v", err)
	}
	result := mustCharge(t, restored, "p1", 5)
	if result.ChargedTicks != 5 || result.RemainingTicks != 85 {
		t.Fatalf("charge after restore = %+v, want 5 charged and 85 left", result)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 10)
	if err := m.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if usage, _ := m.UsageOf("p1"); usage != 10 {
		t.Fatalf("usage after bad restore = %d, want 10", usage)
	}
	session, ok := m.SessionOf("p1")
	if !ok || session.Status != impl.SessionActive {
		t.Fatalf("session after bad restore = %+v/%v, want active", session, ok)
	}
}

func TestLookupsAndCounts(t *testing.T) {
	m := newPlayMeter(t)
	if _, ok := m.UsageOf("missing"); ok {
		t.Fatal("UsageOf(missing) = found, want missing")
	}
	if _, ok := m.RemainingOf("missing"); ok {
		t.Fatal("RemainingOf(missing) = found, want missing")
	}
	if _, ok := m.SessionOf("missing"); ok {
		t.Fatal("SessionOf(missing) = found, want missing")
	}
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 10)
	if usage, ok := m.UsageOf("p1"); !ok || usage != 10 {
		t.Fatalf("usage = %d/%v, want 10/true", usage, ok)
	}
	if remaining, ok := m.RemainingOf("p1"); !ok || remaining != 90 {
		t.Fatalf("remaining = %d/%v, want 90/true", remaining, ok)
	}
	if count := m.PlayerCount(); count != 1 {
		t.Fatalf("player count = %d, want 1", count)
	}
}

func TestSetDaySameDayKeepsCounters(t *testing.T) {
	m := newPlayMeter(t)
	mustBegin(t, m, "p1")
	mustCharge(t, m, "p1", 10)
	if err := m.SetDay(1); err != nil {
		t.Fatalf("same-day SetDay failed: %v", err)
	}
	if usage, _ := m.UsageOf("p1"); usage != 10 {
		t.Fatalf("usage after same-day SetDay = %d, want 10", usage)
	}
	session, ok := m.SessionOf("p1")
	if !ok || session.Status != impl.SessionActive {
		t.Fatalf("session after same-day SetDay = %+v/%v, want active", session, ok)
	}
	if !reflect.DeepEqual(m.Config(), playConfig()) {
		t.Fatalf("config = %+v, want %+v", m.Config(), playConfig())
	}
}
