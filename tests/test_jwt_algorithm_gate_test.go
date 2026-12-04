package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-vuln-09"
)

func newGate() *impl.JwtAlgorithmGate {
	return impl.NewJwtAlgorithmGate(impl.GateConfig{MaxIssuers: 2, MaxKeysPerIssuer: 4})
}

func basePolicy() impl.IssuerPolicy {
	return impl.IssuerPolicy{
		Issuer:            "iss-a",
		AllowedAlgorithms: []impl.JwtAlgorithm{impl.AlgRS256, impl.AlgES256, impl.AlgHS256},
		RequireKid:        true,
		AllowEmbeddedJWK:  false,
		PinnedKeyURLs:     []string{"https://keys.example/jwks"},
		KnownCrit:         []string{"exp"},
	}
}

func policyFor(issuer string) impl.IssuerPolicy {
	p := basePolicy()
	p.Issuer = issuer
	return p
}

func rsaKey(kid string, generation int) impl.SigningKey {
	return impl.SigningKey{Issuer: "iss-a", Kid: kid, Family: impl.FamilyRSA, Status: impl.KeyActive, Generation: generation}
}

func tokenHeader(alg impl.JwtAlgorithm, kid string) impl.TokenHeader {
	return impl.TokenHeader{Algorithm: alg, Kid: kid}
}

func mustPutPolicy(t *testing.T, g *impl.JwtAlgorithmGate, policy impl.IssuerPolicy) {
	t.Helper()
	if err := g.PutPolicy(policy); err != nil {
		t.Fatalf("PutPolicy(%q) failed: %v", policy.Issuer, err)
	}
}

func mustAddKey(t *testing.T, g *impl.JwtAlgorithmGate, key impl.SigningKey) {
	t.Helper()
	if err := g.AddKey(key); err != nil {
		t.Fatalf("AddKey(%q/%d) failed: %v", key.Kid, key.Generation, err)
	}
}

func TestPutPolicyValidatesShape(t *testing.T) {
	g := newGate()
	blank := basePolicy()
	blank.Issuer = " "
	if err := g.PutPolicy(blank); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidPolicy", err)
	}
	empty := basePolicy()
	empty.AllowedAlgorithms = nil
	if err := g.PutPolicy(empty); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("empty algorithms error = %v, want ErrInvalidPolicy", err)
	}
	withNone := basePolicy()
	withNone.AllowedAlgorithms = []impl.JwtAlgorithm{impl.AlgRS256, impl.AlgNone}
	if err := g.PutPolicy(withNone); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("none algorithm policy error = %v, want ErrInvalidPolicy", err)
	}
	duplicate := basePolicy()
	duplicate.AllowedAlgorithms = []impl.JwtAlgorithm{impl.AlgRS256, impl.AlgRS256}
	if err := g.PutPolicy(duplicate); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("duplicate algorithm error = %v, want ErrInvalidPolicy", err)
	}
	plainURL := basePolicy()
	plainURL.PinnedKeyURLs = []string{"http://keys.example/jwks"}
	if err := g.PutPolicy(plainURL); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("non-https pinned url error = %v, want ErrInvalidPolicy", err)
	}
}

func TestIssuerBudgetAndPolicyReplace(t *testing.T) {
	g := impl.NewJwtAlgorithmGate(impl.GateConfig{MaxIssuers: 2, MaxKeysPerIssuer: 2})
	mustPutPolicy(t, g, policyFor("iss-a"))
	mustPutPolicy(t, g, policyFor("iss-b"))
	if err := g.PutPolicy(policyFor("iss-c")); !errors.Is(err, impl.ErrIssuerBudget) {
		t.Fatalf("third issuer error = %v, want ErrIssuerBudget", err)
	}
	mustPutPolicy(t, g, policyFor("iss-a"))
	if got := g.IssuerCount(); got != 2 {
		t.Fatalf("issuer count = %d, want 2", got)
	}
	if _, ok := g.PolicyFor("iss-a"); !ok {
		t.Fatal("PolicyFor(iss-a) not found after replace")
	}
}

