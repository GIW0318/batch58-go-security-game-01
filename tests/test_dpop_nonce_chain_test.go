package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-01"
)

var chainNow = time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC)

const (
	clientOne   = "client-1"
	clientTwo   = "client-2"
	thumbOne    = "thumb-1"
	thumbTwo    = "thumb-2"
	resourceURL = "https://api.example.test/items"
)

func newProofChain() *impl.DpopNonceChain {
	c := impl.NewDpopNonceChain(impl.DpopConfig{
		NonceTTL:         2 * time.Minute,
		ProofMaxAge:      time.Minute,
		ClockSkew:        5 * time.Second,
		MaxReplayEntries: 8,
	})
	c.SetNow(chainNow)
	return c
}

func mustRegister(t *testing.T, c *impl.DpopNonceChain, clientID, thumbprint string) {
	t.Helper()
	if err := c.RegisterClient(clientID, thumbprint); err != nil {
		t.Fatalf("RegisterClient(%q) failed: %v", clientID, err)
	}
}

func mustNonce(t *testing.T, c *impl.DpopNonceChain, clientID string) impl.NonceGrant {
	t.Helper()
	grant, err := c.IssueNonce(clientID)
	if err != nil {
		t.Fatalf("IssueNonce(%q) failed: %v", clientID, err)
	}
	return grant
}

func mustToken(t *testing.T, c *impl.DpopNonceChain, clientID, thumbprint string) impl.AccessToken {
	t.Helper()
	token, err := c.IssueToken(impl.TokenRequest{
		ClientID:   clientID,
		Thumbprint: thumbprint,
		Method:     "POST",
		URL:        resourceURL,
		TTL:        10 * time.Minute,
	})
	if err != nil {
		t.Fatalf("IssueToken(%q) failed: %v", clientID, err)
	}
	return token
}

func makeProof(token impl.AccessToken, nonce, jti string) impl.DpopProof {
	return impl.DpopProof{
		ClientID:   token.ClientID,
		TokenID:    token.TokenID,
		Thumbprint: token.Thumbprint,
		Nonce:      nonce,
		JTI:        jti,
		Method:     token.Method,
		URL:        token.URL,
		IssuedAt:   chainNow,
	}
}

func mustVerify(t *testing.T, c *impl.DpopNonceChain, proof impl.DpopProof) impl.ProofResult {
	t.Helper()
	result, err := c.Verify(proof)
	if err != nil {
		t.Fatalf("Verify(%q) failed: %v", proof.JTI, err)
	}
	return result
}

func TestRegisterClientAndIssueNonce(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	first := mustNonce(t, c, clientOne)
	if first.Generation != 1 || first.Nonce == "" {
		t.Fatalf("first nonce = %+v, want generation 1 with value", first)
	}
	if !first.ExpiresAt.Equal(chainNow.Add(2 * time.Minute)) {
		t.Fatalf("first nonce expiry = %v, want %v", first.ExpiresAt, chainNow.Add(2*time.Minute))
	}
	second := mustNonce(t, c, clientOne)
	if second.Generation != 2 || second.Nonce == first.Nonce {
		t.Fatalf("second nonce = %+v, want generation 2 with a new value", second)
	}
	info, ok := c.NonceInfo(clientOne)
	if !ok || info.Nonce != second.Nonce || info.Generation != 2 {
		t.Fatalf("NonceInfo = %+v/%v, want current nonce %q", info, ok, second.Nonce)
	}
	token := mustToken(t, c, clientOne, thumbOne)
	if _, err := c.Verify(makeProof(token, first.Nonce, "jti-old")); !errors.Is(err, impl.ErrNonceStale) {
		t.Fatalf("proof with superseded nonce error = %v, want ErrNonceStale", err)
	}
}

func TestRegisterClientRejectsDuplicateAndBlank(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	if err := c.RegisterClient(clientOne, thumbTwo); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("duplicate client error = %v, want ErrClientExists", err)
	}
	if err := c.RegisterClient(clientTwo, thumbOne); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("duplicate thumbprint error = %v, want ErrClientExists", err)
	}
	if err := c.RegisterClient(" ", thumbTwo); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterClient(clientTwo, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank thumbprint error = %v, want ErrInvalidRequest", err)
	}
}

