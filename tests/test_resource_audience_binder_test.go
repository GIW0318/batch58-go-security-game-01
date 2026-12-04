package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-09"
)

var binderNow = time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)

func newBinder() *impl.ResourceAudienceBinder {
	b := impl.NewResourceAudienceBinder(impl.BinderConfig{
		MaxResourcesPerGrant: 2,
		MaxGrantTTL:          10 * time.Minute,
		DefaultGrantTTL:      5 * time.Minute,
	})
	b.SetNow(binderNow)
	return b
}

func mustRegister(t *testing.T, b *impl.ResourceAudienceBinder, indicator, audience string) impl.Resource {
	t.Helper()
	res, err := b.RegisterResource(indicator, audience)
	if err != nil {
		t.Fatalf("RegisterResource(%q) failed: %v", indicator, err)
	}
	return res
}

func TestRegisterResourceCanonicalizes(t *testing.T) {
	b := newBinder()
	for _, bad := range []string{
		"http://a.example/r",
		"https://user@a.example/r",
		"https://a.example/r#frag",
		"https://a.example/a/../b",
		"https:///r",
	} {
		if _, err := b.RegisterResource(bad, "aud"); !errors.Is(err, impl.ErrBadIndicator) {
			t.Fatalf("RegisterResource(%q) error = %v, want ErrBadIndicator", bad, err)
		}
	}
	res := mustRegister(t, b, "HTTPS://A.Example:443/r", "aud-a")
	if res.Canonical != "https://a.example/r" {
		t.Fatalf("canonical = %q, want https://a.example/r", res.Canonical)
	}
	if !res.Active || res.Audience != "aud-a" {
		t.Fatalf("resource = %+v, want active audience aud-a", res)
	}
	if found, ok := b.ResourceFor("https://A.EXAMPLE/r"); !ok || found.Canonical != res.Canonical {
		t.Fatalf("ResourceFor equivalent = %+v, %v; want %q", found, ok, res.Canonical)
	}
	if _, ok := b.ResourceFor("https://a.example:8443/r"); ok {
		t.Fatal("ResourceFor with a different port matched")
	}
}

func TestRegisterResourceIsIdempotent(t *testing.T) {
	b := newBinder()
	first := mustRegister(t, b, "https://a.example/r", "aud-a")
	second, err := b.RegisterResource("HTTPS://A.EXAMPLE:443/r", "aud-b")
	if err != nil {
		t.Fatalf("second registration failed: %v", err)
	}
	if second.Audience != first.Audience || second.Canonical != first.Canonical {
		t.Fatalf("second registration = %+v, want the first record %+v", second, first)
	}
	if got := b.ResourceCount(); got != 1 {
		t.Fatalf("resource count = %d, want 1", got)
	}
	if got := b.Stats().GrantsIssued; got != 0 {
		t.Fatalf("grants issued = %d, want 0", got)
	}
}

func TestIssueGrantRejectsUnknownAndRevokedResource(t *testing.T) {
	b := newBinder()
	if _, err := b.IssueGrant("g-miss", "subject-1", "client-1", []string{"https://missing.example/r"}, 0); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("unknown resource error = %v, want ErrUnknownResource", err)
	}
	revoked := mustRegister(t, b, "https://revoked.example/r", "aud-revoked")
	if got := b.RevokeResource(revoked.Canonical); got != 0 {
		t.Fatalf("RevokeResource without grants = %d, want 0", got)
	}
	if _, err := b.IssueGrant("g-revoked", "subject-1", "client-1", []string{revoked.Canonical}, 0); !errors.Is(err, impl.ErrResourceRevoked) {
		t.Fatalf("revoked resource grant error = %v, want ErrResourceRevoked", err)
	}
	if b.ResourceCount() != 1 {
		t.Fatalf("resource count = %d, want 1", b.ResourceCount())
	}
}

func TestIssueGrantDeduplicatesAndEnforcesBudget(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	c := mustRegister(t, b, "https://b.example/r", "aud-b")
	d := mustRegister(t, b, "https://c.example/r", "aud-c")
	grant, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical, a.Canonical, c.Canonical}, 0)
	if err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if len(grant.Audience) != 2 || grant.Audience[0] != a.Canonical || grant.Audience[1] != c.Canonical {
		t.Fatalf("audience = %v, want [%s %s]", grant.Audience, a.Canonical, c.Canonical)
	}
	if grant.Version != 1 {
		t.Fatalf("grant version = %d, want 1", grant.Version)
	}
	if _, err := b.IssueGrant("g-2", "subject-1", "client-1", []string{a.Canonical, c.Canonical, d.Canonical}, 0); !errors.Is(err, impl.ErrResourceBudget) {
		t.Fatalf("over budget error = %v, want ErrResourceBudget", err)
	}
}

