package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-02"
)

var guardNow = time.Date(2026, 8, 4, 9, 0, 0, 0, time.UTC)

func newGuard() *impl.QuicPathMigrationGuard {
	g := impl.NewQuicPathMigrationGuard(impl.PathGuardConfig{
		MaxOpenPaths:         6,
		MaxMigrationAttempts: 4,
		AmplificationFactor:  3,
		ProbeTTL:             30 * time.Second,
	})
	g.SetNow(guardNow)
	return g
}

func openPath(t *testing.T, g *impl.QuicPathMigrationGuard, id string) impl.PathState {
	t.Helper()
	st, err := g.OpenPath(id, id+".example")
	if err != nil {
		t.Fatalf("OpenPath(%q) failed: %v", id, err)
	}
	return st
}

func validatePath(t *testing.T, g *impl.QuicPathMigrationGuard, id string) impl.PathState {
	t.Helper()
	if _, err := g.ProbePath(id, "challenge-"+id); err != nil {
		t.Fatalf("ProbePath(%q) failed: %v", id, err)
	}
	st, err := g.ValidatePath(id, "challenge-"+id)
	if err != nil {
		t.Fatalf("ValidatePath(%q) failed: %v", id, err)
	}
	return st
}

func TestOpenPathRegistersProbingPath(t *testing.T) {
	g := newGuard()
	st := openPath(t, g, "path-a")
	if st.Status != impl.PathProbing {
		t.Fatalf("status = %q, want probing", st.Status)
	}
	if st.PathID != "path-a" || st.Address != "path-a.example" {
		t.Fatalf("state = %+v, want path-a/path-a.example", st)
	}
	if st.CIDSeq != 1 {
		t.Fatalf("first CID sequence = %d, want 1", st.CIDSeq)
	}
	if st.ReceivedBytes != 0 || st.SentBytes != 0 || st.HasProbe {
		t.Fatalf("fresh path counters = %+v, want zero counters and no probe", st)
	}
	if got := g.PathCount(); got != 1 {
		t.Fatalf("path count = %d, want 1", got)
	}
	if got := g.ActivePath(); got != "" {
		t.Fatalf("active path = %q, want empty", got)
	}
}

func TestOpenPathRejectsInvalidDuplicateAndLimit(t *testing.T) {
	g := newGuard()
	if _, err := g.OpenPath("", "addr"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank path error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.OpenPath("path-blank", " "); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank address error = %v, want ErrInvalidPath", err)
	}
	openPath(t, g, "path-1")
	if _, err := g.OpenPath("path-1", "other.example"); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
	openPath(t, g, "path-2")
	openPath(t, g, "path-3")
	openPath(t, g, "path-4")
	openPath(t, g, "path-5")
	openPath(t, g, "path-6")
	if _, err := g.OpenPath("path-7", "path-7.example"); !errors.Is(err, impl.ErrPathLimit) {
		t.Fatalf("over limit error = %v, want ErrPathLimit", err)
	}
	if got := g.PathCount(); got != 6 {
		t.Fatalf("path count = %d, want 6", got)
	}
}

func TestProbePathIssuesDigestAndExpiry(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-p")
	probe, err := g.ProbePath("path-p", "secret-challenge")
	if err != nil {
		t.Fatalf("ProbePath failed: %v", err)
	}
	if probe.PathID != "path-p" {
		t.Fatalf("probe path = %q, want path-p", probe.PathID)
	}
	if probe.ChallengeDigest == "" || probe.ChallengeDigest == "secret-challenge" {
		t.Fatalf("probe digest = %q, want opaque digest", probe.ChallengeDigest)
	}
	wantExpiry := guardNow.Add(30 * time.Second)
	if !probe.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("probe expiry = %v, want %v", probe.ExpiresAt, wantExpiry)
	}
	st, ok := g.Path("path-p")
	if !ok || !st.HasProbe || st.ProbeDigest != probe.ChallengeDigest {
		t.Fatalf("stored path = %+v, want pending probe with same digest", st)
	}
	if _, err := g.ProbePath("path-missing", "c"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown path probe error = %v, want ErrPathNotFound", err)
	}
	if _, err := g.ProbePath("path-p", ""); !errors.Is(err, impl.ErrInvalidProbe) {
		t.Fatalf("blank challenge error = %v, want ErrInvalidProbe", err)
	}
}

func TestProbePathAllowsOnlyOnePendingProbe(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-a")
	openPath(t, g, "path-b")
	if _, err := g.ProbePath("path-a", "challenge-a"); err != nil {
		t.Fatalf("first probe failed: %v", err)
	}
	if _, err := g.ProbePath("path-b", "challenge-b"); !errors.Is(err, impl.ErrProbePending) {
		t.Fatalf("second path probe error = %v, want ErrProbePending", err)
	}
	if _, err := g.ProbePath("path-a", "challenge-a2"); !errors.Is(err, impl.ErrProbePending) {
		t.Fatalf("same path second probe error = %v, want ErrProbePending", err)
	}
	if st, _ := g.Path("path-b"); st.HasProbe {
		t.Fatalf("path-b unexpectedly has probe: %+v", st)
	}
}

