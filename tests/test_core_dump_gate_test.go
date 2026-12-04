package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-sys-08"
)

var dumpNow = time.Date(2026, 6, 4, 14, 0, 0, 0, time.UTC)

func newGate() *impl.CoreDumpGate {
	g := impl.NewCoreDumpGate(impl.DumpConfig{
		MaxActivePerTenant: 2,
		GrantTTL:           10 * time.Minute,
		DefaultQuotaBytes:  1000,
	})
	g.SetNow(dumpNow)
	return g
}

func installPolicy(t *testing.T, g *impl.CoreDumpGate, workload, version string, maxBytes int64) {
	t.Helper()
	if err := g.SetPolicy(impl.Policy{
		Workload: workload,
		Enabled:  true,
		Version:  version,
		MaxBytes: maxBytes,
	}); err != nil {
		t.Fatalf("SetPolicy(%q) failed: %v", workload, err)
	}
}

func dumpRequest(workload, tenant string, heap, secret, credential int64) impl.DumpRequest {
	return impl.DumpRequest{
		Workload: workload,
		Tenant:   tenant,
		PID:      4112,
		Regions: []impl.Region{
			{Name: "heap", Class: "heap", Size: heap},
			{Name: "vault", Class: "secret", Size: secret},
			{Name: "session", Class: "credential", Size: credential},
		},
	}
}

func mustBegin(t *testing.T, g *impl.CoreDumpGate, req impl.DumpRequest) impl.DumpGrant {
	t.Helper()
	grant, err := g.BeginDump(req)
	if err != nil {
		t.Fatalf("BeginDump(%q/%q) failed: %v", req.Workload, req.Tenant, err)
	}
	return grant
}

func TestSetPolicyAndQuotaValidation(t *testing.T) {
	g := newGate()
	if err := g.SetPolicy(impl.Policy{Version: "v1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank workload error = %v, want ErrInvalidRequest", err)
	}
	if err := g.SetPolicy(impl.Policy{Workload: "api", Enabled: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank version error = %v, want ErrInvalidRequest", err)
	}
	if err := g.SetPolicy(impl.Policy{Workload: "api", Enabled: true, Version: "v1", MaxBytes: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative max bytes error = %v, want ErrInvalidRequest", err)
	}
	if err := g.SetTenantQuota("tenant-a", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative quota error = %v, want ErrInvalidRequest", err)
	}
	installPolicy(t, g, "api", "v1", 0)
	if err := g.SetTenantQuota("tenant-a", 500); err != nil {
		t.Fatalf("SetTenantQuota failed: %v", err)
	}
}

func TestBeginRejectsUnknownOrDisabledPolicy(t *testing.T) {
	g := newGate()
	if _, err := g.BeginDump(dumpRequest("api", "tenant-a", 100, 0, 0)); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("unknown policy error = %v, want ErrPolicyNotFound", err)
	}
	if err := g.SetPolicy(impl.Policy{Workload: "api", Enabled: false, Version: "v1"}); err != nil {
		t.Fatalf("SetPolicy disabled failed: %v", err)
	}
	if _, err := g.BeginDump(dumpRequest("api", "tenant-a", 100, 0, 0)); !errors.Is(err, impl.ErrPolicyDisabled) {
		t.Fatalf("disabled policy error = %v, want ErrPolicyDisabled", err)
	}
	if got := g.QuotaUsed("tenant-a"); got != 0 {
		t.Fatalf("quota used after rejected begins = %d, want 0", got)
	}
}

func TestBeginComputesExcludedBytesAndReserves(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 600, 300, 100))
	if grant.ReservedBytes != 600 || grant.ExcludedBytes != 400 {
		t.Fatalf("grant = %+v, want reserved 600 excluded 400", grant)
	}
	if grant.PolicyVersion != "v1" || grant.Tenant != "tenant-a" {
		t.Fatalf("grant metadata = %+v, want tenant-a/v1", grant)
	}
	if !grant.ExpiresAt.Equal(dumpNow.Add(10 * time.Minute)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, dumpNow.Add(10*time.Minute))
	}
	if got := g.QuotaUsed("tenant-a"); got != 600 {
		t.Fatalf("quota used = %d, want 600", got)
	}
	if got := g.ActiveCount("tenant-a"); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
}

