package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-13"
)

var cookieNow = time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)

func newCookieGate() *impl.DnsCookieGate {
	g := impl.NewDnsCookieGate(impl.CookieConfig{
		CookieTTL:        60 * time.Second,
		SecretOverlap:    20 * time.Second,
		BadCookieBudget:  3,
		QuarantineWindow: 30 * time.Second,
	})
	g.SetNow(cookieNow)
	return g
}

func mustIssueCookie(t *testing.T, g *impl.DnsCookieGate, addr, clientCookie string) impl.CookieGrant {
	t.Helper()
	grant, err := g.Issue(addr, clientCookie)
	if err != nil {
		t.Fatalf("Issue(%q, %q) failed: %v", addr, clientCookie, err)
	}
	return grant
}

func verifyCookie(t *testing.T, g *impl.DnsCookieGate, addr, clientCookie, serverCookie string) impl.CookieVerdict {
	t.Helper()
	verdict, err := g.Verify(impl.CookieRequest{
		ClientAddr:   addr,
		ClientCookie: clientCookie,
		ServerCookie: serverCookie,
	})
	if err != nil {
		t.Fatalf("Verify(%q) failed: %v", addr, err)
	}
	return verdict
}

func TestIssueValidatesAndBindsInputs(t *testing.T) {
	g := newCookieGate()
	if _, err := g.Issue("", "client-cookie"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Issue("192.0.2.1", "   "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client cookie error = %v, want ErrInvalidRequest", err)
	}
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	if grant.ServerCookie == "" || grant.Epoch != 1 {
		t.Fatalf("grant = %+v, want non-empty cookie at epoch 1", grant)
	}
	if !grant.IssuedAt.Equal(cookieNow) || !grant.ExpiresAt.Equal(cookieNow.Add(60*time.Second)) {
		t.Fatalf("grant times = %v/%v, want issued now and expiry +60s", grant.IssuedAt, grant.ExpiresAt)
	}
	stats := g.Stats()
	if stats.Issued != 1 || stats.Records != 1 {
		t.Fatalf("stats = %+v, want 1 issued and 1 record", stats)
	}
}

func TestVerifyAcceptsFreshCookie(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieValid || verdict.Epoch != 1 {
		t.Fatalf("verdict = %+v, want valid at epoch 1", verdict)
	}
	if !verdict.RefreshBy.Equal(cookieNow.Add(30 * time.Second)) {
		t.Fatalf("refresh by = %v, want %v", verdict.RefreshBy, cookieNow.Add(30*time.Second))
	}
	if !verdict.ExpiresAt.Equal(cookieNow.Add(60 * time.Second)) {
		t.Fatalf("expires at = %v, want %v", verdict.ExpiresAt, cookieNow.Add(60*time.Second))
	}
	stats := g.Stats()
	if stats.Verified != 1 || stats.Valid != 1 {
		t.Fatalf("stats = %+v, want one valid verification", stats)
	}
}

func TestVerifyRejectsUnknownCookie(t *testing.T) {
	g := newCookieGate()
	if _, err := g.Verify(impl.CookieRequest{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", "unknown-server-cookie")
	if verdict.Status != impl.CookieInvalid {
		t.Fatalf("verdict = %+v, want invalid", verdict)
	}
	if got := g.BadCount("192.0.2.1"); got != 1 {
		t.Fatalf("bad count = %d, want 1", got)
	}
}

func TestVerifyRejectsAddressMismatch(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	verdict := verifyCookie(t, g, "192.0.2.2", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieInvalid {
		t.Fatalf("verdict = %+v, want invalid for changed address", verdict)
	}
	if got := g.BadCount("192.0.2.2"); got != 1 {
		t.Fatalf("bad count of presented source = %d, want 1", got)
	}
}

func TestVerifyRejectsClientCookieMismatch(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	verdict := verifyCookie(t, g, "192.0.2.1", "other-client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieInvalid {
		t.Fatalf("verdict = %+v, want invalid for changed client cookie", verdict)
	}
	if got := g.BadCount("192.0.2.1"); got != 1 {
		t.Fatalf("bad count = %d, want 1", got)
	}
}

func TestVerifyReportsExpiry(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	g.SetNow(cookieNow.Add(60 * time.Second))
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieExpired {
		t.Fatalf("verdict = %+v, want expired at exact expiry", verdict)
	}
	if verdict.Epoch != 1 {
		t.Fatalf("expired verdict epoch = %d, want 1", verdict.Epoch)
	}
}

func TestVerifyRequestsRefreshAfterHalfLife(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	g.SetNow(cookieNow.Add(30 * time.Second))
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieRefresh {
		t.Fatalf("verdict = %+v, want refresh after half life", verdict)
	}
	if got := g.Stats().Refresh; got != 1 {
		t.Fatalf("refresh count = %d, want 1", got)
	}
}

func TestRotateSecretKeepsOldCookieDuringOverlap(t *testing.T) {
	g := newCookieGate()
	oldGrant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	if epoch := g.RotateSecret(); epoch != 2 {
		t.Fatalf("RotateSecret = %d, want 2", epoch)
	}
	g.SetNow(cookieNow.Add(20 * time.Second))
	oldVerdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", oldGrant.ServerCookie)
	if oldVerdict.Status != impl.CookieValid || oldVerdict.Epoch != 1 {
		t.Fatalf("old cookie verdict = %+v, want valid at epoch 1 during overlap", oldVerdict)
	}
	newGrant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	if newGrant.Epoch != 2 {
		t.Fatalf("new grant epoch = %d, want 2", newGrant.Epoch)
	}
	newVerdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", newGrant.ServerCookie)
	if newVerdict.Status != impl.CookieValid || newVerdict.Epoch != 2 {
		t.Fatalf("new cookie verdict = %+v, want valid at epoch 2", newVerdict)
	}
}

func TestRetiredEpochExpiresAfterOverlap(t *testing.T) {
	g := newCookieGate()
	oldGrant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	g.RotateSecret()
	g.SetNow(cookieNow.Add(21 * time.Second))
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", oldGrant.ServerCookie)
	if verdict.Status != impl.CookieExpired {
		t.Fatalf("verdict = %+v, want expired after overlap", verdict)
	}
}

func TestBadCookieBudgetTriggersQuarantine(t *testing.T) {
	g := newCookieGate()
	for i := 1; i <= 3; i++ {
		verdict := verifyCookie(t, g, "192.0.2.9", "client-cookie", fmt.Sprintf("unknown-%d", i))
		if verdict.Status != impl.CookieInvalid {
			t.Fatalf("bad cookie %d verdict = %+v, want invalid", i, verdict)
		}
		if got := g.BadCount("192.0.2.9"); got != i {
			t.Fatalf("bad count after %d = %d, want %d", i, got, i)
		}
	}
	until, ok := g.QuarantineUntil("192.0.2.9")
	if !ok || !until.Equal(cookieNow.Add(30*time.Second)) {
		t.Fatalf("quarantine until = %v, %v; want %v, true", until, ok, cookieNow.Add(30*time.Second))
	}
}

func TestQuarantineRejectsValidCookie(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.3", "client-cookie")
	for i := 0; i < 3; i++ {
		verifyCookie(t, g, "192.0.2.3", "client-cookie", fmt.Sprintf("unknown-%d", i))
	}
	verdict := verifyCookie(t, g, "192.0.2.3", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieQuarantined {
		t.Fatalf("verdict during quarantine = %+v, want quarantined", verdict)
	}
}

func TestConcurrentBadVerificationsCountAtomically(t *testing.T) {
	g := impl.NewDnsCookieGate(impl.CookieConfig{
		CookieTTL:        60 * time.Second,
		SecretOverlap:    20 * time.Second,
		BadCookieBudget:  1000,
		QuarantineWindow: 30 * time.Second,
	})
	g.SetNow(cookieNow)
	const workers = 25
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			verdict, err := g.Verify(impl.CookieRequest{
				ClientAddr:   "192.0.2.7",
				ClientCookie: "client-cookie",
				ServerCookie: fmt.Sprintf("unknown-%d", i),
			})
			if err != nil {
				t.Errorf("concurrent Verify error: %v", err)
				return
			}
			if verdict.Status != impl.CookieInvalid {
				t.Errorf("verdict = %+v, want invalid", verdict)
			}
		}(i)
	}
	wg.Wait()
	if got := g.BadCount("192.0.2.7"); got != workers {
		t.Fatalf("bad count = %d, want %d", got, workers)
	}
}

func TestSweepExpiredRemovesRetiredRecords(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	g.SetNow(cookieNow.Add(90 * time.Second))
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := g.Stats().Records; got != 0 {
		t.Fatalf("record count after sweep = %d, want 0", got)
	}
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieInvalid {
		t.Fatalf("verdict after sweep = %+v, want invalid", verdict)
	}
}

func TestSnapshotRestoreKeepsCountersAndQuarantine(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	verifyCookie(t, g, "192.0.2.4", "client-cookie", "unknown-1")
	verifyCookie(t, g, "192.0.2.4", "client-cookie", "unknown-2")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCookieGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	verdict := verifyCookie(t, restored, "192.0.2.1", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieValid {
		t.Fatalf("restored verdict = %+v, want valid", verdict)
	}
	if got := restored.BadCount("192.0.2.4"); got != 2 {
		t.Fatalf("restored bad count = %d, want 2", got)
	}
	if got := restored.Stats().Issued; got != 1 {
		t.Fatalf("restored issued count = %d, want 1", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newCookieGate()
	grant := mustIssueCookie(t, g, "192.0.2.1", "client-cookie")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := g.Stats().Records; got != 1 {
		t.Fatalf("record count after bad restore = %d, want 1", got)
	}
	verdict := verifyCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie)
	if verdict.Status != impl.CookieValid {
		t.Fatalf("verdict after bad restore = %+v, want valid", verdict)
	}
}
