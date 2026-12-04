package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-09"
)

func newWarden() *impl.MovementBudgetWarden {
	return impl.NewMovementBudgetWarden(impl.Config{
		MaxPlayers:          4,
		UnitsPerTick:        10,
		BurstTicks:          3,
		MaxTickGap:          10,
		TeleportWindowTicks: 5,
	})
}

func mustJoin(t *testing.T, w *impl.MovementBudgetWarden, id string, x, y float64, tick uint64) {
	t.Helper()
	if err := w.JoinPlayer(id, x, y, tick); err != nil {
		t.Fatalf("join %s: %v", id, err)
	}
}

func TestJoinPlayerRegistersPosition(t *testing.T) {
	w := newWarden()
	if err := w.SetTick(10); err != nil {
		t.Fatalf("set tick: %v", err)
	}
	mustJoin(t, w, "p1", 1, 2, 10)
	pos, ok := w.Position("p1")
	if !ok {
		t.Fatal("position not found after join")
	}
	if pos.X != 1 || pos.Y != 2 || pos.Tick != 10 || pos.RemainingBudget != 0 {
		t.Fatalf("unexpected position: %+v", pos)
	}
	if w.CurrentTick() != 10 {
		t.Fatalf("current tick = %d, want 10", w.CurrentTick())
	}
}

func TestJoinPlayerRejectsEmptyAndDuplicate(t *testing.T) {
	w := newWarden()
	if err := w.JoinPlayer("", 0, 0, 0); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("empty player err = %v, want ErrInvalidPlayer", err)
	}
	mustJoin(t, w, "p1", 0, 0, 0)
	if err := w.JoinPlayer("p1", 1, 1, 0); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate player err = %v, want ErrPlayerExists", err)
	}
}

func TestJoinPlayerEnforcesPlayerLimit(t *testing.T) {
	w := impl.NewMovementBudgetWarden(impl.Config{
		MaxPlayers:          1,
		UnitsPerTick:        10,
		BurstTicks:          2,
		MaxTickGap:          5,
		TeleportWindowTicks: 3,
	})
	mustJoin(t, w, "p1", 0, 0, 0)
	if err := w.JoinPlayer("p2", 0, 0, 0); !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("player limit err = %v, want ErrPlayerLimit", err)
	}
}

func TestSubmitMoveRejectsUnknownPlayerAndInvalidCoordinates(t *testing.T) {
	w := newWarden()
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "ghost", Tick: 1, X: 0, Y: 0}); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("unknown player err = %v, want ErrUnknownPlayer", err)
	}
	mustJoin(t, w, "p1", 0, 0, 0)
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 1, X: math.NaN(), Y: 0}); !errors.Is(err, impl.ErrInvalidMove) {
		t.Fatalf("nan coordinate err = %v, want ErrInvalidMove", err)
	}
}

func TestSubmitMoveRejectsStaleTick(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 1, Y: 0}); err != nil {
		t.Fatalf("first move: %v", err)
	}
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 2, Y: 0}); !errors.Is(err, impl.ErrStaleTick) {
		t.Fatalf("stale tick err = %v, want ErrStaleTick", err)
	}
	pos, _ := w.Position("p1")
	if pos.Tick != 2 {
		t.Fatalf("position tick = %d, want 2", pos.Tick)
	}
}

func TestSubmitMoveRejectsTickGap(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 12, X: 1, Y: 0}); !errors.Is(err, impl.ErrTickGap) {
		t.Fatalf("tick gap err = %v, want ErrTickGap", err)
	}
}

func TestSubmitMoveOverBudgetReturnsCorrection(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	res, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 100, Y: 0})
	if !errors.Is(err, impl.ErrOverBudget) {
		t.Fatalf("over budget err = %v, want ErrOverBudget", err)
	}
	if res.Accepted {
		t.Fatal("over budget move reported accepted")
	}
	if math.Abs(res.CorrectionX-10) > 1e-9 || math.Abs(res.CorrectionY) > 1e-9 {
		t.Fatalf("correction = (%v,%v), want (10,0)", res.CorrectionX, res.CorrectionY)
	}
	pos, _ := w.Position("p1")
	if pos.X != 0 || pos.Y != 0 {
		t.Fatalf("position moved on rejection: %+v", pos)
	}
}

