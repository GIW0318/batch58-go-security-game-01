package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-02"
)

var attestNow = time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)

func brokerConfig() impl.AttestConfig {
	return impl.AttestConfig{
		TrustDomain:           "example.org",
		MaxTTLSeconds:         3600,
		MaxSelectors:          4,
		MaxEvidenceAgeSeconds: 300,
		MaxWorkloads:          8,
	}
}

func newBroker(t *testing.T) *impl.WorkloadIdentityBroker {
	t.Helper()
	broker, err := impl.NewWorkloadIdentityBroker(brokerConfig())
	if err != nil {
		t.Fatalf("NewWorkloadIdentityBroker failed: %v", err)
	}
	if broker == nil {
		t.Fatal("NewWorkloadIdentityBroker returned nil broker")
	}
	broker.SetNow(attestNow)
	return broker
}

func setupBroker(t *testing.T) *impl.WorkloadIdentityBroker {
	t.Helper()
	broker := newBroker(t)
	if err := broker.RegisterPolicy("prod", []impl.Selector{{Key: "ns", Value: "prod"}, {Key: "sa", Value: "api"}}, 300); err != nil {
		t.Fatalf("RegisterPolicy failed: %v", err)
	}
	if err := broker.SetActivePolicy("prod"); err != nil {
		t.Fatalf("SetActivePolicy failed: %v", err)
	}
	if err := broker.RegisterEvidenceSource("node", 120); err != nil {
		t.Fatalf("RegisterEvidenceSource failed: %v", err)
	}
	return broker
}

func attestRequest(evidenceID, workloadID string) impl.AttestRequest {
	return impl.AttestRequest{
		WorkloadID:       workloadID,
		SourceID:         "node",
		EvidenceID:       "ev-" + evidenceID,
		EvidenceIssuedAt: attestNow.Add(-30 * time.Second),
		Selectors: []impl.Selector{
			{Key: "ns", Value: "prod"},
			{Key: "sa", Value: "api"},
			{Key: "image", Value: "sha256:abc"},
		},
		TTLSeconds: 300,
	}
}

func presented(cert impl.Credential) impl.PresentedCredential {
	return impl.PresentedCredential{
		CredentialID: cert.CredentialID,
		WorkloadID:   cert.WorkloadID,
		Identity:     cert.Identity,
	}
}

func mustAttest(t *testing.T, broker *impl.WorkloadIdentityBroker, req impl.AttestRequest) impl.Credential {
	t.Helper()
	cert, err := broker.Attest(req)
	if err != nil {
		t.Fatalf("Attest(%q) failed: %v", req.EvidenceID, err)
	}
	return cert
}

