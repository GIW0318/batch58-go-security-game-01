package task

import (
	"errors"
	"testing"
	"time"
)

var extraNow = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

func newExtraArbiter(depth int) *KernelModuleArbiter {
	a := NewKernelModuleArbiter(ModuleArbiterConfig{
		MaxLoaded:          8,
		ApprovalTTL:        10 * time.Minute,
		MaxDependencyDepth: depth,
		TrustedSigners:     []string{"signer-a"},
	})
	a.SetNow(extraNow)
	return a
}

func extraRequest(name string, deps ...string) ModuleRequest {
	return ModuleRequest{
		Name:       name,
		Version:    "1.0.0",
		DependsOn:  deps,
		Parameters: map[string]string{"mode": "safe"},
		Signature:  "sig-" + name,
		Signer:     "signer-a",
		SignedAt:   extraNow.Add(-time.Minute),
	}
}

func extraLoad(t *testing.T, a *KernelModuleArbiter, name string, deps ...string) ModuleRecord {
	t.Helper()
	if _, err := a.Request(extraRequest(name, deps...)); err != nil {
		t.Fatalf("Request(%s): %v", name, err)
	}
	rec, err := a.Commit(name)
	if err != nil {
		t.Fatalf("Commit(%s): %v", name, err)
	}
	return rec
}

func TestExtraFutureSignatureRejected(t *testing.T) {
	a := newExtraArbiter(3)
	req := extraRequest("future")
	req.SignedAt = extraNow.Add(time.Minute)
	if _, err := a.Request(req); !errors.Is(err, ErrSignatureStale) {
		t.Fatalf("future signature error = %v, want ErrSignatureStale", err)
	}
}

func TestExtraSignatureAtTTLBoundaryAccepted(t *testing.T) {
	a := newExtraArbiter(3)
	req := extraRequest("boundary")
	req.SignedAt = extraNow.Add(-10 * time.Minute)
	if _, err := a.Request(req); err != nil {
		t.Fatalf("signature exactly at TTL boundary should be accepted, got %v", err)
	}
}

func TestExtraRequestReplacementWins(t *testing.T) {
	a := newExtraArbiter(3)
	first := extraRequest("dup")
	first.Parameters = map[string]string{"mode": "first"}
	if _, err := a.Request(first); err != nil {
		t.Fatal(err)
	}
	second := extraRequest("dup")
	second.Parameters = map[string]string{"mode": "second"}
	decision, err := a.Request(second)
	if err != nil {
		t.Fatal(err)
	}
	if len(decision.Requires) != 0 {
		t.Fatalf("decision requires = %v", decision.Requires)
	}
	if got := a.ApprovalCount(); got != 1 {
		t.Fatalf("approval count after replacement = %d, want 1", got)
	}
	rec, err := a.Commit("dup")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Generation != 1 || rec.Parameters["mode"] != "second" {
		t.Fatalf("committed record = %+v, want gen1 mode=second", rec)
	}
	if a.LoadedCount() != 1 || a.ApprovalCount() != 0 {
		t.Fatalf("counts loaded=%d approvals=%d", a.LoadedCount(), a.ApprovalCount())
	}
	if _, err := a.Commit("dup"); !errors.Is(err, ErrModuleLoaded) {
		t.Fatalf("second commit error = %v, want ErrModuleLoaded", err)
	}
}

