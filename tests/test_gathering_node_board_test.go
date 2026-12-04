package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-20"
)

func newGatheringBoard() *impl.GatheringNodeBoard {
	return impl.NewGatheringNodeBoard(impl.BoardConfig{
		MaxNodes:           8,
		MaxClaimsPerPlayer: 2,
		YieldBudget:        10,
		EventLogLimit:      32,
	})
}

func gatheringNodeDef(nodeID string, yield int, claimTicks, respawnTicks uint64) impl.NodeDef {
	return impl.NodeDef{NodeID: nodeID, Yield: yield, ClaimTicks: claimTicks, RespawnTicks: respawnTicks}
}

func mustRegisterNode(t *testing.T, b *impl.GatheringNodeBoard, def impl.NodeDef) {
	t.Helper()
	if err := b.RegisterNode(def); err != nil {
		t.Fatalf("RegisterNode(%+v) failed: %v", def, err)
	}
}

func mustClaimNode(t *testing.T, b *impl.GatheringNodeBoard, nodeID, playerID string) impl.Claim {
	t.Helper()
	claim, err := b.Claim(nodeID, playerID)
	if err != nil {
		t.Fatalf("Claim(%q, %q) failed: %v", nodeID, playerID, err)
	}
	return claim
}

func mustNodeState(t *testing.T, b *impl.GatheringNodeBoard, nodeID string) impl.NodeState {
	t.Helper()
	state, ok := b.Node(nodeID)
	if !ok {
		t.Fatalf("Node(%q) not found", nodeID)
	}
	return state
}

func TestRegisterNodeRejectsInvalidAndDuplicate(t *testing.T) {
	b := newGatheringBoard()
	bad := []impl.NodeDef{
		gatheringNodeDef("", 5, 3, 4),
		gatheringNodeDef("ore", 0, 3, 4),
		gatheringNodeDef("ore", 5, 0, 4),
		gatheringNodeDef("ore", 5, 3, 0),
	}
	for _, def := range bad {
		if err := b.RegisterNode(def); !errors.Is(err, impl.ErrInvalidNode) {
			t.Fatalf("RegisterNode(%+v) error = %v, want ErrInvalidNode", def, err)
		}
	}
	valid := gatheringNodeDef("ore", 5, 3, 4)
	mustRegisterNode(t, b, valid)
	if got := b.NodeCount(); got != 1 {
		t.Fatalf("NodeCount = %d, want 1", got)
	}
	if err := b.RegisterNode(valid); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	small := impl.NewGatheringNodeBoard(impl.BoardConfig{
		MaxNodes:           1,
		MaxClaimsPerPlayer: 2,
		YieldBudget:        10,
		EventLogLimit:      8,
	})
	mustRegisterNode(t, small, gatheringNodeDef("a", 1, 1, 1))
	if err := small.RegisterNode(gatheringNodeDef("b", 1, 1, 1)); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("over-limit node error = %v, want ErrNodeLimit", err)
	}
}

func TestClaimReadyNode(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	claim := mustClaimNode(t, b, "ore", "p1")
	if claim.NodeID != "ore" || claim.PlayerID != "p1" || claim.ClaimedAt != 0 || claim.ExpiresAt != 5 {
		t.Fatalf("claim = %+v, want ore/p1 at 0 expiring 5", claim)
	}
	state := mustNodeState(t, b, "ore")
	if state.Status != impl.NodeClaimed || state.Claimant != "p1" || state.ClaimExpiresAt != 5 {
		t.Fatalf("node state = %+v, want claimed by p1 until 5", state)
	}
	if got := b.PendingClaims("p1"); got != 1 {
		t.Fatalf("pending claims = %d, want 1", got)
	}
	events := b.Events()
	if len(events) != 1 || events[0].Kind != impl.EventClaimed || events[0].NodeID != "ore" || events[0].PlayerID != "p1" {
		t.Fatalf("events = %+v, want one claimed event for ore/p1", events)
	}
}

