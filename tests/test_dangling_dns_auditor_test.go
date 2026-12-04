package task

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-vuln-07"
)

var dnsAuditNow = time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC)

func newDnsAuditor() *impl.DanglingDnsAuditor {
	a := impl.NewDanglingDnsAuditor(impl.DnsAuditConfig{
		MaxChainHops:    4,
		QueryBudget:     8,
		MaxRecords:      8,
		MaxSuppressions: 4,
	})
	a.SetNow(dnsAuditNow)
	return a
}

func mustRegisterRecord(t *testing.T, a *impl.DanglingDnsAuditor, name, recordType, target string) {
	t.Helper()
	err := a.RegisterRecord(impl.DnsRecord{Name: name, Type: recordType, Target: target})
	if err != nil {
		t.Fatalf("RegisterRecord(%s, %s) failed: %v", name, recordType, err)
	}
}

func mustRegisterProvider(t *testing.T, a *impl.DanglingDnsAuditor, suffix, provider string, unclaimed bool) {
	t.Helper()
	err := a.RegisterProvider(impl.ProviderFingerprint{Suffix: suffix, Provider: provider, Unclaimed: unclaimed})
	if err != nil {
		t.Fatalf("RegisterProvider(%s) failed: %v", suffix, err)
	}
}

func mustAudit(t *testing.T, a *impl.DanglingDnsAuditor, name string) impl.DnsVerdict {
	t.Helper()
	verdict, err := a.Audit(name)
	if err != nil {
		t.Fatalf("Audit(%s) failed: %v", name, err)
	}
	return verdict
}

func TestRegisterRecordValidation(t *testing.T) {
	a := newDnsAuditor()
	if err := a.RegisterRecord(impl.DnsRecord{Name: "", Type: impl.RecordCNAME, Target: "x.example.com"}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank name error = %v, want ErrInvalidRecord", err)
	}
	if err := a.RegisterRecord(impl.DnsRecord{Name: "alias", Type: "TXT", Target: "x"}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("unsupported type error = %v, want ErrInvalidRecord", err)
	}
	if err := a.RegisterRecord(impl.DnsRecord{Name: "alias", Type: impl.RecordA, Target: ""}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank target error = %v, want ErrInvalidRecord", err)
	}
	mustRegisterRecord(t, a, "host.example.com", impl.RecordA, "192.0.2.10")
	if got := a.RecordNames(); !reflect.DeepEqual(got, []string{"host.example.com"}) {
		t.Fatalf("RecordNames() = %v, want [host.example.com]", got)
	}
}

func TestRegisterRecordReplacesTargetAndVerdict(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", true)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	if v := mustAudit(t, a, "alias"); v.Outcome != impl.OutcomeTakeover {
		t.Fatalf("first verdict = %q, want takeover", v.Outcome)
	}
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	if v, ok := a.Lookup("alias"); !ok || v.Outcome != impl.OutcomeTakeover {
		t.Fatalf("identical re-register verdict = %+v (found=%v), want takeover kept", v, ok)
	}
	mustRegisterRecord(t, a, "live.example.net", impl.RecordA, "192.0.2.20")
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "live.example.net")
	if _, ok := a.Lookup("alias"); ok {
		t.Fatal("verdict survived a target change, want invalidated")
	}
	if v := mustAudit(t, a, "alias"); v.Outcome != impl.OutcomeSafe {
		t.Fatalf("verdict after retarget = %q, want safe", v.Outcome)
	}
}

func TestRecordBudget(t *testing.T) {
	a := impl.NewDanglingDnsAuditor(impl.DnsAuditConfig{
		MaxChainHops:    4,
		QueryBudget:     8,
		MaxRecords:      2,
		MaxSuppressions: 2,
	})
	a.SetNow(dnsAuditNow)
	mustRegisterRecord(t, a, "one", impl.RecordCNAME, "a.example.net")
	mustRegisterRecord(t, a, "two", impl.RecordCNAME, "b.example.net")
	if err := a.RegisterRecord(impl.DnsRecord{Name: "three", Type: impl.RecordCNAME, Target: "c.example.net"}); !errors.Is(err, impl.ErrRecordBudget) {
		t.Fatalf("record budget error = %v, want ErrRecordBudget", err)
	}
	if got := len(a.RecordNames()); got != 2 {
		t.Fatalf("record count at budget = %d, want 2", got)
	}
}

