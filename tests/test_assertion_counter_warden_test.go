package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-19"
)

var wardenNow = time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)

func newWarden() *impl.AssertionCounterWarden {
	w := impl.NewAssertionCounterWarden(impl.WardenConfig{
		MaxCredentialsPerUser: 4,
		MaxEvidence:           16,
	})
	w.SetNow(wardenNow)
	return w
}

func mustRegisterCredential(t *testing.T, w *impl.AssertionCounterWarden, credentialID, userID string, supported bool, counter uint32) {
	t.Helper()
	if err := w.Register(credentialID, userID, supported, counter); err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", credentialID, userID, err)
	}
}

func mustAssert(t *testing.T, w *impl.AssertionCounterWarden, credentialID, userID string, counter uint32) impl.AssertionGrant {
	t.Helper()
	grant, err := w.Assert(impl.Assertion{CredentialID: credentialID, UserID: userID, Counter: counter})
	if err != nil {
		t.Fatalf("Assert(%q, counter=%d) failed: %v", credentialID, counter, err)
	}
	return grant
}

func mustRecord(t *testing.T, w *impl.AssertionCounterWarden, credentialID string) impl.CredentialRecord {
	t.Helper()
	rec, ok := w.Lookup(credentialID)
	if !ok {
		t.Fatalf("Lookup(%q) not found", credentialID)
	}
	return rec
}

func TestRegisterRejectsInvalidAndDuplicate(t *testing.T) {
	w := newWarden()
	if err := w.Register("", "u1", true, 0); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	if err := w.Register("cred-1", "", true, 0); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank user error = %v, want ErrInvalidCredential", err)
	}
	if err := w.Register("cred-1", "u1", false, 3); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("unsupported counter with nonzero start error = %v, want ErrInvalidCredential", err)
	}
	mustRegisterCredential(t, w, "cred-1", "u1", true, 7)
	rec := mustRecord(t, w, "cred-1")
	if rec.Status != impl.CredentialActive || rec.LastCounter != 7 || !rec.CounterSupported {
		t.Fatalf("registered record = %+v, want active counter 7 with support", rec)
	}
	if !rec.RegisteredAt.Equal(wardenNow) {
		t.Fatalf("registered at = %v, want %v", rec.RegisteredAt, wardenNow)
	}
	if err := w.Register("cred-1", "u1", true, 7); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
}

func TestRegisterEnforcesPerUserLimit(t *testing.T) {
	w := impl.NewAssertionCounterWarden(impl.WardenConfig{
		MaxCredentialsPerUser: 2,
		MaxEvidence:           8,
	})
	w.SetNow(wardenNow)
	mustRegisterCredential(t, w, "cred-a", "u1", true, 1)
	mustRegisterCredential(t, w, "cred-b", "u1", true, 1)
	if err := w.Register("cred-c", "u1", true, 1); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("over-limit credential error = %v, want ErrCredentialLimit", err)
	}
	mustRegisterCredential(t, w, "cred-d", "u2", true, 1)
	if got := len(w.ListForUser("u1")); got != 2 {
		t.Fatalf("u1 credentials = %d, want 2", got)
	}
}

func TestAssertRejectsUnknownAndForeignCredential(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 4)
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-missing", UserID: "u1", Counter: 5}); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown credential error = %v, want ErrUnknownCredential", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "u2", Counter: 5}); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("foreign user error = %v, want ErrUnknownCredential", err)
	}
	if rec := mustRecord(t, w, "cred-1"); rec.LastCounter != 4 || rec.Status != impl.CredentialActive {
		t.Fatalf("record after rejected assertions = %+v, want unchanged active counter 4", rec)
	}
}

func TestAssertAdvancesCounterAndIssuesSession(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 4)
	grant := mustAssert(t, w, "cred-1", "u1", 5)
	if grant.SessionID == "" || grant.CredentialID != "cred-1" || grant.UserID != "u1" || grant.Counter != 5 {
		t.Fatalf("grant = %+v, want allocated session for counter 5", grant)
	}
	if !grant.AcceptedAt.Equal(wardenNow) {
		t.Fatalf("grant accepted at = %v, want %v", grant.AcceptedAt, wardenNow)
	}
	rec := mustRecord(t, w, "cred-1")
	if rec.LastCounter != 5 || !rec.LastUsedAt.Equal(wardenNow) {
		t.Fatalf("record after assertion = %+v, want counter 5 used at %v", rec, wardenNow)
	}
	if stats := w.Stats(); stats.Sessions != 1 || stats.Credentials != 1 {
		t.Fatalf("stats = %+v, want one credential and one session", stats)
	}
}

