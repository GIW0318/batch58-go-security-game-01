package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the certificate authority.
var (
	ErrInvalidRequest       = errors.New("invalid certificate request")
	ErrUnknownRole          = errors.New("unknown role")
	ErrPrincipalNotAllowed  = errors.New("principal not allowed for role")
	ErrInvalidTTL           = errors.New("invalid certificate lifetime")
	ErrDuplicateRequest     = errors.New("request already issued")
	ErrCertificateLimit     = errors.New("active certificate limit reached")
	ErrUnsupportedOption    = errors.New("unsupported critical option")
	ErrUnsupportedExtension = errors.New("unsupported extension")
	ErrCertNotFound         = errors.New("certificate not found")
	ErrCertificateMismatch  = errors.New("certificate does not match record")
	ErrCertRevoked          = errors.New("certificate revoked")
	ErrAlreadyRevoked       = errors.New("certificate already revoked")
	ErrCertExpired          = errors.New("certificate expired")
	ErrSerialExhausted      = errors.New("serial space exhausted")
	ErrBadSnapshot          = errors.New("malformed authority snapshot")
)

// Certificate status values.
const (
	CertIssued  = "issued"
	CertRevoked = "revoked"
	CertExpired = "expired"
)

// CertAuthorityConfig carries the role matrix and the issuance limits.
type CertAuthorityConfig struct {
	RolePrincipals    map[string][]string
	AllowedOptions    []string
	AllowedExtensions []string
	MaxTTL            time.Duration
	MaxCertificates   int
	MaxSerial         uint64
}

// CertRequest is one short-lived certificate request.
type CertRequest struct {
	RequestID       string
	Role            string
	Principal       string
	KeyID           string
	TTL             time.Duration
	CriticalOptions map[string]string
	Extensions      []string
}

// Certificate is one issued certificate record.
type Certificate struct {
	Serial          uint64
	RequestID       string
	Role            string
	Principal       string
	KeyID           string
	IssuedAt        time.Time
	ExpiresAt       time.Time
	CriticalOptions map[string]string
	Extensions      []string
	Status          string
	RevokedAt       time.Time
	RevokeReason    string
}

// AuthorityStats is a read-only summary of the authority.
type AuthorityStats struct {
	Issued     int
	Revoked    int
	Expired    int
	Active     int
	NextSerial uint64
}

// SshCertAuthority owns role authorization, serial allocation and revocation.
type SshCertAuthority struct {
	cfg CertAuthorityConfig
	now time.Time
}

// NewSshCertAuthority builds an empty authority with the given policy.
func NewSshCertAuthority(cfg CertAuthorityConfig) *SshCertAuthority {
	return &SshCertAuthority{cfg: cfg}
}

// Config returns the policy the authority was built with.
func (a *SshCertAuthority) Config() CertAuthorityConfig {
	return a.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (a *SshCertAuthority) SetNow(now time.Time) {
	a.now = now
}

// RegisterRole replaces the principal list allowed for one role.
func (a *SshCertAuthority) RegisterRole(role string, principals []string) error {
	return errNotImplemented
}

// Issue validates one request and returns the issued certificate.
func (a *SshCertAuthority) Issue(req CertRequest) (Certificate, error) {
	return Certificate{}, errNotImplemented
}

// Verify checks one certificate against its record, role policy and expiry.
func (a *SshCertAuthority) Verify(cert Certificate) error {
	return errNotImplemented
}

// Revoke marks one issued certificate as revoked.
func (a *SshCertAuthority) Revoke(serial uint64, reason string) error {
	return errNotImplemented
}

// Lookup returns the record of one serial number.
func (a *SshCertAuthority) Lookup(serial uint64) (Certificate, bool) {
	return Certificate{}, false
}

// IssuedCount returns the total number of certificate records.
func (a *SshCertAuthority) IssuedCount() int {
	return 0
}

// ActiveCount returns the number of issued and unexpired certificates.
func (a *SshCertAuthority) ActiveCount() int {
	return 0
}

// SweepExpired marks issued certificates whose lifetime has ended.
func (a *SshCertAuthority) SweepExpired() int {
	return 0
}

// Stats returns the summary of the authority.
func (a *SshCertAuthority) Stats() AuthorityStats {
	return AuthorityStats{}
}

// Snapshot exports records, role policy and the next serial number.
func (a *SshCertAuthority) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole authority state from a snapshot.
func (a *SshCertAuthority) Restore(data []byte) error {
	return errNotImplemented
}