func TestBeginEnforcesPerDumpMax(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 500)
	if _, err := g.BeginDump(dumpRequest("api", "tenant-a", 501, 0, 0)); !errors.Is(err, impl.ErrDumpTooLarge) {
		t.Fatalf("over max error = %v, want ErrDumpTooLarge", err)
	}
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 500, 0, 0))
	if grant.ReservedBytes != 500 {
		t.Fatalf("reserved = %d, want 500", grant.ReservedBytes)
	}
}

func TestBeginEnforcesTenantQuota(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	if err := g.SetTenantQuota("tenant-a", 1000); err != nil {
		t.Fatalf("quota failed: %v", err)
	}
	mustBegin(t, g, dumpRequest("api", "tenant-a", 700, 0, 0))
	if _, err := g.BeginDump(dumpRequest("api", "tenant-a", 400, 0, 0)); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota error = %v, want ErrQuotaExceeded", err)
	}
	if got := g.QuotaUsed("tenant-a"); got != 700 {
		t.Fatalf("quota used = %d, want 700", got)
	}
	if _, err := g.BeginDump(dumpRequest("api", "tenant-b", 400, 0, 0)); err != nil {
		t.Fatalf("other tenant begin failed: %v", err)
	}
}

func TestBeginEnforcesActiveLimit(t *testing.T) {
	g := impl.NewCoreDumpGate(impl.DumpConfig{
		MaxActivePerTenant: 1,
		GrantTTL:           10 * time.Minute,
		DefaultQuotaBytes:  1000,
	})
	g.SetNow(dumpNow)
	installPolicy(t, g, "api", "v1", 0)
	first := mustBegin(t, g, dumpRequest("api", "tenant-a", 100, 0, 0))
	if _, err := g.BeginDump(dumpRequest("api", "tenant-a", 100, 0, 0)); !errors.Is(err, impl.ErrConcurrencyLimit) {
		t.Fatalf("second active error = %v, want ErrConcurrencyLimit", err)
	}
	if _, err := g.CommitDump(first.GrantID, "sum-1", 100); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if _, err := g.BeginDump(dumpRequest("api", "tenant-a", 100, 0, 0)); err != nil {
		t.Fatalf("begin after commit failed: %v", err)
	}
}

func TestCommitSettlesReservationAndRecordsSnapshot(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 800, 200, 0))
	rec, err := g.CommitDump(grant.GrantID, "sha256-abc", 500)
	if err != nil {
		t.Fatalf("CommitDump failed: %v", err)
	}
	if rec.Status != impl.DumpCommitted || rec.CommittedBytes != 500 || rec.ReservedBytes != 800 {
		t.Fatalf("record = %+v, want committed 500 of 800", rec)
	}
	if rec.Checksum != "sha256-abc" || rec.PolicyVersion != "v1" || rec.ExcludedBytes != 200 {
		t.Fatalf("record metadata = %+v, want checksum/v1/excluded 200", rec)
	}
	if !rec.CommittedAt.Equal(dumpNow) {
		t.Fatalf("committed at = %v, want %v", rec.CommittedAt, dumpNow)
	}
	if got := g.QuotaUsed("tenant-a"); got != 500 {
		t.Fatalf("quota used = %d, want 500", got)
	}
	if got := g.ActiveCount("tenant-a"); got != 0 {
		t.Fatalf("active count = %d, want 0", got)
	}
}