func TestEqualCounterSuspendsCredential(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 10)
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "u1", Counter: 10}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("equal counter error = %v, want ErrCounterRegression", err)
	}
	rec := mustRecord(t, w, "cred-1")
	if rec.Status != impl.CredentialSuspended || rec.SuspendReason != "counter_regression" {
		t.Fatalf("record after equal counter = %+v, want suspended for counter_regression", rec)
	}
	if !rec.SuspendedAt.Equal(wardenNow) {
		t.Fatalf("suspended at = %v, want %v", rec.SuspendedAt, wardenNow)
	}
	evidence := w.Evidence()
	if len(evidence) != 1 || evidence[0].Observed != 10 || evidence[0].Expected != 10 || evidence[0].CredentialID != "cred-1" {
		t.Fatalf("evidence = %+v, want one equal-counter record", evidence)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "u1", Counter: 11}); !errors.Is(err, impl.ErrCredentialSuspended) {
		t.Fatalf("assertion after suspension error = %v, want ErrCredentialSuspended", err)
	}
}

func TestLowerCounterRecordsEvidenceAndSuspends(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 9)
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "u1", Counter: 4}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("lower counter error = %v, want ErrCounterRegression", err)
	}
	evidence := w.Evidence()
	if len(evidence) != 1 || evidence[0].Observed != 4 || evidence[0].Expected != 9 {
		t.Fatalf("evidence = %+v, want observed 4 expected 9", evidence)
	}
	if rec := mustRecord(t, w, "cred-1"); rec.Status != impl.CredentialSuspended || rec.LastCounter != 9 {
		t.Fatalf("record after lower counter = %+v, want suspended with stored counter 9", rec)
	}
}

func TestManualSuspendIsIdempotent(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 1)
	if err := w.Suspend("cred-1", "manual"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	rec := mustRecord(t, w, "cred-1")
	if rec.Status != impl.CredentialSuspended || rec.SuspendReason != "manual" {
		t.Fatalf("record after manual suspend = %+v, want suspended for manual", rec)
	}
	if err := w.Suspend("cred-1", "again"); err != nil {
		t.Fatalf("second Suspend failed: %v", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "u1", Counter: 2}); !errors.Is(err, impl.ErrCredentialSuspended) {
		t.Fatalf("assertion while suspended error = %v, want ErrCredentialSuspended", err)
	}
	if err := w.Suspend("cred-missing", "manual"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("unknown Suspend error = %v, want ErrUnknownCredential", err)
	}
}

func TestReinstateRaisesFloorAndReactivates(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 5)
	if err := w.Suspend("cred-1", "manual"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	if err := w.Reinstate("cred-1", 7); err != nil {
		t.Fatalf("Reinstate(7) failed: %v", err)
	}
	rec := mustRecord(t, w, "cred-1")
	if rec.Status != impl.CredentialActive || rec.LastCounter != 7 || rec.SuspendReason != "" {
		t.Fatalf("record after reinstate = %+v, want active counter 7", rec)
	}
	if !rec.SuspendedAt.IsZero() {
		t.Fatalf("suspended at after reinstate = %v, want zero", rec.SuspendedAt)
	}
	grant := mustAssert(t, w, "cred-1", "u1", 8)
	if grant.Counter != 8 {
		t.Fatalf("grant after reinstate = %+v, want counter 8", grant)
	}
}

func TestReinstateRejectsLowFloorAndActiveCredential(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 5)
	if err := w.Suspend("cred-1", "manual"); err != nil {
		t.Fatalf("Suspend failed: %v", err)
	}
	if err := w.Reinstate("cred-1", 4); !errors.Is(err, impl.ErrCounterFloor) {
		t.Fatalf("low floor error = %v, want ErrCounterFloor", err)
	}
	if rec := mustRecord(t, w, "cred-1"); rec.Status != impl.CredentialSuspended || rec.LastCounter != 5 {
		t.Fatalf("record after low floor = %+v, want still suspended at 5", rec)
	}
	mustRegisterCredential(t, w, "cred-2", "u1", true, 2)
	if err := w.Reinstate("cred-2", 3); !errors.Is(err, impl.ErrNotSuspended) {
		t.Fatalf("active reinstate error = %v, want ErrNotSuspended", err)
	}
}

func TestListForUserIsStableAndScoped(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-b", "u1", true, 1)
	mustRegisterCredential(t, w, "cred-a", "u1", true, 2)
	mustRegisterCredential(t, w, "cred-c", "u2", true, 3)
	u1 := w.ListForUser("u1")
	if len(u1) != 2 || u1[0].CredentialID != "cred-a" || u1[1].CredentialID != "cred-b" {
		t.Fatalf("u1 credentials = %+v, want sorted cred-a then cred-b", u1)
	}
	if got := len(w.ListForUser("u2")); got != 1 {
		t.Fatalf("u2 credentials = %d, want 1", got)
	}
	if got := len(w.ListForUser("ghost")); got != 0 {
		t.Fatalf("ghost credentials = %d, want 0", got)
	}
	if _, ok := w.Lookup("cred-missing"); ok {
		t.Fatal("Lookup(cred-missing) = found, want missing")
	}
}