func TestExtraReloadBumpsGenerationAndOldLeaseStale(t *testing.T) {
	a := newExtraArbiter(3)
	rec := extraLoad(t, a, "alpha")
	if rec.Generation != 1 {
		t.Fatalf("first generation = %d, want 1", rec.Generation)
	}
	oldLease, err := a.AcquireUse("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if oldLease.Generation != 1 {
		t.Fatalf("lease generation = %d, want 1", oldLease.Generation)
	}
	if a.InUseCount("alpha") != 1 {
		t.Fatalf("in-use = %d, want 1", a.InUseCount("alpha"))
	}
	if err := a.ReleaseUse(oldLease.LeaseID); err != nil {
		t.Fatal(err)
	}
	if err := a.Unload("alpha"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Lookup("alpha"); ok {
		t.Fatal("alpha still lookupable after unload")
	}
	reloaded := extraLoad(t, a, "alpha")
	if reloaded.Generation != 2 {
		t.Fatalf("reload generation = %d, want 2", reloaded.Generation)
	}
	if err := a.ReleaseUse(oldLease.LeaseID); !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("old lease release after reload = %v, want ErrLeaseStale", err)
	}
	if a.InUseCount("alpha") != 0 {
		t.Fatalf("old lease must not touch new generation count, got %d", a.InUseCount("alpha"))
	}
	newLease, err := a.AcquireUse("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if newLease.Generation != 2 {
		t.Fatalf("new lease generation = %d, want 2", newLease.Generation)
	}
	if a.InUseCount("alpha") != 1 {
		t.Fatalf("in-use after new lease = %d, want 1", a.InUseCount("alpha"))
	}
	if err := a.ReleaseUse(newLease.LeaseID); err != nil {
		t.Fatal(err)
	}
	if a.InUseCount("alpha") != 0 {
		t.Fatalf("in-use after release = %d, want 0", a.InUseCount("alpha"))
	}
}

