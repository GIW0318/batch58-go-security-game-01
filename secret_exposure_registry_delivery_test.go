package task

import (
	"fmt"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

// serClock is the fixed logical instant used by the delivery scenario.
func serClock() time.Time {
	return time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
}

// serVisiblePathsAt evaluates the registry's own suppression predicate at an
// explicit logical time, so the visible set is derived from fingerprint,
// path and clock rather than hard-coded samples.
func serVisiblePathsAt(t *testing.T, r *SecretExposureRegistry, fingerprint string, now time.Time) []string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	record := r.exposures[fingerprint]
	if record == nil {
		return nil
	}
	visible := make([]string, 0, len(record.Locations))
	for _, location := range record.Locations {
		if r.locationVisibleLocked(record.RuleID, location, now) {
			visible = append(visible, location.Path+":"+strconv.Itoa(location.Line))
		}
	}
	sort.Strings(visible)
	return visible
}

func serActiveFingerprints(r *SecretExposureRegistry) []string {
	active := r.ActiveFindings()
	fingerprints := make([]string, 0, len(active))
	for _, exposure := range active {
		fingerprints = append(fingerprints, exposure.Fingerprint)
	}
	return fingerprints
}

// TestSecretExposureDeliveryScenario walks the original incident: one leaked
// fingerprint hit in three files is merged into a single record, a directory
// suppression hides part/all of the locations, and crossing the absolute
// expiry (without running Sweep) restores visibility on every query.
func TestSecretExposureDeliveryScenario(t *testing.T) {
	t0 := serClock()
	const ruleID = "rule-secret-scan"
	const fingerprint = "fp-cred-7f3a"

	r := NewSecretExposureRegistry(ExposureConfig{MaxExposures: 16, MaxLocationsPerExposure: 8})
	r.SetNow(t0)

	hits := []Finding{
		{RuleID: ruleID, Fingerprint: fingerprint, Path: "services/api/handler.go", Line: 42, Commit: "c-1001"},
		{RuleID: ruleID, Fingerprint: fingerprint, Path: "services/worker/crypto.go", Line: 17, Commit: "c-1002"},
		{RuleID: ruleID, Fingerprint: fingerprint, Path: "configs/prod/env.yaml", Line: 8, Commit: "c-1003"},
	}

	var merged Exposure
	for _, hit := range hits {
		exposure, err := r.Report(hit)
		if err != nil {
			t.Fatalf("Report(%s) failed: %v", hit.Path, err)
		}
		merged = exposure
	}
	duplicate, err := r.Report(hits[0])
	if err != nil {
		t.Fatalf("duplicate Report failed: %v", err)
	}

	if merged.Revision != 3 || len(merged.Locations) != 3 {
		t.Fatalf("merged = revision %d / %d locations, want revision 3 / 3", merged.Revision, len(merged.Locations))
	}
	if duplicate.Revision != 3 || len(r.Locations(fingerprint)) != 3 {
		t.Fatalf("duplicate advanced state: revision=%d locations=%d", duplicate.Revision, len(r.Locations(fingerprint)))
	}

	t.Logf("MERGE fingerprint=%s rule=%s state=%s revision=%d locations=%d",
		fingerprint, merged.RuleID, merged.State, merged.Revision, len(merged.Locations))
	for _, location := range merged.Locations {
		t.Logf("  MERGED_LOC %s:%d commit=%s", location.Path, location.Line, location.Commit)
	}
	t.Logf("IDEMPOTENT_REPEAT revision=%d (revision stays 3)", duplicate.Revision)

	if err := r.Suppress(Suppression{
		ID: "sup-services", RuleID: ruleID, PathPrefix: "services/",
		ExpiresAt: t0.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("Suppress(services) failed: %v", err)
	}
	if _, err := r.Report(Finding{
		RuleID: ruleID, Fingerprint: "fp-legacy-9b2c",
		Path: "legacy/old_client.go", Line: 5, Commit: "c-2001",
	}); err != nil {
		t.Fatalf("Report(legacy) failed: %v", err)
	}
	if err := r.Suppress(Suppression{
		ID: "sup-legacy", RuleID: ruleID, PathPrefix: "legacy/",
		ExpiresAt: t0.Add(time.Hour),
	}); err != nil {
		t.Fatalf("Suppress(legacy) failed: %v", err)
	}

	probe := func(label string, now time.Time) {
		r.SetNow(now)
		t.Logf("VISIBILITY time=%s label=%s active=%v visibleLocations[%s]=%v",
			now.UTC().Format("2006-01-02T15:04:05Z"), label,
			serActiveFingerprints(r), fingerprint, serVisiblePathsAt(t, r, fingerprint, now))
	}

	probe("suppressions-live", t0)
	probe("before-legacy-expiry", t0.Add(59*time.Minute))
	probe("at-legacy-expiry-no-sweep", t0.Add(time.Hour))
	probe("at-services-expiry-no-sweep", t0.Add(2*time.Hour))

	r.SetNow(t0)
	if got := serActiveFingerprints(r); fmt.Sprint(got) != "[fp-cred-7f3a]" {
		t.Fatalf("active at t0 = %v, want [fp-cred-7f3a]", got)
	}
	if got := serVisiblePathsAt(t, r, fingerprint, t0); fmt.Sprint(got) != "[configs/prod/env.yaml:8]" {
		t.Fatalf("visible at t0 = %v, want [configs/prod/env.yaml:8]", got)
	}

	atLegacyExpiry := t0.Add(time.Hour)
	r.SetNow(atLegacyExpiry)
	if got := serActiveFingerprints(r); fmt.Sprint(got) != "[fp-cred-7f3a fp-legacy-9b2c]" {
		t.Fatalf("active at legacy expiry = %v, want both fingerprints", got)
	}
	if got := serVisiblePathsAt(t, r, fingerprint, atLegacyExpiry); fmt.Sprint(got) != "[configs/prod/env.yaml:8]" {
		t.Fatalf("visible at 09:00 = %v, want only configs location", got)
	}

	atServicesExpiry := t0.Add(2 * time.Hour)
	r.SetNow(atServicesExpiry)
	if got := serActiveFingerprints(r); len(got) != 2 {
		t.Fatalf("active at services expiry = %v, want 2 fingerprints", got)
	}
	wantVisible := "[configs/prod/env.yaml:8 services/api/handler.go:42 services/worker/crypto.go:17]"
	if got := serVisiblePathsAt(t, r, fingerprint, atServicesExpiry); fmt.Sprint(got) != wantVisible {
		t.Fatalf("visible at 10:00 = %v, want %s", got, wantVisible)
	}

	if removed := r.SweepExpired(); removed != 2 {
		t.Fatalf("SweepExpired at 10:00 = %d, want 2", removed)
	}
	if removed := r.SweepExpired(); removed != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", removed)
	}
}