func TestIssueCredentialsValidateInput(t *testing.T) {
	c := newProofChain()
	if _, err := c.IssueNonce(clientOne); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("nonce for unknown client error = %v, want ErrUnknownClient", err)
	}
	mustRegister(t, c, clientOne, thumbOne)
	if _, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientOne, Thumbprint: thumbOne, Method: "GET", URL: resourceURL, TTL: time.Minute,
	}); err != nil {
		t.Fatalf("IssueToken valid request failed: %v", err)
	}
	if _, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientTwo, Thumbprint: thumbTwo, Method: "GET", URL: resourceURL, TTL: time.Minute,
	}); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("token for unknown client error = %v, want ErrUnknownClient", err)
	}
	if _, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientOne, Thumbprint: thumbTwo, Method: "GET", URL: resourceURL, TTL: time.Minute,
	}); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("token with wrong thumbprint error = %v, want ErrKeyMismatch", err)
	}
	if _, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientOne, Thumbprint: thumbOne, Method: " ", URL: resourceURL, TTL: time.Minute,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("token with blank method error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientOne, Thumbprint: thumbOne, Method: "GET", URL: resourceURL, TTL: 0,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("token with zero ttl error = %v, want ErrInvalidRequest", err)
	}
}

func TestIssueTokenBindsClientKeyAndRequest(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	token := mustToken(t, c, clientOne, thumbOne)
	if token.TokenID == "" || token.ClientID != clientOne || token.Thumbprint != thumbOne {
		t.Fatalf("token identity = %+v, want client/key bound", token)
	}
	if token.Method != "POST" || token.URL != resourceURL {
		t.Fatalf("token request binding = %q %q, want POST %q", token.Method, token.URL, resourceURL)
	}
	if !token.ExpiresAt.Equal(chainNow.Add(10 * time.Minute)) {
		t.Fatalf("token expiry = %v, want %v", token.ExpiresAt, chainNow.Add(10*time.Minute))
	}
	info, ok := c.TokenInfo(token.TokenID)
	if !ok || info.Revoked || info.Thumbprint != thumbOne {
		t.Fatalf("TokenInfo = %+v/%v, want active bound token", info, ok)
	}
	other, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientOne, Thumbprint: thumbOne, Method: "GET", URL: resourceURL, TTL: time.Minute,
	})
	if err != nil {
		t.Fatalf("second IssueToken failed: %v", err)
	}
	if other.TokenID == token.TokenID {
		t.Fatal("second token reused the first token identifier")
	}
}

func TestVerifyAcceptsAndAdvancesNonceChain(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	result := mustVerify(t, c, makeProof(token, nonce.Nonce, "jti-1"))
	if result.TokenID != token.TokenID || result.JTI != "jti-1" {
		t.Fatalf("proof result = %+v, want token %q and jti-1", result, token.TokenID)
	}
	if result.Generation != 2 || result.NextNonce == "" || result.NextNonce == nonce.Nonce {
		t.Fatalf("next nonce = %+v, want generation 2 with a fresh value", result)
	}
	if !result.AcceptedAt.Equal(chainNow) {
		t.Fatalf("accepted at = %v, want %v", result.AcceptedAt, chainNow)
	}
	stats := c.ReplayStats()
	if stats.ReplayEntries != 1 || stats.AcceptedProofs != 1 {
		t.Fatalf("stats = %+v, want one replay entry and one accepted proof", stats)
	}
	info, ok := c.NonceInfo(clientOne)
	if !ok || info.Nonce != result.NextNonce || info.Generation != 2 {
		t.Fatalf("active nonce after verify = %+v/%v, want %q", info, ok, result.NextNonce)
	}
}

func TestVerifyRejectsUnknownToken(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	proof := impl.DpopProof{
		ClientID:   clientOne,
		TokenID:    "tok-missing",
		Thumbprint: thumbOne,
		Nonce:      nonce.Nonce,
		JTI:        "jti-missing",
		Method:     "POST",
		URL:        resourceURL,
		IssuedAt:   chainNow,
	}
	if _, err := c.Verify(proof); !errors.Is(err, impl.ErrTokenNotFound) {
		t.Fatalf("unknown token error = %v, want ErrTokenNotFound", err)
	}
	info, ok := c.NonceInfo(clientOne)
	if !ok || info.Generation != 1 {
		t.Fatalf("nonce after failed verify = %+v/%v, want untouched generation 1", info, ok)
	}
}

