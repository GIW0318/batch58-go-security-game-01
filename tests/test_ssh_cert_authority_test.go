package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-03"
)

var authorityNow = time.Date(2026, 7, 8, 9, 30, 0, 0, time.UTC)

func newAuthority() *impl.SshCertAuthority {
	a := impl.NewSshCertAuthority(impl.CertAuthorityConfig{
		RolePrincipals: map[string][]string{
			"ops": {"alice", "bob"},
			"dba": {"carol"},
		},
		AllowedOptions:    []string{"force-command", "source-address"},
		AllowedExtensions: []string{"permit-agent-forwarding", "permit-port-forwarding"},
		MaxTTL:            time.Hour,
		MaxCertificates:   5,
		MaxSerial:         100,
	})
	a.SetNow(authorityNow)
	return a
}

func certRequest(requestID, role, principal, keyID string) impl.CertRequest {
	return impl.CertRequest{
		RequestID: requestID,
		Role:      role,
		Principal: principal,
		KeyID:     keyID,
		TTL:       30 * time.Minute,
	}
}

func issueCert(t *testing.T, a *impl.SshCertAuthority, req impl.CertRequest) impl.Certificate {
	t.Helper()
	cert, err := a.Issue(req)
	if err != nil {
		t.Fatalf("Issue(%q) failed: %v", req.RequestID, err)
	}
	return cert
}