func TestCommitRejectsOversizeAndKeepsActive(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 500, 0, 0))
	if _, err := g.CommitDump(grant.GrantID, "sha256-big", 501); !errors.Is(err, impl.ErrDumpTooLarge) {
		t.Fatalf("oversize commit error = %v, want ErrDumpTooLarge", err)
	}
	rec, ok := g.Lookup(grant.GrantID)
	if !ok || rec.Status != impl.DumpActive {
		t.Fatalf("record after oversize = %+v, %v; want active", rec, ok)
	}
	if got := g.QuotaUsed("tenant-a"); got != 500 {
		t.Fatalf("quota after oversize = %d, want 500", got)
	}
	if _, err := g.CommitDump(grant.GrantID, "sha256-ok", 400); err != nil {
		t.Fatalf("valid commit failed: %v", err)
	}
	if got := g.QuotaUsed("tenant-a"); got != 400 {
		t.Fatalf("quota after refund = %d, want 400", got)
	}
}

func TestCommitAfterExpiryReleases(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 600, 0, 0))
	g.SetNow(dumpNow.Add(10 * time.Minute))
	if _, err := g.CommitDump(grant.GrantID, "sha256-late", 600); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("late commit error = %v, want ErrGrantExpired", err)
	}
	if got := g.QuotaUsed("tenant-a"); got != 0 {
		t.Fatalf("quota after expiry = %d, want 0", got)
	}
	rec, ok := g.Lookup(grant.GrantID)
	if !ok || rec.Status != impl.DumpExpired {
		t.Fatalf("record after expiry = %+v, %v; want expired", rec, ok)
	}
	if _, err := g.CommitDump(grant.GrantID, "sha256-again", 600); !errors.Is(err, impl.ErrGrantClosed) {
		t.Fatalf("second commit error = %v, want ErrGrantClosed", err)
	}
}

func TestAbortReleasesAndIsIdempotent(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 500, 0, 0))
	aborted, err := g.AbortDump(grant.GrantID)
	if err != nil || !aborted {
		t.Fatalf("AbortDump = %v, %v; want true, nil", aborted, err)
	}
	if got := g.QuotaUsed("tenant-a"); got != 0 {
		t.Fatalf("quota after abort = %d, want 0", got)
	}
	aborted, err = g.AbortDump(grant.GrantID)
	if err != nil || aborted {
		t.Fatalf("second AbortDump = %v, %v; want false, nil", aborted, err)
	}
	if _, err := g.CommitDump(grant.GrantID, "sha256-x", 500); !errors.Is(err, impl.ErrGrantClosed) {
		t.Fatalf("commit aborted error = %v, want ErrGrantClosed", err)
	}
	if _, err := g.AbortDump("dump-missing"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown abort error = %v, want ErrGrantNotFound", err)
	}
}

func TestPurgeFreesCommittedQuotaOnce(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	grant := mustBegin(t, g, dumpRequest("api", "tenant-a", 500, 0, 0))
	if _, err := g.CommitDump(grant.GrantID, "sha256-purge", 300); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	freed, ok := g.PurgeDump(grant.GrantID)
	if !ok || freed != 300 {
		t.Fatalf("PurgeDump = %d, %v; want 300, true", freed, ok)
	}
	if got := g.QuotaUsed("tenant-a"); got != 0 {
		t.Fatalf("quota after purge = %d, want 0", got)
	}
	freed, ok = g.PurgeDump(grant.GrantID)
	if ok || freed != 0 {
		t.Fatalf("second PurgeDump = %d, %v; want 0, false", freed, ok)
	}
}

