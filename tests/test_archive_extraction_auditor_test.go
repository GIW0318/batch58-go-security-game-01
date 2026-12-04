package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-vuln-02"
)

const testRoot = "/srv/drop"

func newArchiveAuditor() *impl.ArchiveExtractionAuditor {
	return impl.NewArchiveExtractionAuditor(impl.ArchiveAuditConfig{
		Root:          testRoot,
		MaxEntries:    32,
		MaxTotalBytes: 1 << 20,
		MaxDepth:      6,
		MaxLinkHops:   8,
	})
}

func fileEntry(name string, size int64) impl.ArchiveEntry {
	return impl.ArchiveEntry{Name: name, Kind: impl.EntryFile, Size: size, Mode: 0o644}
}

func dirEntry(name string) impl.ArchiveEntry {
	return impl.ArchiveEntry{Name: name, Kind: impl.EntryDir, Mode: 0o755}
}

func symlinkEntry(name, target string) impl.ArchiveEntry {
	return impl.ArchiveEntry{Name: name, Kind: impl.EntrySymlink, Target: target, Mode: 0o777}
}

func hardlinkEntry(name, target string) impl.ArchiveEntry {
	return impl.ArchiveEntry{Name: name, Kind: impl.EntryHardlink, Target: target, Mode: 0o644}
}

func mustBegin(t *testing.T, a *impl.ArchiveExtractionAuditor, planID string, entries []impl.ArchiveEntry) impl.AuditReport {
	t.Helper()
	report, err := a.BeginPlan(planID, entries)
	if err != nil {
		t.Fatalf("BeginPlan(%q) failed: %v", planID, err)
	}
	return report
}

func rejectionCodes(report impl.AuditReport) []string {
	codes := make([]string, 0, len(report.Rejections))
	for _, rejection := range report.Rejections {
		codes = append(codes, rejection.Code)
	}
	return codes
}

func hasCode(report impl.AuditReport, code string) bool {
	for _, rejection := range report.Rejections {
		if rejection.Code == code {
			return true
		}
	}
	return false
}

func TestBeginPlanAcceptsSafeEntries(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-ok", []impl.ArchiveEntry{
		fileEntry("app/config.txt", 120),
		dirEntry("logs"),
		symlinkEntry("current", "app"),
	})
	if report.Status != impl.PlanPending {
		t.Fatalf("status = %q, want pending", report.Status)
	}
	if len(report.Entries) != 3 || len(report.Rejections) != 0 {
		t.Fatalf("report = %+v, want 3 accepted and no rejections", report)
	}
	if report.TotalBytes != 120 {
		t.Fatalf("total bytes = %d, want 120", report.TotalBytes)
	}
	byName := make(map[string]impl.ResolvedEntry)
	for _, entry := range report.Entries {
		byName[entry.Name] = entry
	}
	if got := byName["app/config.txt"].Resolved; got != "/srv/drop/app/config.txt" {
		t.Fatalf("file landing = %q", got)
	}
	if got := byName["current"].Target; got != "/srv/drop/app" {
		t.Fatalf("symlink target = %q, want /srv/drop/app", got)
	}
	if got := byName["app/config.txt"].Mode; got != 0o644 {
		t.Fatalf("mode = %o, want 644", got)
	}
	if got := a.PlanCount(); got != 1 {
		t.Fatalf("plan count = %d, want 1", got)
	}
}

func TestBeginPlanRejectsUnsafeNames(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-names", []impl.ArchiveEntry{
		fileEntry("../escape", 1),
		fileEntry("/absolute", 1),
		fileEntry("dir\\file", 1),
		fileEntry("", 1),
		fileEntry("a/./b", 1),
	})
	if report.Status != impl.PlanRejected {
		t.Fatalf("status = %q, want rejected", report.Status)
	}
	if len(report.Rejections) != 5 {
		t.Fatalf("rejections = %v, want 5 invalid names", rejectionCodes(report))
	}
	for _, rejection := range report.Rejections {
		if rejection.Code != "invalid_name" {
			t.Fatalf("rejection code = %q, want invalid_name", rejection.Code)
		}
	}
	if len(report.Entries) != 0 {
		t.Fatalf("accepted entries = %d, want 0", len(report.Entries))
	}
	if err := a.Commit("plan-names"); !errors.Is(err, impl.ErrPlanRejected) {
		t.Fatalf("commit rejected plan error = %v, want ErrPlanRejected", err)
	}
}

func TestBeginPlanRejectsUnknownKindAndNegativeSize(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-kind", []impl.ArchiveEntry{
		{Name: "device", Kind: "device", Size: 0},
		{Name: "bad.txt", Kind: impl.EntryFile, Size: -4},
	})
	if report.Status != impl.PlanRejected {
		t.Fatalf("status = %q, want rejected", report.Status)
	}
	if !hasCode(report, "kind") || !hasCode(report, "negative_size") {
		t.Fatalf("codes = %v, want kind and negative_size", rejectionCodes(report))
	}
}