func TestValidatePathConsumesChallengeOnce(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-v")
	if _, err := g.ProbePath("path-v", "right"); err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if _, err := g.ValidatePath("path-v", "wrong"); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("wrong challenge error = %v, want ErrChallengeMismatch", err)
	}
	if _, err := g.ValidatePath("path-v", "right"); !errors.Is(err, impl.ErrProbeMissing) {
		t.Fatalf("reused challenge error = %v, want ErrProbeMissing", err)
	}
	if _, err := g.ProbePath("path-v", "right"); err != nil {
		t.Fatalf("re-probe failed: %v", err)
	}
	st, err := g.ValidatePath("path-v", "right")
	if err != nil {
		t.Fatalf("second validate failed: %v", err)
	}
	if st.Status != impl.PathValidated || !st.ValidatedAt.Equal(guardNow) {
		t.Fatalf("validated state = %+v, want validated at module clock", st)
	}
	if st.HasProbe || st.ProbeDigest != "" {
		t.Fatalf("validated state retained probe: %+v", st)
	}
}

func TestValidatePathRejectsExpiredProbe(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-e")
	if _, err := g.ProbePath("path-e", "late"); err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	g.SetNow(guardNow.Add(30 * time.Second))
	if _, err := g.ValidatePath("path-e", "late"); !errors.Is(err, impl.ErrProbeExpired) {
		t.Fatalf("expired probe error = %v, want ErrProbeExpired", err)
	}
	st, _ := g.Path("path-e")
	if st.Status != impl.PathProbing || st.HasProbe {
		t.Fatalf("state after expiry = %+v, want probing without probe", st)
	}
	if _, err := g.ProbePath("path-e", "late-2"); err != nil {
		t.Fatalf("probe after expiry failed: %v", err)
	}
}

func TestMigrateRequiresValidatedPath(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-m")
	if _, err := g.Migrate("path-m"); !errors.Is(err, impl.ErrNotValidated) {
		t.Fatalf("probing migrate error = %v, want ErrNotValidated", err)
	}
	validatePath(t, g, "path-m")
	st, err := g.Migrate("path-m")
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if st.Status != impl.PathActive || g.ActivePath() != "path-m" {
		t.Fatalf("active state = %+v active=%q, want path-m active", st, g.ActivePath())
	}
	if _, err := g.Migrate("path-m"); !errors.Is(err, impl.ErrAlreadyActive) {
		t.Fatalf("repeat migrate error = %v, want ErrAlreadyActive", err)
	}
	if _, err := g.Migrate("path-missing"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown migrate error = %v, want ErrPathNotFound", err)
	}
}

func TestMigrationAttemptLimit(t *testing.T) {
	g := impl.NewQuicPathMigrationGuard(impl.PathGuardConfig{
		MaxOpenPaths:         4,
		MaxMigrationAttempts: 1,
		AmplificationFactor:  3,
		ProbeTTL:             30 * time.Second,
	})
	g.SetNow(guardNow)
	openPath(t, g, "path-a")
	openPath(t, g, "path-b")
	validatePath(t, g, "path-a")
	validatePath(t, g, "path-b")
	if _, err := g.Migrate("path-a"); err != nil {
		t.Fatalf("first migration failed: %v", err)
	}
	if _, err := g.Migrate("path-b"); !errors.Is(err, impl.ErrMigrationLimit) {
		t.Fatalf("second migration error = %v, want ErrMigrationLimit", err)
	}
	if got := g.ActivePath(); got != "path-a" {
		t.Fatalf("active path = %q, want path-a", got)
	}
	if st, _ := g.Path("path-b"); st.Status != impl.PathValidated {
		t.Fatalf("path-b status = %q, want validated", st.Status)
	}
}

func TestAmplificationBudgetOnUnvalidatedPath(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-budget")
	if err := g.RecordReceived("path-budget", 100); err != nil {
		t.Fatalf("RecordReceived failed: %v", err)
	}
	if got, err := g.SendBudget("path-budget"); err != nil || got != 300 {
		t.Fatalf("budget = %d, %v; want 300, nil", got, err)
	}
	if err := g.RecordSend("path-budget", 300); err != nil {
		t.Fatalf("send at budget failed: %v", err)
	}
	if got, _ := g.SendBudget("path-budget"); got != 0 {
		t.Fatalf("budget after exact send = %d, want 0", got)
	}
	if err := g.RecordSend("path-budget", 1); !errors.Is(err, impl.ErrAmplificationBudget) {
		t.Fatalf("over budget error = %v, want ErrAmplificationBudget", err)
	}
	st, _ := g.Path("path-budget")
	if st.SentBytes != 300 {
		t.Fatalf("sent bytes after rejected send = %d, want 300", st.SentBytes)
	}
	validatePath(t, g, "path-budget")
	if got, _ := g.SendBudget("path-budget"); got != -1 {
		t.Fatalf("validated budget = %d, want -1", got)
	}
	if err := g.RecordSend("path-budget", 5000); err != nil {
		t.Fatalf("validated send failed: %v", err)
	}
	if err := g.RecordSend("path-budget", 0); !errors.Is(err, impl.ErrInvalidBytes) {
		t.Fatalf("zero send error = %v, want ErrInvalidBytes", err)
	}
}

