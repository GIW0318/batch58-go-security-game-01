package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-20"
)

func boardLimit1() *impl.GatheringNodeBoard {
	return impl.NewGatheringNodeBoard(impl.BoardConfig{
		MaxNodes: 8, MaxClaimsPerPlayer: 3, YieldBudget: 20, EventLogLimit: 4,
	})
}

func TestExtraStableOrderIndependentOfRegistration(t *testing.T) {
	orderA := []string{"n3", "n1", "n2"}
	orderB := []string{"n2", "n3", "n1"}
	run := func(order []string) []impl.NodeEvent {
		b := boardLimit1()
		for _, id := range order {
			if err := b.RegisterNode(impl.NodeDef{NodeID: id, Yield: 2, ClaimTicks: 2, RespawnTicks: 2}); err != nil {
				t.Fatalf("register %s: %v", id, err)
			}
			if _, err := b.Claim(id, "p1"); err != nil {
				t.Fatalf("claim %s: %v", id, err)
			}
		}
		evs, err := b.AdvanceTo(4)
		if err != nil {
			t.Fatalf("advance: %v", err)
		}
		return evs
	}
	a := run(orderA)
	b := run(orderB)
	if len(a) != len(b) {
		t.Fatalf("event count differs: %d vs %d", len(a), len(b))
	}
	wantOrder := []string{"n1", "n2", "n3", "n1", "n2", "n3"}
	for i, ev := range a {
		if ev.NodeID != wantOrder[i] || b[i].NodeID != wantOrder[i] {
			t.Fatalf("position %d got %s/%s want %s", i, ev.NodeID, b[i].NodeID, wantOrder[i])
		}
		if ev.Kind != impl.EventClaimExpired {
			t.Fatalf("event %d kind = %s, want claim_expired", i, ev.Kind)
		}
	}
}

func TestExtraEventLogDropsOldest(t *testing.T) {
	b := boardLimit1()
	if err := b.RegisterNode(impl.NodeDef{NodeID: "x", Yield: 1, ClaimTicks: 5, RespawnTicks: 5}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := b.Claim("x", "p1"); err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
		if err := b.Release("x", "p1"); err != nil {
			t.Fatalf("release %d: %v", i, err)
		}
	}
	evs := b.Events()
	if len(evs) != 4 {
		t.Fatalf("retained events = %d, want 4", len(evs))
	}
	for i, ev := range evs {
		wantKind := impl.EventClaimed
		if i%2 == 1 {
			wantKind = impl.EventReleased
		}
		if ev.Kind != wantKind {
			t.Fatalf("ev[%d] = %s, want %s (oldest dropped)", i, ev.Kind, wantKind)
		}
	}
	evs[0] = impl.NodeEvent{Kind: "mutated"}
	if again := b.Events(); again[0].Kind == "mutated" {
		t.Fatal("Events() must return a defensive copy")
	}
}

func TestExtraClaimValidationAndDepletedBusy(t *testing.T) {
	b := boardLimit1()
	if err := b.RegisterNode(impl.NodeDef{NodeID: "ore", Yield: 5, ClaimTicks: 3, RespawnTicks: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Claim("ore", ""); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("empty player claim = %v, want ErrInvalidPlayer", err)
	}
	if _, err := b.Claim("ore", "p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Harvest("ore", "p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Claim("ore", "p2"); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("depleted claim = %v, want ErrNodeBusy", err)
	}
	if err := b.ResetBudget(""); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("empty reset = %v, want ErrInvalidPlayer", err)
	}
	if got := b.PendingClaims("p1"); got != 0 {
		t.Fatalf("pending after harvest = %d, want 0", got)
	}
}

func TestExtraConcurrentClaimDifferentPlayersOneWinner(t *testing.T) {
	b := boardLimit1()
	if err := b.RegisterNode(impl.NodeDef{NodeID: "ore", Yield: 5, ClaimTicks: 3, RespawnTicks: 2}); err != nil {
		t.Fatal(err)
	}
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := b.Claim("ore", "player")
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	won := 0
	for err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, impl.ErrNodeBusy):
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("winners = %d, want 1", won)
	}
	st, _ := b.Node("ore")
	if st.Status != impl.NodeClaimed || st.Claimant != "player" {
		t.Fatalf("state after race = %+v", st)
	}
}

func TestExtraRestoreBadPayloadKeepsState(t *testing.T) {
	b := boardLimit1()
	if err := b.RegisterNode(impl.NodeDef{NodeID: "ore", Yield: 5, ClaimTicks: 3, RespawnTicks: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Claim("ore", "p1"); err != nil {
		t.Fatal(err)
	}
	for _, payload := range [][]byte{nil, []byte(""), []byte("{bad json")} {
		if err := b.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%v) = %v, want ErrBadSnapshot", payload, err)
		}
	}
	st, ok := b.Node("ore")
	if !ok || st.Status != impl.NodeClaimed || st.ClaimExpiresAt != 3 {
		t.Fatalf("state after bad restores = %+v ok=%v", st, ok)
	}
}
