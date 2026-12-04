package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-game-dev-01"
)

var bookNow = time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)

func newBook() *impl.StreakRewardBook {
	b := impl.NewStreakRewardBook(impl.StreakConfig{
		CycleLength:       5,
		MaxMakeupPerCycle: 2,
		MakeupWindowDays:  3,
	})
	b.SetNow(bookNow)
	return b
}

func bookDay(n int) time.Time {
	return time.Date(2026, 5, n, 9, 0, 0, 0, time.UTC)
}

func mustCheckIn(t *testing.T, b *impl.StreakRewardBook, player string, day int) impl.StreakState {
	t.Helper()
	b.SetNow(bookDay(day))
	state, err := b.CheckIn(player)
	if err != nil {
		t.Fatalf("CheckIn(%q, day %d) failed: %v", player, day, err)
	}
	return state
}

func TestCheckInFirstDayAndRepeat(t *testing.T) {
	b := newBook()
	if _, ok := b.State("p1"); ok {
		t.Fatal("State(p1) = found before any check-in, want missing")
	}
	state := mustCheckIn(t, b, "p1", 12)
	if state.Streak != 1 || state.Cycle != 1 {
		t.Fatalf("first state = %+v, want streak 1 cycle 1", state)
	}
	if state.LastDay != "2026-05-12" {
		t.Fatalf("last day = %q, want 2026-05-12", state.LastDay)
	}
	if state.MakeupUsed != 0 || len(state.Claimed) != 0 {
		t.Fatalf("fresh state = %+v, want empty claims and zero makeup", state)
	}
	if got := b.PlayerCount(); got != 1 {
		t.Fatalf("player count = %d, want 1", got)
	}
	b.SetNow(bookDay(12))
	if _, err := b.CheckIn("p1"); !errors.Is(err, impl.ErrAlreadyCheckedIn) {
		t.Fatalf("repeat check-in error = %v, want ErrAlreadyCheckedIn", err)
	}
	again, ok := b.State("p1")
	if !ok || again.Streak != 1 {
		t.Fatalf("state after repeat = %+v, %v; want streak 1", again, ok)
	}
}

func TestCheckInConsecutiveGapAndBackwardDay(t *testing.T) {
	b := newBook()
	mustCheckIn(t, b, "p1", 12)
	mustCheckIn(t, b, "p1", 13)
	state := mustCheckIn(t, b, "p1", 14)
	if state.Streak != 3 || state.Cycle != 1 {
		t.Fatalf("consecutive state = %+v, want streak 3 cycle 1", state)
	}
	state = mustCheckIn(t, b, "p1", 16)
	if state.Streak != 1 || state.Cycle != 2 {
		t.Fatalf("gap state = %+v, want streak 1 cycle 2", state)
	}
	b.SetNow(bookDay(15))
	if _, err := b.CheckIn("p1"); !errors.Is(err, impl.ErrDayOutOfOrder) {
		t.Fatalf("backward day error = %v, want ErrDayOutOfOrder", err)
	}
	guard, _ := b.State("p1")
	if guard.Streak != 1 || guard.LastDay != "2026-05-16" {
		t.Fatalf("state after backward day = %+v, want unchanged last day 2026-05-16", guard)
	}
}

func TestCycleWrapsAfterLength(t *testing.T) {
	b := newBook()
	for day := 12; day <= 16; day++ {
		mustCheckIn(t, b, "p1", day)
	}
	full, _ := b.State("p1")
	if full.Streak != 5 || full.Cycle != 1 {
		t.Fatalf("full cycle state = %+v, want streak 5 cycle 1", full)
	}
	if _, err := b.Claim("p1", 1); err != nil {
		t.Fatalf("Claim(milestone 1) failed: %v", err)
	}
	next := mustCheckIn(t, b, "p1", 17)
	if next.Streak != 1 || next.Cycle != 2 {
		t.Fatalf("wrap state = %+v, want streak 1 cycle 2", next)
	}
}

func TestCheckInRejectsBlankPlayer(t *testing.T) {
	b := newBook()
	for _, player := range []string{"", "   "} {
		if _, err := b.CheckIn(player); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("CheckIn(%q) error = %v, want ErrInvalidRequest", player, err)
		}
		if _, err := b.Makeup(player, "2026-05-11"); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Makeup(%q) error = %v, want ErrInvalidRequest", player, err)
		}
		if _, err := b.Claim(player, 1); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Claim(%q) error = %v, want ErrInvalidRequest", player, err)
		}
	}
	if got := b.PlayerCount(); got != 0 {
		t.Fatalf("player count = %d, want 0", got)
	}
}

