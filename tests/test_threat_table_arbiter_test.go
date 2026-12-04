package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-game-dev-02"
)

var threatNow = time.Date(2026, 10, 2, 20, 0, 0, 0, time.UTC)

func newThreatTable() *impl.ThreatTableArbiter {
	t := impl.NewThreatTableArbiter(impl.ThreatConfig{
		MaxActors:         6,
		MaxThreatPerActor: 10000,
		SwitchPercent:     110,
	})
	t.SetNow(threatNow)
	return t
}

func mustJoin(t *testing.T, table *impl.ThreatTableArbiter, actor string) {
	t.Helper()
	if err := table.JoinEncounter(actor); err != nil {
		t.Fatalf("JoinEncounter(%q) failed: %v", actor, err)
	}
}

func mustAdd(t *testing.T, table *impl.ThreatTableArbiter, actor string, amount int64) {
	t.Helper()
	if err := table.AddThreat(actor, amount); err != nil {
		t.Fatalf("AddThreat(%q, %d) failed: %v", actor, amount, err)
	}
}

func TestJoinEncounterAssignsOrder(t *testing.T) {
	table := newThreatTable()
	if got := table.CurrentTarget(); got != "" {
		t.Fatalf("empty target = %q", got)
	}
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	rows := table.Table()
	if len(rows) != 2 {
		t.Fatalf("table rows = %d, want 2", len(rows))
	}
	if rows[0].ActorID != "alpha" || rows[0].JoinSeq != 1 || rows[0].Threat != 0 {
		t.Fatalf("first row = %+v, want alpha seq 1 zero threat", rows[0])
	}
	if rows[1].ActorID != "beta" || rows[1].JoinSeq != 2 {
		t.Fatalf("second row = %+v, want beta seq 2", rows[1])
	}
	if err := table.JoinEncounter("alpha"); !errors.Is(err, impl.ErrActorExists) {
		t.Fatalf("duplicate join error = %v, want ErrActorExists", err)
	}
	if err := table.JoinEncounter(" "); !errors.Is(err, impl.ErrInvalidActor) {
		t.Fatalf("blank join error = %v, want ErrInvalidActor", err)
	}
}

func TestJoinEncounterEnforcesActorLimit(t *testing.T) {
	table := impl.NewThreatTableArbiter(impl.ThreatConfig{
		MaxActors:         2,
		MaxThreatPerActor: 1000,
		SwitchPercent:     110,
	})
	table.SetNow(threatNow)
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	if err := table.JoinEncounter("gamma"); !errors.Is(err, impl.ErrActorLimit) {
		t.Fatalf("over actor limit error = %v, want ErrActorLimit", err)
	}
}

func TestAddThreatAccumulatesAndCaps(t *testing.T) {
	table := impl.NewThreatTableArbiter(impl.ThreatConfig{
		MaxActors:         4,
		MaxThreatPerActor: 1000,
		SwitchPercent:     110,
	})
	table.SetNow(threatNow)
	mustJoin(t, table, "alpha")
	mustAdd(t, table, "alpha", 600)
	mustAdd(t, table, "alpha", 600)
	value, ok := table.ThreatOf("alpha")
	if !ok || value != 1000 {
		t.Fatalf("threat = %d, %v; want capped 1000", value, ok)
	}
	mustAdd(t, table, "alpha", 50)
	value, _ = table.ThreatOf("alpha")
	if value != 1000 {
		t.Fatalf("threat after post-cap add = %d, want 1000", value)
	}
	rows := table.Table()
	if len(rows) != 1 || rows[0].Threat != 1000 || rows[0].ActorID != "alpha" {
		t.Fatalf("rows = %+v, want capped alpha", rows)
	}
}

func TestAddThreatRejectsInvalidActorAndAmount(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	if err := table.AddThreat("missing", 10); !errors.Is(err, impl.ErrActorNotFound) {
		t.Fatalf("unknown actor error = %v, want ErrActorNotFound", err)
	}
	if err := table.AddThreat("alpha", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if err := table.AddThreat("alpha", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative amount error = %v, want ErrInvalidAmount", err)
	}
}

func TestFirstThreatSelectsTarget(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 50)
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("first target = %q, want alpha", got)
	}
	mustAdd(t, table, "beta", 10)
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("target after small beta threat = %q, want alpha", got)
	}
}

func TestSwitchHysteresisAtBoundary(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 109)
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("target at 109%% = %q, want alpha", got)
	}
	mustAdd(t, table, "beta", 1)
	if got := table.CurrentTarget(); got != "beta" {
		t.Fatalf("target at 110%% = %q, want beta", got)
	}
}

