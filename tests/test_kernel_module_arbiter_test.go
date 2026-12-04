package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-sys-03"
)

var arbiterNow = time.Date(2026, 6, 2, 9, 0, 0, 0, time.UTC)

func newArbiter() *impl.KernelModuleArbiter {
	a := impl.NewKernelModuleArbiter(impl.ModuleArbiterConfig{
		MaxLoaded:          8,
		ApprovalTTL:        10 * time.Minute,
		MaxDependencyDepth: 3,
		TrustedSigners:     []string{"signer-a"},
	})
	a.SetNow(arbiterNow)
	return a
}

func moduleRequest(name string, deps ...string) impl.ModuleRequest {
	return impl.ModuleRequest{
		Name:      name,
		Version:   "1.0.0",
		DependsOn: deps,
		Parameters: map[string]string{
			"mode": "safe",
		},
		Signature: "sig-" + name,
		Signer:    "signer-a",
		SignedAt:  arbiterNow.Add(-time.Minute),
	}
}

func mustRequest(t *testing.T, a *impl.KernelModuleArbiter, req impl.ModuleRequest) impl.ModuleDecision {
	t.Helper()
	decision, err := a.Request(req)
	if err != nil {
		t.Fatalf("Request(%q) failed: %v", req.Name, err)
	}
	return decision
}

func mustCommit(t *testing.T, a *impl.KernelModuleArbiter, name string) impl.ModuleRecord {
	t.Helper()
	rec, err := a.Commit(name)
	if err != nil {
		t.Fatalf("Commit(%q) failed: %v", name, err)
	}
	return rec
}

func loadModule(t *testing.T, a *impl.KernelModuleArbiter, name string, deps ...string) impl.ModuleRecord {
	t.Helper()
	mustRequest(t, a, moduleRequest(name, deps...))
	return mustCommit(t, a, name)
}