func TestMakeupExtendsStreak(t *testing.T) {
	b := newBook()
	mustCheckIn(t, b, "p1", 14)
	state, err := b.Makeup("p1", "2026-05-13")
	if err != nil {
		t.Fatalf("Makeup(2026-05-13) failed: %v", err)
	}
	if state.Streak != 2 || state.MakeupUsed != 1 || state.LastDay != "2026-05-14" {
		t.Fatalf("state after first makeup = %+v, want streak 2 makeup 1 last 2026-05-14", state)
	}
	state, err = b.Makeup("p1", "2026-05-12")
	if err != nil {
		t.Fatalf("Makeup(2026-05-12) failed: %v", err)
	}
	if state.Streak != 3 || state.MakeupUsed != 2 {
		t.Fatalf("state after second makeup = %+v, want streak 3 makeup 2", state)
	}
	if _, err := b.Makeup("p1", "2026-05-14"); !errors.Is(err, impl.ErrMakeupUnavailable) {
		t.Fatalf("makeup today error = %v, want ErrMakeupUnavailable", err)
	}
	if _, err := b.Makeup("p1", "2026-05-15"); !errors.Is(err, impl.ErrMakeupUnavailable) {
		t.Fatalf("makeup future error = %v, want ErrMakeupUnavailable", err)
	}
}

func TestMakeupLimit(t *testing.T) {
	b := impl.NewStreakRewardBook(impl.StreakConfig{
		CycleLength:       5,
		MaxMakeupPerCycle: 1,
		MakeupWindowDays:  3,
	})
	b.SetNow(bookDay(14))
	mustCheckIn(t, b, "p1", 14)
	if _, err := b.Makeup("p1", "2026-05-13"); err != nil {
		t.Fatalf("first makeup failed: %v", err)
	}
	if _, err := b.Makeup("p1", "2026-05-12"); !errors.Is(err, impl.ErrMakeupLimit) {
		t.Fatalf("second makeup error = %v, want ErrMakeupLimit", err)
	}
}

func TestMakeupWindowAndNonAdjacent(t *testing.T) {
	b := newBook()
	mustCheckIn(t, b, "p1", 20)
	if _, err := b.Makeup("p1", "2026-05-15"); !errors.Is(err, impl.ErrMakeupOutOfWindow) {
		t.Fatalf("old makeup error = %v, want ErrMakeupOutOfWindow", err)
	}
	if _, err := b.Makeup("p1", "2026-05-18"); !errors.Is(err, impl.ErrMakeupUnavailable) {
		t.Fatalf("non adjacent makeup error = %v, want ErrMakeupUnavailable", err)
	}
	mustCheckIn(t, b, "p2", 18)
	mustCheckIn(t, b, "p2", 20)
	state, err := b.Makeup("p2", "2026-05-19")
	if err != nil {
		t.Fatalf("Makeup(p2, 2026-05-19) failed: %v", err)
	}
	if state.Streak != 2 {
		t.Fatalf("p2 streak after bridged makeup = %d, want 2", state.Streak)
	}
}

func TestClaimRequiresStreakAndValidation(t *testing.T) {
	b := newBook()
	for day := 12; day <= 14; day++ {
		mustCheckIn(t, b, "p1", day)
	}
	if _, err := b.Claim("p1", 4); !errors.Is(err, impl.ErrMilestoneUnreached) {
		t.Fatalf("unreached milestone error = %v, want ErrMilestoneUnreached", err)
	}
	if _, err := b.Claim("p1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("milestone 0 error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Claim("p1", 6); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("milestone 6 error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Claim("ghost", 1); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("unknown player claim error = %v, want ErrUnknownPlayer", err)
	}
}

func TestClaimOncePerCycle(t *testing.T) {
	b := newBook()
	for day := 12; day <= 14; day++ {
		mustCheckIn(t, b, "p1", day)
	}
	grant, err := b.Claim("p1", 2)
	if err != nil {
		t.Fatalf("Claim(milestone 2) failed: %v", err)
	}
	if grant.GrantID == "" || grant.PlayerID != "p1" || grant.Milestone != 2 {
		t.Fatalf("grant = %+v, want populated grant for p1 milestone 2", grant)
	}
	if grant.Day != "2026-05-14" || grant.Streak != 3 {
		t.Fatalf("grant day/streak = %q/%d, want 2026-05-14/3", grant.Day, grant.Streak)
	}
	if _, err := b.Claim("p1", 2); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("repeat claim error = %v, want ErrAlreadyClaimed", err)
	}
	state, _ := b.State("p1")
	if len(state.Claimed) != 1 || state.Claimed[0] != 2 {
		t.Fatalf("claimed list = %v, want [2]", state.Claimed)
	}
}

