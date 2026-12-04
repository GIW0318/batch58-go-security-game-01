package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-08"
)

var guardNow = time.Date(2026, 6, 2, 9, 30, 0, 0, time.UTC)

func newGuard() *impl.AuthenticatorCounterGuard {
	g := impl.NewAuthenticatorCounterGuard(impl.GuardConfig{MaxCredentialsPerUser: 2})
	g.SetNow(guardNow)
	return g
}

func registration(id, user string) impl.Registration {
	return impl.Registration{
		CredentialID:   id,
		UserID:         user,
		RPID:           "login.example",
		Counter:        0,
		CounterCapable: true,
	}
}

func mustRegister(t *testing.T, g *impl.AuthenticatorCounterGuard, reg impl.Registration) impl.CredentialRecord {
	t.Helper()
	rec, err := g.Register(reg)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", reg.CredentialID, err)
	}
	return rec
}

func assertion(id, user string, counter uint32) impl.Assertion {
	return impl.Assertion{
		CredentialID: id,
		UserID:       user,
		RPID:         "login.example",
		Counter:      counter,
	}
}

func TestRegisterRejectsBlankAndDuplicate(t *testing.T) {
	g := newGuard()
	if _, err := g.Register(impl.Registration{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank registration error = %v, want ErrInvalidRequest", err)
	}
	noRP := registration("cred-rp", "user-1")
	noRP.RPID = " "
	if _, err := g.Register(noRP); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rp error = %v, want ErrInvalidRequest", err)
	}
	rec := mustRegister(t, g, registration("cred-1", "user-1"))
	if rec.Status != impl.CredentialActive || rec.UserID != "user-1" || rec.RPID != "login.example" {
		t.Fatalf("registered record = %+v, want active user-1/login.example", rec)
	}
	if !rec.RegisteredAt.Equal(guardNow) {
		t.Fatalf("registered at = %v, want %v", rec.RegisteredAt, guardNow)
	}
	if _, err := g.Register(registration("cred-1", "user-2")); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
}

func TestRegisterEnforcesPerUserLimit(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-a", "user-1"))
	mustRegister(t, g, registration("cred-b", "user-1"))
	if _, err := g.Register(registration("cred-c", "user-1")); !errors.Is(err, impl.ErrUserCredentialLimit) {
		t.Fatalf("third credential error = %v, want ErrUserCredentialLimit", err)
	}
	if _, err := g.Register(registration("cred-d", "user-2")); err != nil {
		t.Fatalf("other user registration failed: %v", err)
	}
	if !g.Retire("cred-a") {
		t.Fatal("Retire(cred-a) = false, want true")
	}
	if _, err := g.Register(registration("cred-c", "user-1")); err != nil {
		t.Fatalf("registration after retire failed: %v", err)
	}
}

func TestLookupReturnsCopyAndCounts(t *testing.T) {
	g := newGuard()
	if _, ok := g.Lookup("cred-missing"); ok {
		t.Fatal("Lookup(cred-missing) = found, want missing")
	}
	mustRegister(t, g, registration("cred-1", "user-1"))
	rec, ok := g.Lookup("cred-1")
	if !ok || rec.Status != impl.CredentialActive {
		t.Fatalf("Lookup(cred-1) = %+v, %v, want active", rec, ok)
	}
	rec.Status = "tampered"
	again, ok := g.Lookup("cred-1")
	if !ok || again.Status != impl.CredentialActive {
		t.Fatalf("Lookup after caller mutation = %+v, %v, want active", again, ok)
	}
	if got := g.CredentialCount(); got != 1 {
		t.Fatalf("credential count = %d, want 1", got)
	}
}

func TestAuthenticateRejectsUnknownAndRetired(t *testing.T) {
	g := newGuard()
	if _, err := g.Authenticate(assertion("cred-missing", "user-1", 1)); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	mustRegister(t, g, registration("cred-1", "user-1"))
	if !g.Retire("cred-1") {
		t.Fatal("Retire(cred-1) = false, want true")
	}
	if _, err := g.Authenticate(assertion("cred-1", "user-1", 1)); !errors.Is(err, impl.ErrCredentialRetired) {
		t.Fatalf("retired credential error = %v, want ErrCredentialRetired", err)
	}
}

