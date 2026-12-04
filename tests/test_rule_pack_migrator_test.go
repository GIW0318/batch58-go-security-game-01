package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-vuln-04"
)

var migratorNow = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

func newMigrator() *impl.RulePackMigrator {
	m := impl.NewRulePackMigrator(impl.MigratorConfig{
		MaxSuccessorsPerRule: 4,
		MaxMigrationEntries:  16,
	})
	m.SetNow(migratorNow)
	return m
}

func mustRule(t *testing.T, m *impl.RulePackMigrator, ruleID string) {
	t.Helper()
	if err := m.RegisterRule(impl.RuleRecord{RuleID: ruleID, PackVersion: 1, Severity: impl.SeverityHigh}); err != nil {
		t.Fatalf("RegisterRule(%q) failed: %v", ruleID, err)
	}
}

func mustFinding(t *testing.T, m *impl.RulePackMigrator, ruleID, fingerprint string) {
	t.Helper()
	if err := m.AddFinding(impl.Finding{RuleID: ruleID, Fingerprint: fingerprint}); err != nil {
		t.Fatalf("AddFinding(%q, %q) failed: %v", ruleID, fingerprint, err)
	}
}

func mustWaiver(t *testing.T, m *impl.RulePackMigrator, ruleID, fingerprint string, expires time.Time) {
	t.Helper()
	if err := m.AddWaiver(impl.Waiver{RuleID: ruleID, Fingerprint: fingerprint, ExpiresAt: expires}); err != nil {
		t.Fatalf("AddWaiver(%q, %q) failed: %v", ruleID, fingerprint, err)
	}
}

func renamePlan(oldRule, newRule string) impl.MigrationPlan {
	return impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{{
			OldRuleID: oldRule,
			Kind:      impl.MappingRename,
			NewRules:  []impl.RuleRecord{{RuleID: newRule, PackVersion: 2, Severity: impl.SeverityMedium}},
		}},
	}
}

func TestRegisterRuleRejectsInvalidAndDuplicate(t *testing.T) {
	m := newMigrator()
	if err := m.RegisterRule(impl.RuleRecord{RuleID: "", PackVersion: 1, Severity: impl.SeverityHigh}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("blank rule id error = %v, want ErrInvalidRule", err)
	}
	if err := m.RegisterRule(impl.RuleRecord{RuleID: "r1", PackVersion: 1, Severity: "urgent"}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("bad severity error = %v, want ErrInvalidRule", err)
	}
	if err := m.RegisterRule(impl.RuleRecord{RuleID: "r1", PackVersion: 2, Severity: impl.SeverityHigh}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("wrong pack version error = %v, want ErrInvalidRule", err)
	}
	mustRule(t, m, "r1")
	if err := m.RegisterRule(impl.RuleRecord{RuleID: "r1", PackVersion: 1, Severity: impl.SeverityLow}); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	if got := m.RuleCount(); got != 1 {
		t.Fatalf("rule count = %d, want 1", got)
	}
}

func TestAddFindingRequiresKnownRuleAndUniqueKey(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	if err := m.AddFinding(impl.Finding{RuleID: "missing", Fingerprint: "fp-1"}); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("unknown rule error = %v, want ErrUnknownRule", err)
	}
	if err := m.AddFinding(impl.Finding{RuleID: "r1", Fingerprint: " "}); !errors.Is(err, impl.ErrInvalidFinding) {
		t.Fatalf("blank fingerprint error = %v, want ErrInvalidFinding", err)
	}
	mustFinding(t, m, "r1", "fp-1")
	if err := m.AddFinding(impl.Finding{RuleID: "r1", Fingerprint: "fp-1"}); !errors.Is(err, impl.ErrFindingExists) {
		t.Fatalf("duplicate finding error = %v, want ErrFindingExists", err)
	}
	if got := m.FindingCount(); got != 1 {
		t.Fatalf("finding count = %d, want 1", got)
	}
}

func TestAddWaiverValidation(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	if err := m.AddWaiver(impl.Waiver{RuleID: "r1", Fingerprint: "fp-missing", ExpiresAt: migratorNow.Add(time.Hour)}); !errors.Is(err, impl.ErrUnknownFinding) {
		t.Fatalf("unknown finding error = %v, want ErrUnknownFinding", err)
	}
	if err := m.AddWaiver(impl.Waiver{RuleID: "r1", Fingerprint: "fp-1", ExpiresAt: migratorNow}); !errors.Is(err, impl.ErrWaiverExpired) {
		t.Fatalf("expired waiver error = %v, want ErrWaiverExpired", err)
	}
	mustWaiver(t, m, "r1", "fp-1", migratorNow.Add(time.Hour))
	if err := m.AddWaiver(impl.Waiver{RuleID: "r1", Fingerprint: "fp-1", ExpiresAt: migratorNow.Add(2 * time.Hour)}); !errors.Is(err, impl.ErrWaiverExists) {
		t.Fatalf("duplicate waiver error = %v, want ErrWaiverExists", err)
	}
	if got := m.WaiverCount(); got != 1 {
		t.Fatalf("waiver count = %d, want 1", got)
	}
}