func TestConfigValidation(t *testing.T) {
	broker := newBroker(t)
	cfg := broker.Config()
	if cfg.TrustDomain != "example.org" || cfg.MaxTTLSeconds != 3600 || cfg.MaxSelectors != 4 || cfg.MaxEvidenceAgeSeconds != 300 || cfg.MaxWorkloads != 8 {
		t.Fatalf("config = %+v, want example.org/3600/4/300/8", cfg)
	}
	invalid := []impl.AttestConfig{
		{TrustDomain: "", MaxTTLSeconds: 3600, MaxSelectors: 4, MaxEvidenceAgeSeconds: 300, MaxWorkloads: 8},
		{TrustDomain: "example.org", MaxTTLSeconds: 0, MaxSelectors: 4, MaxEvidenceAgeSeconds: 300, MaxWorkloads: 8},
		{TrustDomain: "example.org", MaxTTLSeconds: 3600, MaxSelectors: 0, MaxEvidenceAgeSeconds: 300, MaxWorkloads: 8},
		{TrustDomain: "example.org", MaxTTLSeconds: 3600, MaxSelectors: 4, MaxEvidenceAgeSeconds: 0, MaxWorkloads: 8},
		{TrustDomain: "example.org", MaxTTLSeconds: 3600, MaxSelectors: 4, MaxEvidenceAgeSeconds: 300, MaxWorkloads: 0},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewWorkloadIdentityBroker(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("invalid config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestPolicyRegistration(t *testing.T) {
	broker := newBroker(t)
	if err := broker.RegisterPolicy("", []impl.Selector{{Key: "ns", Value: "prod"}}, 300); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank policy error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterPolicy("prod", nil, 300); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty selectors error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterPolicy("prod", []impl.Selector{{Key: "ns", Value: "a"}, {Key: "ns", Value: "b"}}, 300); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate selector error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterPolicy("prod", []impl.Selector{{Key: "ns", Value: "prod"}}, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero policy ttl error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterPolicy("prod", []impl.Selector{{Key: "ns", Value: "prod"}}, 3601); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over global ttl error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterPolicy("prod", []impl.Selector{{Key: "ns", Value: "prod"}}, 300); err != nil {
		t.Fatalf("valid policy failed: %v", err)
	}
	if err := broker.RegisterPolicy("prod", []impl.Selector{{Key: "ns", Value: "prod"}}, 300); !errors.Is(err, impl.ErrPolicyExists) {
		t.Fatalf("duplicate policy error = %v, want ErrPolicyExists", err)
	}
	if err := broker.SetActivePolicy("ghost"); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("unknown active policy error = %v, want ErrPolicyNotFound", err)
	}
	if err := broker.SetActivePolicy("prod"); err != nil {
		t.Fatalf("SetActivePolicy(prod) failed: %v", err)
	}
}

func TestEvidenceSourceRegistration(t *testing.T) {
	broker := newBroker(t)
	if err := broker.RegisterEvidenceSource("", 120); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank source error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterEvidenceSource("node", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero age error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterEvidenceSource("node", 301); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over global age error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.RegisterEvidenceSource("node", 120); err != nil {
		t.Fatalf("valid source failed: %v", err)
	}
	if err := broker.RegisterEvidenceSource("node", 120); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
	if err := broker.DisableEvidenceSource("ghost"); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown source error = %v, want ErrSourceNotFound", err)
	}
	if err := broker.DisableEvidenceSource("node"); err != nil {
		t.Fatalf("DisableEvidenceSource failed: %v", err)
	}
	if err := broker.DisableEvidenceSource("node"); err != nil {
		t.Fatalf("second DisableEvidenceSource failed: %v", err)
	}
}

func TestAttestWithoutActivePolicy(t *testing.T) {
	broker := newBroker(t)
	if err := broker.RegisterEvidenceSource("node", 120); err != nil {
		t.Fatalf("RegisterEvidenceSource failed: %v", err)
	}
	if _, err := broker.Attest(attestRequest("e1", "wl/app")); !errors.Is(err, impl.ErrNoActivePolicy) {
		t.Fatalf("no active policy error = %v, want ErrNoActivePolicy", err)
	}
}

func TestAttestValidation(t *testing.T) {
	broker := setupBroker(t)
	unknownSource := attestRequest("e1", "wl/app")
	unknownSource.SourceID = "ghost"
	if _, err := broker.Attest(unknownSource); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown source error = %v, want ErrSourceNotFound", err)
	}
	blankWorkload := attestRequest("e1", " ")
	if _, err := broker.Attest(blankWorkload); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank workload error = %v, want ErrInvalidRequest", err)
	}
	blankEvidence := attestRequest("e1", "wl/app")
	blankEvidence.EvidenceID = ""
	if _, err := broker.Attest(blankEvidence); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank evidence error = %v, want ErrInvalidRequest", err)
	}
	tooMany := attestRequest("e1", "wl/app")
	tooMany.Selectors = []impl.Selector{
		{Key: "ns", Value: "prod"},
		{Key: "sa", Value: "api"},
		{Key: "image", Value: "sha256:abc"},
		{Key: "zone", Value: "a"},
		{Key: "rack", Value: "b"},
	}
	if _, err := broker.Attest(tooMany); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("too many selectors error = %v, want ErrInvalidRequest", err)
	}
	wrongValue := attestRequest("e1", "wl/app")
	wrongValue.Selectors[0].Value = "dev"
	if _, err := broker.Attest(wrongValue); !errors.Is(err, impl.ErrSelectorMismatch) {
		t.Fatalf("wrong selector error = %v, want ErrSelectorMismatch", err)
	}
	missing := attestRequest("e1", "wl/app")
	missing.Selectors = []impl.Selector{{Key: "ns", Value: "prod"}, {Key: "image", Value: "sha256:abc"}}
	if _, err := broker.Attest(missing); !errors.Is(err, impl.ErrSelectorMismatch) {
		t.Fatalf("missing selector error = %v, want ErrSelectorMismatch", err)
	}
	overTTL := attestRequest("e1", "wl/app")
	overTTL.TTLSeconds = 301
	if _, err := broker.Attest(overTTL); !errors.Is(err, impl.ErrTTLExceeded) {
		t.Fatalf("over ttl error = %v, want ErrTTLExceeded", err)
	}
	if _, err := broker.Attest(attestRequest("e1", "wl/app")); err != nil {
		t.Fatalf("valid attestation failed: %v", err)
	}
}

