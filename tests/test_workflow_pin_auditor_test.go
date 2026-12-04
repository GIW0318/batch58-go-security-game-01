package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-vuln-05"
)

var auditNow = time.Date(2026, 7, 14, 8, 30, 0, 0, time.UTC)

func newAuditor() *impl.WorkflowPinAuditor {
	a := impl.NewWorkflowPinAuditor(impl.AuditPolicy{
		Revision:          "policy-1",
		RequireSHA:        true,
		TrustedPublishers: []string{"trusted-org"},
		AllowLocalActions: false,
		MaxFindings:       8,
		SensitiveTriggers: []string{"pull_request_target"},
	})
	a.SetNow(auditNow)
	return a
}

func workflowWithSteps(id string, steps ...impl.StepSpec) impl.WorkflowSpec {
	return impl.WorkflowSpec{
		ID:          id,
		Trigger:     "push",
		Permissions: map[string]string{"contents": "read"},
		Jobs:        []impl.JobSpec{{ID: "build", Steps: steps}},
	}
}

func step(index int, uses string) impl.StepSpec {
	return impl.StepSpec{Index: index, Uses: uses}
}

func TestAuditRejectsInvalidWorkflow(t *testing.T) {
	a := newAuditor()
	cases := []impl.WorkflowSpec{
		{ID: "", Trigger: "push", Jobs: []impl.JobSpec{{ID: "build", Steps: []impl.StepSpec{step(0, "actions/checkout@"+shaRef)}}}},
		{ID: "wf", Trigger: "", Jobs: []impl.JobSpec{{ID: "build", Steps: []impl.StepSpec{step(0, "actions/checkout@"+shaRef)}}}},
		{ID: "wf", Trigger: "push"},
		{ID: "wf", Trigger: "push", Jobs: []impl.JobSpec{{ID: "build", Steps: []impl.StepSpec{{Index: 0}}}}},
	}
	for i, wf := range cases {
		if _, err := a.Audit(wf); !errors.Is(err, impl.ErrInvalidWorkflow) {
			t.Fatalf("case %d error = %v, want ErrInvalidWorkflow", i, err)
		}
	}
}

const shaRef = "0123456789abcdef0123456789abcdef01234567"

func TestUnpinnedActionProducesHighFinding(t *testing.T) {
	a := newAuditor()
	report, err := a.Audit(workflowWithSteps("wf-1", step(2, "actions/checkout@v4")))
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("findings = %+v, want one", report.Findings)
	}
	finding := report.Findings[0]
	if finding.Code != impl.CodeUnpinnedAction || finding.Severity != impl.SeverityHigh {
		t.Fatalf("finding = %+v, want unpinned high", finding)
	}
	if finding.StepIndex != 2 || finding.Target != "actions/checkout@v4" {
		t.Fatalf("finding location = %+v, want step 2 and original target", finding)
	}
	if finding.Fingerprint == "" || finding.Waived {
		t.Fatalf("finding fingerprint/waived = %q/%v, want stable and unwaived", finding.Fingerprint, finding.Waived)
	}
}

func TestSHAPinnedActionPasses(t *testing.T) {
	a := newAuditor()
	report, err := a.Audit(workflowWithSteps("wf-2", step(0, "actions/checkout@"+shaRef)))
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("findings = %+v, want none for sha pinned action", report.Findings)
	}
}

func TestUntrustedPublisherFinding(t *testing.T) {
	a := impl.NewWorkflowPinAuditor(impl.AuditPolicy{
		Revision:          "policy-2",
		RequireSHA:        false,
		TrustedPublishers: []string{"trusted-org"},
		AllowLocalActions: false,
		MaxFindings:       8,
	})
	a.SetNow(auditNow)
	report, err := a.Audit(workflowWithSteps("wf-3", step(0, "evil-org/tool@v1"), step(1, "trusted-org/tool@v1")))
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("findings = %+v, want one untrusted source", report.Findings)
	}
	if report.Findings[0].Code != impl.CodeUntrustedSource || report.Findings[0].Target != "evil-org/tool@v1" {
		t.Fatalf("finding = %+v, want untrusted-source for evil-org", report.Findings[0])
	}
}