func TestApplyRenameMovesFindingsAndWaivers(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	expires := migratorNow.Add(2 * time.Hour)
	mustWaiver(t, m, "r1", "fp-1", expires)
	result, err := m.Apply(renamePlan("r1", "r2"))
	if err != nil {
		t.Fatalf("Apply rename failed: %v", err)
	}
	if result.FromVersion != 1 || result.ToVersion != 2 {
		t.Fatalf("result versions = %d->%d, want 1->2", result.FromVersion, result.ToVersion)
	}
	if result.FindingsMoved != 1 || result.WaiversMoved != 1 || result.FindingsClosed != 0 {
		t.Fatalf("result counts = %+v, want one moved finding and one moved waiver", result)
	}
	if got := m.CurrentVersion(); got != 2 {
		t.Fatalf("current version = %d, want 2", got)
	}
	if _, ok := m.LookupFinding("r1", "fp-1"); ok {
		t.Fatal("finding still under old rule after rename")
	}
	finding, ok := m.LookupFinding("r2", "fp-1")
	if !ok || finding.Status != impl.FindingOpen || finding.Severity != impl.SeverityMedium {
		t.Fatalf("renamed finding = %+v, %v; want open medium", finding, ok)
	}
	waiver, ok := m.LookupWaiver("r2", "fp-1")
	if !ok || !waiver.ExpiresAt.Equal(expires) {
		t.Fatalf("renamed waiver = %+v, %v; want expiry preserved", waiver, ok)
	}
}

func TestApplyRejectsStaleAndFuturePlans(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	if _, err := m.Apply(renamePlan("r1", "r2")); err != nil {
		t.Fatalf("first migration failed: %v", err)
	}
	if _, err := m.Apply(renamePlan("r1", "r2")); !errors.Is(err, impl.ErrPackVersion) {
		t.Fatalf("replayed plan error = %v, want ErrPackVersion", err)
	}
	stale := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{{
			OldRuleID: "r2",
			Kind:      impl.MappingRename,
			NewRules:  []impl.RuleRecord{{RuleID: "r3", PackVersion: 2, Severity: impl.SeverityHigh}},
		}},
	}
	if _, err := m.Apply(stale); !errors.Is(err, impl.ErrPackVersion) {
		t.Fatalf("stale plan error = %v, want ErrPackVersion", err)
	}
	gap := impl.MigrationPlan{FromVersion: 2, ToVersion: 4}
	if _, err := m.Apply(gap); !errors.Is(err, impl.ErrPackVersion) {
		t.Fatalf("version gap error = %v, want ErrPackVersion", err)
	}
	if got := m.CurrentVersion(); got != 2 {
		t.Fatalf("current version after rejected plans = %d, want 2", got)
	}
}

func TestApplyRequiresCompleteCoverage(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustRule(t, m, "r2")
	mustFinding(t, m, "r2", "fp-2")
	plan := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{{
			OldRuleID: "r1",
			Kind:      impl.MappingRename,
			NewRules:  []impl.RuleRecord{{RuleID: "r1-next", PackVersion: 2, Severity: impl.SeverityHigh}},
		}},
	}
	if _, err := m.Apply(plan); !errors.Is(err, impl.ErrPlanIncomplete) {
		t.Fatalf("incomplete plan error = %v, want ErrPlanIncomplete", err)
	}
	if got := m.CurrentVersion(); got != 1 {
		t.Fatalf("current version = %d, want 1", got)
	}
	if _, ok := m.LookupFinding("r2", "fp-2"); !ok {
		t.Fatal("finding changed after rejected incomplete plan")
	}
}