func TestClaimBusyNodeIsRejected(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	mustClaimNode(t, b, "ore", "p1")
	if _, err := b.Claim("ore", "p2"); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("busy claim error = %v, want ErrNodeBusy", err)
	}
	state := mustNodeState(t, b, "ore")
	if state.Claimant != "p1" {
		t.Fatalf("claimant after rejected claim = %q, want p1", state.Claimant)
	}
	if got := b.PendingClaims("p2"); got != 0 {
		t.Fatalf("p2 pending claims = %d, want 0", got)
	}
}

func TestReleaseReturnsNodeToReady(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	mustClaimNode(t, b, "ore", "p1")
	if err := b.Release("ore", "p2"); !errors.Is(err, impl.ErrNotClaimant) {
		t.Fatalf("foreign release error = %v, want ErrNotClaimant", err)
	}
	if err := b.Release("ore", "p1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	state := mustNodeState(t, b, "ore")
	if state.Status != impl.NodeReady || state.Claimant != "" {
		t.Fatalf("node state after release = %+v, want ready with no claimant", state)
	}
	if got := b.PendingClaims("p1"); got != 0 {
		t.Fatalf("pending claims after release = %d, want 0", got)
	}
	if err := b.Release("ore", "p1"); !errors.Is(err, impl.ErrNodeNotClaimed) {
		t.Fatalf("second release error = %v, want ErrNodeNotClaimed", err)
	}
	events := b.Events()
	if len(events) != 2 || events[0].Kind != impl.EventClaimed || events[1].Kind != impl.EventReleased {
		t.Fatalf("events = %+v, want claimed then released", events)
	}
}

func TestHarvestCreditsYieldAndAnchorsRespawn(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	mustClaimNode(t, b, "ore", "p1")
	result, err := b.Harvest("ore", "p1")
	if err != nil {
		t.Fatalf("Harvest failed: %v", err)
	}
	if result.Yield != 6 || result.YieldUsed != 6 || result.YieldRemaining != 4 || result.ReadyAt != 3 {
		t.Fatalf("harvest result = %+v, want yield 6 used 6 remaining 4 respawn 3", result)
	}
	state := mustNodeState(t, b, "ore")
	if state.Status != impl.NodeDepleted || state.ReadyAt != 3 || state.Claimant != "" {
		t.Fatalf("node after harvest = %+v, want depleted respawning at 3", state)
	}
	if got := b.PendingClaims("p1"); got != 0 {
		t.Fatalf("pending claims after harvest = %d, want 0", got)
	}
	events := b.Events()
	if len(events) != 2 || events[1].Kind != impl.EventHarvested || events[1].PlayerID != "p1" {
		t.Fatalf("events = %+v, want harvested event second", events)
	}
}

func TestHarvestRequiresClaimant(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	if _, err := b.Harvest("ore", "p1"); !errors.Is(err, impl.ErrNodeNotClaimed) {
		t.Fatalf("unclaimed harvest error = %v, want ErrNodeNotClaimed", err)
	}
	mustClaimNode(t, b, "ore", "p1")
	if _, err := b.Harvest("ore", "p2"); !errors.Is(err, impl.ErrNotClaimant) {
		t.Fatalf("foreign harvest error = %v, want ErrNotClaimant", err)
	}
	state := mustNodeState(t, b, "ore")
	if state.Status != impl.NodeClaimed || state.Claimant != "p1" {
		t.Fatalf("node after rejected harvest = %+v, want still claimed by p1", state)
	}
	used, _ := b.PlayerYield("p2")
	if used != 0 {
		t.Fatalf("p2 used yield = %d, want 0", used)
	}
}

func TestYieldBudgetRejectsHarvestAndResetClearsUsed(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore-a", 6, 5, 3))
	mustRegisterNode(t, b, gatheringNodeDef("ore-b", 6, 5, 3))
	mustClaimNode(t, b, "ore-a", "p1")
	if _, err := b.Harvest("ore-a", "p1"); err != nil {
		t.Fatalf("first Harvest failed: %v", err)
	}
	mustClaimNode(t, b, "ore-b", "p1")
	if _, err := b.Harvest("ore-b", "p1"); !errors.Is(err, impl.ErrYieldBudget) {
		t.Fatalf("over-budget harvest error = %v, want ErrYieldBudget", err)
	}
	used, remaining := b.PlayerYield("p1")
	if used != 6 || remaining != 4 {
		t.Fatalf("yield after rejected harvest = %d/%d, want 6 used and 4 remaining", used, remaining)
	}
	if err := b.ResetBudget("p1"); err != nil {
		t.Fatalf("ResetBudget failed: %v", err)
	}
	used, remaining = b.PlayerYield("p1")
	if used != 0 || remaining != 10 {
		t.Fatalf("yield after reset = %d/%d, want 0 used and 10 remaining", used, remaining)
	}
}

func TestClaimLimitPerPlayer(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore-a", 2, 5, 3))
	mustRegisterNode(t, b, gatheringNodeDef("ore-b", 2, 5, 3))
	mustRegisterNode(t, b, gatheringNodeDef("ore-c", 2, 5, 3))
	mustClaimNode(t, b, "ore-a", "p1")
	mustClaimNode(t, b, "ore-b", "p1")
	if _, err := b.Claim("ore-c", "p1"); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("over-limit claim error = %v, want ErrClaimLimit", err)
	}
	if got := b.PendingClaims("p1"); got != 2 {
		t.Fatalf("pending claims at limit = %d, want 2", got)
	}
	if err := b.Release("ore-a", "p1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if _, err := b.Claim("ore-c", "p1"); err != nil {
		t.Fatalf("claim after freeing slot failed: %v", err)
	}
	if got := b.PendingClaims("p1"); got != 2 {
		t.Fatalf("pending claims after replacement = %d, want 2", got)
	}
}