func TestBeginPlanRejectsDuplicateLanding(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-dup", []impl.ArchiveEntry{
		fileEntry("same.txt", 5),
		fileEntry("same.txt", 5),
	})
	if !hasCode(report, "duplicate") {
		t.Fatalf("codes = %v, want duplicate", rejectionCodes(report))
	}
	if len(report.Entries) != 1 {
		t.Fatalf("accepted entries = %d, want 1", len(report.Entries))
	}
}

func TestSymlinkEscapeIsRejected(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-escape", []impl.ArchiveEntry{
		symlinkEntry("up", "../../etc/passwd"),
		symlinkEntry("abs", "/etc/shadow"),
		symlinkEntry("win", "..\\..\\boot.ini"),
	})
	if report.Status != impl.PlanRejected {
		t.Fatalf("status = %q, want rejected", report.Status)
	}
	if !hasCode(report, "symlink_escape") {
		t.Fatalf("codes = %v, want symlink_escape", rejectionCodes(report))
	}
	if count := len(report.Rejections); count != 3 {
		t.Fatalf("rejections = %v, want 3", rejectionCodes(report))
	}
}

func TestSymlinkChainResolvesUnderRoot(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-chain", []impl.ArchiveEntry{
		dirEntry("data"),
		symlinkEntry("link", "data"),
		fileEntry("link/file.txt", 10),
	})
	if report.Status != impl.PlanPending {
		t.Fatalf("status = %q, rejections=%v", report.Status, rejectionCodes(report))
	}
	if len(report.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(report.Entries))
	}
	if got := report.Entries[2].Resolved; got != "/srv/drop/data/file.txt" {
		t.Fatalf("resolved through symlink = %q, want /srv/drop/data/file.txt", got)
	}
}

func TestSymlinkLoopIsRejected(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-loop", []impl.ArchiveEntry{
		symlinkEntry("a", "b"),
		symlinkEntry("b", "a"),
	})
	if report.Status != impl.PlanRejected {
		t.Fatalf("status = %q, want rejected", report.Status)
	}
	if !hasCode(report, "symlink_loop") {
		t.Fatalf("codes = %v, want symlink_loop", rejectionCodes(report))
	}
}

func TestHardlinkToAcceptedFile(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-hard", []impl.ArchiveEntry{
		fileEntry("data/original.bin", 100),
		hardlinkEntry("alias.bin", "data/original.bin"),
	})
	if report.Status != impl.PlanPending {
		t.Fatalf("status = %q, rejections=%v", report.Status, rejectionCodes(report))
	}
	if len(report.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(report.Entries))
	}
	alias := report.Entries[1]
	if alias.Kind != impl.EntryHardlink || alias.Target != "/srv/drop/data/original.bin" {
		t.Fatalf("hardlink = %+v, want target data/original.bin", alias)
	}
}

func TestHardlinkTargetMustBeAcceptedRegularFile(t *testing.T) {
	a := newArchiveAuditor()
	report := mustBegin(t, a, "plan-hard-bad", []impl.ArchiveEntry{
		dirEntry("dir"),
		fileEntry("real.txt", 3),
		symlinkEntry("link", "real.txt"),
		hardlinkEntry("to-missing", "missing.txt"),
		hardlinkEntry("to-dir", "dir"),
		hardlinkEntry("to-link", "link"),
	})
	if !hasCode(report, "hardlink_target") {
		t.Fatalf("codes = %v, want hardlink_target", rejectionCodes(report))
	}
	if len(report.Rejections) != 3 {
		t.Fatalf("rejections = %v, want 3", rejectionCodes(report))
	}
}

func TestDepthAndEntryBudget(t *testing.T) {
	shallow := impl.NewArchiveExtractionAuditor(impl.ArchiveAuditConfig{
		Root: testRoot, MaxEntries: 10, MaxTotalBytes: 1000, MaxDepth: 2, MaxLinkHops: 4,
	})
	report := mustBegin(t, shallow, "plan-depth", []impl.ArchiveEntry{fileEntry("a/b/c.txt", 1)})
	if report.Status != impl.PlanRejected || !hasCode(report, "depth") {
		t.Fatalf("depth report = %+v, want depth rejection", report)
	}
	limited := impl.NewArchiveExtractionAuditor(impl.ArchiveAuditConfig{
		Root: testRoot, MaxEntries: 2, MaxTotalBytes: 1000, MaxDepth: 5, MaxLinkHops: 4,
	})
	report = mustBegin(t, limited, "plan-count", []impl.ArchiveEntry{
		fileEntry("a", 1), fileEntry("b", 1), fileEntry("c", 1),
	})
	if report.Status != impl.PlanRejected || !hasCode(report, "entry_budget") {
		t.Fatalf("entry budget report = %+v, want entry_budget", report)
	}
	if len(report.Entries) != 0 {
		t.Fatalf("accepted entries = %d, want 0", len(report.Entries))
	}
}