func TestApplyRejectsUnknownOldRuleAndDuplicateNewID(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustRule(t, m, "r2")
	unknown := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{
			{OldRuleID: "r1", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r3", PackVersion: 2, Severity: impl.SeverityHigh}}},
			{OldRuleID: "r2", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r4", PackVersion: 2, Severity: impl.SeverityHigh}}},
			{OldRuleID: "r-missing", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r5", PackVersion: 2, Severity: impl.SeverityHigh}}},
		},
	}
	if _, err := m.Apply(unknown); !errors.Is(err, impl.ErrMappingInvalid) {
		t.Fatalf("unknown old rule error = %v, want ErrMappingInvalid", err)
	}
	collision := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{
			{OldRuleID: "r1", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r2", PackVersion: 2, Severity: impl.SeverityHigh}}},
			{OldRuleID: "r2", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r9", PackVersion: 2, Severity: impl.SeverityHigh}}},
		},
	}
	if _, err := m.Apply(collision); !errors.Is(err, impl.ErrMappingInvalid) {
		t.Fatalf("new id collision error = %v, want ErrMappingInvalid", err)
	}
	duplicate := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{
			{OldRuleID: "r1", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r7", PackVersion: 2, Severity: impl.SeverityHigh}}},
			{OldRuleID: "r2", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r7", PackVersion: 2, Severity: impl.SeverityHigh}}},
		},
	}
	if _, err := m.Apply(duplicate); !errors.Is(err, impl.ErrMappingInvalid) {
		t.Fatalf("duplicate new id error = %v, want ErrMappingInvalid", err)
	}
	if got := m.CurrentVersion(); got != 1 {
		t.Fatalf("current version after rejected mappings = %d, want 1", got)
	}
}

func TestApplyRetiresRule(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	mustWaiver(t, m, "r1", "fp-1", migratorNow.Add(time.Hour))
	plan := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings:    []impl.RuleMapping{{OldRuleID: "r1", Kind: impl.MappingRetire}},
	}
	result, err := m.Apply(plan)
	if err != nil {
		t.Fatalf("Apply retire failed: %v", err)
	}
	if result.FindingsClosed != 1 || result.WaiversDropped != 1 || result.FindingsMoved != 0 {
		t.Fatalf("retire result = %+v, want one closed finding and one dropped waiver", result)
	}
	finding, ok := m.LookupFinding("r1", "fp-1")
	if !ok || finding.Status != impl.FindingClosed || finding.CloseReason != impl.CloseReasonRetired {
		t.Fatalf("retired finding = %+v, %v; want closed with retire reason", finding, ok)
	}
	if _, ok := m.LookupWaiver("r1", "fp-1"); ok {
		t.Fatal("waiver survived rule retirement")
	}
}

func TestApplyMergeDeduplicatesFindings(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustRule(t, m, "r2")
	mustFinding(t, m, "r1", "fp-shared")
	mustFinding(t, m, "r2", "fp-shared")
	plan := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{
			{OldRuleID: "r1", Kind: impl.MappingMerge, NewRules: []impl.RuleRecord{{RuleID: "r-merged", PackVersion: 2, Severity: impl.SeverityCritical}}},
			{OldRuleID: "r2", Kind: impl.MappingMerge, NewRules: []impl.RuleRecord{{RuleID: "r-merged", PackVersion: 2, Severity: impl.SeverityCritical}}},
		},
	}
	result, err := m.Apply(plan)
	if err != nil {
		t.Fatalf("Apply merge failed: %v", err)
	}
	if result.FindingsMoved != 2 || result.FindingsMerged != 1 || result.FindingsClosed != 0 {
		t.Fatalf("merge result = %+v, want two moved and one merged", result)
	}
	if got := m.FindingCount(); got != 1 {
		t.Fatalf("finding count after merge = %d, want 1", got)
	}
	finding, ok := m.LookupFinding("r-merged", "fp-shared")
	if !ok || finding.Severity != impl.SeverityCritical || finding.Status != impl.FindingOpen {
		t.Fatalf("merged finding = %+v, %v; want open critical", finding, ok)
	}
}

func TestApplySplitFansOutFindingsAndWaivers(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	mustWaiver(t, m, "r1", "fp-1", migratorNow.Add(time.Hour))
	plan := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{{
			OldRuleID: "r1",
			Kind:      impl.MappingSplit,
			NewRules: []impl.RuleRecord{
				{RuleID: "r2a", PackVersion: 2, Severity: impl.SeverityHigh},
				{RuleID: "r2b", PackVersion: 2, Severity: impl.SeverityLow},
			},
		}},
	}
	result, err := m.Apply(plan)
	if err != nil {
		t.Fatalf("Apply split failed: %v", err)
	}
	if result.FindingsMoved != 1 || result.WaiversMoved != 1 || result.FindingsMerged != 0 {
		t.Fatalf("split result = %+v, want one moved finding and one moved waiver", result)
	}
	for _, ruleID := range []string{"r2a", "r2b"} {
		if _, ok := m.LookupFinding(ruleID, "fp-1"); !ok {
			t.Fatalf("finding missing for split successor %q", ruleID)
		}
		if _, ok := m.LookupWaiver(ruleID, "fp-1"); !ok {
			t.Fatalf("waiver missing for split successor %q", ruleID)
		}
	}
	if got := m.FindingCount(); got != 2 {
		t.Fatalf("finding count after split = %d, want 2", got)
	}
	if got := m.WaiverCount(); got != 2 {
		t.Fatalf("waiver count after split = %d, want 2", got)
	}
}

func TestApplyEnforcesSuccessorLimit(t *testing.T) {
	m := impl.NewRulePackMigrator(impl.MigratorConfig{MaxSuccessorsPerRule: 2, MaxMigrationEntries: 8})
	m.SetNow(migratorNow)
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	plan := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{{
			OldRuleID: "r1",
			Kind:      impl.MappingSplit,
			NewRules: []impl.RuleRecord{
				{RuleID: "r2a", PackVersion: 2, Severity: impl.SeverityHigh},
				{RuleID: "r2b", PackVersion: 2, Severity: impl.SeverityHigh},
				{RuleID: "r2c", PackVersion: 2, Severity: impl.SeverityHigh},
			},
		}},
	}
	if _, err := m.Apply(plan); !errors.Is(err, impl.ErrMappingInvalid) {
		t.Fatalf("successor limit error = %v, want ErrMappingInvalid", err)
	}
	if got := m.CurrentVersion(); got != 1 {
		t.Fatalf("current version = %d, want 1", got)
	}
	if _, ok := m.LookupFinding("r1", "fp-1"); !ok {
		t.Fatal("finding changed after rejected successor limit")
	}
}