func TestRequestRejectsBlankFields(t *testing.T) {
	a := newArbiter()
	cases := []impl.ModuleRequest{
		{Name: "", Version: "1", Signature: "s", Signer: "signer-a", SignedAt: arbiterNow},
		{Name: "alpha", Version: "", Signature: "s", Signer: "signer-a", SignedAt: arbiterNow},
		{Name: "alpha", Version: "1", Signature: "", Signer: "signer-a", SignedAt: arbiterNow},
		{Name: "alpha", Version: "1", Signature: "s", Signer: "", SignedAt: arbiterNow},
	}
	for i, req := range cases {
		if _, err := a.Request(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
}

func TestRequestRejectsUntrustedSignerAndStaleSignature(t *testing.T) {
	a := newArbiter()
	untrusted := moduleRequest("alpha")
	untrusted.Signer = "signer-z"
	if _, err := a.Request(untrusted); !errors.Is(err, impl.ErrUntrustedSigner) {
		t.Fatalf("untrusted signer error = %v, want ErrUntrustedSigner", err)
	}
	stale := moduleRequest("beta")
	stale.SignedAt = arbiterNow.Add(-11 * time.Minute)
	if _, err := a.Request(stale); !errors.Is(err, impl.ErrSignatureStale) {
		t.Fatalf("stale signature error = %v, want ErrSignatureStale", err)
	}
}

func TestRequestApprovesWithExpiry(t *testing.T) {
	a := newArbiter()
	decision := mustRequest(t, a, moduleRequest("alpha", "dep-a"))
	if decision.Name != "alpha" || decision.Status != impl.DecisionApproved {
		t.Fatalf("decision = %+v, want approved alpha", decision)
	}
	if len(decision.Requires) != 1 || decision.Requires[0] != "dep-a" {
		t.Fatalf("decision requires = %v, want [dep-a]", decision.Requires)
	}
	if !decision.ApprovedAt.Equal(arbiterNow) {
		t.Fatalf("approved at = %v, want %v", decision.ApprovedAt, arbiterNow)
	}
	if want := arbiterNow.Add(10 * time.Minute); !decision.ExpiresAt.Equal(want) {
		t.Fatalf("expiry = %v, want %v", decision.ExpiresAt, want)
	}
	if got := a.ApprovalCount(); got != 1 {
		t.Fatalf("approval count = %d, want 1", got)
	}
}

func TestRequestRejectsLoadedDuplicate(t *testing.T) {
	a := newArbiter()
	loadModule(t, a, "alpha")
	if _, err := a.Request(moduleRequest("alpha")); !errors.Is(err, impl.ErrModuleLoaded) {
		t.Fatalf("duplicate request error = %v, want ErrModuleLoaded", err)
	}
	if got := a.ApprovalCount(); got != 0 {
		t.Fatalf("approval count = %d, want 0", got)
	}
}

func TestCommitRequiresApproval(t *testing.T) {
	a := newArbiter()
	if _, err := a.Commit("missing"); !errors.Is(err, impl.ErrApprovalNotFound) {
		t.Fatalf("commit without approval error = %v, want ErrApprovalNotFound", err)
	}
	if got := a.LoadedCount(); got != 0 {
		t.Fatalf("loaded count = %d, want 0", got)
	}
}

func TestCommitRejectsExpiredApproval(t *testing.T) {
	a := newArbiter()
	mustRequest(t, a, moduleRequest("alpha"))
	a.SetNow(arbiterNow.Add(10 * time.Minute))
	if _, err := a.Commit("alpha"); !errors.Is(err, impl.ErrApprovalExpired) {
		t.Fatalf("commit at approval expiry error = %v, want ErrApprovalExpired", err)
	}
	if _, ok := a.Lookup("alpha"); ok {
		t.Fatal("Lookup(alpha) = loaded, want missing")
	}
}

func TestConcurrentCommitSingleWinner(t *testing.T) {
	a := newArbiter()
	mustRequest(t, a, moduleRequest("alpha"))
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Commit("alpha")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrModuleLoaded):
		default:
			t.Fatalf("concurrent commit error = %v, want nil or ErrModuleLoaded", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted commits = %d, want exactly 1", accepted)
	}
	if got := a.LoadedCount(); got != 1 {
		t.Fatalf("loaded count after race = %d, want 1", got)
	}
}

func TestCommitRequiresLoadedDependencies(t *testing.T) {
	a := newArbiter()
	mustRequest(t, a, moduleRequest("alpha", "dep-a"))
	if _, err := a.Commit("alpha"); !errors.Is(err, impl.ErrDependencyMissing) {
		t.Fatalf("missing dependency error = %v, want ErrDependencyMissing", err)
	}
	if got := a.ApprovalCount(); got != 1 {
		t.Fatalf("approval count after failed commit = %d, want 1", got)
	}
}

func TestDependencySelfCycleRejected(t *testing.T) {
	a := newArbiter()
	if _, err := a.Request(moduleRequest("alpha", "alpha")); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("self dependency error = %v, want ErrDependencyCycle", err)
	}
}

func TestDependencyDepthLimit(t *testing.T) {
	a := impl.NewKernelModuleArbiter(impl.ModuleArbiterConfig{
		MaxLoaded:          8,
		ApprovalTTL:        10 * time.Minute,
		MaxDependencyDepth: 2,
		TrustedSigners:     []string{"signer-a"},
	})
	a.SetNow(arbiterNow)
	loadModule(t, a, "base")
	loadModule(t, a, "middle", "base")
	loadModule(t, a, "top", "middle")
	if _, err := a.Request(moduleRequest("over", "top")); !errors.Is(err, impl.ErrDependencyDepth) {
		t.Fatalf("deep dependency error = %v, want ErrDependencyDepth", err)
	}
}