func TestAuthenticateRejectsUserAndRPIDMismatch(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-1", "user-1"))
	if _, err := g.Authenticate(assertion("cred-1", "user-2", 1)); !errors.Is(err, impl.ErrUserMismatch) {
		t.Fatalf("user mismatch error = %v, want ErrUserMismatch", err)
	}
	wrongRP := assertion("cred-1", "user-1", 1)
	wrongRP.RPID = "other.example"
	if _, err := g.Authenticate(wrongRP); !errors.Is(err, impl.ErrRPIDMismatch) {
		t.Fatalf("rp mismatch error = %v, want ErrRPIDMismatch", err)
	}
	verdict, err := g.Authenticate(assertion("cred-1", "user-1", 1))
	if err != nil {
		t.Fatalf("valid assertion failed: %v", err)
	}
	if !verdict.Accepted || verdict.Counter != 1 || verdict.Status != impl.CredentialActive {
		t.Fatalf("verdict = %+v, want accepted counter 1", verdict)
	}
}

func TestAuthenticateAdvancesCounter(t *testing.T) {
	g := newGuard()
	reg := registration("cred-1", "user-1")
	reg.Counter = 3
	mustRegister(t, g, reg)
	verdict, err := g.Authenticate(assertion("cred-1", "user-1", 4))
	if err != nil || !verdict.Accepted {
		t.Fatalf("assertion counter 4 = %+v, %v; want accepted", verdict, err)
	}
	rec, _ := g.Lookup("cred-1")
	if rec.Counter != 4 {
		t.Fatalf("stored counter = %d, want 4", rec.Counter)
	}
	if _, err := g.Authenticate(assertion("cred-1", "user-1", 9)); err != nil {
		t.Fatalf("assertion counter 9 failed: %v", err)
	}
	rec, _ = g.Lookup("cred-1")
	if rec.Counter != 9 {
		t.Fatalf("stored counter = %d, want 9", rec.Counter)
	}
}

func TestAuthenticateQuarantinesRegression(t *testing.T) {
	g := newGuard()
	reg := registration("cred-1", "user-1")
	reg.Counter = 5
	mustRegister(t, g, reg)
	verdict, err := g.Authenticate(assertion("cred-1", "user-1", 5))
	if !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("equal counter error = %v, want ErrCounterRegression", err)
	}
	if verdict.Accepted || verdict.Status != impl.CredentialQuarantined {
		t.Fatalf("regression verdict = %+v, want rejected quarantined", verdict)
	}
	rec, _ := g.Lookup("cred-1")
	if rec.Status != impl.CredentialQuarantined || !rec.QuarantinedAt.Equal(guardNow) {
		t.Fatalf("quarantined record = %+v, want quarantined at %v", rec, guardNow)
	}
	if _, err := g.Authenticate(assertion("cred-1", "user-1", 6)); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("assertion after quarantine error = %v, want ErrCredentialQuarantined", err)
	}
}

func TestCounterlessRejectsNonZero(t *testing.T) {
	g := newGuard()
	reg := registration("cred-soft", "user-1")
	reg.CounterCapable = false
	mustRegister(t, g, reg)
	if _, err := g.Authenticate(assertion("cred-soft", "user-1", 1)); !errors.Is(err, impl.ErrCounterUnsupported) {
		t.Fatalf("counterless non-zero error = %v, want ErrCounterUnsupported", err)
	}
}

func TestQuarantineAndRetireTransitions(t *testing.T) {
	g := newGuard()
	if _, err := g.Quarantine("cred-missing", "cloned"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown quarantine error = %v, want ErrCredentialNotFound", err)
	}
	mustRegister(t, g, registration("cred-1", "user-1"))
	if _, err := g.Quarantine("cred-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reason error = %v, want ErrInvalidRequest", err)
	}
	changed, err := g.Quarantine("cred-1", "cloned authenticator")
	if err != nil || !changed {
		t.Fatalf("Quarantine(cred-1) = %v, %v; want true, nil", changed, err)
	}
	changed, err = g.Quarantine("cred-1", "again")
	if err != nil || changed {
		t.Fatalf("second Quarantine(cred-1) = %v, %v; want false, nil", changed, err)
	}
	rec, _ := g.Lookup("cred-1")
	if rec.QuarantineReason != "cloned authenticator" {
		t.Fatalf("quarantine reason = %q, want cloned authenticator", rec.QuarantineReason)
	}
	if !g.Retire("cred-1") {
		t.Fatal("Retire(cred-1) = false, want true")
	}
	if g.Retire("cred-1") {
		t.Fatal("second Retire(cred-1) = true, want false")
	}
	if g.Retire("cred-missing") {
		t.Fatal("Retire(cred-missing) = true, want false")
	}
}

func TestConcurrentSameCounterSingleWinner(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-1", "user-1"))
	const workers = 2
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Authenticate(assertion("cred-1", "user-1", 2))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	regressions := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrCounterRegression):
			regressions++
		default:
			t.Fatalf("concurrent assertion error = %v", err)
		}
	}
	if accepted != 1 || regressions != 1 {
		t.Fatalf("accepted/regressions = %d/%d, want 1/1", accepted, regressions)
	}
	rec, _ := g.Lookup("cred-1")
	if rec.Status != impl.CredentialQuarantined || rec.Counter != 2 {
		t.Fatalf("record after race = %+v, want quarantined at counter 2", rec)
	}
}

