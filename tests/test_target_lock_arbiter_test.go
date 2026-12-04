package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-game-dev-16"
)

func newLockArbiter() *impl.TargetLockArbiter {
	return impl.NewTargetLockArbiter(impl.LockConfig{
		MaxRange:            30,
		GraceTicks:          5,
		SwitchCooldownTicks: 10,
		MaxCandidates:       6,
	})
}

func liveCandidate(id string, distance int) impl.Candidate {
	return impl.Candidate{EntityID: id, Distance: distance, Alive: true, Visible: true}
}

func TestAcquireRejectsBlankPlayer(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("", 0, []impl.Candidate{liveCandidate("e1", 5)}); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("blank player error = %v, want ErrInvalidPlayer", err)
	}
	if got := a.PlayerCount(); got != 0 {
		t.Fatalf("PlayerCount = %d, want 0", got)
	}
}

func TestAcquirePicksNearestEligible(t *testing.T) {
	a := newLockArbiter()
	candidates := []impl.Candidate{liveCandidate("far", 20), liveCandidate("near", 10), liveCandidate("edge", 30)}
	view, err := a.Acquire("p1", 7, candidates)
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if view.TargetID != "near" || view.Status != impl.LockHeld || view.SinceTick != 7 {
		t.Fatalf("lock view = %+v, want held on near since tick 7", view)
	}
	if got := a.ActiveCount(); got != 1 {
		t.Fatalf("ActiveCount = %d, want 1", got)
	}
	if got := a.PlayerCount(); got != 1 {
		t.Fatalf("PlayerCount = %d, want 1", got)
	}
}

func TestAcquireTieBreaksByEntityID(t *testing.T) {
	orders := [][]impl.Candidate{
		{liveCandidate("z", 10), liveCandidate("a", 10), liveCandidate("m", 10)},
		{liveCandidate("m", 10), liveCandidate("z", 10), liveCandidate("a", 10)},
		{liveCandidate("a", 10), liveCandidate("m", 10), liveCandidate("z", 10)},
	}
	for i, candidates := range orders {
		a := newLockArbiter()
		view, err := a.Acquire("p1", 1, candidates)
		if err != nil {
			t.Fatalf("order %d Acquire failed: %v", i, err)
		}
		if view.TargetID != "a" {
			t.Fatalf("order %d target = %q, want a", i, view.TargetID)
		}
	}
}

func TestAcquireRejectsNoEligibleCandidate(t *testing.T) {
	a := newLockArbiter()
	dead := liveCandidate("dead", 5)
	dead.Alive = false
	hidden := liveCandidate("hidden", 5)
	hidden.Visible = false
	stealth := liveCandidate("stealth", 5)
	stealth.Stealth = true
	candidates := []impl.Candidate{dead, hidden, stealth, liveCandidate("far", 31), liveCandidate("negative", -1)}
	if _, err := a.Acquire("p1", 1, candidates); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("no candidate error = %v, want ErrNoCandidate", err)
	}
	if got := a.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount = %d, want 0", got)
	}
}

func TestAcquireRejectsCandidateBudget(t *testing.T) {
	a := newLockArbiter()
	candidates := make([]impl.Candidate, 7)
	for i := range candidates {
		candidates[i] = liveCandidate(string(rune('a'+i)), 10)
	}
	if _, err := a.Acquire("p1", 1, candidates); !errors.Is(err, impl.ErrCandidateBudget) {
		t.Fatalf("candidate budget error = %v, want ErrCandidateBudget", err)
	}
}

func TestAcquireRejectsDuplicateCandidate(t *testing.T) {
	a := newLockArbiter()
	candidates := []impl.Candidate{liveCandidate("dup", 5), liveCandidate("dup", 10)}
	if _, err := a.Acquire("p1", 1, candidates); !errors.Is(err, impl.ErrDuplicateCandidate) {
		t.Fatalf("duplicate candidate error = %v, want ErrDuplicateCandidate", err)
	}
}

func TestAcquireTwiceRejected(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 5)}); err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if _, err := a.Acquire("p1", 2, []impl.Candidate{liveCandidate("e2", 5)}); !errors.Is(err, impl.ErrAlreadyLocked) {
		t.Fatalf("second Acquire error = %v, want ErrAlreadyLocked", err)
	}
}

func TestRefreshKeepsHeldTarget(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 10), liveCandidate("e2", 12)}); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	view, err := a.Refresh("p1", 3, []impl.Candidate{liveCandidate("e1", 11), liveCandidate("e2", 12)})
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if view.TargetID != "e1" || view.Status != impl.LockHeld || view.GraceUntilTick != 0 || view.SinceTick != 1 {
		t.Fatalf("refreshed view = %+v, want held on e1 since tick 1", view)
	}
}

func TestRefreshEntersGraceAndRelocks(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 10)}); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	view, err := a.Refresh("p1", 2, []impl.Candidate{liveCandidate("e1", 40)})
	if err != nil {
		t.Fatalf("Refresh into grace failed: %v", err)
	}
	if view.Status != impl.LockGrace || view.TargetID != "e1" || view.GraceUntilTick != 7 {
		t.Fatalf("grace view = %+v, want grace on e1 until tick 7", view)
	}
	view, err = a.Refresh("p1", 4, []impl.Candidate{liveCandidate("e1", 12)})
	if err != nil {
		t.Fatalf("Refresh relock failed: %v", err)
	}
	if view.Status != impl.LockHeld || view.GraceUntilTick != 0 {
		t.Fatalf("relocked view = %+v, want held with cleared grace", view)
	}
}