func TestSizeBudgetRejectsEntryAndPlan(t *testing.T) {
	a := impl.NewArchiveExtractionAuditor(impl.ArchiveAuditConfig{
		Root: testRoot, MaxEntries: 10, MaxTotalBytes: 100, MaxDepth: 5, MaxLinkHops: 4,
	})
	report := mustBegin(t, a, "plan-size", []impl.ArchiveEntry{
		fileEntry("first.bin", 60),
		fileEntry("second.bin", 60),
	})
	if report.Status != impl.PlanRejected || !hasCode(report, "size_budget") {
		t.Fatalf("report = %+v, want size_budget rejection", report)
	}
	if report.TotalBytes != 60 {
		t.Fatalf("total bytes = %d, want 60", report.TotalBytes)
	}
	if len(report.Entries) != 1 {
		t.Fatalf("accepted entries = %d, want 1", len(report.Entries))
	}
	if err := a.Commit("plan-size"); !errors.Is(err, impl.ErrPlanRejected) {
		t.Fatalf("commit error = %v, want ErrPlanRejected", err)
	}
}

func TestCommitIsIdempotentAndBeginReplays(t *testing.T) {
	a := newArchiveAuditor()
	entries := []impl.ArchiveEntry{fileEntry("app/a.txt", 7)}
	mustBegin(t, a, "plan-commit", entries)
	if err := a.Commit("plan-commit"); err != nil {
		t.Fatalf("first commit failed: %v", err)
	}
	if err := a.Commit("plan-commit"); err != nil {
		t.Fatalf("second commit failed: %v", err)
	}
	if got := a.CommittedCount(); got != 1 {
		t.Fatalf("committed count = %d, want 1", got)
	}
	report := mustBegin(t, a, "plan-commit", entries)
	if report.Status != impl.PlanCommitted {
		t.Fatalf("replayed status = %q, want committed", report.Status)
	}
	if _, err := a.BeginPlan("plan-commit", []impl.ArchiveEntry{fileEntry("other.txt", 1)}); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("different replay error = %v, want ErrPlanExists", err)
	}
}

func TestAbortOnlyAffectsPendingPlan(t *testing.T) {
	a := newArchiveAuditor()
	mustBegin(t, a, "plan-abort", []impl.ArchiveEntry{fileEntry("a.txt", 1)})
	if err := a.Abort("plan-abort"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if err := a.Abort("plan-abort"); err != nil {
		t.Fatalf("repeat Abort failed: %v", err)
	}
	if err := a.Commit("plan-abort"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("commit after abort error = %v, want ErrPlanState", err)
	}
	report, ok := a.Report("plan-abort")
	if !ok || report.Status != impl.PlanAborted {
		t.Fatalf("report = %+v, %v; want aborted", report, ok)
	}
	mustBegin(t, a, "plan-done", []impl.ArchiveEntry{fileEntry("b.txt", 1)})
	if err := a.Commit("plan-done"); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if err := a.Abort("plan-done"); !errors.Is(err, impl.ErrPlanState) {
		t.Fatalf("abort committed error = %v, want ErrPlanState", err)
	}
}

func TestSnapshotRestoreKeepsPlanStates(t *testing.T) {
	a := newArchiveAuditor()
	mustBegin(t, a, "plan-pending", []impl.ArchiveEntry{fileEntry("pending.txt", 9)})
	mustBegin(t, a, "plan-committed", []impl.ArchiveEntry{fileEntry("done.txt", 4)})
	if err := a.Commit("plan-committed"); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArchiveAuditor()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PlanCount(); got != 2 {
		t.Fatalf("restored plan count = %d, want 2", got)
	}
	if got := restored.CommittedCount(); got != 1 {
		t.Fatalf("restored committed = %d, want 1", got)
	}
	pending, ok := restored.Report("plan-pending")
	if !ok || pending.Status != impl.PlanPending {
		t.Fatalf("restored pending = %+v, %v", pending, ok)
	}
	committed, ok := restored.Report("plan-committed")
	if !ok || committed.Status != impl.PlanCommitted {
		t.Fatalf("restored committed = %+v, %v", committed, ok)
	}
	if err := restored.Commit("plan-pending"); err != nil {
		t.Fatalf("commit after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.CommittedCount(); got != 2 {
		t.Fatalf("committed after bad restore = %d, want 2", got)
	}
}

func TestConcurrentCommitSingleTransition(t *testing.T) {
	a := newArchiveAuditor()
	mustBegin(t, a, "plan-race", []impl.ArchiveEntry{fileEntry("race.txt", 1)})
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.Commit("plan-race")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent commit error = %v", err)
		}
	}
	if got := a.CommittedCount(); got != 1 {
		t.Fatalf("committed count = %d, want 1", got)
	}
	report, _ := a.Report("plan-race")
	if report.Status != impl.PlanCommitted {
		t.Fatalf("status = %q, want committed", report.Status)
	}
	if err := a.Commit("missing"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("missing plan commit error = %v, want ErrPlanNotFound", err)
	}
}