func TestTauntForcesTargetAndRejectsSecondTaunt(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 10)
	if err := table.Taunt("beta", 5*time.Second); err != nil {
		t.Fatalf("Taunt failed: %v", err)
	}
	if got := table.CurrentTarget(); got != "beta" {
		t.Fatalf("taunted target = %q, want beta", got)
	}
	mustAdd(t, table, "alpha", 10000)
	if got := table.CurrentTarget(); got != "beta" {
		t.Fatalf("target during taunt = %q, want beta", got)
	}
	if err := table.Taunt("alpha", time.Second); !errors.Is(err, impl.ErrTauntActive) {
		t.Fatalf("second taunt error = %v, want ErrTauntActive", err)
	}
	if err := table.Taunt("missing", time.Second); !errors.Is(err, impl.ErrActorNotFound) {
		t.Fatalf("unknown taunt error = %v, want ErrActorNotFound", err)
	}
	if err := table.Taunt("alpha", 0); !errors.Is(err, impl.ErrTauntActive) && !errors.Is(err, impl.ErrInvalidTaunt) {
		t.Fatalf("zero duration error = %v, want ErrInvalidTaunt", err)
	}
}

func TestTauntExpiryReevaluatesTarget(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 10)
	if err := table.Taunt("beta", 5*time.Second); err != nil {
		t.Fatalf("Taunt failed: %v", err)
	}
	table.SetNow(threatNow.Add(5 * time.Second))
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("target at taunt expiry = %q, want alpha", got)
	}
	rows := table.Table()
	for _, row := range rows {
		if row.Taunting {
			t.Fatalf("row still taunting at expiry: %+v", row)
		}
	}
}

func TestDropThreatAndReevaluation(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 100)
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("initial target = %q, want alpha by join order", got)
	}
	if err := table.DropThreat("alpha", 50); err != nil {
		t.Fatalf("DropThreat failed: %v", err)
	}
	if value, _ := table.ThreatOf("alpha"); value != 50 {
		t.Fatalf("alpha threat = %d, want 50", value)
	}
	if got := table.CurrentTarget(); got != "beta" {
		t.Fatalf("target after drop = %q, want beta", got)
	}
	if err := table.DropThreat("alpha", -1); !errors.Is(err, impl.ErrInvalidPercent) {
		t.Fatalf("negative percent error = %v, want ErrInvalidPercent", err)
	}
	if err := table.DropThreat("alpha", 101); !errors.Is(err, impl.ErrInvalidPercent) {
		t.Fatalf("over percent error = %v, want ErrInvalidPercent", err)
	}
	if err := table.DropThreat("beta", 100); err != nil {
		t.Fatalf("full drop failed: %v", err)
	}
	if value, _ := table.ThreatOf("beta"); value != 0 {
		t.Fatalf("beta threat = %d, want 0", value)
	}
}

func TestTransferThreatIsAtomic(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 300)
	mustAdd(t, table, "beta", 100)
	if err := table.TransferThreat("alpha", "beta", 200); err != nil {
		t.Fatalf("TransferThreat failed: %v", err)
	}
	alpha, _ := table.ThreatOf("alpha")
	beta, _ := table.ThreatOf("beta")
	if alpha != 100 || beta != 300 {
		t.Fatalf("after transfer alpha=%d beta=%d, want 100/300", alpha, beta)
	}
	if got := table.CurrentTarget(); got != "beta" {
		t.Fatalf("target after transfer = %q, want beta", got)
	}
	if err := table.TransferThreat("alpha", "beta", 1000); !errors.Is(err, impl.ErrInsufficientThreat) {
		t.Fatalf("insufficient transfer error = %v, want ErrInsufficientThreat", err)
	}
	if err := table.TransferThreat("alpha", "alpha", 10); !errors.Is(err, impl.ErrSameActor) {
		t.Fatalf("self transfer error = %v, want ErrSameActor", err)
	}
	if err := table.TransferThreat("alpha", "beta", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero transfer error = %v, want ErrInvalidAmount", err)
	}
	if err := table.TransferThreat("missing", "beta", 10); !errors.Is(err, impl.ErrActorNotFound) {
		t.Fatalf("missing source error = %v, want ErrActorNotFound", err)
	}
}