func TestGraceExpiryLosesLock(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 10)}); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if _, err := a.Refresh("p1", 2, []impl.Candidate{liveCandidate("e1", 40)}); err != nil {
		t.Fatalf("Refresh into grace failed: %v", err)
	}
	if _, err := a.Refresh("p1", 7, []impl.Candidate{liveCandidate("e1", 40)}); !errors.Is(err, impl.ErrLockLost) {
		t.Fatalf("grace expiry error = %v, want ErrLockLost", err)
	}
	if _, ok := a.InspectLock("p1"); ok {
		t.Fatal("lock still present after grace expiry")
	}
	if got := a.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after expiry = %d, want 0", got)
	}
}

func TestDeadTargetLosesLockImmediately(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 10)}); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	dead := liveCandidate("e1", 10)
	dead.Alive = false
	if _, err := a.Refresh("p1", 2, []impl.Candidate{dead}); !errors.Is(err, impl.ErrLockLost) {
		t.Fatalf("dead target error = %v, want ErrLockLost", err)
	}
	if _, ok := a.InspectLock("p1"); ok {
		t.Fatal("dead target lock still present")
	}
}

func TestStealthTargetLosesLockImmediately(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 10)}); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	stealth := liveCandidate("e1", 10)
	stealth.Stealth = true
	if _, err := a.Refresh("p1", 2, []impl.Candidate{stealth}); !errors.Is(err, impl.ErrLockLost) {
		t.Fatalf("stealth target error = %v, want ErrLockLost", err)
	}
	if _, ok := a.InspectLock("p1"); ok {
		t.Fatal("stealth target lock still present")
	}
}

func TestSwitchCooldown(t *testing.T) {
	a := newLockArbiter()
	candidates := []impl.Candidate{liveCandidate("e1", 10), liveCandidate("e2", 12), liveCandidate("e3", 14)}
	if _, err := a.Acquire("p1", 1, candidates); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	view, err := a.Switch("p1", "e2", 2)
	if err != nil {
		t.Fatalf("first Switch failed: %v", err)
	}
	if view.TargetID != "e2" || view.LastSwitchTick != 2 || !view.HasSwitched {
		t.Fatalf("switched view = %+v, want e2 switched at tick 2", view)
	}
	if _, err := a.Switch("p1", "e3", 5); !errors.Is(err, impl.ErrSwitchCooldown) {
		t.Fatalf("cooldown error = %v, want ErrSwitchCooldown", err)
	}
	view, err = a.Switch("p1", "e3", 12)
	if err != nil {
		t.Fatalf("Switch after cooldown failed: %v", err)
	}
	if view.TargetID != "e3" || view.LastSwitchTick != 12 {
		t.Fatalf("second switched view = %+v, want e3 at tick 12", view)
	}
}

func TestReleaseResetAndCounts(t *testing.T) {
	a := newLockArbiter()
	if _, err := a.Acquire("p1", 1, []impl.Candidate{liveCandidate("e1", 10)}); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if err := a.Release("p1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if err := a.Release("p1"); !errors.Is(err, impl.ErrNoLock) {
		t.Fatalf("second Release error = %v, want ErrNoLock", err)
	}
	if err := a.ResetPlayer("p1"); err != nil {
		t.Fatalf("ResetPlayer without lock failed: %v", err)
	}
	if got := a.PlayerCount(); got != 0 {
		t.Fatalf("PlayerCount after release = %d, want 0", got)
	}
	if _, err := a.Acquire("p2", 1, []impl.Candidate{liveCandidate("e1", 10)}); err != nil {
		t.Fatalf("Acquire p2 failed: %v", err)
	}
	if err := a.ResetPlayer("p2"); err != nil {
		t.Fatalf("ResetPlayer failed: %v", err)
	}
	if got := a.ActiveCount(); got != 0 {
		t.Fatalf("ActiveCount after reset = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesGraceAndCooldown(t *testing.T) {
	a := newLockArbiter()
	candidates := []impl.Candidate{liveCandidate("e1", 10), liveCandidate("e2", 12), liveCandidate("e3", 14)}
	if _, err := a.Acquire("p1", 1, candidates); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if _, err := a.Switch("p1", "e2", 2); err != nil {
		t.Fatalf("Switch failed: %v", err)
	}
	if _, err := a.Refresh("p1", 3, []impl.Candidate{liveCandidate("e2", 40), liveCandidate("e3", 14)}); err != nil {
		t.Fatalf("Refresh into grace failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLockArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, ok := restored.InspectLock("p1")
	if !ok || view.TargetID != "e2" || view.Status != impl.LockGrace || view.GraceUntilTick != 8 {
		t.Fatalf("restored view = %+v, %v; want grace on e2 until tick 8", view, ok)
	}
	if view.LastSwitchTick != 2 || !view.HasSwitched {
		t.Fatalf("restored cooldown = %+v, want switched at tick 2", view)
	}
	if _, err := restored.Switch("p1", "e3", 5); !errors.Is(err, impl.ErrSwitchCooldown) {
		t.Fatalf("cooldown after restore error = %v, want ErrSwitchCooldown", err)
	}
	if _, err := restored.Refresh("p1", 4, []impl.Candidate{liveCandidate("e2", 12), liveCandidate("e3", 14)}); err != nil {
		t.Fatalf("Refresh relock after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("bad-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if view, ok := restored.InspectLock("p1"); !ok || view.TargetID != "e2" {
		t.Fatalf("state lost after bad restore: %+v, %v", view, ok)
	}
}