func TestAuditUnknownRecord(t *testing.T) {
	a := newDnsAuditor()
	if _, err := a.Audit("missing.example.com"); !errors.Is(err, impl.ErrRecordNotFound) {
		t.Fatalf("unknown record error = %v, want ErrRecordNotFound", err)
	}
	if got := a.Stats().Verdicts; got != 0 {
		t.Fatalf("verdict count after unknown audit = %d, want 0", got)
	}
}

func TestAuditUnclaimedProviderTakeover(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", true)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	v := mustAudit(t, a, "alias")
	if v.Outcome != impl.OutcomeTakeover {
		t.Fatalf("outcome = %q, want takeover", v.Outcome)
	}
	if v.Terminal != "bucket.example.net" || v.Hops != 1 || v.Provider != "CloudX" {
		t.Fatalf("verdict = %+v, want terminal bucket.example.net, 1 hop, CloudX", v)
	}
	if got := a.Stats().Records; got != 1 {
		t.Fatalf("record stats = %d, want 1", got)
	}
}

func TestAuditLiveTerminalSafe(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", true)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "host.example.net")
	mustRegisterRecord(t, a, "host.example.net", impl.RecordA, "192.0.2.10")
	v := mustAudit(t, a, "alias")
	if v.Outcome != impl.OutcomeSafe {
		t.Fatalf("outcome = %q, want safe for a terminal with an address", v.Outcome)
	}
	if v.Terminal != "host.example.net" {
		t.Fatalf("terminal = %q, want host.example.net", v.Terminal)
	}
}

func TestAuditClaimedProviderSafe(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", false)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	v := mustAudit(t, a, "alias")
	if v.Outcome != impl.OutcomeSafe {
		t.Fatalf("outcome = %q, want safe for a claimed provider endpoint", v.Outcome)
	}
	if v.Provider != "CloudX" {
		t.Fatalf("provider = %q, want CloudX", v.Provider)
	}
}

func TestAuditNoProviderUndetermined(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.other.net")
	v := mustAudit(t, a, "alias")
	if v.Outcome != impl.OutcomeUndetermined {
		t.Fatalf("outcome = %q, want undetermined without a provider match", v.Outcome)
	}
	if v.Terminal != "bucket.other.net" {
		t.Fatalf("terminal = %q, want bucket.other.net", v.Terminal)
	}
}

func TestChainLoopRejected(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterRecord(t, a, "a.example.com", impl.RecordCNAME, "b.example.com")
	mustRegisterRecord(t, a, "b.example.com", impl.RecordCNAME, "a.example.com")
	if _, err := a.Chain("a.example.com"); !errors.Is(err, impl.ErrResolutionLoop) {
		t.Fatalf("Chain loop error = %v, want ErrResolutionLoop", err)
	}
	if _, err := a.Audit("a.example.com"); !errors.Is(err, impl.ErrResolutionLoop) {
		t.Fatalf("Audit loop error = %v, want ErrResolutionLoop", err)
	}
	if _, ok := a.Lookup("a.example.com"); ok {
		t.Fatal("loop audit stored a verdict, want none")
	}
}

func TestChainHopLimit(t *testing.T) {
	a := impl.NewDanglingDnsAuditor(impl.DnsAuditConfig{
		MaxChainHops:    2,
		QueryBudget:     8,
		MaxRecords:      8,
		MaxSuppressions: 2,
	})
	a.SetNow(dnsAuditNow)
	mustRegisterRecord(t, a, "a.example.com", impl.RecordCNAME, "b.example.com")
	mustRegisterRecord(t, a, "b.example.com", impl.RecordCNAME, "c.example.com")
	mustRegisterRecord(t, a, "c.example.com", impl.RecordCNAME, "d.example.com")
	if _, err := a.Audit("a.example.com"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("hop limit error = %v, want ErrChainTooLong", err)
	}
}