func TestAddKeyValidatesKey(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	blankKid := rsaKey(" ", 1)
	if err := g.AddKey(blankKid); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank kid error = %v, want ErrInvalidKey", err)
	}
	badFamily := rsaKey("k1", 1)
	badFamily.Family = impl.KeyFamily("DSA")
	if err := g.AddKey(badFamily); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("bad family error = %v, want ErrInvalidKey", err)
	}
	zeroGen := rsaKey("k1", 0)
	if err := g.AddKey(zeroGen); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("zero generation error = %v, want ErrInvalidKey", err)
	}
	unknownIssuer := rsaKey("k1", 1)
	unknownIssuer.Issuer = "iss-missing"
	if err := g.AddKey(unknownIssuer); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer key error = %v, want ErrIssuerUnknown", err)
	}
}

func TestAddKeyGenerationIsMonotonic(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	found, ok := g.KeyFor("iss-a", "k1")
	if !ok || found.Generation != 1 {
		t.Fatalf("KeyFor = %+v, %v; want generation 1", found, ok)
	}
	if err := g.AddKey(rsaKey("k1", 1)); !errors.Is(err, impl.ErrKeyVersion) {
		t.Fatalf("same generation error = %v, want ErrKeyVersion", err)
	}
	mustAddKey(t, g, rsaKey("k1", 2))
	found, ok = g.KeyFor("iss-a", "k1")
	if !ok || found.Generation != 2 {
		t.Fatalf("KeyFor after rotation = %+v, %v; want generation 2", found, ok)
	}
}

func TestKeyBudgetPerIssuer(t *testing.T) {
	g := impl.NewJwtAlgorithmGate(impl.GateConfig{MaxIssuers: 2, MaxKeysPerIssuer: 2})
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	mustAddKey(t, g, rsaKey("k2", 1))
	if err := g.AddKey(rsaKey("k3", 1)); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("third key error = %v, want ErrKeyBudget", err)
	}
	mustAddKey(t, g, rsaKey("k1", 2))
	if got := g.KeyCount("iss-a"); got != 2 {
		t.Fatalf("key count = %d, want 2", got)
	}
}

func TestInspectRejectsUnknownIssuerAndBlankAlgorithm(t *testing.T) {
	g := newGate()
	if _, err := g.Inspect("iss-missing", tokenHeader(impl.AlgRS256, "k1")); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer error = %v, want ErrIssuerUnknown", err)
	}
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	if _, err := g.Inspect("iss-a", tokenHeader("", "k1")); !errors.Is(err, impl.ErrBadHeader) {
		t.Fatalf("blank algorithm error = %v, want ErrBadHeader", err)
	}
}

func TestInspectRejectsNoneAlgorithm(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgNone, "k1")); !errors.Is(err, impl.ErrAlgNone) {
		t.Fatalf("none algorithm error = %v, want ErrAlgNone", err)
	}
}

func TestInspectRejectsDisallowedAlgorithm(t *testing.T) {
	g := newGate()
	policy := basePolicy()
	policy.AllowedAlgorithms = []impl.JwtAlgorithm{impl.AlgRS256}
	mustPutPolicy(t, g, policy)
	mustAddKey(t, g, rsaKey("k1", 1))
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgES256, "k1")); !errors.Is(err, impl.ErrAlgNotAllowed) {
		t.Fatalf("disallowed algorithm error = %v, want ErrAlgNotAllowed", err)
	}
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "k1")); err != nil {
		t.Fatalf("allowed algorithm failed: %v", err)
	}
}

func TestInspectRejectsEmbeddedKey(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	header := tokenHeader(impl.AlgRS256, "k1")
	header.EmbeddedJWK = true
	if _, err := g.Inspect("iss-a", header); !errors.Is(err, impl.ErrEmbeddedKey) {
		t.Fatalf("embedded jwk error = %v, want ErrEmbeddedKey", err)
	}
	allow := basePolicy()
	allow.AllowEmbeddedJWK = true
	mustPutPolicy(t, g, allow)
	if _, err := g.Inspect("iss-a", header); err != nil {
		t.Fatalf("allowed embedded jwk failed: %v", err)
	}
}

func TestInspectRejectsUntrustedKeyURL(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	byJKU := tokenHeader(impl.AlgRS256, "k1")
	byJKU.KeyURL = "https://evil.example/jwks"
	if _, err := g.Inspect("iss-a", byJKU); !errors.Is(err, impl.ErrUntrustedKeyURL) {
		t.Fatalf("untrusted jku error = %v, want ErrUntrustedKeyURL", err)
	}
	byX5U := tokenHeader(impl.AlgRS256, "k1")
	byX5U.CertURL = "https://evil.example/cert"
	if _, err := g.Inspect("iss-a", byX5U); !errors.Is(err, impl.ErrUntrustedKeyURL) {
		t.Fatalf("untrusted x5u error = %v, want ErrUntrustedKeyURL", err)
	}
	pinned := tokenHeader(impl.AlgRS256, "k1")
	pinned.KeyURL = "https://keys.example/jwks"
	if _, err := g.Inspect("iss-a", pinned); err != nil {
		t.Fatalf("pinned jku failed: %v", err)
	}
}