func TestSweepExpiredReleasesAll(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	first := mustBegin(t, g, dumpRequest("api", "tenant-a", 300, 0, 0))
	second := mustBegin(t, g, dumpRequest("api", "tenant-b", 400, 0, 0))
	g.SetNow(dumpNow.Add(10 * time.Minute))
	if got := g.SweepExpired(); got != 2 {
		t.Fatalf("SweepExpired = %d, want 2", got)
	}
	if got := g.QuotaUsed("tenant-a"); got != 0 {
		t.Fatalf("tenant-a quota = %d, want 0", got)
	}
	if got := g.QuotaUsed("tenant-b"); got != 0 {
		t.Fatalf("tenant-b quota = %d, want 0", got)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	for _, id := range []string{first.GrantID, second.GrantID} {
		rec, ok := g.Lookup(id)
		if !ok || rec.Status != impl.DumpExpired {
			t.Fatalf("swept record %q = %+v, %v; want expired", id, rec, ok)
		}
	}
}

func TestQuotaAccountingAcrossTenants(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	if err := g.SetTenantQuota("tenant-a", 1000); err != nil {
		t.Fatalf("quota failed: %v", err)
	}
	a := mustBegin(t, g, dumpRequest("api", "tenant-a", 300, 0, 0))
	b := mustBegin(t, g, dumpRequest("api", "tenant-b", 200, 0, 0))
	if _, err := g.CommitDump(a.GrantID, "sha256-a", 300); err != nil {
		t.Fatalf("commit a failed: %v", err)
	}
	if _, err := g.CommitDump(b.GrantID, "sha256-b", 200); err != nil {
		t.Fatalf("commit b failed: %v", err)
	}
	if got := g.QuotaUsed("tenant-a"); got != 300 {
		t.Fatalf("tenant-a quota = %d, want 300", got)
	}
	if got := g.QuotaUsed("tenant-b"); got != 200 {
		t.Fatalf("tenant-b quota = %d, want 200", got)
	}
	if freed, ok := g.PurgeDump(a.GrantID); !ok || freed != 300 {
		t.Fatalf("purge a = %d, %v; want 300, true", freed, ok)
	}
	if got := g.QuotaUsed("tenant-b"); got != 200 {
		t.Fatalf("tenant-b quota after purge a = %d, want 200", got)
	}
}

func TestConcurrentBeginAtQuotaSingleWinner(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v1", 0)
	if err := g.SetTenantQuota("tenant-a", 1000); err != nil {
		t.Fatalf("quota failed: %v", err)
	}
	const workers = 2
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.BeginDump(dumpRequest("api", "tenant-a", 600, 0, 0))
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
		case errors.Is(err, impl.ErrQuotaExceeded):
		default:
			t.Fatalf("concurrent begin error = %v", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted begins = %d, want 1", accepted)
	}
	if got := g.QuotaUsed("tenant-a"); got != 600 {
		t.Fatalf("quota used = %d, want 600", got)
	}
}

func TestSnapshotRestorePreservesStates(t *testing.T) {
	g := newGate()
	installPolicy(t, g, "api", "v2", 0)
	if err := g.SetTenantQuota("tenant-a", 1000); err != nil {
		t.Fatalf("quota failed: %v", err)
	}
	active := mustBegin(t, g, dumpRequest("api", "tenant-a", 600, 100, 0))
	committed := mustBegin(t, g, dumpRequest("api", "tenant-b", 400, 0, 0))
	if _, err := g.CommitDump(committed.GrantID, "sha256-keep", 250); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	rec, ok := restored.Lookup(active.GrantID)
	if !ok || rec.Status != impl.DumpActive || rec.ReservedBytes != 600 {
		t.Fatalf("restored active = %+v, %v; want active reserved 600", rec, ok)
	}
	rec, ok = restored.Lookup(committed.GrantID)
	if !ok || rec.Status != impl.DumpCommitted || rec.CommittedBytes != 250 {
		t.Fatalf("restored committed = %+v, %v; want committed 250", rec, ok)
	}
	if got := restored.QuotaUsed("tenant-a"); got != 600 {
		t.Fatalf("restored tenant-a quota = %d, want 600", got)
	}
	if got := restored.QuotaUsed("tenant-b"); got != 250 {
		t.Fatalf("restored tenant-b quota = %d, want 250", got)
	}
	if _, err := restored.CommitDump(active.GrantID, "sha256-after", 500); err != nil {
		t.Fatalf("commit after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if rec, ok := restored.Lookup(active.GrantID); !ok || rec.Status != impl.DumpCommitted {
		t.Fatalf("record after bad restore = %+v, %v; want committed", rec, ok)
	}
}