// TestSecretExposureEdgeBehavior pins down spec edges not covered by the
// shipped suite: wildcard rules, prefix semantics, time-based re-evaluation
// without sweeping, revoked absorption, copy isolation and snapshot counters.
func TestSecretExposureEdgeBehavior(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	r := NewSecretExposureRegistry(ExposureConfig{})
	r.SetNow(now)

	mustReport := func(f Finding) Exposure {
		t.Helper()
		exposure, err := r.Report(f)
		if err != nil {
			t.Fatalf("Report(%+v) unexpected error: %v", f, err)
		}
		return exposure
	}

	// Wildcard suppression applies to any rule id under the prefix.
	mustReport(Finding{RuleID: "rule-x", Fingerprint: "fp-wild", Path: "tmp/a.go", Line: 1, Commit: "c1"})
	if err := r.Suppress(Suppression{ID: "wild", RuleID: "*", PathPrefix: "tmp/", ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if active := serActiveFingerprints(r); len(active) != 0 {
		t.Fatalf("wildcard suppression active = %v, want empty", active)
	}
	r.SetNow(now.Add(time.Hour))
	if active := serActiveFingerprints(r); fmt.Sprint(active) != "[fp-wild]" {
		t.Fatalf("wildcard expiry re-eval active = %v, want [fp-wild] without sweep", active)
	}
	r.SetNow(now)

	// Rule mismatch + prefix-boundary semantics.
	mustReport(Finding{RuleID: "rule-y", Fingerprint: "fp-prefix", Path: "srcx/edge.go", Line: 2, Commit: "c2"})
	if err := r.Suppress(Suppression{ID: "mismatch", RuleID: "rule-other", PathPrefix: "src", ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := serVisiblePathsAt(t, r, "fp-prefix", now); len(got) != 1 {
		t.Fatalf("rule mismatch / non-prefix path should stay visible, got %v", got)
	}

	// Revoked terminal record absorbs brand-new locations and freezes revision.
	rev := mustReport(Finding{RuleID: "rule-1", Fingerprint: "fp-rev", Path: "a.go", Line: 1, Commit: "c1"})
	if rev.Revision != 1 {
		t.Fatalf("initial revision = %d, want 1", rev.Revision)
	}
	if _, err := r.Verify("fp-rev", Verification{Evidence: "proof", Valid: true}); err != nil {
		t.Fatal(err)
	}
	revoked, err := r.Revoke("fp-rev")
	if err != nil || revoked.State != ExposureRevoked || revoked.Revision != 3 {
		t.Fatalf("revoke = %+v/%v, want revoked rev3", revoked, err)
	}
	later, err := r.Report(Finding{RuleID: "rule-1", Fingerprint: "fp-rev", Path: "new/b.go", Line: 9, Commit: "c9"})
	if err != nil {
		t.Fatalf("report after revoke unexpected error: %v", err)
	}
	if later.State != ExposureRevoked || later.Revision != 3 || len(later.Locations) != 1 {
		t.Fatalf("post-revoke report mutated record: %+v", later)
	}
	if got := len(r.Locations("fp-rev")); got != 1 {
		t.Fatalf("revoked locations = %d, want 1", got)
	}

	// Dismissed is terminal too: a brand-new location must not grow it or
	// advance its revision (point 6 + monotonic-revision constraint).
	dismissed := mustReport(Finding{RuleID: "rule-1", Fingerprint: "fp-dis", Path: "d.go", Line: 1, Commit: "c1"})
	if dismissed.Revision != 1 {
		t.Fatalf("dismissed seed revision = %d, want 1", dismissed.Revision)
	}
	if _, err := r.Verify("fp-dis", Verification{Evidence: "false-positive-evidence", Valid: false}); err != nil {
		t.Fatal(err)
	}
	dismissedAgain, err := r.Report(Finding{RuleID: "rule-1", Fingerprint: "fp-dis", Path: "new-d.go", Line: 7, Commit: "c7"})
	if err != nil {
		t.Fatalf("report after dismissal unexpected error: %v", err)
	}
	if dismissedAgain.State != ExposureDismissed || dismissedAgain.Revision != 2 || len(dismissedAgain.Locations) != 1 {
		t.Fatalf("dismissed record mutated by later report: %+v", dismissedAgain)
	}

	// Callers cannot mutate internal state through returned slices.
	view, _ := r.Lookup("fp-rev")
	view.Locations[0].Path = "mutated"
	locations := r.Locations("fp-rev")
	locations[0].Path = "mutated-too"
	again, ok := r.Lookup("fp-rev")
	if !ok || again.Locations[0].Path != "a.go" {
		t.Fatalf("internal locations leaked through copies: %+v", again.Locations)
	}

	// Snapshot preserves terminal state, locations, suppressions and counters.
	snapshot, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := NewSecretExposureRegistry(ExposureConfig{})
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore into fresh registry failed: %v", err)
	}
	restoredRev, ok := restored.Lookup("fp-rev")
	if !ok || restoredRev.State != ExposureRevoked || restoredRev.Revision != 3 || len(restoredRev.Locations) != 1 {
		t.Fatalf("restored revoked record = %+v/%v", restoredRev, ok)
	}
	originalStats := r.Stats()
	restoredStats := restored.Stats()
	if restoredStats.Exposures != originalStats.Exposures || restoredStats.Locations != originalStats.Locations ||
		restoredStats.Suppressions != originalStats.Suppressions ||
		restoredStats.Reports != originalStats.Reports || restoredStats.Verifications != originalStats.Verifications {
		t.Fatalf("stats mismatch after restore: original=%+v restored=%+v", originalStats, restoredStats)
	}
	restored.SetNow(now)
	if got := restored.SweepExpired(); got != 0 {
		t.Fatalf("sweep at fixed clock removed %d, want 0 (expiries are one hour out)", got)
	}
}

// TestSecretExposureConcurrentAccess hammers the registry from parallel
// goroutines to exercise the single critical section under the race detector.
func TestSecretExposureConcurrentAccess(t *testing.T) {
	r := NewSecretExposureRegistry(ExposureConfig{MaxExposures: 100000, MaxLocationsPerExposure: 1000})
	r.SetNow(serClock())

	const goroutines = 16
	const perGoroutine = 50
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				fingerprint := fmt.Sprintf("fp-conc-%d-%d", g, i)
				if _, err := r.Report(Finding{
					RuleID: "rule-conc", Fingerprint: fingerprint,
					Path: fmt.Sprintf("dir/%d.go", i), Line: i + 1, Commit: "c",
				}); err != nil {
					t.Errorf("concurrent Report: %v", err)
					return
				}
				_ = r.ActiveFindings()
				_, _ = r.Lookup(fingerprint)
				_ = r.Locations(fingerprint)
				_ = r.Stats()
			}
		}(g)
	}
	wg.Wait()

	if stats := r.Stats(); stats.Exposures != goroutines*perGoroutine || stats.Locations != goroutines*perGoroutine {
		t.Fatalf("concurrent stats = %+v", stats)
	}
}