func TestIssueRejectsBlankFields(t *testing.T) {
	a := newAuthority()
	cases := []impl.CertRequest{
		{RequestID: "", Role: "ops", Principal: "alice", KeyID: "key-1", TTL: time.Minute},
		{RequestID: "req-1", Role: "", Principal: "alice", KeyID: "key-1", TTL: time.Minute},
		{RequestID: "req-1", Role: "ops", Principal: "", KeyID: "key-1", TTL: time.Minute},
		{RequestID: "req-1", Role: "ops", Principal: "alice", KeyID: "", TTL: time.Minute},
	}
	for i, req := range cases {
		if _, err := a.Issue(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if got := a.IssuedCount(); got != 0 {
		t.Fatalf("issued count after invalid requests = %d, want 0", got)
	}
}

func TestIssueRejectsUnknownRole(t *testing.T) {
	a := newAuthority()
	if err := a.RegisterRole(" ", []string{"alice"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank role registration error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Issue(certRequest("req-unknown", "release", "alice", "key-1")); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("unknown role error = %v, want ErrUnknownRole", err)
	}
}

func TestIssueRejectsPrincipalNotAllowed(t *testing.T) {
	a := newAuthority()
	if _, err := a.Issue(certRequest("req-1", "ops", "carol", "key-1")); !errors.Is(err, impl.ErrPrincipalNotAllowed) {
		t.Fatalf("principal mismatch error = %v, want ErrPrincipalNotAllowed", err)
	}
	if err := a.RegisterRole("ops", []string{"alice"}); err != nil {
		t.Fatalf("RegisterRole failed: %v", err)
	}
	if _, err := a.Issue(certRequest("req-2", "ops", "bob", "key-1")); !errors.Is(err, impl.ErrPrincipalNotAllowed) {
		t.Fatalf("removed principal error = %v, want ErrPrincipalNotAllowed", err)
	}
}

func TestIssueRejectsInvalidTTL(t *testing.T) {
	a := newAuthority()
	zero := certRequest("req-zero", "ops", "alice", "key-1")
	zero.TTL = 0
	if _, err := a.Issue(zero); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
	long := certRequest("req-long", "ops", "alice", "key-1")
	long.TTL = time.Hour + time.Second
	if _, err := a.Issue(long); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("over max ttl error = %v, want ErrInvalidTTL", err)
	}
}

func TestIssueReturnsBoundCertificate(t *testing.T) {
	a := newAuthority()
	req := certRequest("req-bound", "ops", "alice", "key-1")
	req.CriticalOptions = map[string]string{"force-command": "uptime"}
	req.Extensions = []string{"permit-agent-forwarding"}
	cert := issueCert(t, a, req)
	if cert.Serial != 1 {
		t.Fatalf("serial = %d, want 1", cert.Serial)
	}
	if cert.RequestID != "req-bound" || cert.Role != "ops" || cert.Principal != "alice" || cert.KeyID != "key-1" {
		t.Fatalf("certificate binding = %+v, want request fields preserved", cert)
	}
	if cert.Status != impl.CertIssued {
		t.Fatalf("status = %q, want issued", cert.Status)
	}
	if !cert.IssuedAt.Equal(authorityNow) || !cert.ExpiresAt.Equal(authorityNow.Add(30*time.Minute)) {
		t.Fatalf("validity = %v..%v, want issued now and 30 minutes", cert.IssuedAt, cert.ExpiresAt)
	}
	if cert.CriticalOptions["force-command"] != "uptime" {
		t.Fatalf("critical options = %+v, want force-command preserved", cert.CriticalOptions)
	}
	if len(cert.Extensions) != 1 || cert.Extensions[0] != "permit-agent-forwarding" {
		t.Fatalf("extensions = %+v, want permit-agent-forwarding", cert.Extensions)
	}
}

func TestIssueSerialMonotonic(t *testing.T) {
	a := newAuthority()
	for i, requestID := range []string{"req-1", "req-2", "req-3"} {
		cert := issueCert(t, a, certRequest(requestID, "ops", "alice", "key-1"))
		if cert.Serial != uint64(i+1) {
			t.Fatalf("%s serial = %d, want %d", requestID, cert.Serial, i+1)
		}
	}
	if got := a.IssuedCount(); got != 3 {
		t.Fatalf("issued count = %d, want 3", got)
	}
}

func TestIssueRejectsDuplicateRequestID(t *testing.T) {
	a := newAuthority()
	first := issueCert(t, a, certRequest("req-dup", "ops", "alice", "key-1"))
	second, err := a.Issue(certRequest("req-dup", "ops", "alice", "key-2"))
	if !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate request error = %v, want ErrDuplicateRequest", err)
	}
	if second.Serial != first.Serial {
		t.Fatalf("duplicate certificate serial = %d, want original %d", second.Serial, first.Serial)
	}
	if got := a.IssuedCount(); got != 1 {
		t.Fatalf("issued count after duplicate = %d, want 1", got)
	}
}

func TestIssueEnforcesCertificateLimit(t *testing.T) {
	base := newAuthority().Config()
	base.MaxCertificates = 2
	a := impl.NewSshCertAuthority(base)
	a.SetNow(authorityNow)
	issueCert(t, a, certRequest("req-1", "ops", "alice", "key-1"))
	issueCert(t, a, certRequest("req-2", "ops", "bob", "key-2"))
	if _, err := a.Issue(certRequest("req-3", "dba", "carol", "key-3")); !errors.Is(err, impl.ErrCertificateLimit) {
		t.Fatalf("over limit error = %v, want ErrCertificateLimit", err)
	}
	if err := a.Revoke(1, "key rotation"); err != nil {
		t.Fatalf("Revoke(1) failed: %v", err)
	}
	cert := issueCert(t, a, certRequest("req-3", "dba", "carol", "key-3"))
	if cert.Serial != 3 {
		t.Fatalf("serial after revocation = %d, want 3", cert.Serial)
	}
	if got := a.ActiveCount(); got != 2 {
		t.Fatalf("active count = %d, want 2", got)
	}
}

func TestIssueRejectsUnsupportedOptionAndExtension(t *testing.T) {
	a := newAuthority()
	badOption := certRequest("req-opt", "ops", "alice", "key-1")
	badOption.CriticalOptions = map[string]string{"permit-pty": "yes"}
	if _, err := a.Issue(badOption); !errors.Is(err, impl.ErrUnsupportedOption) {
		t.Fatalf("unsupported option error = %v, want ErrUnsupportedOption", err)
	}
	badExtension := certRequest("req-ext", "ops", "alice", "key-1")
	badExtension.Extensions = []string{"permit-X11-forwarding"}
	if _, err := a.Issue(badExtension); !errors.Is(err, impl.ErrUnsupportedExtension) {
		t.Fatalf("unsupported extension error = %v, want ErrUnsupportedExtension", err)
	}
	good := certRequest("req-good", "ops", "alice", "key-1")
	good.CriticalOptions = map[string]string{"source-address": "10.0.0.0/8"}
	good.Extensions = []string{"permit-port-forwarding"}
	cert := issueCert(t, a, good)
	if cert.CriticalOptions["source-address"] != "10.0.0.0/8" {
		t.Fatalf("source-address = %q, want preserved", cert.CriticalOptions["source-address"])
	}
}

func TestVerifyAcceptsIssuedAndRejectsTampered(t *testing.T) {
	a := newAuthority()
	cert := issueCert(t, a, certRequest("req-verify", "ops", "alice", "key-1"))
	if err := a.Verify(cert); err != nil {
		t.Fatalf("Verify issued certificate failed: %v", err)
	}
	tampered := cert
	tampered.Principal = "bob"
	if err := a.Verify(tampered); !errors.Is(err, impl.ErrCertificateMismatch) {
		t.Fatalf("tampered principal error = %v, want ErrCertificateMismatch", err)
	}
	missing := cert
	missing.Serial = 999
	if err := a.Verify(missing); !errors.Is(err, impl.ErrCertNotFound) {
		t.Fatalf("unknown serial error = %v, want ErrCertNotFound", err)
	}
}

func TestVerifyRejectsRevokedAndBadRevokeInput(t *testing.T) {
	a := newAuthority()
	cert := issueCert(t, a, certRequest("req-revoke", "ops", "alice", "key-1"))
	if err := a.Revoke(cert.Serial, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank revoke reason error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Revoke(cert.Serial, "laptop lost"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := a.Verify(cert); !errors.Is(err, impl.ErrCertRevoked) {
		t.Fatalf("verify revoked error = %v, want ErrCertRevoked", err)
	}
	if err := a.Revoke(cert.Serial, "again"); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrAlreadyRevoked", err)
	}
	record, ok := a.Lookup(cert.Serial)
	if !ok || record.Status != impl.CertRevoked || record.RevokeReason != "laptop lost" {
		t.Fatalf("revoked record = %+v, %v; want revoked with reason", record, ok)
	}
}

func TestVerifyRejectsExpired(t *testing.T) {
	a := newAuthority()
	cert := issueCert(t, a, certRequest("req-expire", "ops", "alice", "key-1"))
	a.SetNow(authorityNow.Add(30 * time.Minute))
	if err := a.Verify(cert); !errors.Is(err, impl.ErrCertExpired) {
		t.Fatalf("verify at expiry error = %v, want ErrCertExpired", err)
	}
	if got := a.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	stats := a.Stats()
	if stats.Expired != 1 || stats.Active != 0 {
		t.Fatalf("stats after expiry = %+v, want 1 expired and 0 active", stats)
	}
	if err := a.Verify(cert); !errors.Is(err, impl.ErrCertExpired) {
		t.Fatalf("verify swept certificate error = %v, want ErrCertExpired", err)
	}
}

func TestConcurrentIssueSingleSerial(t *testing.T) {
	a := newAuthority()
	const workers = 24
	certs := make([]impl.Certificate, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			certs[idx], errs[idx] = a.Issue(certRequest("req-race", "ops", "alice", "key-race"))
		}(i)
	}
	wg.Wait()
	accepted := 0
	for i := 0; i < workers; i++ {
		switch {
		case errs[i] == nil:
			accepted++
		case errors.Is(errs[i], impl.ErrDuplicateRequest):
		default:
			t.Fatalf("worker %d error = %v, want nil or ErrDuplicateRequest", i, errs[i])
		}
		if certs[i].Serial != 1 {
			t.Fatalf("worker %d serial = %d, want 1", i, certs[i].Serial)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted issues = %d, want exactly 1", accepted)
	}
	if got := a.IssuedCount(); got != 1 {
		t.Fatalf("issued count after race = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesSerialAndRevocations(t *testing.T) {
	a := newAuthority()
	first := issueCert(t, a, certRequest("req-1", "ops", "alice", "key-1"))
	second := issueCert(t, a, certRequest("req-2", "dba", "carol", "key-2"))
	if err := a.Revoke(first.Serial, "lost"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuthority()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(authorityNow)
	if err := restored.Verify(first); !errors.Is(err, impl.ErrCertRevoked) {
		t.Fatalf("restored revoked verify error = %v, want ErrCertRevoked", err)
	}
	if err := restored.Verify(second); err != nil {
		t.Fatalf("restored valid verify failed: %v", err)
	}
	next := issueCert(t, restored, certRequest("req-3", "ops", "bob", "key-3"))
	if next.Serial != 3 {
		t.Fatalf("serial after restore = %d, want 3", next.Serial)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newAuthority()
	cert := issueCert(t, a, certRequest("req-keep", "ops", "alice", "key-1"))
	if err := a.Restore([]byte("invalid")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := a.Lookup(cert.Serial); !ok {
		t.Fatal("record missing after bad restore, want preserved")
	}
	next := issueCert(t, a, certRequest("req-next", "ops", "alice", "key-2"))
	if next.Serial != 2 {
		t.Fatalf("serial after bad restore = %d, want 2", next.Serial)
	}
}
