package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-16"
)

var pinNow = time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)

func newTokenGuard() *impl.TokenPinGuard {
	g := impl.NewTokenPinGuard(impl.PinPolicy{
		MinSecretLength: 6,
		MaxSecretLength: 12,
		MaxPINAttempts:  5,
		MaxPUKAttempts:  3,
	})
	g.SetNow(pinNow)
	return g
}

func enrollToken(t *testing.T, g *impl.TokenPinGuard, tokenID, pin, puk string) {
	t.Helper()
	if err := g.EnrollToken(tokenID, pin, puk); err != nil {
		t.Fatalf("EnrollToken(%q) failed: %v", tokenID, err)
	}
}

func mustRecord(t *testing.T, g *impl.TokenPinGuard, tokenID string) impl.TokenRecord {
	t.Helper()
	rec, err := g.InspectToken(tokenID)
	if err != nil {
		t.Fatalf("InspectToken(%q) failed: %v", tokenID, err)
	}
	return rec
}

func lockPIN(t *testing.T, g *impl.TokenPinGuard, tokenID string) {
	t.Helper()
	for i := 0; i < 5; i++ {
		g.VerifyPIN(tokenID, "000000")
	}
}

func TestEnrollValidatesSecretsAndUniqueness(t *testing.T) {
	g := newTokenGuard()
	if err := g.EnrollToken("", "123456", "999999"); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank token error = %v, want ErrInvalidToken", err)
	}
	if err := g.EnrollToken("tok-1", "12345", "999999"); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("short pin error = %v, want ErrInvalidSecret", err)
	}
	if err := g.EnrollToken("tok-1", "123456", "9999999999999"); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("long puk error = %v, want ErrInvalidSecret", err)
	}
	enrollToken(t, g, "tok-1", "123456", "999999")
	if err := g.EnrollToken("tok-1", "654321", "888888"); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("duplicate token error = %v, want ErrTokenExists", err)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.Status != impl.TokenActive || rec.PINFailures != 0 || rec.PUKFailures != 0 {
		t.Fatalf("new token record = %+v, want active with zero failures", rec)
	}
	if rec.PINDigest == "" || rec.PINDigest == "123456" || rec.PUKDigest == "" || rec.PUKDigest == "999999" {
		t.Fatalf("record digests = %q/%q, want non-plaintext digests", rec.PINDigest, rec.PUKDigest)
	}
	if got := g.TokenCount(); got != 1 {
		t.Fatalf("TokenCount = %d, want 1", got)
	}
}