func TestSubmitMoveSpendsAccumulatedBudget(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	first, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 6, Y: 0})
	if err != nil {
		t.Fatalf("first move: %v", err)
	}
	if math.Abs(first.RemainingBudget-4) > 1e-9 {
		t.Fatalf("remaining after first move = %v, want 4", first.RemainingBudget)
	}
	second, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 3, X: 12, Y: 0})
	if err != nil {
		t.Fatalf("second move: %v", err)
	}
	if math.Abs(second.RemainingBudget-8) > 1e-9 {
		t.Fatalf("remaining after second move = %v, want 8", second.RemainingBudget)
	}
	if got := w.Stats().Accepted; got != 2 {
		t.Fatalf("accepted = %d, want 2", got)
	}
}

func TestLeavePlayerRemovesStateAndFreesSlot(t *testing.T) {
	w := impl.NewMovementBudgetWarden(impl.Config{
		MaxPlayers:          1,
		UnitsPerTick:        10,
		BurstTicks:          2,
		MaxTickGap:          5,
		TeleportWindowTicks: 3,
	})
	if err := w.LeavePlayer("ghost"); !errors.Is(err, impl.ErrUnknownPlayer) {
		t.Fatalf("leave unknown err = %v, want ErrUnknownPlayer", err)
	}
	mustJoin(t, w, "p1", 0, 0, 0)
	if err := w.LeavePlayer("p1"); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if _, ok := w.Position("p1"); ok {
		t.Fatal("position still present after leave")
	}
	mustJoin(t, w, "p2", 0, 0, 0)
}

func TestTeleportWithoutGrantIsRejected(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 50, Y: 50, Teleport: true}); !errors.Is(err, impl.ErrTeleportRequired) {
		t.Fatalf("teleport without grant err = %v, want ErrTeleportRequired", err)
	}
}

func TestTeleportWithGrantIsAcceptedAndResetsBudget(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	grant, err := w.GrantTeleport("p1", 100, 100)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	res, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 100, Y: 100, Teleport: true, TeleportGrantID: grant.ID})
	if err != nil {
		t.Fatalf("teleport: %v", err)
	}
	if !res.Accepted || !res.TeleportUsed || res.RemainingBudget != 0 {
		t.Fatalf("unexpected teleport result: %+v", res)
	}
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 3, X: 101, Y: 100}); err != nil {
		t.Fatalf("move after teleport: %v", err)
	}
	if got := w.Stats().Teleports; got != 1 {
		t.Fatalf("teleports = %d, want 1", got)
	}
}

func TestTeleportWrongTargetDoesNotConsumeGrant(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	grant, err := w.GrantTeleport("p1", 100, 100)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 101, Y: 100, Teleport: true, TeleportGrantID: grant.ID}); !errors.Is(err, impl.ErrTeleportTarget) {
		t.Fatalf("wrong target err = %v, want ErrTeleportTarget", err)
	}
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: 100, Y: 100, Teleport: true, TeleportGrantID: grant.ID}); err != nil {
		t.Fatalf("correct target after failed attempt: %v", err)
	}
}

func TestConcurrentSubmitSameTickHasSingleWinner(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 1)
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	stale := 0
	for _, point := range [][2]float64{{5, 0}, {0, 5}} {
		wg.Add(1)
		go func(x, y float64) {
			defer wg.Done()
			_, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 2, X: x, Y: y})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrStaleTick):
				stale++
			}
		}(point[0], point[1])
	}
	wg.Wait()
	if success != 1 || stale != 1 {
		t.Fatalf("success=%d stale=%d, want 1/1", success, stale)
	}
}

func TestSnapshotRestorePreservesStateAndGrant(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 4, 5, 2)
	if _, err := w.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 3, X: 6, Y: 5}); err != nil {
		t.Fatalf("move: %v", err)
	}
	grant, err := w.GrantTeleport("p1", 40, 40)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	pos, ok := restored.Position("p1")
	if !ok || pos.X != 6 || pos.Y != 5 || pos.Tick != 3 {
		t.Fatalf("restored position: %+v ok=%v", pos, ok)
	}
	if restored.Stats() != w.Stats() {
		t.Fatalf("stats mismatch: %+v vs %+v", restored.Stats(), w.Stats())
	}
	if _, err := restored.SubmitMove(impl.MoveInput{PlayerID: "p1", Tick: 4, X: 40, Y: 40, Teleport: true, TeleportGrantID: grant.ID}); err != nil {
		t.Fatalf("grant lost after restore: %v", err)
	}
}

func TestBadSnapshotKeepsExistingState(t *testing.T) {
	w := newWarden()
	mustJoin(t, w, "p1", 0, 0, 0)
	before := w.Stats()
	if err := w.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if _, ok := w.Position("p1"); !ok {
		t.Fatal("existing state lost after bad snapshot")
	}
	if w.Stats() != before {
		t.Fatalf("stats changed after bad snapshot: %+v vs %+v", w.Stats(), before)
	}
}