func TestIssueGrantRejectsDuplicateIDAndBadTTL(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); !errors.Is(err, impl.ErrGrantExists) {
		t.Fatalf("duplicate grant error = %v, want ErrGrantExists", err)
	}
	if _, err := b.IssueGrant("g-2", "subject-1", "client-1", []string{a.Canonical}, 11*time.Minute); !errors.Is(err, impl.ErrGrantTTL) {
		t.Fatalf("over long ttl error = %v, want ErrGrantTTL", err)
	}
	grant, err := b.IssueGrant("g-3", "subject-1", "client-1", []string{a.Canonical}, 0)
	if err != nil {
		t.Fatalf("IssueGrant(default ttl) failed: %v", err)
	}
	if want := binderNow.Add(5 * time.Minute); !grant.ExpiresAt.Equal(want) {
		t.Fatalf("expiry = %v, want %v", grant.ExpiresAt, want)
	}
}

func TestVerifyUseAcceptsBoundAudience(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	c := mustRegister(t, b, "https://b.example/r", "aud-b")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical, c.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	decision, err := b.VerifyUse("g-1", "HTTPS://A.EXAMPLE:443/r")
	if err != nil {
		t.Fatalf("VerifyUse(a) failed: %v", err)
	}
	if decision.Resource != a.Canonical || decision.Audience != "aud-a" || decision.Subject != "subject-1" || decision.ClientID != "client-1" {
		t.Fatalf("decision = %+v, want canonical resource and grant binding", decision)
	}
	if !decision.VerifiedAt.Equal(binderNow) {
		t.Fatalf("verified at = %v, want %v", decision.VerifiedAt, binderNow)
	}
	if _, err := b.VerifyUse("g-1", c.Canonical); err != nil {
		t.Fatalf("VerifyUse(b) failed: %v", err)
	}
}

func TestVerifyUseRejectsUnknownRevokedExpiredGrant(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	if _, err := b.VerifyUse("g-missing", a.Canonical); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown grant error = %v, want ErrGrantNotFound", err)
	}
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if err := b.RevokeGrant("g-1"); err != nil {
		t.Fatalf("RevokeGrant failed: %v", err)
	}
	if _, err := b.VerifyUse("g-1", a.Canonical); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("revoked grant error = %v, want ErrGrantRevoked", err)
	}
	if _, err := b.IssueGrant("g-2", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant(g-2) failed: %v", err)
	}
	b.SetNow(binderNow.Add(5 * time.Minute))
	if _, err := b.VerifyUse("g-2", a.Canonical); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired grant error = %v, want ErrGrantExpired", err)
	}
}

func TestVerifyUseRejectsUnboundAudience(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	c := mustRegister(t, b, "https://b.example/r", "aud-b")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if _, err := b.VerifyUse("g-1", c.Canonical); !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("unbound audience error = %v, want ErrAudienceMismatch", err)
	}
}

func TestVerifyUseRejectsRevokedResource(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if got := b.RevokeResource(a.Canonical); got != 1 {
		t.Fatalf("RevokeResource = %d, want 1 affected grant", got)
	}
	if _, err := b.VerifyUse("g-1", a.Canonical); !errors.Is(err, impl.ErrResourceRevoked) {
		t.Fatalf("revoked resource use error = %v, want ErrResourceRevoked", err)
	}
}

func TestRotateGrantNarrowsAudience(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	c := mustRegister(t, b, "https://b.example/r", "aud-b")
	d := mustRegister(t, b, "https://c.example/r", "aud-c")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical, c.Canonical, d.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	rotated, err := b.RotateGrant("g-1", []string{d.Canonical, a.Canonical})
	if err != nil {
		t.Fatalf("RotateGrant failed: %v", err)
	}
	if rotated.Version != 2 || len(rotated.Audience) != 2 {
		t.Fatalf("rotated grant = %+v, want version 2 and two resources", rotated)
	}
	if _, err := b.VerifyUse("g-1", c.Canonical); !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("removed resource error = %v, want ErrAudienceMismatch", err)
	}
	if _, err := b.VerifyUse("g-1", a.Canonical); err != nil {
		t.Fatalf("retained resource use failed: %v", err)
	}
	again, err := b.RotateGrant("g-1", []string{a.Canonical, d.Canonical})
	if err != nil {
		t.Fatalf("idempotent RotateGrant failed: %v", err)
	}
	if again.Version != 2 {
		t.Fatalf("idempotent rotation version = %d, want 2", again.Version)
	}
}