func TestApplyIsAtomicOnLateValidationError(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustRule(t, m, "r2")
	mustFinding(t, m, "r1", "fp-1")
	mustFinding(t, m, "r2", "fp-2")
	plan := impl.MigrationPlan{
		FromVersion: 1,
		ToVersion:   2,
		Mappings: []impl.RuleMapping{
			{OldRuleID: "r1", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r-next", PackVersion: 2, Severity: impl.SeverityHigh}}},
			{OldRuleID: "r2", Kind: impl.MappingRename, NewRules: []impl.RuleRecord{{RuleID: "r-next", PackVersion: 2, Severity: impl.SeverityHigh}}},
		},
	}
	if _, err := m.Apply(plan); !errors.Is(err, impl.ErrMappingInvalid) {
		t.Fatalf("late duplicate error = %v, want ErrMappingInvalid", err)
	}
	if got := m.CurrentVersion(); got != 1 {
		t.Fatalf("current version = %d, want 1", got)
	}
	if _, ok := m.LookupFinding("r1", "fp-1"); !ok {
		t.Fatal("finding r1 changed after rejected plan")
	}
	if _, ok := m.LookupFinding("r2", "fp-2"); !ok {
		t.Fatal("finding r2 changed after rejected plan")
	}
	if _, ok := m.LookupFinding("r-next", "fp-1"); ok {
		t.Fatal("partial migration wrote a successor finding")
	}
}

func TestConcurrentApplyKeepsSingleWinner(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	plan := renamePlan("r1", "r2")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.Apply(plan)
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
		case errors.Is(err, impl.ErrPackVersion):
		default:
			t.Fatalf("concurrent Apply error = %v, want nil or ErrPackVersion", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted migrations = %d, want exactly 1", accepted)
	}
	if got := m.CurrentVersion(); got != 2 {
		t.Fatalf("current version = %d, want 2", got)
	}
	if _, ok := m.LookupFinding("r2", "fp-1"); !ok {
		t.Fatal("finding missing after concurrent migration")
	}
}

func TestSnapshotRestorePreservesVersionAndEntries(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	mustWaiver(t, m, "r1", "fp-1", migratorNow.Add(time.Hour))
	if _, err := m.Apply(renamePlan("r1", "r2")); err != nil {
		t.Fatalf("migration before snapshot failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMigrator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CurrentVersion(); got != 2 {
		t.Fatalf("restored version = %d, want 2", got)
	}
	if _, ok := restored.LookupFinding("r2", "fp-1"); !ok {
		t.Fatal("restored finding missing")
	}
	if _, ok := restored.LookupWaiver("r2", "fp-1"); !ok {
		t.Fatal("restored waiver missing")
	}
	if _, err := restored.Apply(renamePlan("r1", "r2")); !errors.Is(err, impl.ErrPackVersion) {
		t.Fatalf("replayed plan after restore error = %v, want ErrPackVersion", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	m := newMigrator()
	mustRule(t, m, "r1")
	mustFinding(t, m, "r1", "fp-1")
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := m.CurrentVersion(); got != 1 {
		t.Fatalf("version after bad restore = %d, want 1", got)
	}
	if _, ok := m.LookupFinding("r1", "fp-1"); !ok {
		t.Fatal("finding lost after bad restore")
	}
}