func TestVerifyRejectsRevokedAndExpiredToken(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	if err := c.RevokeToken(token.TokenID); err != nil {
		t.Fatalf("RevokeToken failed: %v", err)
	}
	info, ok := c.TokenInfo(token.TokenID)
	if !ok || !info.Revoked {
		t.Fatalf("revoked token info = %+v/%v, want revoked", info, ok)
	}
	if _, err := c.Verify(makeProof(info, nonce.Nonce, "jti-revoked")); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("revoked token proof error = %v, want ErrTokenRevoked", err)
	}
	if err := c.RevokeToken(token.TokenID); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("second revoke error = %v, want ErrTokenRevoked", err)
	}
	short, err := c.IssueToken(impl.TokenRequest{
		ClientID: clientOne, Thumbprint: thumbOne, Method: "POST", URL: resourceURL, TTL: time.Minute,
	})
	if err != nil {
		t.Fatalf("short token issue failed: %v", err)
	}
	c.SetNow(chainNow.Add(time.Minute))
	if _, err := c.Verify(makeProof(short, nonce.Nonce, "jti-expired")); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("expired token proof error = %v, want ErrTokenExpired", err)
	}
}

func TestVerifyRejectsTokenBindingMismatch(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	mustRegister(t, c, clientTwo, thumbTwo)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)

	otherClient := makeProof(token, nonce.Nonce, "jti-other-client")
	otherClient.ClientID = clientTwo
	if _, err := c.Verify(otherClient); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("other client error = %v, want ErrTokenMismatch", err)
	}
	otherKey := makeProof(token, nonce.Nonce, "jti-other-key")
	otherKey.Thumbprint = thumbTwo
	if _, err := c.Verify(otherKey); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("other key error = %v, want ErrKeyMismatch", err)
	}
	otherMethod := makeProof(token, nonce.Nonce, "jti-other-method")
	otherMethod.Method = "DELETE"
	if _, err := c.Verify(otherMethod); !errors.Is(err, impl.ErrRequestMismatch) {
		t.Fatalf("other method error = %v, want ErrRequestMismatch", err)
	}
	otherURL := makeProof(token, nonce.Nonce, "jti-other-url")
	otherURL.URL = resourceURL + "/extra"
	if _, err := c.Verify(otherURL); !errors.Is(err, impl.ErrRequestMismatch) {
		t.Fatalf("other url error = %v, want ErrRequestMismatch", err)
	}
	info, ok := c.NonceInfo(clientOne)
	if !ok || info.Generation != 1 {
		t.Fatalf("nonce after binding failures = %+v/%v, want untouched", info, ok)
	}
}

func TestVerifyRejectsProofOutsideWindow(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)

	old := makeProof(token, nonce.Nonce, "jti-old")
	old.IssuedAt = chainNow.Add(-time.Minute - time.Nanosecond)
	if _, err := c.Verify(old); !errors.Is(err, impl.ErrProofStale) {
		t.Fatalf("old proof error = %v, want ErrProofStale", err)
	}
	future := makeProof(token, nonce.Nonce, "jti-future")
	future.IssuedAt = chainNow.Add(5*time.Second + time.Nanosecond)
	if _, err := c.Verify(future); !errors.Is(err, impl.ErrProofStale) {
		t.Fatalf("future proof error = %v, want ErrProofStale", err)
	}
	edge := makeProof(token, nonce.Nonce, "jti-edge")
	edge.IssuedAt = chainNow.Add(5 * time.Second)
	if _, err := c.Verify(edge); err != nil {
		t.Fatalf("proof at clock skew edge failed: %v", err)
	}
}

func TestVerifyRejectsReusedNonce(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	mustVerify(t, c, makeProof(token, nonce.Nonce, "jti-1"))
	replay := makeProof(token, nonce.Nonce, "jti-2")
	if _, err := c.Verify(replay); !errors.Is(err, impl.ErrNonceStale) {
		t.Fatalf("reused nonce error = %v, want ErrNonceStale", err)
	}
	info, ok := c.NonceInfo(clientOne)
	if !ok || info.Generation != 2 {
		t.Fatalf("nonce after reuse attempt = %+v/%v, want generation 2", info, ok)
	}
}