func TestRotateGrantRejectsWideningAndUnknown(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	c := mustRegister(t, b, "https://b.example/r", "aud-b")
	d := mustRegister(t, b, "https://c.example/r", "aud-c")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical, c.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if _, err := b.RotateGrant("g-1", []string{a.Canonical, c.Canonical, d.Canonical}); !errors.Is(err, impl.ErrAudienceWiden) {
		t.Fatalf("widening rotation error = %v, want ErrAudienceWiden", err)
	}
	if _, err := b.RotateGrant("g-1", []string{a.Canonical, "https://missing.example/r"}); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("unknown rotation resource error = %v, want ErrUnknownResource", err)
	}
	if _, err := b.RotateGrant("g-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty rotation error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RevokeGrant("g-1"); err != nil {
		t.Fatalf("RevokeGrant failed: %v", err)
	}
	if _, err := b.RotateGrant("g-1", []string{a.Canonical}); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("rotation of revoked grant error = %v, want ErrGrantRevoked", err)
	}
}

func TestRevokeGrantIsIdempotent(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	if err := b.RevokeGrant("g-1"); err != nil {
		t.Fatalf("first RevokeGrant failed: %v", err)
	}
	if err := b.RevokeGrant("g-1"); err != nil {
		t.Fatalf("second RevokeGrant failed: %v", err)
	}
	grant, ok := b.GrantFor("g-1")
	if !ok || !grant.Revoked {
		t.Fatalf("GrantFor after revoke = %+v, %v; want revoked grant", grant, ok)
	}
	if _, err := b.VerifyUse("g-1", a.Canonical); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("use after revoke error = %v, want ErrGrantRevoked", err)
	}
}

func TestRevokeResourceCascadesOnce(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	c := mustRegister(t, b, "https://b.example/r", "aud-b")
	d := mustRegister(t, b, "https://c.example/r", "aud-c")
	for _, spec := range []struct {
		id  string
		aud []string
	}{
		{"g-1", []string{a.Canonical, c.Canonical}},
		{"g-2", []string{c.Canonical, d.Canonical}},
		{"g-3", []string{d.Canonical}},
	} {
		if _, err := b.IssueGrant(spec.id, "subject-1", "client-1", spec.aud, 0); err != nil {
			t.Fatalf("IssueGrant(%s) failed: %v", spec.id, err)
		}
	}
	if got := b.RevokeResource(c.Canonical); got != 2 {
		t.Fatalf("first RevokeResource = %d, want 2", got)
	}
	if got := b.RevokeResource(c.Canonical); got != 0 {
		t.Fatalf("second RevokeResource = %d, want 0", got)
	}
	if _, err := b.VerifyUse("g-1", c.Canonical); !errors.Is(err, impl.ErrResourceRevoked) {
		t.Fatalf("revoked resource use error = %v, want ErrResourceRevoked", err)
	}
	if _, err := b.VerifyUse("g-3", d.Canonical); err != nil {
		t.Fatalf("unaffected resource use failed: %v", err)
	}
}

func TestSnapshotRestoreActiveGrants(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	if _, err := b.IssueGrant("g-1", "subject-1", "client-1", []string{a.Canonical}, 0); err != nil {
		t.Fatalf("IssueGrant failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewResourceAudienceBinder(impl.BinderConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(binderNow)
	if _, err := restored.VerifyUse("g-1", a.Canonical); err != nil {
		t.Fatalf("restored use failed: %v", err)
	}
	if found, ok := restored.ResourceFor(a.Canonical); !ok || found.Audience != "aud-a" {
		t.Fatalf("restored resource = %+v, %v; want audience aud-a", found, ok)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.VerifyUse("g-1", a.Canonical); err != nil {
		t.Fatalf("failed restore cleared the state: %v", err)
	}
}

func TestConcurrentIssueGrantSameID(t *testing.T) {
	b := newBinder()
	a := mustRegister(t, b, "https://a.example/r", "aud-a")
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.IssueGrant("g-race", "subject-1", "client-1", []string{a.Canonical}, 0)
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
		case errors.Is(err, impl.ErrGrantExists):
		default:
			t.Fatalf("concurrent IssueGrant error = %v, want nil or ErrGrantExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted grants = %d, want exactly 1", accepted)
	}
	if got := b.Stats().GrantsIssued; got != 1 {
		t.Fatalf("grants issued = %d, want 1", got)
	}
}