func TestLocalActionPolicy(t *testing.T) {
	blocked := newAuditor()
	report, err := blocked.Audit(workflowWithSteps("wf-4", step(0, "./.github/actions/build")))
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 1 || report.Findings[0].Code != impl.CodeLocalAction {
		t.Fatalf("findings = %+v, want local-action finding", report.Findings)
	}
	allowed := impl.NewWorkflowPinAuditor(impl.AuditPolicy{
		Revision:          "policy-3",
		RequireSHA:        true,
		TrustedPublishers: []string{"trusted-org"},
		AllowLocalActions: true,
		MaxFindings:       8,
	})
	allowed.SetNow(auditNow)
	report, err = allowed.Audit(workflowWithSteps("wf-5", step(0, "./.github/actions/build")))
	if err != nil {
		t.Fatalf("Audit with local allowed failed: %v", err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("findings = %+v, want none for allowed local action", report.Findings)
	}
}

func TestSensitiveTriggerWriteFinding(t *testing.T) {
	a := newAuditor()
	wf := workflowWithSteps("wf-6", step(0, "actions/checkout@"+shaRef))
	wf.Trigger = "pull_request_target"
	wf.Permissions = map[string]string{"contents": "write"}
	report, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 1 || report.Findings[0].Code != impl.CodeSensitiveWrite {
		t.Fatalf("findings = %+v, want sensitive-trigger-write", report.Findings)
	}
	wf.ID = "wf-7"
	wf.Permissions = map[string]string{"contents": "read"}
	report, err = a.Audit(wf)
	if err != nil {
		t.Fatalf("Audit read permission failed: %v", err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("findings = %+v, want none for read permission", report.Findings)
	}
}

func TestFindingsSortedWithStableFingerprints(t *testing.T) {
	a := newAuditor()
	report, err := a.Audit(workflowWithSteps("wf-8",
		step(5, "actions/upload@v3"),
		step(1, "actions/checkout@v4"),
		step(3, "evil-org/tool@main"),
	))
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 3 {
		t.Fatalf("findings = %+v, want three", report.Findings)
	}
	if report.Findings[0].StepIndex != 1 || report.Findings[1].StepIndex != 3 || report.Findings[2].StepIndex != 5 {
		t.Fatalf("finding order = %+v, want step order 1,3,5", report.Findings)
	}
	seen := map[string]bool{}
	for _, finding := range report.Findings {
		if finding.Fingerprint == "" {
			t.Fatalf("empty fingerprint in %+v", finding)
		}
		if seen[finding.Fingerprint] {
			t.Fatalf("duplicate fingerprint %q", finding.Fingerprint)
		}
		seen[finding.Fingerprint] = true
	}
}

func TestAuditIsIdempotent(t *testing.T) {
	a := newAuditor()
	wf := workflowWithSteps("wf-9", step(0, "actions/checkout@v4"))
	first, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("first Audit failed: %v", err)
	}
	second, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("second Audit failed: %v", err)
	}
	if first.WorkflowDigest != second.WorkflowDigest {
		t.Fatalf("digests = %q/%q, want equal", first.WorkflowDigest, second.WorkflowDigest)
	}
	if len(second.Findings) != len(first.Findings) {
		t.Fatalf("second findings = %+v, want %d", second.Findings, len(first.Findings))
	}
	if got := a.WorkflowCount(); got != 1 {
		t.Fatalf("workflow count = %d, want 1", got)
	}
	if got := a.Stats().Audits; got != 1 {
		t.Fatalf("audit counter = %d, want 1 for identical input", got)
	}
}

func TestReportMissingReturnsFalse(t *testing.T) {
	a := newAuditor()
	if _, ok := a.Report("never-audited"); ok {
		t.Fatal("Report(never-audited) = found, want missing")
	}
	if _, err := a.Audit(workflowWithSteps("wf-known", step(0, "actions/checkout@"+shaRef))); err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if _, ok := a.Report("wf-known"); !ok {
		t.Fatal("Report(wf-known) = missing, want cached report")
	}
	if got := a.WorkflowCount(); got != 1 {
		t.Fatalf("workflow count = %d, want 1", got)
	}
}