func TestExtraSnapshotPendingApprovalUsesAbsoluteExpiry(t *testing.T) {
	source := newExtraArbiter(3)
	extraLoad(t, source, "dep")
	if _, err := source.Request(extraRequest("pending", "dep")); err != nil {
		t.Fatal(err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := NewKernelModuleArbiter(ModuleArbiterConfig{
		MaxLoaded: 8, ApprovalTTL: 10 * time.Minute, MaxDependencyDepth: 3,
		TrustedSigners: []string{"signer-a"},
	})
	restored.SetNow(extraNow)
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	restored.SetNow(extraNow.Add(10 * time.Minute))
	if _, err := restored.Commit("pending"); !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("commit at absolute expiry error = %v, want ErrApprovalExpired", err)
	}
	restored.SetNow(extraNow.Add(9 * time.Minute))
	rec, err := restored.Commit("pending")
	if err != nil {
		t.Fatalf("commit before expiry after restore failed: %v", err)
	}
	if rec.Name != "pending" || rec.Signer != "signer-a" || len(rec.DependsOn) != 1 || rec.DependsOn[0] != "dep" {
		t.Fatalf("restored approval record = %+v", rec)
	}
}

func TestExtraRestoreReplacesWholeStateAndBadPayloadKeepsIt(t *testing.T) {
	source := newExtraArbiter(3)
	extraLoad(t, source, "base")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	target := newExtraArbiter(3)
	extraLoad(t, target, "other")
	if err := target.Restore(data); err != nil {
		t.Fatal(err)
	}
	if _, ok := target.Lookup("base"); !ok {
		t.Fatal("base missing after restore")
	}
	if _, ok := target.Lookup("other"); ok {
		t.Fatal("stale module other survived whole-state restore")
	}
	before := target.LoadedModules()
	if err := target.Restore([]byte("{broken")); !errors.Is(err, ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	after := target.LoadedModules()
	if len(after) != len(before) || after[0].Name != before[0].Name {
		t.Fatalf("state changed after bad restore: before=%+v after=%+v", before, after)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)-1] = 'x'
	if err := target.Restore(corrupt); !errors.Is(err, ErrBadSnapshot) {
		t.Fatalf("tampered snapshot error = %v, want ErrBadSnapshot", err)
	}
	if target.LoadedCount() != 1 {
		t.Fatalf("loaded count after tampered restore = %d, want 1", target.LoadedCount())
	}
}

func TestExtraReturnedCopiesAreIndependent(t *testing.T) {
	a := newExtraArbiter(3)
	extraLoad(t, a, "base")
	req := extraRequest("alpha", "base")
	req.Parameters["mode"] = "initial"
	if _, err := a.Request(req); err != nil {
		t.Fatal(err)
	}
	req.Parameters["mode"] = "mutated-after-request"
	req.DependsOn[0] = "mutated-dep"
	rec, err := a.Commit("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Parameters["mode"] != "initial" || rec.DependsOn[0] != "base" {
		t.Fatalf("internal state aliased request input: %+v", rec)
	}
	rec.Parameters["mode"] = "caller-hack"
	rec.DependsOn[0] = "caller-hack"
	again, ok := a.Lookup("alpha")
	if !ok || again.Parameters["mode"] != "initial" || again.DependsOn[0] != "base" {
		t.Fatalf("Lookup returned aliased state: %+v ok=%v", again, ok)
	}
	all := a.LoadedModules()
	all[0].Parameters["mode"] = "list-hack"
	if refreshed, _ := a.Lookup(all[0].Name); refreshed.Parameters["mode"] == "list-hack" {
		t.Fatal("LoadedModules result aliases internal state")
	}
	cfg := a.Config()
	cfg.TrustedSigners[0] = "signer-evil"
	if got := a.Config().TrustedSigners[0]; got != "signer-a" {
		t.Fatalf("Config returned aliased trusted signers: %q", got)
	}
}

func TestExtraCycleThroughPendingApprovals(t *testing.T) {
	a := newExtraArbiter(3)
	if _, err := a.Request(extraRequest("a", "b")); err != nil {
		t.Fatalf("Request a->b failed: %v", err)
	}
	if _, err := a.Request(extraRequest("b", "a")); !errors.Is(err, ErrDependencyCycle) {
		t.Fatalf("pending cycle error = %v, want ErrDependencyCycle", err)
	}
}

func TestExtraDepthThroughPendingChain(t *testing.T) {
	a := newExtraArbiter(2)
	for _, name := range []string{"x1", "x2", "x3"} {
		dep := map[string]string{"x1": "x2", "x2": "x3", "x3": "x4"}[name]
		if _, err := a.Request(extraRequest(name, dep)); err != nil {
			t.Fatalf("Request %s -> %s failed: %v", name, dep, err)
		}
	}
	if _, err := a.Request(extraRequest("x4")); err != nil {
		t.Fatalf("Request x4 failed: %v", err)
	}
	if _, err := a.Request(extraRequest("top", "x1")); !errors.Is(err, ErrDependencyDepth) {
		t.Fatalf("pending deep chain error = %v, want ErrDependencyDepth", err)
	}
}

func TestExtraNotFoundAndDiscardErrors(t *testing.T) {
	a := newExtraArbiter(3)
	if _, err := a.AcquireUse("ghost"); !errors.Is(err, ErrModuleNotFound) {
		t.Fatalf("AcquireUse unknown = %v, want ErrModuleNotFound", err)
	}
	if err := a.Unload("ghost"); !errors.Is(err, ErrModuleNotFound) {
		t.Fatalf("Unload unknown = %v, want ErrModuleNotFound", err)
	}
	if err := a.Discard("ghost"); !errors.Is(err, ErrApprovalNotFound) {
		t.Fatalf("Discard missing = %v, want ErrApprovalNotFound", err)
	}
	if err := a.ReleaseUse("nope"); !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("ReleaseUse unknown = %v, want ErrLeaseStale", err)
	}
}

func TestExtraStatsReflectsState(t *testing.T) {
	a := newExtraArbiter(3)
	extraLoad(t, a, "alpha")
	if _, err := a.Request(extraRequest("beta")); err != nil {
		t.Fatal(err)
	}
	lease, err := a.AcquireUse("alpha")
	if err != nil {
		t.Fatal(err)
	}
	stats := a.Stats()
	if stats.Loaded != 1 || stats.Approvals != 1 || stats.Leases != 1 {
		t.Fatalf("stats = %+v, want loaded=1 approvals=1 leases=1", stats)
	}
	if err := a.ReleaseUse(lease.LeaseID); err != nil {
		t.Fatal(err)
	}
	stats = a.Stats()
	if stats.Leases != 0 {
		t.Fatalf("stats leases after release = %d, want 0", stats.Leases)
	}
}