func TestCapacityLimit(t *testing.T) {
	a := impl.NewKernelModuleArbiter(impl.ModuleArbiterConfig{
		MaxLoaded:          1,
		ApprovalTTL:        10 * time.Minute,
		MaxDependencyDepth: 3,
		TrustedSigners:     []string{"signer-a"},
	})
	a.SetNow(arbiterNow)
	loadModule(t, a, "alpha")
	mustRequest(t, a, moduleRequest("beta"))
	if _, err := a.Commit("beta"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("capacity error = %v, want ErrCapacity", err)
	}
	if got := a.LoadedCount(); got != 1 {
		t.Fatalf("loaded count = %d, want 1", got)
	}
}

func TestAcquireUseBlocksUnload(t *testing.T) {
	a := newArbiter()
	loadModule(t, a, "alpha")
	lease, err := a.AcquireUse("alpha")
	if err != nil {
		t.Fatalf("AcquireUse(alpha) failed: %v", err)
	}
	if lease.Module != "alpha" || lease.LeaseID == "" || lease.Generation != 1 {
		t.Fatalf("lease = %+v, want alpha generation 1", lease)
	}
	if got := a.InUseCount("alpha"); got != 1 {
		t.Fatalf("in-use count = %d, want 1", got)
	}
	if err := a.Unload("alpha"); !errors.Is(err, impl.ErrModuleInUse) {
		t.Fatalf("unload in-use error = %v, want ErrModuleInUse", err)
	}
	if err := a.ReleaseUse(lease.LeaseID); err != nil {
		t.Fatalf("ReleaseUse failed: %v", err)
	}
	if err := a.Unload("alpha"); err != nil {
		t.Fatalf("Unload after release failed: %v", err)
	}
}

func TestUnloadRejectsLoadedDependents(t *testing.T) {
	a := newArbiter()
	loadModule(t, a, "base")
	loadModule(t, a, "middle", "base")
	if err := a.Unload("base"); !errors.Is(err, impl.ErrDependentLoaded) {
		t.Fatalf("unload depended-on error = %v, want ErrDependentLoaded", err)
	}
	if err := a.Unload("middle"); err != nil {
		t.Fatalf("Unload(middle) failed: %v", err)
	}
	if err := a.Unload("base"); err != nil {
		t.Fatalf("Unload(base) failed: %v", err)
	}
	if got := a.LoadedCount(); got != 0 {
		t.Fatalf("loaded count = %d, want 0", got)
	}
}

func TestReleaseUseStaleIsRejected(t *testing.T) {
	a := newArbiter()
	loadModule(t, a, "alpha")
	lease, err := a.AcquireUse("alpha")
	if err != nil {
		t.Fatalf("AcquireUse failed: %v", err)
	}
	if err := a.ReleaseUse(lease.LeaseID); err != nil {
		t.Fatalf("first release failed: %v", err)
	}
	if err := a.ReleaseUse(lease.LeaseID); !errors.Is(err, impl.ErrLeaseStale) {
		t.Fatalf("second release error = %v, want ErrLeaseStale", err)
	}
	if err := a.ReleaseUse("lease-missing"); !errors.Is(err, impl.ErrLeaseStale) {
		t.Fatalf("unknown lease error = %v, want ErrLeaseStale", err)
	}
	if got := a.InUseCount("alpha"); got != 0 {
		t.Fatalf("in-use count = %d, want 0", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	a := newArbiter()
	loadModule(t, a, "base")
	loadModule(t, a, "middle", "base")
	lease, err := a.AcquireUse("middle")
	if err != nil {
		t.Fatalf("AcquireUse(middle) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	rec, ok := restored.Lookup("middle")
	if !ok || rec.Generation != 1 || len(rec.DependsOn) != 1 || rec.DependsOn[0] != "base" {
		t.Fatalf("restored record = %+v, %v; want middle generation 1 depending on base", rec, ok)
	}
	if got := restored.InUseCount("middle"); got != 1 {
		t.Fatalf("restored in-use count = %d, want 1", got)
	}
	if err := restored.ReleaseUse(lease.LeaseID); err != nil {
		t.Fatalf("restored lease release failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.LoadedCount(); got != 2 {
		t.Fatalf("loaded count after bad restore = %d, want 2", got)
	}
}