func TestConcurrentEqualCountersKeepSingleSuccess(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 0)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Assert(impl.Assertion{CredentialID: "cred-1", UserID: "u1", Counter: 1})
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
		case errors.Is(err, impl.ErrCounterRegression), errors.Is(err, impl.ErrCredentialSuspended):
		default:
			t.Fatalf("concurrent assertion error = %v, want regression or suspended", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted assertions = %d, want exactly 1", accepted)
	}
	if rec := mustRecord(t, w, "cred-1"); rec.Status != impl.CredentialSuspended || rec.LastCounter != 1 {
		t.Fatalf("record after race = %+v, want suspended at counter 1", rec)
	}
	if got := len(w.Evidence()); got != 1 {
		t.Fatalf("evidence after race = %d, want 1", got)
	}
}

func TestSequentialIncreasesIssueDistinctSessions(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 0)
	seen := make(map[string]bool)
	for counter := uint32(1); counter <= 3; counter++ {
		grant := mustAssert(t, w, "cred-1", "u1", counter)
		if grant.Counter != counter {
			t.Fatalf("grant counter = %d, want %d", grant.Counter, counter)
		}
		if seen[grant.SessionID] {
			t.Fatalf("duplicate session id %q", grant.SessionID)
		}
		seen[grant.SessionID] = true
	}
	if rec := mustRecord(t, w, "cred-1"); rec.LastCounter != 3 {
		t.Fatalf("last counter = %d, want 3", rec.LastCounter)
	}
	if stats := w.Stats(); stats.Sessions != 3 {
		t.Fatalf("session count = %d, want 3", stats.Sessions)
	}
}

func TestSnapshotRestorePreservesActiveAndSuspended(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-a", "u1", true, 5)
	mustRegisterCredential(t, w, "cred-b", "u2", true, 2)
	if grant := mustAssert(t, w, "cred-a", "u1", 6); grant.Counter != 6 {
		t.Fatalf("grant before snapshot = %+v, want counter 6", grant)
	}
	if err := w.Suspend("cred-b", "manual"); err != nil {
		t.Fatalf("Suspend before snapshot failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(wardenNow.Add(time.Hour))
	active := mustRecord(t, restored, "cred-a")
	if active.Status != impl.CredentialActive || active.LastCounter != 6 {
		t.Fatalf("restored active record = %+v, want active counter 6", active)
	}
	suspended := mustRecord(t, restored, "cred-b")
	if suspended.Status != impl.CredentialSuspended || suspended.SuspendReason != "manual" {
		t.Fatalf("restored suspended record = %+v, want suspended for manual", suspended)
	}
	if grant := mustAssert(t, restored, "cred-a", "u1", 7); grant.Counter != 7 {
		t.Fatalf("grant after restore = %+v, want counter 7", grant)
	}
	if _, err := restored.Assert(impl.Assertion{CredentialID: "cred-b", UserID: "u2", Counter: 3}); !errors.Is(err, impl.ErrCredentialSuspended) {
		t.Fatalf("suspended assertion after restore error = %v, want ErrCredentialSuspended", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-1", "u1", true, 1)
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if rec := mustRecord(t, w, "cred-1"); rec.Status != impl.CredentialActive || rec.LastCounter != 1 {
		t.Fatalf("record after malformed restore = %+v, want unchanged active counter 1", rec)
	}
	if grant := mustAssert(t, w, "cred-1", "u1", 2); grant.Counter != 2 {
		t.Fatalf("grant after malformed restore = %+v, want counter 2", grant)
	}
}

func TestEvidenceKeepsRegressionOrderAndFields(t *testing.T) {
	w := newWarden()
	mustRegisterCredential(t, w, "cred-a", "u1", true, 5)
	mustRegisterCredential(t, w, "cred-b", "u2", true, 2)
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-a", UserID: "u1", Counter: 4}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("cred-a regression error = %v, want ErrCounterRegression", err)
	}
	if _, err := w.Assert(impl.Assertion{CredentialID: "cred-b", UserID: "u2", Counter: 2}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("cred-b regression error = %v, want ErrCounterRegression", err)
	}
	evidence := w.Evidence()
	if len(evidence) != 2 {
		t.Fatalf("evidence = %d, want 2", len(evidence))
	}
	if evidence[0].CredentialID != "cred-a" || evidence[0].Observed != 4 || evidence[0].Expected != 5 {
		t.Fatalf("evidence[0] = %+v, want cred-a observed 4 expected 5", evidence[0])
	}
	if evidence[1].CredentialID != "cred-b" || evidence[1].Observed != 2 || evidence[1].Expected != 2 {
		t.Fatalf("evidence[1] = %+v, want cred-b observed 2 expected 2", evidence[1])
	}
	if !evidence[0].At.Equal(wardenNow) || evidence[0].Reason != "counter_regression" {
		t.Fatalf("evidence timestamp/reason = %+v, want %v and counter_regression", evidence[0], wardenNow)
	}
	if stats := w.Stats(); stats.Suspended != 2 || stats.Evidence != 2 {
		t.Fatalf("stats = %+v, want 2 suspended and 2 evidence", stats)
	}
}
