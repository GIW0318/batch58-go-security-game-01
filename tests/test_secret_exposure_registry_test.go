package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-vuln-06"
)

var exposureNow = time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)

func newExposureRegistry(cfg impl.ExposureConfig) *impl.SecretExposureRegistry {
	if cfg.MaxExposures == 0 {
		cfg.MaxExposures = 8
	}
	if cfg.MaxLocationsPerExposure == 0 {
		cfg.MaxLocationsPerExposure = 4
	}
	r := impl.NewSecretExposureRegistry(cfg)
	r.SetNow(exposureNow)
	return r
}

func exposureFinding(fingerprint, path string, line int) impl.Finding {
	return impl.Finding{RuleID: "rule-1", Fingerprint: fingerprint, Path: path, Line: line, Commit: "commit-1"}
}

func mustReportExposure(t *testing.T, r *impl.SecretExposureRegistry, f impl.Finding) impl.Exposure {
	t.Helper()
	exp, err := r.Report(f)
	if err != nil {
		t.Fatalf("Report(%q, %q) failed: %v", f.Fingerprint, f.Path, err)
	}
	return exp
}

func mustVerifyExposure(t *testing.T, r *impl.SecretExposureRegistry, fingerprint string, valid bool) impl.Exposure {
	t.Helper()
	exp, err := r.Verify(fingerprint, impl.Verification{Evidence: "probe-" + fingerprint, Valid: valid})
	if err != nil {
		t.Fatalf("Verify(%q) failed: %v", fingerprint, err)
	}
	return exp
}

func TestReportValidation(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	bad := []impl.Finding{
		{RuleID: "", Fingerprint: "fp", Path: "a.go", Line: 1, Commit: "c1"},
		{RuleID: "rule-1", Fingerprint: "", Path: "a.go", Line: 1, Commit: "c1"},
		{RuleID: "rule-1", Fingerprint: "fp", Path: "", Line: 1, Commit: "c1"},
		{RuleID: "rule-1", Fingerprint: "fp", Path: "a.go", Line: 0, Commit: "c1"},
		{RuleID: "rule-1", Fingerprint: "fp", Path: "a.go", Line: 1, Commit: "  "},
	}
	for i, f := range bad {
		if _, err := r.Report(f); !errors.Is(err, impl.ErrInvalidFinding) {
			t.Fatalf("bad finding %d error = %v, want ErrInvalidFinding", i, err)
		}
	}
	exp := mustReportExposure(t, r, exposureFinding("fp-1", "src/a.go", 12))
	if exp.State != impl.ExposureOpen || exp.Revision != 1 || len(exp.Locations) != 1 {
		t.Fatalf("exposure = %+v, want open rev1 with one location", exp)
	}
	if stats := r.Stats(); stats.Reports != 1 {
		t.Fatalf("reports = %d, want 1", stats.Reports)
	}
}

func TestReportIdempotentLocation(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	f := exposureFinding("fp-1", "src/a.go", 12)
	mustReportExposure(t, r, f)
	again := mustReportExposure(t, r, f)
	if again.Revision != 1 {
		t.Fatalf("revision after duplicate = %d, want 1", again.Revision)
	}
	if got := len(r.Locations("fp-1")); got != 1 {
		t.Fatalf("location count = %d, want 1", got)
	}
}

func TestReportMergesNewLocation(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "src/a.go", 12))
	exp := mustReportExposure(t, r, exposureFinding("fp-1", "src/b.go", 40))
	if exp.Revision != 2 {
		t.Fatalf("revision = %d, want 2", exp.Revision)
	}
	if len(exp.Locations) != 2 {
		t.Fatalf("locations = %+v, want 2 entries", exp.Locations)
	}
	exp.Locations[0].Path = "tampered"
	again, ok := r.Lookup("fp-1")
	if !ok || again.Locations[0].Path == "tampered" {
		t.Fatalf("Lookup exposed internal locations: %+v", again.Locations)
	}
}

func TestReportFingerprintConflict(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "src/a.go", 12))
	other := impl.Finding{RuleID: "rule-2", Fingerprint: "fp-1", Path: "src/b.go", Line: 1, Commit: "commit-1"}
	if _, err := r.Report(other); !errors.Is(err, impl.ErrFingerprintConflict) {
		t.Fatalf("rule conflict error = %v, want ErrFingerprintConflict", err)
	}
}

func TestExposureLimit(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{MaxExposures: 2})
	mustReportExposure(t, r, exposureFinding("fp-1", "a.go", 1))
	mustReportExposure(t, r, exposureFinding("fp-2", "b.go", 1))
	if _, err := r.Report(exposureFinding("fp-3", "c.go", 1)); !errors.Is(err, impl.ErrExposureLimit) {
		t.Fatalf("third exposure error = %v, want ErrExposureLimit", err)
	}
}