func TestLeaveEncounterRepairsTarget(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustJoin(t, table, "gamma")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 50)
	mustAdd(t, table, "gamma", 40)
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("initial target = %q, want alpha", got)
	}
	if err := table.LeaveEncounter("beta"); err != nil {
		t.Fatalf("leave beta failed: %v", err)
	}
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("target after non-target leave = %q, want alpha", got)
	}
	if err := table.LeaveEncounter("alpha"); err != nil {
		t.Fatalf("leave alpha failed: %v", err)
	}
	if got := table.CurrentTarget(); got != "gamma" {
		t.Fatalf("target after target leave = %q, want gamma", got)
	}
	if _, ok := table.ThreatOf("alpha"); ok {
		t.Fatal("alpha still in encounter")
	}
	if err := table.LeaveEncounter("missing"); !errors.Is(err, impl.ErrActorNotFound) {
		t.Fatalf("missing leave error = %v, want ErrActorNotFound", err)
	}
}

func TestTableOrderAndReset(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustJoin(t, table, "gamma")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 100)
	mustAdd(t, table, "gamma", 50)
	rows := table.Table()
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	want := []string{"alpha", "beta", "gamma"}
	for i, id := range want {
		if rows[i].ActorID != id {
			t.Fatalf("row %d = %q, want %q", i, rows[i].ActorID, id)
		}
		if rows[i].Taunting {
			t.Fatalf("row %d unexpectedly taunting", i)
		}
	}
	if got := table.Reset(); got != 3 {
		t.Fatalf("reset count = %d, want 3", got)
	}
	if got := len(table.Table()); got != 0 {
		t.Fatalf("rows after reset = %d, want 0", got)
	}
	if got := table.CurrentTarget(); got != "" {
		t.Fatalf("target after reset = %q, want empty", got)
	}
	if _, ok := table.ThreatOf("alpha"); ok {
		t.Fatal("alpha survived reset")
	}
	mustJoin(t, table, "delta")
	if rows := table.Table(); len(rows) != 1 || rows[0].JoinSeq != 1 {
		t.Fatalf("post-reset join = %+v, want seq 1", rows)
	}
}

func TestSnapshotRestorePreservesTaunt(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 300)
	mustAdd(t, table, "beta", 150)
	if err := table.Taunt("beta", 5*time.Second); err != nil {
		t.Fatalf("Taunt failed: %v", err)
	}
	data, err := table.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newThreatTable()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(threatNow)
	if got := restored.CurrentTarget(); got != "beta" {
		t.Fatalf("restored target = %q, want beta", got)
	}
	rows := restored.Table()
	if len(rows) != 2 || rows[0].ActorID != "alpha" || rows[0].Threat != 300 {
		t.Fatalf("restored rows = %+v, want alpha 300 first", rows)
	}
	for _, row := range rows {
		if row.ActorID == "beta" && !row.Taunting {
			t.Fatalf("restored beta not taunting: %+v", row)
		}
	}
	restored.SetNow(threatNow.Add(5 * time.Second))
	if got := restored.CurrentTarget(); got != "alpha" {
		t.Fatalf("target after restored taunt expiry = %q, want alpha", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	table := newThreatTable()
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 100)
	mustAdd(t, table, "beta", 50)
	data, err := table.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := table.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := table.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := table.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated restore error = %v, want ErrBadSnapshot", err)
	}
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("target after bad restore = %q, want alpha", got)
	}
	if rows := table.Table(); len(rows) != 2 {
		t.Fatalf("rows after bad restore = %d, want 2", len(rows))
	}
}

func TestConcurrentThreatAndTaunt(t *testing.T) {
	table := impl.NewThreatTableArbiter(impl.ThreatConfig{
		MaxActors:         4,
		MaxThreatPerActor: 100000,
		SwitchPercent:     110,
	})
	table.SetNow(threatNow)
	mustJoin(t, table, "alpha")
	mustJoin(t, table, "beta")
	mustAdd(t, table, "alpha", 1000)
	const workers = 20
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = table.AddThreat("alpha", 10)
		}()
		go func() {
			defer wg.Done()
			_ = table.AddThreat("beta", 10)
		}()
	}
	wg.Wait()
	alpha, _ := table.ThreatOf("alpha")
	beta, _ := table.ThreatOf("beta")
	if alpha != 1200 || beta != 200 {
		t.Fatalf("concurrent totals = %d/%d, want 1200/200", alpha, beta)
	}
	if got := table.CurrentTarget(); got != "alpha" {
		t.Fatalf("target after concurrent adds = %q, want alpha", got)
	}
	errs := make(chan error, 2)
	var tauntWG sync.WaitGroup
	for _, actor := range []string{"alpha", "beta"} {
		tauntWG.Add(1)
		go func(id string) {
			defer tauntWG.Done()
			errs <- table.Taunt(id, time.Second)
		}(actor)
	}
	tauntWG.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrTauntActive):
		default:
			t.Fatalf("concurrent taunt error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("taunt winners = %d, want 1", wins)
	}
}