func TestInspectRejectsUnsupportedCriticalHeader(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	unsupported := tokenHeader(impl.AlgRS256, "k1")
	unsupported.Critical = []string{"exp", "b64"}
	if _, err := g.Inspect("iss-a", unsupported); !errors.Is(err, impl.ErrUnsupportedCrit) {
		t.Fatalf("unsupported crit error = %v, want ErrUnsupportedCrit", err)
	}
	known := tokenHeader(impl.AlgRS256, "k1")
	known.Critical = []string{"exp"}
	if _, err := g.Inspect("iss-a", known); err != nil {
		t.Fatalf("known crit failed: %v", err)
	}
}

func TestInspectValidatesKidShape(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "")); !errors.Is(err, impl.ErrKidRequired) {
		t.Fatalf("missing kid error = %v, want ErrKidRequired", err)
	}
	for _, kid := range []string{"../k1", "k/1", "k 1"} {
		if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, kid)); !errors.Is(err, impl.ErrBadKid) {
			t.Fatalf("kid %q error = %v, want ErrBadKid", kid, err)
		}
	}
}

func TestInspectRejectsRetiredAndRevokedKeys(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("k1", 1))
	mustAddKey(t, g, rsaKey("k2", 1))
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "missing")); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("missing key error = %v, want ErrKeyNotFound", err)
	}
	if err := g.RetireKey("iss-a", "k1"); err != nil {
		t.Fatalf("RetireKey failed: %v", err)
	}
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "k1")); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("retired key error = %v, want ErrKeyRetired", err)
	}
	if err := g.RevokeKey("iss-a", "k2"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "k2")); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked key error = %v, want ErrKeyRevoked", err)
	}
}

func TestInspectMatchesAlgorithmKeyFamily(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	mustAddKey(t, g, rsaKey("rsa-1", 1))
	mustAddKey(t, g, impl.SigningKey{Issuer: "iss-a", Kid: "ec-1", Family: impl.FamilyEC, Status: impl.KeyActive, Generation: 1})
	mustAddKey(t, g, impl.SigningKey{Issuer: "iss-a", Kid: "oct-1", Family: impl.FamilyOct, Status: impl.KeyActive, Generation: 1})
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgHS256, "rsa-1")); !errors.Is(err, impl.ErrKeyTypeMismatch) {
		t.Fatalf("HS256 with RSA key error = %v, want ErrKeyTypeMismatch", err)
	}
	if _, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "oct-1")); !errors.Is(err, impl.ErrKeyTypeMismatch) {
		t.Fatalf("RS256 with oct key error = %v, want ErrKeyTypeMismatch", err)
	}
	inspected, err := g.Inspect("iss-a", tokenHeader(impl.AlgES256, "ec-1"))
	if err != nil {
		t.Fatalf("ES256 with EC key failed: %v", err)
	}
	if inspected.Key.Family != impl.FamilyEC || inspected.Key.Kid != "ec-1" || inspected.Issuer != "iss-a" {
		t.Fatalf("inspection = %+v, want EC key ec-1 of iss-a", inspected)
	}
	rsaInspected, err := g.Inspect("iss-a", tokenHeader(impl.AlgRS256, "rsa-1"))
	if err != nil {
		t.Fatalf("RS256 with RSA key failed: %v", err)
	}
	if rsaInspected.Key.Family != impl.FamilyRSA {
		t.Fatalf("rsa inspection = %+v, want RSA family", rsaInspected)
	}
}

func TestConcurrentAddKeySameGeneration(t *testing.T) {
	g := newGate()
	mustPutPolicy(t, g, basePolicy())
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.AddKey(rsaKey("k-race", 1))
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrKeyVersion):
		default:
			t.Fatalf("concurrent AddKey error = %v, want nil or ErrKeyVersion", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted keys = %d, want exactly 1", accepted)
	}
	if got := g.KeyCount("iss-a"); got != 1 {
		t.Fatalf("key count = %d, want 1", got)
	}
}