func TestClaimExpiresAtExactTick(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	mustClaimNode(t, b, "ore", "p1")
	events, err := b.AdvanceTo(4)
	if err != nil {
		t.Fatalf("AdvanceTo(4) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events before expiry = %d, want 0", len(events))
	}
	if state := mustNodeState(t, b, "ore"); state.Status != impl.NodeClaimed {
		t.Fatalf("node before expiry = %+v, want claimed", state)
	}
	events, err = b.AdvanceTo(5)
	if err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	if len(events) != 1 || events[0].Kind != impl.EventClaimExpired || events[0].Tick != 5 || events[0].PlayerID != "p1" {
		t.Fatalf("expiry events = %+v, want one claim_expired at 5", events)
	}
	state := mustNodeState(t, b, "ore")
	if state.Status != impl.NodeReady || state.Claimant != "" {
		t.Fatalf("node at expiry = %+v, want ready", state)
	}
	if got := b.PendingClaims("p1"); got != 0 {
		t.Fatalf("pending claims at expiry = %d, want 0", got)
	}
}

func TestRespawnAtExactTick(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	if _, err := b.AdvanceTo(2); err != nil {
		t.Fatalf("AdvanceTo(2) failed: %v", err)
	}
	mustClaimNode(t, b, "ore", "p1")
	result, err := b.Harvest("ore", "p1")
	if err != nil {
		t.Fatalf("Harvest failed: %v", err)
	}
	if result.ReadyAt != 5 {
		t.Fatalf("respawn anchor = %d, want 5", result.ReadyAt)
	}
	if _, err := b.AdvanceTo(4); err != nil {
		t.Fatalf("AdvanceTo(4) failed: %v", err)
	}
	if state := mustNodeState(t, b, "ore"); state.Status != impl.NodeDepleted {
		t.Fatalf("node before respawn = %+v, want depleted", state)
	}
	events, err := b.AdvanceTo(5)
	if err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	if len(events) != 1 || events[0].Kind != impl.EventRespawned || events[0].Tick != 5 {
		t.Fatalf("respawn events = %+v, want one respawned at 5", events)
	}
	if state := mustNodeState(t, b, "ore"); state.Status != impl.NodeReady {
		t.Fatalf("node at respawn = %+v, want ready", state)
	}
}