func TestClaimOrder(t *testing.T) {
	b := newBook()
	for day := 12; day <= 14; day++ {
		mustCheckIn(t, b, "p1", day)
	}
	if _, err := b.Claim("p1", 2); !errors.Is(err, impl.ErrClaimOutOfOrder) {
		t.Fatalf("skip to 2 error = %v, want ErrClaimOutOfOrder", err)
	}
	if _, err := b.Claim("p1", 1); err != nil {
		t.Fatalf("Claim(1) failed: %v", err)
	}
	if _, err := b.Claim("p1", 3); !errors.Is(err, impl.ErrClaimOutOfOrder) {
		t.Fatalf("skip to 3 error = %v, want ErrClaimOutOfOrder", err)
	}
	if _, err := b.Claim("p1", 2); err != nil {
		t.Fatalf("Claim(2) failed: %v", err)
	}
	if _, err := b.Claim("p1", 3); err != nil {
		t.Fatalf("Claim(3) failed: %v", err)
	}
	state, _ := b.State("p1")
	if fmt.Sprint(state.Claimed) != "[1 2 3]" {
		t.Fatalf("claimed list = %v, want [1 2 3]", state.Claimed)
	}
}

func TestConcurrentCheckInSingles(t *testing.T) {
	b := newBook()
	b.SetNow(bookDay(12))
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.CheckIn("race")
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
		case errors.Is(err, impl.ErrAlreadyCheckedIn):
		default:
			t.Fatalf("concurrent check-in error = %v, want nil or ErrAlreadyCheckedIn", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted check-ins = %d, want exactly 1", accepted)
	}
	state, _ := b.State("race")
	if state.Streak != 1 {
		t.Fatalf("race streak = %d, want 1", state.Streak)
	}
}

func TestConcurrentClaimSingles(t *testing.T) {
	b := newBook()
	for day := 12; day <= 14; day++ {
		mustCheckIn(t, b, "p1", day)
	}
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Claim("p1", 1)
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
		case errors.Is(err, impl.ErrAlreadyClaimed):
		default:
			t.Fatalf("concurrent claim error = %v, want nil or ErrAlreadyClaimed", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted claims = %d, want exactly 1", accepted)
	}
	state, _ := b.State("p1")
	if len(state.Claimed) != 1 {
		t.Fatalf("claimed list after race = %v, want one entry", state.Claimed)
	}
}

func TestSnapshotRestoreKeepsStreak(t *testing.T) {
	b := newBook()
	for day := 12; day <= 14; day++ {
		mustCheckIn(t, b, "p1", day)
	}
	if _, err := b.Claim("p1", 1); err != nil {
		t.Fatalf("Claim(1) failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}
	restored := newBook()
	restored.SetNow(bookDay(14))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.State("p1")
	if !ok || state.Streak != 3 || state.LastDay != "2026-05-14" || state.Cycle != 1 {
		t.Fatalf("restored state = %+v, %v; want streak 3 last 2026-05-14 cycle 1", state, ok)
	}
	next := mustCheckIn(t, restored, "p1", 15)
	if next.Streak != 4 {
		t.Fatalf("streak after restored check-in = %d, want 4", next.Streak)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newBook()
	mustCheckIn(t, b, "p1", 12)
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	state, ok := b.State("p1")
	if !ok || state.Streak != 1 || state.LastDay != "2026-05-12" {
		t.Fatalf("state after bad restore = %+v, %v; want unchanged", state, ok)
	}
	if got := b.PlayerCount(); got != 1 {
		t.Fatalf("player count after bad restore = %d, want 1", got)
	}
}

func TestMultiplePlayersIsolated(t *testing.T) {
	b := newBook()
	mustCheckIn(t, b, "p1", 12)
	mustCheckIn(t, b, "p2", 12)
	mustCheckIn(t, b, "p1", 13)
	one, _ := b.State("p1")
	two, _ := b.State("p2")
	if one.Streak != 2 || two.Streak != 1 {
		t.Fatalf("isolated streaks = %d/%d, want 2/1", one.Streak, two.Streak)
	}
	if got := b.PlayerCount(); got != 2 {
		t.Fatalf("player count = %d, want 2", got)
	}
	if _, ok := b.State("ghost"); ok {
		t.Fatal("State(ghost) = found, want missing")
	}
}