func TestAttestSuccess(t *testing.T) {
	broker := setupBroker(t)
	cert := mustAttest(t, broker, attestRequest("e1", "wl/app"))
	if cert.CredentialID == "" || cert.WorkloadID != "wl/app" {
		t.Fatalf("credential = %+v, want populated wl/app", cert)
	}
	if cert.Identity != "spiffe://example.org/wl/app" {
		t.Fatalf("identity = %q, want spiffe://example.org/wl/app", cert.Identity)
	}
	if cert.Generation != 1 || len(cert.Selectors) != 3 {
		t.Fatalf("generation/selectors = %d/%d, want 1/3", cert.Generation, len(cert.Selectors))
	}
	if !cert.IssuedAt.Equal(attestNow) || !cert.ExpiresAt.Equal(attestNow.Add(300*time.Second)) {
		t.Fatalf("credential times = %v/%v, want now and now+300s", cert.IssuedAt, cert.ExpiresAt)
	}
	if cert.Revoked || cert.Superseded {
		t.Fatalf("fresh credential = %+v, want active", cert)
	}
	stored, ok := broker.Lookup(cert.CredentialID)
	if !ok || stored.Generation != 1 {
		t.Fatalf("Lookup = %+v, %v; want generation 1", stored, ok)
	}
	if got := broker.ActiveCount(); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
}

func TestReattestSupersedesOldCredential(t *testing.T) {
	broker := setupBroker(t)
	first := mustAttest(t, broker, attestRequest("e1", "wl/app"))
	second := mustAttest(t, broker, attestRequest("e2", "wl/app"))
	if second.Generation != 2 {
		t.Fatalf("second generation = %d, want 2", second.Generation)
	}
	if _, err := broker.Verify(presented(first)); !errors.Is(err, impl.ErrCredentialSuperseded) {
		t.Fatalf("old credential verify error = %v, want ErrCredentialSuperseded", err)
	}
	if _, err := broker.Verify(presented(second)); err != nil {
		t.Fatalf("new credential verify failed: %v", err)
	}
	old, _ := broker.Lookup(first.CredentialID)
	if !old.Superseded {
		t.Fatalf("old credential = %+v, want superseded", old)
	}
	if got := broker.ActiveCount(); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
}

func TestEvidenceFreshness(t *testing.T) {
	broker := setupBroker(t)
	stale := attestRequest("e1", "wl/app")
	stale.EvidenceIssuedAt = attestNow.Add(-121 * time.Second)
	if _, err := broker.Attest(stale); !errors.Is(err, impl.ErrEvidenceStale) {
		t.Fatalf("stale evidence error = %v, want ErrEvidenceStale", err)
	}
	future := attestRequest("e2", "wl/app")
	future.EvidenceIssuedAt = attestNow.Add(5 * time.Minute)
	if _, err := broker.Attest(future); !errors.Is(err, impl.ErrEvidenceFuture) {
		t.Fatalf("future evidence error = %v, want ErrEvidenceFuture", err)
	}
	fresh := attestRequest("e3", "wl/app")
	fresh.EvidenceIssuedAt = attestNow.Add(-120 * time.Second)
	if _, err := broker.Attest(fresh); err != nil {
		t.Fatalf("boundary-fresh evidence failed: %v", err)
	}
}

func TestTTLCappedByPolicy(t *testing.T) {
	broker := setupBroker(t)
	atCap := attestRequest("e1", "wl/app")
	if _, err := broker.Attest(atCap); err != nil {
		t.Fatalf("ttl at policy cap failed: %v", err)
	}
	over := attestRequest("e2", "wl/app")
	over.TTLSeconds = 301
	if _, err := broker.Attest(over); !errors.Is(err, impl.ErrTTLExceeded) {
		t.Fatalf("ttl over policy error = %v, want ErrTTLExceeded", err)
	}
}

func TestRevoke(t *testing.T) {
	broker := setupBroker(t)
	cert := mustAttest(t, broker, attestRequest("e1", "wl/app"))
	if err := broker.Revoke("ghost", "x"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrCredentialNotFound", err)
	}
	if err := broker.Revoke(cert.CredentialID, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reason error = %v, want ErrInvalidRequest", err)
	}
	if err := broker.Revoke(cert.CredentialID, "key leaked"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	stored, ok := broker.Lookup(cert.CredentialID)
	if !ok || !stored.Revoked || stored.RevokeReason != "key leaked" {
		t.Fatalf("revoked record = %+v, %v; want revoked with reason", stored, ok)
	}
	if _, err := broker.Verify(presented(cert)); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("verify revoked error = %v, want ErrCredentialRevoked", err)
	}
	if err := broker.Revoke(cert.CredentialID, "again"); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrAlreadyRevoked", err)
	}
	if got := broker.RevokeByWorkload("wl/app"); got != 0 {
		t.Fatalf("RevokeByWorkload after revoke = %d, want 0", got)
	}
}