func TestAdvanceRejectsTickRegression(t *testing.T) {
	b := newGatheringBoard()
	if _, err := b.AdvanceTo(10); err != nil {
		t.Fatalf("AdvanceTo(10) failed: %v", err)
	}
	if _, err := b.AdvanceTo(9); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("AdvanceTo(9) error = %v, want ErrTickRegression", err)
	}
	if got := b.Tick(); got != 10 {
		t.Fatalf("Tick = %d, want 10", got)
	}
	events, err := b.AdvanceTo(10)
	if err != nil || len(events) != 0 {
		t.Fatalf("AdvanceTo(10) again = %d events, %v; want 0, nil", len(events), err)
	}
}

func TestConcurrentClaimHasSingleWinner(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Claim("ore", "p1")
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
		case errors.Is(err, impl.ErrNodeBusy):
		default:
			t.Fatalf("concurrent claim error = %v, want ErrNodeBusy", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted claims = %d, want exactly 1", accepted)
	}
	if got := b.PendingClaims("p1"); got != 1 {
		t.Fatalf("pending claims after race = %d, want 1", got)
	}
	if state := mustNodeState(t, b, "ore"); state.Claimant != "p1" {
		t.Fatalf("claimant after race = %q, want p1", state.Claimant)
	}
}

func TestEventsCanBeCleared(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore", 6, 5, 3))
	mustClaimNode(t, b, "ore", "p1")
	if err := b.Release("ore", "p1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	events := b.Events()
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	b.ClearEvents()
	if got := len(b.Events()); got != 0 {
		t.Fatalf("events after clear = %d, want 0", got)
	}
}

func TestUnknownNodeErrors(t *testing.T) {
	b := newGatheringBoard()
	if _, ok := b.Node("missing"); ok {
		t.Fatal("Node(missing) = found, want missing")
	}
	if _, err := b.Claim("missing", "p1"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("claim unknown node error = %v, want ErrUnknownNode", err)
	}
	if _, err := b.Harvest("missing", "p1"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("harvest unknown node error = %v, want ErrUnknownNode", err)
	}
	if err := b.Release("missing", "p1"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("release unknown node error = %v, want ErrUnknownNode", err)
	}
}

func TestSnapshotRestorePreservesClaimsBudgetsAndRespawn(t *testing.T) {
	b := newGatheringBoard()
	mustRegisterNode(t, b, gatheringNodeDef("ore-a", 6, 5, 3))
	mustRegisterNode(t, b, gatheringNodeDef("ore-b", 6, 5, 3))
	if _, err := b.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	mustClaimNode(t, b, "ore-a", "p1")
	mustClaimNode(t, b, "ore-b", "p1")
	if _, err := b.Harvest("ore-b", "p1"); err != nil {
		t.Fatalf("Harvest(ore-b) failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGatheringBoard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Tick(); got != 5 {
		t.Fatalf("restored tick = %d, want 5", got)
	}
	claimed := mustNodeState(t, restored, "ore-a")
	if claimed.Status != impl.NodeClaimed || claimed.Claimant != "p1" || claimed.ClaimExpiresAt != 10 {
		t.Fatalf("restored claimed node = %+v, want claimed by p1 until 10", claimed)
	}
	depleted := mustNodeState(t, restored, "ore-b")
	if depleted.Status != impl.NodeDepleted || depleted.ReadyAt != 8 {
		t.Fatalf("restored depleted node = %+v, want depleted until 8", depleted)
	}
	if got := restored.PendingClaims("p1"); got != 1 {
		t.Fatalf("restored pending claims = %d, want 1", got)
	}
	used, remaining := restored.PlayerYield("p1")
	if used != 6 || remaining != 4 {
		t.Fatalf("restored yield = %d/%d, want 6 used and 4 remaining", used, remaining)
	}
	events, err := restored.AdvanceTo(8)
	if err != nil {
		t.Fatalf("AdvanceTo(8) after restore failed: %v", err)
	}
	if len(events) != 1 || events[0].Kind != impl.EventRespawned || events[0].NodeID != "ore-b" {
		t.Fatalf("restored respawn events = %+v, want ore-b respawned", events)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if state := mustNodeState(t, restored, "ore-a"); state.Status != impl.NodeClaimed {
		t.Fatalf("ore-a after malformed restore = %+v, want claimed", state)
	}
}