func TestSnapshotRestorePreservesStates(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-keep", "user-1"))
	mustRegister(t, g, registration("cred-bad", "user-1"))
	if _, err := g.Authenticate(assertion("cred-keep", "user-1", 2)); err != nil {
		t.Fatalf("advance counter failed: %v", err)
	}
	if _, err := g.Authenticate(assertion("cred-bad", "user-1", 1)); err != nil {
		t.Fatalf("first assertion failed: %v", err)
	}
	if _, err := g.Authenticate(assertion("cred-bad", "user-1", 1)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("regression error = %v, want ErrCounterRegression", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	keep, ok := restored.Lookup("cred-keep")
	if !ok || keep.Status != impl.CredentialActive || keep.Counter != 2 {
		t.Fatalf("restored keep = %+v, %v; want active counter 2", keep, ok)
	}
	bad, ok := restored.Lookup("cred-bad")
	if !ok || bad.Status != impl.CredentialQuarantined {
		t.Fatalf("restored bad = %+v, %v; want quarantined", bad, ok)
	}
	if _, err := restored.Authenticate(assertion("cred-bad", "user-1", 3)); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("restored quarantine error = %v, want ErrCredentialQuarantined", err)
	}
	if _, err := restored.Authenticate(assertion("cred-keep", "user-1", 3)); err != nil {
		t.Fatalf("restored active assertion failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-1", "user-1"))
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if rec, ok := g.Lookup("cred-1"); !ok || rec.Status != impl.CredentialActive {
		t.Fatalf("record after bad restore = %+v, %v; want unchanged active", rec, ok)
	}
	if got := g.CredentialCount(); got != 1 {
		t.Fatalf("count after bad restore = %d, want 1", got)
	}
}

func TestCountsTrackActiveQuarantinedRetired(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-a", "user-1"))
	mustRegister(t, g, registration("cred-b", "user-1"))
	if got := g.ActiveCount("user-1"); got != 2 {
		t.Fatalf("active count = %d, want 2", got)
	}
	if _, err := g.Quarantine("cred-a", "cloned"); err != nil {
		t.Fatalf("quarantine failed: %v", err)
	}
	if got := g.ActiveCount("user-1"); got != 1 {
		t.Fatalf("active count after quarantine = %d, want 1", got)
	}
	if got := g.QuarantinedCount(); got != 1 {
		t.Fatalf("quarantined count = %d, want 1", got)
	}
	if !g.Retire("cred-b") {
		t.Fatal("retire failed")
	}
	if got := g.ActiveCount("user-1"); got != 0 {
		t.Fatalf("active count after retire = %d, want 0", got)
	}
	if got := g.CredentialCount(); got != 2 {
		t.Fatalf("total count = %d, want 2", got)
	}
	if got := g.QuarantinedCount(); got != 1 {
		t.Fatalf("quarantined count after retire = %d, want 1", got)
	}
}

func TestRegisterAfterRetireAllowsReplacement(t *testing.T) {
	g := newGuard()
	first := mustRegister(t, g, registration("cred-old", "user-1"))
	if first.Status != impl.CredentialActive {
		t.Fatalf("first status = %q, want active", first.Status)
	}
	if !g.Retire("cred-old") {
		t.Fatal("Retire(cred-old) = false, want true")
	}
	second, err := g.Register(registration("cred-new", "user-1"))
	if err != nil {
		t.Fatalf("Register(cred-new) failed: %v", err)
	}
	if second.Status != impl.CredentialActive || second.CredentialID != "cred-new" {
		t.Fatalf("second record = %+v, want active cred-new", second)
	}
	old, ok := g.Lookup("cred-old")
	if !ok || old.Status != impl.CredentialRetired {
		t.Fatalf("old record = %+v, %v; want retired", old, ok)
	}
	if _, err := g.Register(registration("cred-old", "user-1")); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("re-register retired id error = %v, want ErrCredentialExists", err)
	}
}

func TestQuarantinedCredentialCannotAuthenticate(t *testing.T) {
	g := newGuard()
	mustRegister(t, g, registration("cred-1", "user-1"))
	changed, err := g.Quarantine("cred-1", "manual review")
	if err != nil || !changed {
		t.Fatalf("Quarantine = %v, %v; want true, nil", changed, err)
	}
	if _, err := g.Authenticate(assertion("cred-1", "user-1", 1)); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("quarantined authentication error = %v, want ErrCredentialQuarantined", err)
	}
	if got := g.ActiveCount("user-1"); got != 0 {
		t.Fatalf("active count = %d, want 0", got)
	}
}
