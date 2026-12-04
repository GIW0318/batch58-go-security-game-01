package task_test

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-13"
)

var behaviorNow = time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)

func newBehaviorCookieGate() *impl.DnsCookieGate {
	g := impl.NewDnsCookieGate(impl.CookieConfig{
		CookieTTL:        60 * time.Second,
		SecretOverlap:    20 * time.Second,
		BadCookieBudget:  3,
		QuarantineWindow: 30 * time.Second,
	})
	g.SetNow(behaviorNow)
	return g
}

func issueBehaviorCookie(t *testing.T, g *impl.DnsCookieGate, addr, clientCookie string) impl.CookieGrant {
	t.Helper()
	grant, err := g.Issue(addr, clientCookie)
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}
	return grant
}

func verifyBehaviorCookie(t *testing.T, g *impl.DnsCookieGate, addr, clientCookie, serverCookie string) impl.CookieVerdict {
	t.Helper()
	verdict, err := g.Verify(impl.CookieRequest{
		ClientAddr:   addr,
		ClientCookie: clientCookie,
		ServerCookie: serverCookie,
	})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	return verdict
}

func TestBehaviorCorrectVerificationClearsBadCount(t *testing.T) {
	g := newBehaviorCookieGate()
	grant := issueBehaviorCookie(t, g, "192.0.2.1", "client-cookie")

	if got := verifyBehaviorCookie(t, g, "192.0.2.1", "wrong-client", grant.ServerCookie).Status; got != impl.CookieInvalid {
		t.Fatalf("mismatch verdict = %q, want invalid", got)
	}
	if got := g.BadCount("192.0.2.1"); got != 1 {
		t.Fatalf("bad count before recovery = %d, want 1", got)
	}
	if got := verifyBehaviorCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie).Status; got != impl.CookieValid {
		t.Fatalf("recovery verdict = %q, want valid", got)
	}
	if got := g.BadCount("192.0.2.1"); got != 0 {
		t.Fatalf("bad count after recovery = %d, want 0", got)
	}
}

func TestBehaviorExpiredCookieIsNotCountedAsBad(t *testing.T) {
	g := newBehaviorCookieGate()
	grant := issueBehaviorCookie(t, g, "192.0.2.1", "client-cookie")
	g.SetNow(behaviorNow.Add(60 * time.Second))

	if got := verifyBehaviorCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie).Status; got != impl.CookieExpired {
		t.Fatalf("expiry verdict = %q, want expired", got)
	}
	if got := g.BadCount("192.0.2.1"); got != 0 {
		t.Fatalf("bad count after expiry = %d, want 0", got)
	}
}

func TestBehaviorEpochMoreThanOneGenerationBehindExpires(t *testing.T) {
	g := newBehaviorCookieGate()
	first := issueBehaviorCookie(t, g, "192.0.2.1", "client-cookie")
	g.RotateSecret()
	g.RotateSecret()

	if got := verifyBehaviorCookie(t, g, "192.0.2.1", "client-cookie", first.ServerCookie).Status; got != impl.CookieExpired {
		t.Fatalf("two-generation-old verdict = %q, want expired", got)
	}
	if got := g.BadCount("192.0.2.1"); got != 0 {
		t.Fatalf("bad count after stale epoch = %d, want 0", got)
	}
}

func TestBehaviorQuarantineExpiryClearsBadCount(t *testing.T) {
	g := newBehaviorCookieGate()
	for i := 0; i < 3; i++ {
		verifyBehaviorCookie(t, g, "192.0.2.9", "client-cookie", "unknown")
	}
	until, ok := g.QuarantineUntil("192.0.2.9")
	if !ok {
		t.Fatal("source is not quarantined")
	}

	g.SetNow(until)
	if _, ok := g.QuarantineUntil("192.0.2.9"); ok {
		t.Fatal("quarantine still active at its deadline")
	}
	if got := g.BadCount("192.0.2.9"); got != 0 {
		t.Fatalf("bad count after quarantine expiry = %d, want 0", got)
	}
}

func TestBehaviorSweepUsesEachEpochOverlapDeadline(t *testing.T) {
	g := newBehaviorCookieGate()
	old := issueBehaviorCookie(t, g, "192.0.2.1", "client-cookie")
	g.RotateSecret()
	g.SetNow(behaviorNow.Add(10 * time.Second))
	g.RotateSecret()
	g.SetNow(behaviorNow.Add(21 * time.Second))

	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	verdict := verifyBehaviorCookie(t, g, "192.0.2.1", "client-cookie", old.ServerCookie)
	if verdict.Status != impl.CookieInvalid {
		t.Fatalf("swept cookie verdict = %q, want invalid", verdict.Status)
	}
}

func TestBehaviorRestoreKeepsRotationOverlapAndQuarantine(t *testing.T) {
	g := newBehaviorCookieGate()
	old := issueBehaviorCookie(t, g, "192.0.2.1", "client-cookie")
	g.RotateSecret()
	g.SetNow(behaviorNow.Add(10 * time.Second))
	for i := 0; i < 3; i++ {
		verifyBehaviorCookie(t, g, "192.0.2.9", "client-cookie", "unknown")
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newBehaviorCookieGate()
	restored.SetNow(behaviorNow.Add(10 * time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := verifyBehaviorCookie(t, restored, "192.0.2.1", "client-cookie", old.ServerCookie).Status; got != impl.CookieValid {
		t.Fatalf("old cookie in restored overlap = %q, want valid", got)
	}
	if got := verifyBehaviorCookie(t, restored, "192.0.2.9", "client-cookie", old.ServerCookie).Status; got != impl.CookieQuarantined {
		t.Fatalf("restored quarantine verdict = %q, want quarantined", got)
	}
}

func TestBehaviorRestoreRejectsMalformedSnapshotWithoutChangingState(t *testing.T) {
	g := newBehaviorCookieGate()
	grant := issueBehaviorCookie(t, g, "192.0.2.1", "client-cookie")
	before := g.Stats()

	if err := g.Restore([]byte(`{"version":1,"epoch":0}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed structural snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte(`{"version":1,"epoch":1}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("incomplete snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := g.Stats(); got != before {
		t.Fatalf("stats changed after bad restore: got %+v, want %+v", got, before)
	}
	if got := verifyBehaviorCookie(t, g, "192.0.2.1", "client-cookie", grant.ServerCookie).Status; got != impl.CookieValid {
		t.Fatalf("cookie verdict after bad restore = %q, want valid", got)
	}
}