func TestLocationLimit(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{MaxLocationsPerExposure: 2})
	mustReportExposure(t, r, exposureFinding("fp-1", "a.go", 1))
	mustReportExposure(t, r, exposureFinding("fp-1", "b.go", 2))
	if _, err := r.Report(exposureFinding("fp-1", "c.go", 3)); !errors.Is(err, impl.ErrLocationLimit) {
		t.Fatalf("third location error = %v, want ErrLocationLimit", err)
	}
	if got := len(r.Locations("fp-1")); got != 2 {
		t.Fatalf("location count = %d, want 2", got)
	}
}

func TestVerifyRules(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	if _, err := r.Verify("missing", impl.Verification{Evidence: "probe", Valid: true}); !errors.Is(err, impl.ErrUnknownFingerprint) {
		t.Fatalf("unknown verify error = %v, want ErrUnknownFingerprint", err)
	}
	mustReportExposure(t, r, exposureFinding("fp-1", "a.go", 1))
	if _, err := r.Verify("fp-1", impl.Verification{Evidence: "  ", Valid: true}); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank evidence error = %v, want ErrInvalidEvidence", err)
	}
	exp := mustVerifyExposure(t, r, "fp-1", true)
	if exp.State != impl.ExposureVerified || exp.Evidence != "probe-fp-1" || exp.Revision != 2 {
		t.Fatalf("verified exposure = %+v, want verified rev2 with evidence", exp)
	}
	if stats := r.Stats(); stats.Verifications != 1 {
		t.Fatalf("verifications = %d, want 1", stats.Verifications)
	}
}

func TestVerifyInvalidDismisses(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "a.go", 1))
	exp := mustVerifyExposure(t, r, "fp-1", false)
	if exp.State != impl.ExposureDismissed {
		t.Fatalf("state = %q, want dismissed", exp.State)
	}
	again := mustReportExposure(t, r, exposureFinding("fp-1", "a.go", 1))
	if again.State != impl.ExposureDismissed || again.Revision != exp.Revision {
		t.Fatalf("report after dismissal = %+v, want unchanged dismissed record", again)
	}
	if _, err := r.Verify("fp-1", impl.Verification{Evidence: "second-probe", Valid: true}); !errors.Is(err, impl.ErrExposureDismissed) {
		t.Fatalf("verify dismissed error = %v, want ErrExposureDismissed", err)
	}
}

func TestRevokeTransitions(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "a.go", 1))
	if _, err := r.Revoke("fp-1"); !errors.Is(err, impl.ErrNotVerified) {
		t.Fatalf("revoke open exposure error = %v, want ErrNotVerified", err)
	}
	verified := mustVerifyExposure(t, r, "fp-1", true)
	revoked, err := r.Revoke("fp-1")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if revoked.State != impl.ExposureRevoked || revoked.Revision != verified.Revision+1 {
		t.Fatalf("revoked exposure = %+v, want revoked at revision %d", revoked, verified.Revision+1)
	}
	if _, err := r.Revoke("fp-1"); !errors.Is(err, impl.ErrExposureRevoked) {
		t.Fatalf("second revoke error = %v, want ErrExposureRevoked", err)
	}
	if _, err := r.Verify("fp-1", impl.Verification{Evidence: "late-probe", Valid: true}); !errors.Is(err, impl.ErrExposureRevoked) {
		t.Fatalf("verify revoked error = %v, want ErrExposureRevoked", err)
	}
}

func TestSuppressionHidesLocations(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "src/a.go", 1))
	mustReportExposure(t, r, exposureFinding("fp-1", "lib/b.go", 2))
	if err := r.Suppress(impl.Suppression{ID: "s1", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow.Add(2 * time.Hour)}); err != nil {
		t.Fatalf("Suppress(src) failed: %v", err)
	}
	active := r.ActiveFindings()
	if len(active) != 1 {
		t.Fatalf("active findings = %d, want 1 with one visible location", len(active))
	}
	if err := r.Suppress(impl.Suppression{ID: "s2", RuleID: "rule-1", PathPrefix: "lib/", ExpiresAt: exposureNow.Add(2 * time.Hour)}); err != nil {
		t.Fatalf("Suppress(lib) failed: %v", err)
	}
	if got := len(r.ActiveFindings()); got != 0 {
		t.Fatalf("active findings = %d, want 0 when every location is suppressed", got)
	}
	if got := len(r.Locations("fp-1")); got != 2 {
		t.Fatalf("locations = %d, want suppressed locations to stay recorded", got)
	}
	if err := r.RemoveSuppression("s1"); err != nil {
		t.Fatalf("RemoveSuppression failed: %v", err)
	}
	if got := len(r.ActiveFindings()); got != 1 {
		t.Fatalf("active findings after removal = %d, want 1", got)
	}
}