func TestRevokeByWorkload(t *testing.T) {
	broker := setupBroker(t)
	first := mustAttest(t, broker, attestRequest("e1", "wl/a"))
	second := mustAttest(t, broker, attestRequest("e2", "wl/b"))
	if got := broker.RevokeByWorkload("wl/a"); got != 1 {
		t.Fatalf("RevokeByWorkload(wl/a) = %d, want 1", got)
	}
	if _, err := broker.Verify(presented(first)); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoked workload verify error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := broker.Verify(presented(second)); err != nil {
		t.Fatalf("other workload verify failed: %v", err)
	}
	if got := broker.RevokeByWorkload("wl/a"); got != 0 {
		t.Fatalf("second RevokeByWorkload(wl/a) = %d, want 0", got)
	}
	if got := broker.RevokeByWorkload("wl/ghost"); got != 0 {
		t.Fatalf("unknown workload revoke = %d, want 0", got)
	}
}

func TestVerifyBinding(t *testing.T) {
	broker := setupBroker(t)
	cert := mustAttest(t, broker, attestRequest("e1", "wl/app"))
	wrongWorkload := presented(cert)
	wrongWorkload.WorkloadID = "wl/other"
	if _, err := broker.Verify(wrongWorkload); !errors.Is(err, impl.ErrCredentialBinding) {
		t.Fatalf("wrong workload error = %v, want ErrCredentialBinding", err)
	}
	wrongIdentity := presented(cert)
	wrongIdentity.Identity = "spiffe://example.org/wl/other"
	if _, err := broker.Verify(wrongIdentity); !errors.Is(err, impl.ErrCredentialBinding) {
		t.Fatalf("wrong identity error = %v, want ErrCredentialBinding", err)
	}
	unknown := presented(cert)
	unknown.CredentialID = "cred-ghost"
	if _, err := broker.Verify(unknown); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestVerifyExpired(t *testing.T) {
	broker := setupBroker(t)
	cert := mustAttest(t, broker, attestRequest("e1", "wl/app"))
	broker.SetNow(attestNow.Add(300*time.Second - time.Nanosecond))
	if _, err := broker.Verify(presented(cert)); err != nil {
		t.Fatalf("verify before expiry failed: %v", err)
	}
	broker.SetNow(attestNow.Add(300 * time.Second))
	if _, err := broker.Verify(presented(cert)); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("verify at expiry error = %v, want ErrCredentialExpired", err)
	}
}

func TestConcurrentAttestGenerations(t *testing.T) {
	broker := setupBroker(t)
	const workers = 20
	var wg sync.WaitGroup
	results := make(chan impl.Credential, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			cert, err := broker.Attest(attestRequest(fmt.Sprintf("e%d", index), "wl/app"))
			if err != nil {
				errs <- err
				return
			}
			results <- cert
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent attest error = %v, want nil", err)
	}
	seen := make(map[int]bool)
	var newest impl.Credential
	for cert := range results {
		if seen[cert.Generation] {
			t.Fatalf("duplicate generation %d", cert.Generation)
		}
		seen[cert.Generation] = true
		if cert.Generation == workers {
			newest = cert
		}
	}
	for generation := 1; generation <= workers; generation++ {
		if !seen[generation] {
			t.Fatalf("missing generation %d", generation)
		}
	}
	if newest.CredentialID == "" {
		t.Fatal("newest credential not found")
	}
	if _, err := broker.Verify(presented(newest)); err != nil {
		t.Fatalf("newest credential verify failed: %v", err)
	}
	if got := broker.ActiveCount(); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	broker := setupBroker(t)
	first := mustAttest(t, broker, attestRequest("e1", "wl/app"))
	second := mustAttest(t, broker, attestRequest("e2", "wl/app"))
	if err := broker.Revoke(second.CredentialID, "rotated out"); err != nil {
		t.Fatalf("Revoke(second) failed: %v", err)
	}
	data, err := broker.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBroker(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.Verify(presented(first)); !errors.Is(err, impl.ErrCredentialSuperseded) {
		t.Fatalf("restored superseded error = %v, want ErrCredentialSuperseded", err)
	}
	if _, err := restored.Verify(presented(second)); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("restored revoked error = %v, want ErrCredentialRevoked", err)
	}
	third := mustAttest(t, restored, attestRequest("e3", "wl/app"))
	if third.Generation != 3 {
		t.Fatalf("restored next generation = %d, want 3", third.Generation)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Verify(presented(third)); err != nil {
		t.Fatalf("verify after bad restore failed: %v", err)
	}
}