func TestWaiveSuppressesFinding(t *testing.T) {
	a := newAuditor()
	wf := workflowWithSteps("wf-10", step(0, "actions/checkout@v4"))
	report, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	fingerprint := report.Findings[0].Fingerprint
	if err := a.Waive("wf-10", fingerprint, "temporary exception", 30*time.Minute); err != nil {
		t.Fatalf("Waive failed: %v", err)
	}
	stored, ok := a.Report("wf-10")
	if !ok {
		t.Fatal("Report after waiver = missing")
	}
	if !stored.Findings[0].Waived {
		t.Fatalf("finding after waiver = %+v, want waived", stored.Findings[0])
	}
	waivers := a.Waivers("wf-10")
	if len(waivers) != 1 || waivers[0].Fingerprint != fingerprint {
		t.Fatalf("waivers = %+v, want one matching waiver", waivers)
	}
}

func TestWaiverExpires(t *testing.T) {
	a := newAuditor()
	wf := workflowWithSteps("wf-11", step(0, "actions/checkout@v4"))
	report, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if err := a.Waive("wf-11", report.Findings[0].Fingerprint, "short exception", 5*time.Minute); err != nil {
		t.Fatalf("Waive failed: %v", err)
	}
	a.SetNow(auditNow.Add(5 * time.Minute))
	refreshed, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("Audit after waiver expiry failed: %v", err)
	}
	if refreshed.Findings[0].Waived {
		t.Fatalf("finding after waiver expiry = %+v, want unwaived", refreshed.Findings[0])
	}
	if got := len(a.Waivers("wf-11")); got != 0 {
		t.Fatalf("live waivers = %d, want 0", got)
	}
}

func TestPolicyRevisionInvalidatesReports(t *testing.T) {
	a := newAuditor()
	if _, err := a.Audit(workflowWithSteps("wf-12", step(0, "actions/checkout@"+shaRef))); err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if err := a.SetPolicy(impl.AuditPolicy{
		Revision:          "policy-1",
		RequireSHA:        false,
		TrustedPublishers: []string{"trusted-org"},
		AllowLocalActions: true,
		MaxFindings:       8,
	}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("same revision error = %v, want ErrInvalidPolicy", err)
	}
	if err := a.SetPolicy(impl.AuditPolicy{
		Revision:          "policy-2",
		RequireSHA:        false,
		TrustedPublishers: []string{"trusted-org"},
		AllowLocalActions: true,
		MaxFindings:       8,
	}); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if _, ok := a.Report("wf-12"); ok {
		t.Fatal("Report after policy revision = found, want invalidated")
	}
	if got := a.Policy().Revision; got != "policy-2" {
		t.Fatalf("active revision = %q, want policy-2", got)
	}
}

func TestFindingCapTruncates(t *testing.T) {
	a := impl.NewWorkflowPinAuditor(impl.AuditPolicy{
		Revision:          "policy-4",
		RequireSHA:        true,
		TrustedPublishers: []string{"trusted-org"},
		AllowLocalActions: false,
		MaxFindings:       2,
	})
	a.SetNow(auditNow)
	report, err := a.Audit(workflowWithSteps("wf-13",
		step(0, "actions/checkout@v4"),
		step(1, "actions/upload@v3"),
		step(2, "actions/cache@v4"),
	))
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Findings) != 2 {
		t.Fatalf("findings = %+v, want cap of two", report.Findings)
	}
	if report.Findings[1].Code != impl.CodeFindingsTruncated {
		t.Fatalf("last finding = %+v, want truncation marker", report.Findings[1])
	}
}

func TestSnapshotRestorePreservesReportsAndWaivers(t *testing.T) {
	a := newAuditor()
	wf := workflowWithSteps("wf-14", step(0, "actions/checkout@v4"))
	report, err := a.Audit(wf)
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if err := a.Waive("wf-14", report.Findings[0].Fingerprint, "carried exception", time.Hour); err != nil {
		t.Fatalf("Waive failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuditor()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Report("wf-14")
	if !ok || len(stored.Findings) != 1 || !stored.Findings[0].Waived {
		t.Fatalf("restored report = %+v, %v; want waived finding", stored, ok)
	}
	if got := restored.Policy().Revision; got != "policy-1" {
		t.Fatalf("restored policy revision = %q, want policy-1", got)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newAuditor()
	wf := workflowWithSteps("wf-15", step(0, "actions/checkout@v4"))
	if _, err := a.Audit(wf); err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := a.Report("wf-15"); !ok {
		t.Fatal("bad restore removed existing report")
	}
}