func TestRetirePathRules(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-a")
	validatePath(t, g, "path-a")
	if _, err := g.Migrate("path-a"); err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	if _, err := g.RetirePath("path-a"); !errors.Is(err, impl.ErrActivePath) {
		t.Fatalf("retire active error = %v, want ErrActivePath", err)
	}
	openPath(t, g, "path-b")
	removed, err := g.RetirePath("path-b")
	if err != nil || !removed {
		t.Fatalf("retire probing path = %v, %v; want true, nil", removed, err)
	}
	if _, ok := g.Path("path-b"); ok {
		t.Fatal("retired path still visible")
	}
	removed, err = g.RetirePath("path-b")
	if err != nil || removed {
		t.Fatalf("repeat retire = %v, %v; want false, nil", removed, err)
	}
	if got := g.PathCount(); got != 1 {
		t.Fatalf("path count = %d, want 1", got)
	}
}

func TestPathCountAndActivePath(t *testing.T) {
	g := newGuard()
	if got := g.PathCount(); got != 0 {
		t.Fatalf("empty count = %d, want 0", got)
	}
	if got := g.ActivePath(); got != "" {
		t.Fatalf("empty active = %q", got)
	}
	openPath(t, g, "path-a")
	openPath(t, g, "path-b")
	validatePath(t, g, "path-a")
	if _, err := g.Migrate("path-a"); err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	if got := g.PathCount(); got != 2 {
		t.Fatalf("count = %d, want 2", got)
	}
	if got := g.ActivePath(); got != "path-a" {
		t.Fatalf("active = %q, want path-a", got)
	}
}

func TestSnapshotRestorePreservesPathsAndProbe(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-a")
	openPath(t, g, "path-b")
	openPath(t, g, "path-c")
	if err := g.RecordReceived("path-b", 40); err != nil {
		t.Fatalf("receive failed: %v", err)
	}
	validatePath(t, g, "path-b")
	if _, err := g.Migrate("path-b"); err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	if _, err := g.ProbePath("path-c", "pending-c"); err != nil {
		t.Fatalf("probe c failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ActivePath(); got != "path-b" {
		t.Fatalf("restored active = %q, want path-b", got)
	}
	if got := restored.PathCount(); got != 3 {
		t.Fatalf("restored count = %d, want 3", got)
	}
	if got, _ := restored.SendBudget("path-b"); got != -1 {
		t.Fatalf("restored active budget = %d, want -1", got)
	}
	st, ok := restored.Path("path-c")
	if !ok || !st.HasProbe || st.ProbeDigest == "" {
		t.Fatalf("restored probe state = %+v, want pending probe", st)
	}
	if _, err := restored.ProbePath("path-a", "new-probe"); !errors.Is(err, impl.ErrProbePending) {
		t.Fatalf("probe slot after restore error = %v, want ErrProbePending", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-keep")
	if _, err := g.ProbePath("path-keep", "keep"); err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if err := g.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.PathCount(); got != 1 {
		t.Fatalf("count after bad restore = %d, want 1", got)
	}
	st, ok := g.Path("path-keep")
	if !ok || !st.HasProbe {
		t.Fatalf("state after bad restore = %+v, want pending probe preserved", st)
	}
}

func TestConcurrentMigrateHasSingleWinner(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-race")
	validatePath(t, g, "path-race")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Migrate("path-race")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrAlreadyActive):
		default:
			t.Fatalf("concurrent migrate error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("winners = %d, want 1", wins)
	}
	if got := g.ActivePath(); got != "path-race" {
		t.Fatalf("active = %q, want path-race", got)
	}
}

func TestConcurrentProbeHasSinglePending(t *testing.T) {
	g := newGuard()
	openPath(t, g, "path-a")
	openPath(t, g, "path-b")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		id := "path-a"
		if i%2 == 1 {
			id = "path-b"
		}
		wg.Add(1)
		go func(pathID string) {
			defer wg.Done()
			_, err := g.ProbePath(pathID, "challenge-race")
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrProbePending):
		default:
			t.Fatalf("concurrent probe error = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("probe winners = %d, want 1", wins)
	}
	pending := 0
	for _, id := range []string{"path-a", "path-b"} {
		if st, _ := g.Path(id); st.HasProbe {
			pending++
		}
	}
	if pending != 1 {
		t.Fatalf("pending probes = %d, want 1", pending)
	}
}