func TestVerifyRejectsDuplicateProofIdentifier(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	result := mustVerify(t, c, makeProof(token, nonce.Nonce, "jti-1"))
	duplicate := makeProof(token, result.NextNonce, "jti-1")
	if _, err := c.Verify(duplicate); !errors.Is(err, impl.ErrProofReplay) {
		t.Fatalf("duplicate jti error = %v, want ErrProofReplay", err)
	}
	info, ok := c.NonceInfo(clientOne)
	if !ok || info.Generation != 2 {
		t.Fatalf("nonce after replay rejection = %+v/%v, want generation 2", info, ok)
	}
}

func TestVerifyRejectsWhenReplayBudgetIsFull(t *testing.T) {
	c := impl.NewDpopNonceChain(impl.DpopConfig{
		NonceTTL:         2 * time.Minute,
		ProofMaxAge:      time.Minute,
		ClockSkew:        5 * time.Second,
		MaxReplayEntries: 1,
	})
	c.SetNow(chainNow)
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	result := mustVerify(t, c, makeProof(token, nonce.Nonce, "jti-1"))
	second := makeProof(token, result.NextNonce, "jti-2")
	if _, err := c.Verify(second); !errors.Is(err, impl.ErrReplayBudget) {
		t.Fatalf("full replay budget error = %v, want ErrReplayBudget", err)
	}
	c.SetNow(chainNow.Add(time.Minute + time.Second))
	if got := c.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	second.IssuedAt = chainNow.Add(time.Minute + time.Second)
	if _, err := c.Verify(second); err != nil {
		t.Fatalf("verify after replay sweep failed: %v", err)
	}
}

func TestConcurrentVerifyHasSingleWinner(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	proof := makeProof(token, nonce.Nonce, "jti-race")

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Verify(proof)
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
		case errors.Is(err, impl.ErrNonceStale):
		default:
			t.Fatalf("concurrent verify error = %v, want nil or ErrNonceStale", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted proofs = %d, want exactly 1", accepted)
	}
	stats := c.ReplayStats()
	if stats.ReplayEntries != 1 || stats.AcceptedProofs != 1 {
		t.Fatalf("stats after race = %+v, want one entry and one acceptance", stats)
	}
}

func TestNonceExpiryAndRenewal(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	c.SetNow(chainNow.Add(2 * time.Minute))
	proof := makeProof(token, nonce.Nonce, "jti-late")
	proof.IssuedAt = chainNow.Add(2 * time.Minute)
	if _, err := c.Verify(proof); !errors.Is(err, impl.ErrNonceExpired) {
		t.Fatalf("expired nonce error = %v, want ErrNonceExpired", err)
	}
	if _, ok := c.NonceInfo(clientOne); ok {
		t.Fatal("NonceInfo reported an expired nonce as active")
	}
	renewed := mustNonce(t, c, clientOne)
	if renewed.Generation != 2 {
		t.Fatalf("renewed generation = %d, want 2", renewed.Generation)
	}
	proof = makeProof(token, renewed.Nonce, "jti-fresh")
	proof.IssuedAt = chainNow.Add(2 * time.Minute)
	if _, err := c.Verify(proof); err != nil {
		t.Fatalf("verify with renewed nonce failed: %v", err)
	}
}

func TestSnapshotRestorePreservesNonceAndReplayState(t *testing.T) {
	c := newProofChain()
	mustRegister(t, c, clientOne, thumbOne)
	nonce := mustNonce(t, c, clientOne)
	token := mustToken(t, c, clientOne, thumbOne)
	first := mustVerify(t, c, makeProof(token, nonce.Nonce, "jti-1"))
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProofChain()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.NonceInfo(clientOne)
	if !ok || info.Nonce != first.NextNonce || info.Generation != 2 {
		t.Fatalf("restored nonce = %+v/%v, want %q", info, ok, first.NextNonce)
	}
	if stats := restored.ReplayStats(); stats.ReplayEntries != 1 || stats.AcceptedProofs != 1 {
		t.Fatalf("restored stats = %+v, want one entry and one acceptance", stats)
	}
	second := makeProof(token, first.NextNonce, "jti-2")
	secondResult := mustVerify(t, restored, second)
	replay := makeProof(token, secondResult.NextNonce, "jti-1")
	if _, err := restored.Verify(replay); !errors.Is(err, impl.ErrProofReplay) {
		t.Fatalf("restored replay error = %v, want ErrProofReplay", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if info, ok := restored.NonceInfo(clientOne); !ok || info.Nonce != secondResult.NextNonce {
		t.Fatalf("nonce after bad restore = %+v/%v, want %q", info, ok, secondResult.NextNonce)
	}
}