func TestVerifySuccessResetsFailures(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	if _, err := g.VerifyPIN("tok-1", "000000"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("first wrong pin error = %v, want ErrPINMismatch", err)
	}
	if _, err := g.VerifyPIN("tok-1", "000000"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("second wrong pin error = %v, want ErrPINMismatch", err)
	}
	res, err := g.VerifyPIN("tok-1", "123456")
	if err != nil {
		t.Fatalf("correct pin failed: %v", err)
	}
	if res.Status != impl.TokenActive || res.RemainingPINAttempts != 5 {
		t.Fatalf("verify result = %+v, want active with 5 attempts", res)
	}
	if !res.LastVerifiedAt.Equal(pinNow) {
		t.Fatalf("LastVerifiedAt = %v, want %v", res.LastVerifiedAt, pinNow)
	}
	if _, err := g.VerifyPIN("tok-1", "000000"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("wrong pin after reset error = %v, want ErrPINMismatch", err)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.PINFailures != 1 {
		t.Fatalf("PINFailures after one failure = %d, want 1", rec.PINFailures)
	}
}

func TestVerifyReportsRemainingAttempts(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	wantRemaining := []int{4, 3, 2}
	for i, want := range wantRemaining {
		res, err := g.VerifyPIN("tok-1", "000000")
		if !errors.Is(err, impl.ErrPINMismatch) {
			t.Fatalf("attempt %d error = %v, want ErrPINMismatch", i+1, err)
		}
		if res.RemainingPINAttempts != want {
			t.Fatalf("attempt %d remaining = %d, want %d", i+1, res.RemainingPINAttempts, want)
		}
	}
}

func TestPINLocksAtAttemptLimit(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	var lastErr error
	for i := 0; i < 5; i++ {
		_, lastErr = g.VerifyPIN("tok-1", "000000")
	}
	if !errors.Is(lastErr, impl.ErrPINLocked) {
		t.Fatalf("fifth failure error = %v, want ErrPINLocked", lastErr)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.Status != impl.TokenPINLocked || rec.PINFailures != 5 {
		t.Fatalf("locked record = %+v, want pin_locked with 5 failures", rec)
	}
	if _, err := g.VerifyPIN("tok-1", "123456"); !errors.Is(err, impl.ErrPINLocked) {
		t.Fatalf("correct pin on locked token error = %v, want ErrPINLocked", err)
	}
}

func TestUnblockWithPUKRestoresAccess(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	lockPIN(t, g, "tok-1")
	if _, err := g.UnblockWithPUK("tok-1", "999999", "654321", "req-unblock"); err != nil {
		t.Fatalf("UnblockWithPUK failed: %v", err)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.Status != impl.TokenActive || rec.PINFailures != 0 {
		t.Fatalf("unblocked record = %+v, want active with zero pin failures", rec)
	}
	if _, err := g.VerifyPIN("tok-1", "123456"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("old pin after unblock error = %v, want ErrPINMismatch", err)
	}
	if _, err := g.VerifyPIN("tok-1", "654321"); err != nil {
		t.Fatalf("new pin after unblock failed: %v", err)
	}
	if _, err := g.UnblockWithPUK("tok-1", "999999", "777777", "req-unblock"); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("reused unblock request error = %v, want ErrRequestExists", err)
	}
}

func TestWrongPUKLocksToken(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	lockPIN(t, g, "tok-1")
	var lastErr error
	for i := 0; i < 3; i++ {
		_, lastErr = g.UnblockWithPUK("tok-1", "000000", "654321", fmt.Sprintf("req-puk-%d", i))
	}
	if !errors.Is(lastErr, impl.ErrPUKLocked) {
		t.Fatalf("third wrong puk error = %v, want ErrPUKLocked", lastErr)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.Status != impl.TokenPUKLocked || rec.PUKFailures != 3 {
		t.Fatalf("puk locked record = %+v, want puk_locked with 3 failures", rec)
	}
	if _, err := g.UnblockWithPUK("tok-1", "999999", "654321", "req-puk-right"); !errors.Is(err, impl.ErrPUKLocked) {
		t.Fatalf("correct puk on puk locked token error = %v, want ErrPUKLocked", err)
	}
	if _, err := g.AdminReset("tok-1", "654321", "req-admin-1"); err != nil {
		t.Fatalf("admin reset failed: %v", err)
	}
	if _, err := g.VerifyPIN("tok-1", "654321"); err != nil {
		t.Fatalf("pin after admin reset failed: %v", err)
	}
}

func TestChangePINRequiresOldAndDistinct(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	if _, err := g.ChangePIN("tok-1", "000000", "654321", "req-c1"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("wrong old pin error = %v, want ErrPINMismatch", err)
	}
	if _, err := g.ChangePIN("tok-1", "123456", "123456", "req-c2"); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("same pin error = %v, want ErrInvalidSecret", err)
	}
	if _, err := g.ChangePIN("tok-1", "123456", "12345", "req-c3"); !errors.Is(err, impl.ErrInvalidSecret) {
		t.Fatalf("short new pin error = %v, want ErrInvalidSecret", err)
	}
	rec, err := g.ChangePIN("tok-1", "123456", "654321", "req-c4")
	if err != nil {
		t.Fatalf("ChangePIN failed: %v", err)
	}
	if rec.PINVersion != 2 {
		t.Fatalf("PINVersion = %d, want 2", rec.PINVersion)
	}
	if _, err := g.VerifyPIN("tok-1", "123456"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("old pin after change error = %v, want ErrPINMismatch", err)
	}
	if _, err := g.VerifyPIN("tok-1", "654321"); err != nil {
		t.Fatalf("new pin after change failed: %v", err)
	}
}

func TestChangePINRequestIDIsSingleUse(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	if _, err := g.ChangePIN("tok-1", "123456", "654321", "req-once"); err != nil {
		t.Fatalf("first ChangePIN failed: %v", err)
	}
	if _, err := g.ChangePIN("tok-1", "123456", "777777", "req-once"); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("reused request error = %v, want ErrRequestExists", err)
	}
	if _, err := g.VerifyPIN("tok-1", "654321"); err != nil {
		t.Fatalf("first new pin failed: %v", err)
	}
	if _, err := g.VerifyPIN("tok-1", "777777"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("second new pin error = %v, want ErrPINMismatch", err)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.PINVersion != 2 {
		t.Fatalf("PINVersion after duplicate request = %d, want 2", rec.PINVersion)
	}
}

func TestAdminResetClearsLocks(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	lockPIN(t, g, "tok-1")
	rec, err := g.AdminReset("tok-1", "222222", "req-reset-pin")
	if err != nil {
		t.Fatalf("AdminReset from pin lock failed: %v", err)
	}
	if rec.Status != impl.TokenActive || rec.PINFailures != 0 || rec.PUKFailures != 0 {
		t.Fatalf("record after reset = %+v, want active and zero counters", rec)
	}
	lockPIN(t, g, "tok-1")
	for i := 0; i < 3; i++ {
		g.UnblockWithPUK("tok-1", "000000", "333333", fmt.Sprintf("req-lock-puk-%d", i))
	}
	rec, err = g.AdminReset("tok-1", "333333", "req-reset-puk")
	if err != nil {
		t.Fatalf("AdminReset from puk lock failed: %v", err)
	}
	if rec.Status != impl.TokenActive || rec.PUKFailures != 0 {
		t.Fatalf("record after puk reset = %+v, want active and zero puk failures", rec)
	}
}

func TestRetireIsTerminal(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	if err := g.RetireToken("tok-1"); err != nil {
		t.Fatalf("RetireToken failed: %v", err)
	}
	if err := g.RetireToken("tok-1"); err != nil {
		t.Fatalf("second RetireToken failed: %v", err)
	}
	if _, err := g.VerifyPIN("tok-1", "123456"); !errors.Is(err, impl.ErrTokenRetired) {
		t.Fatalf("verify retired error = %v, want ErrTokenRetired", err)
	}
	if _, err := g.ChangePIN("tok-1", "123456", "654321", "req-r1"); !errors.Is(err, impl.ErrTokenRetired) {
		t.Fatalf("change retired error = %v, want ErrTokenRetired", err)
	}
	if _, err := g.UnblockWithPUK("tok-1", "999999", "654321", "req-r2"); !errors.Is(err, impl.ErrTokenRetired) {
		t.Fatalf("unblock retired error = %v, want ErrTokenRetired", err)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.Status != impl.TokenRetired || !rec.RetiredAt.Equal(pinNow) {
		t.Fatalf("retired record = %+v, want retired at %v", rec, pinNow)
	}
}

func TestSetNowUpdatesLastVerifiedAt(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	later := pinNow.Add(2 * time.Hour)
	g.SetNow(later)
	res, err := g.VerifyPIN("tok-1", "123456")
	if err != nil {
		t.Fatalf("VerifyPIN failed: %v", err)
	}
	if !res.LastVerifiedAt.Equal(later) {
		t.Fatalf("LastVerifiedAt = %v, want %v", res.LastVerifiedAt, later)
	}
	if !mustRecord(t, g, "tok-1").LastVerifiedAt.Equal(later) {
		t.Fatalf("stored LastVerifiedAt does not match injected clock")
	}
}

func TestConcurrentChangeSameRequestSingleWinner(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.ChangePIN("tok-1", "123456", "222222", "req-race")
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
		case errors.Is(err, impl.ErrRequestExists):
		default:
			t.Fatalf("concurrent change error = %v, want nil or ErrRequestExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted changes = %d, want exactly 1", accepted)
	}
	rec := mustRecord(t, g, "tok-1")
	if rec.PINVersion != 2 {
		t.Fatalf("PINVersion after race = %d, want 2", rec.PINVersion)
	}
	if _, err := g.VerifyPIN("tok-1", "222222"); err != nil {
		t.Fatalf("winning pin failed: %v", err)
	}
	if _, err := g.VerifyPIN("tok-1", "123456"); !errors.Is(err, impl.ErrPINMismatch) {
		t.Fatalf("old pin after race error = %v, want ErrPINMismatch", err)
	}
}

func TestStatsCountsTokenStates(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-a", "123456", "999999")
	enrollToken(t, g, "tok-b", "123456", "999999")
	enrollToken(t, g, "tok-c", "123456", "999999")
	enrollToken(t, g, "tok-d", "123456", "999999")
	lockPIN(t, g, "tok-b")
	lockPIN(t, g, "tok-c")
	for i := 0; i < 3; i++ {
		g.UnblockWithPUK("tok-c", "000000", "333333", fmt.Sprintf("req-c-%d", i))
	}
	if err := g.RetireToken("tok-d"); err != nil {
		t.Fatalf("RetireToken failed: %v", err)
	}
	stats := g.Stats()
	if stats.Active != 1 || stats.PINLocked != 1 || stats.PUKLocked != 1 || stats.Retired != 1 {
		t.Fatalf("Stats = %+v, want 1/1/1/1", stats)
	}
	if got := g.TokenCount(); got != 4 {
		t.Fatalf("TokenCount = %d, want 4", got)
	}
}

func TestSnapshotRestorePreservesLockedState(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-1", "123456", "999999")
	for i := 0; i < 4; i++ {
		g.VerifyPIN("tok-1", "000000")
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTokenGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(pinNow)
	rec := mustRecord(t, restored, "tok-1")
	if rec.PINFailures != 4 || rec.Status != impl.TokenActive {
		t.Fatalf("restored record = %+v, want active with 4 failures", rec)
	}
	if _, err := restored.VerifyPIN("tok-1", "000000"); !errors.Is(err, impl.ErrPINLocked) {
		t.Fatalf("failure after restore error = %v, want ErrPINLocked", err)
	}
	if _, err := restored.VerifyPIN("tok-1", "123456"); !errors.Is(err, impl.ErrPINLocked) {
		t.Fatalf("correct pin after restore lock error = %v, want ErrPINLocked", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newTokenGuard()
	enrollToken(t, g, "tok-keep", "123456", "999999")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := g.TokenCount(); got != 1 {
		t.Fatalf("TokenCount after bad restore = %d, want 1", got)
	}
	if _, err := g.VerifyPIN("tok-keep", "123456"); err != nil {
		t.Fatalf("token lost after bad restore: %v", err)
	}
}