func TestSuppressionValidation(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	bad := []impl.Suppression{
		{ID: "", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow.Add(time.Hour)},
		{ID: "s1", RuleID: "", PathPrefix: "src/", ExpiresAt: exposureNow.Add(time.Hour)},
		{ID: "s1", RuleID: "rule-1", PathPrefix: " ", ExpiresAt: exposureNow.Add(time.Hour)},
		{ID: "s1", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow},
		{ID: "s1", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow.Add(-time.Hour)},
	}
	for i, s := range bad {
		if err := r.Suppress(s); !errors.Is(err, impl.ErrInvalidSuppression) {
			t.Fatalf("bad suppression %d error = %v, want ErrInvalidSuppression", i, err)
		}
	}
	good := impl.Suppression{ID: "s1", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow.Add(time.Hour)}
	if err := r.Suppress(good); err != nil {
		t.Fatalf("Suppress failed: %v", err)
	}
	if err := r.Suppress(good); !errors.Is(err, impl.ErrSuppressionExists) {
		t.Fatalf("duplicate suppression error = %v, want ErrSuppressionExists", err)
	}
	if err := r.RemoveSuppression("missing"); !errors.Is(err, impl.ErrUnknownSuppression) {
		t.Fatalf("unknown suppression removal error = %v, want ErrUnknownSuppression", err)
	}
}

func TestSweepExpiredSuppressions(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	if err := r.Suppress(impl.Suppression{ID: "short", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow.Add(time.Hour)}); err != nil {
		t.Fatalf("Suppress(short) failed: %v", err)
	}
	if err := r.Suppress(impl.Suppression{ID: "long", RuleID: "rule-1", PathPrefix: "lib/", ExpiresAt: exposureNow.Add(2 * time.Hour)}); err != nil {
		t.Fatalf("Suppress(long) failed: %v", err)
	}
	r.SetNow(exposureNow.Add(time.Hour))
	if got := r.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if err := r.RemoveSuppression("long"); err != nil {
		t.Fatalf("long suppression should survive sweep: %v", err)
	}
	if err := r.RemoveSuppression("short"); !errors.Is(err, impl.ErrUnknownSuppression) {
		t.Fatalf("short suppression removal error = %v, want ErrUnknownSuppression", err)
	}
	if got := r.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
}

func TestActiveFindingsFiltering(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-a", "a/1.go", 1))
	mustReportExposure(t, r, exposureFinding("fp-b", "b/1.go", 1))
	mustVerifyExposure(t, r, "fp-b", true)
	mustReportExposure(t, r, exposureFinding("fp-c", "c/1.go", 1))
	mustVerifyExposure(t, r, "fp-c", false)
	mustReportExposure(t, r, exposureFinding("fp-d", "d/1.go", 1))
	if err := r.Suppress(impl.Suppression{ID: "s-d", RuleID: "rule-1", PathPrefix: "d/", ExpiresAt: exposureNow.Add(time.Hour)}); err != nil {
		t.Fatalf("Suppress failed: %v", err)
	}
	active := r.ActiveFindings()
	if len(active) != 2 || active[0].Fingerprint != "fp-a" || active[1].Fingerprint != "fp-b" {
		t.Fatalf("active findings = %+v, want [fp-a fp-b]", active)
	}
	if active[1].State != impl.ExposureVerified {
		t.Fatalf("verified exposure state = %q, want verified", active[1].State)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "src/a.go", 1))
	mustVerifyExposure(t, r, "fp-1", true)
	mustReportExposure(t, r, exposureFinding("fp-1", "src/b.go", 2))
	if err := r.Suppress(impl.Suppression{ID: "s1", RuleID: "rule-1", PathPrefix: "src/", ExpiresAt: exposureNow.Add(3 * time.Hour)}); err != nil {
		t.Fatalf("Suppress failed: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	if _, err := r.Revoke("fp-1"); err != nil {
		t.Fatalf("Revoke after snapshot failed: %v", err)
	}
	if err := r.RemoveSuppression("s1"); err != nil {
		t.Fatalf("RemoveSuppression after snapshot failed: %v", err)
	}
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	exp, ok := r.Lookup("fp-1")
	if !ok || exp.State != impl.ExposureVerified {
		t.Fatalf("exposure after restore = %+v/%v, want verified/true", exp, ok)
	}
	if got := len(exp.Locations); got != 2 {
		t.Fatalf("locations after restore = %d, want 2", got)
	}
	if got := len(r.ActiveFindings()); got != 0 {
		t.Fatalf("active findings after restore = %d, want 0 while the suppression is live", got)
	}
	if err := r.RemoveSuppression("s1"); err != nil {
		t.Fatalf("restored suppression removal failed: %v", err)
	}
	if got := len(r.ActiveFindings()); got != 1 {
		t.Fatalf("active findings after suppression removal = %d, want 1", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newExposureRegistry(impl.ExposureConfig{})
	mustReportExposure(t, r, exposureFinding("fp-1", "src/a.go", 1))
	if err := r.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	invalid := []byte(`{"exposures":[{"fingerprint":"fp-x","rule":"rule-1","state":"weird","revision":1}]}`)
	if err := r.Restore(invalid); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("invalid state restore error = %v, want ErrBadSnapshot", err)
	}
	if exp, ok := r.Lookup("fp-1"); !ok || exp.State != impl.ExposureOpen || len(exp.Locations) != 1 {
		t.Fatalf("state changed after failed restore: %+v/%v", exp, ok)
	}
	if stats := r.Stats(); stats.Exposures != 1 || stats.Locations != 1 {
		t.Fatalf("stats after failed restore = %+v, want 1 exposure and 1 location", stats)
	}
}