func TestAuditQueryBudget(t *testing.T) {
	a := impl.NewDanglingDnsAuditor(impl.DnsAuditConfig{
		MaxChainHops:    6,
		QueryBudget:     2,
		MaxRecords:      8,
		MaxSuppressions: 2,
	})
	a.SetNow(dnsAuditNow)
	mustRegisterRecord(t, a, "a.example.com", impl.RecordCNAME, "b.example.com")
	mustRegisterRecord(t, a, "b.example.com", impl.RecordCNAME, "c.example.com")
	mustRegisterRecord(t, a, "c.example.com", impl.RecordCNAME, "d.example.com")
	v, err := a.Audit("a.example.com")
	if err != nil {
		t.Fatalf("budget audit failed: %v", err)
	}
	if v.Outcome != impl.OutcomeUndetermined {
		t.Fatalf("outcome = %q, want undetermined when the query budget runs out", v.Outcome)
	}
	if !strings.Contains(v.Reason, "预算") {
		t.Fatalf("reason = %q, want it to mention the query budget", v.Reason)
	}
}

func TestRegisterProviderValidation(t *testing.T) {
	a := newDnsAuditor()
	if err := a.RegisterProvider(impl.ProviderFingerprint{Suffix: "", Provider: "CloudX", Unclaimed: true}); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("blank suffix error = %v, want ErrInvalidProvider", err)
	}
	if err := a.RegisterProvider(impl.ProviderFingerprint{Suffix: "example.net", Provider: "", Unclaimed: true}); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("blank provider error = %v, want ErrInvalidProvider", err)
	}
	if got := a.Stats().Providers; got != 0 {
		t.Fatalf("provider count after invalid fingerprints = %d, want 0", got)
	}
}

func TestSuppressionMasksVerdict(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", true)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	mustAudit(t, a, "alias")
	if err := a.Suppress("alias", "", time.Minute); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank reason error = %v, want ErrInvalidRecord", err)
	}
	if err := a.Suppress("missing", "known false positive", time.Minute); !errors.Is(err, impl.ErrRecordNotFound) {
		t.Fatalf("unknown record error = %v, want ErrRecordNotFound", err)
	}
	if err := a.Suppress("alias", "owned by the platform team", 30*time.Minute); err != nil {
		t.Fatalf("Suppress(alias) failed: %v", err)
	}
	v, ok := a.Lookup("alias")
	if !ok || v.Outcome != impl.OutcomeSuppressed {
		t.Fatalf("suppressed verdict = %+v (found=%v), want suppressed", v, ok)
	}
	if got := a.SuppressedCount(); got != 1 {
		t.Fatalf("suppressed count = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesAuditor(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", true)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	mustRegisterRecord(t, a, "host.example.com", impl.RecordA, "192.0.2.10")
	mustAudit(t, a, "alias")
	if err := a.Suppress("alias", "tracked as a known provider endpoint", 20*time.Minute); err != nil {
		t.Fatalf("Suppress(alias) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDnsAuditor()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(dnsAuditNow)
	v, ok := restored.Lookup("alias")
	if !ok || v.Outcome != impl.OutcomeSuppressed {
		t.Fatalf("restored verdict = %+v (found=%v), want suppressed", v, ok)
	}
	if got := restored.RecordNames(); !reflect.DeepEqual(got, []string{"alias", "host.example.com"}) {
		t.Fatalf("restored record names = %v, want [alias host.example.com]", got)
	}
	stats := restored.Stats()
	if stats.Records != 2 || stats.Providers != 1 || stats.Suppressions != 1 {
		t.Fatalf("restored stats = %+v, want 2 records, 1 provider, 1 suppression", stats)
	}
	if err := restored.Restore([]byte("not-a-dns-audit-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if v, ok := restored.Lookup("alias"); !ok || v.Outcome != impl.OutcomeSuppressed {
		t.Fatalf("verdict after malformed restore = %+v (found=%v), want unchanged", v, ok)
	}
}

func TestConcurrentAuditsAgree(t *testing.T) {
	a := newDnsAuditor()
	mustRegisterProvider(t, a, "example.net", "CloudX", true)
	mustRegisterRecord(t, a, "alias", impl.RecordCNAME, "bucket.example.net")
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.DnsVerdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := a.Audit("alias")
			results <- v
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent audit failed: %v", err)
		}
	}
	for v := range results {
		if v.Outcome != impl.OutcomeTakeover {
			t.Fatalf("concurrent verdict = %+v, want takeover", v)
		}
	}
	if v, ok := a.Lookup("alias"); !ok || v.Outcome != impl.OutcomeTakeover {
		t.Fatalf("stored verdict after race = %+v (found=%v), want takeover", v, ok)
	}
}
