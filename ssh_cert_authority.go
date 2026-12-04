package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	snapshotKind    = "gsb/batch58-go-safety-auth-03/ssh-cert-authority"
	snapshotVersion = 1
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

// snapshotEnvelope is the serializable full state of the authority.
type snapshotEnvelope struct {
	Kind         string              `json:"kind"`
	Version      int                 `json:"version"`
	NextSerial   uint64              `json:"next_serial"`
	Roles        map[string][]string `json:"roles"`
	Certificates []Certificate       `json:"certificates"`
}

// SshCertAuthority owns role authorization, serial allocation and revocation.
type SshCertAuthority struct {
	mu         sync.Mutex
	cfg        CertAuthorityConfig
	now        time.Time
	roles      map[string][]string
	records    map[uint64]*Certificate
	requestIDs map[string]uint64
	nextSerial uint64
}

// NewSshCertAuthority builds an empty authority with the given policy.
func NewSshCertAuthority(cfg CertAuthorityConfig) *SshCertAuthority {
	a := &SshCertAuthority{
		cfg:        cfg,
		roles:      make(map[string][]string, len(cfg.RolePrincipals)),
		records:    make(map[uint64]*Certificate),
		requestIDs: make(map[string]uint64),
		nextSerial: 1,
	}
	for role, principals := range cfg.RolePrincipals {
		a.roles[role] = append([]string(nil), principals...)
	}
	return a
}

// Config returns the policy the authority was built with.
func (a *SshCertAuthority) Config() CertAuthorityConfig {
	return a.cfg
}

// SetNow moves the module clock used for issuance and expiry decisions.
func (a *SshCertAuthority) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// RegisterRole replaces the principal list allowed for one role.
func (a *SshCertAuthority) RegisterRole(role string, principals []string) error {
	if isBlank(role) {
		return ErrInvalidRequest
	}
	allowed := append([]string(nil), principals...)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.roles[role] = allowed
	return nil
}

// Issue validates one request and returns the issued certificate.
func (a *SshCertAuthority) Issue(req CertRequest) (Certificate, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(req.RequestID) || isBlank(req.Role) || isBlank(req.Principal) || isBlank(req.KeyID) {
		return Certificate{}, ErrInvalidRequest
	}
	if _, registered := a.roles[req.Role]; !registered {
		return Certificate{}, ErrUnknownRole
	}
	if !containsPrincipal(a.roles[req.Role], req.Principal) {
		return Certificate{}, ErrPrincipalNotAllowed
	}
	if req.TTL <= 0 || req.TTL > a.cfg.MaxTTL {
		return Certificate{}, ErrInvalidTTL
	}
	for key, value := range req.CriticalOptions {
		if !containsString(a.cfg.AllowedOptions, key) || isBlank(value) {
			return Certificate{}, ErrUnsupportedOption
		}
	}
	for _, name := range req.Extensions {
		if !containsString(a.cfg.AllowedExtensions, name) {
			return Certificate{}, ErrUnsupportedExtension
		}
	}

	// The request ID is the idempotency key. A replay returns the original
	// certificate and never allocates a new serial or record.
	if serial, duplicated := a.requestIDs[req.RequestID]; duplicated {
		return cloneCertificate(a.records[serial]), ErrDuplicateRequest
	}

	now := a.currentTimeLocked()
	if a.activeCountLocked(now) >= a.cfg.MaxCertificates {
		return Certificate{}, ErrCertificateLimit
	}

	serial := a.nextSerial
	if serial > a.cfg.MaxSerial {
		return Certificate{}, ErrSerialExhausted
	}

	cert := Certificate{
		Serial:          serial,
		RequestID:       req.RequestID,
		Role:            req.Role,
		Principal:       req.Principal,
		KeyID:           req.KeyID,
		IssuedAt:        now,
		ExpiresAt:       now.Add(req.TTL),
		CriticalOptions: copyStringMap(req.CriticalOptions),
		Extensions:      copyStringSlice(req.Extensions),
		Status:          CertIssued,
	}
	a.records[serial] = &cert
	a.requestIDs[req.RequestID] = serial
	a.nextSerial = serial + 1

	return cloneCertificate(&cert), nil
}

// Verify checks one certificate against its record, current role policy and lifetime.
func (a *SshCertAuthority) Verify(cert Certificate) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, found := a.records[cert.Serial]
	if !found {
		return ErrCertNotFound
	}
	if record.RequestID != cert.RequestID ||
		record.Role != cert.Role ||
		record.Principal != cert.Principal ||
		record.KeyID != cert.KeyID {
		return ErrCertificateMismatch
	}
	if record.Status == CertRevoked {
		return ErrCertRevoked
	}
	now := a.currentTimeLocked()
	if record.Status == CertExpired || !now.Before(record.ExpiresAt) {
		return ErrCertExpired
	}
	if !containsPrincipal(a.roles[record.Role], record.Principal) {
		return ErrPrincipalNotAllowed
	}
	return nil
}

// Revoke marks one issued certificate as revoked.
func (a *SshCertAuthority) Revoke(serial uint64, reason string) error {
	if isBlank(reason) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	record, found := a.records[serial]
	if !found {
		return ErrCertNotFound
	}
	if record.Status == CertRevoked {
		return ErrAlreadyRevoked
	}
	now := a.currentTimeLocked()
	if record.Status == CertExpired || !now.Before(record.ExpiresAt) {
		return ErrCertExpired
	}

	record.Status = CertRevoked
	record.RevokedAt = now
	record.RevokeReason = reason
	return nil
}

// Lookup returns a copy of the record for one serial number.
func (a *SshCertAuthority) Lookup(serial uint64) (Certificate, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, found := a.records[serial]
	if !found {
		return Certificate{}, false
	}
	return cloneCertificate(record), true
}

// IssuedCount returns the total number of certificate records.
func (a *SshCertAuthority) IssuedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.records)
}

// ActiveCount returns the number of records that are neither revoked nor expired.
func (a *SshCertAuthority) ActiveCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeCountLocked(a.currentTimeLocked())
}

// SweepExpired marks issued certificates whose lifetime has ended.
func (a *SshCertAuthority) SweepExpired() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.currentTimeLocked()
	swept := 0
	for _, record := range a.records {
		if record.Status != CertIssued {
			continue
		}
		if !now.Before(record.ExpiresAt) {
			record.Status = CertExpired
			swept++
		}
	}
	return swept
}

// Stats returns the summary of the authority.
func (a *SshCertAuthority) Stats() AuthorityStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := AuthorityStats{
		Issued:     len(a.records),
		NextSerial: a.nextSerial,
	}
	now := a.currentTimeLocked()
	for _, record := range a.records {
		switch {
		case record.Status == CertRevoked:
			stats.Revoked++
		case record.Status == CertExpired || !now.Before(record.ExpiresAt):
			stats.Expired++
		default:
			stats.Active++
		}
	}
	return stats
}

// Snapshot exports records, role policy and the next serial number.
func (a *SshCertAuthority) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	envelope := snapshotEnvelope{
		Kind:         snapshotKind,
		Version:      snapshotVersion,
		NextSerial:   a.nextSerial,
		Roles:        make(map[string][]string, len(a.roles)),
		Certificates: make([]Certificate, 0, len(a.records)),
	}
	for role, principals := range a.roles {
		envelope.Roles[role] = append([]string(nil), principals...)
	}
	serials := make([]uint64, 0, len(a.records))
	for serial := range a.records {
		serials = append(serials, serial)
	}
	sort.Slice(serials, func(i, j int) bool { return serials[i] < serials[j] })
	for _, serial := range serials {
		envelope.Certificates = append(envelope.Certificates, cloneCertificate(a.records[serial]))
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole authority state from a snapshot.
func (a *SshCertAuthority) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Kind != snapshotKind || envelope.Version != snapshotVersion || envelope.NextSerial == 0 {
		return ErrBadSnapshot
	}

	records := make(map[uint64]*Certificate, len(envelope.Certificates))
	requestIDs := make(map[string]uint64, len(envelope.Certificates))
	var maxSerial uint64
	for i := range envelope.Certificates {
		cert := envelope.Certificates[i]
		if cert.Serial == 0 || isBlank(cert.RequestID) {
			return ErrBadSnapshot
		}
		if _, exists := records[cert.Serial]; exists {
			return ErrBadSnapshot
		}
		if _, exists := requestIDs[cert.RequestID]; exists {
			return ErrBadSnapshot
		}
		if cert.Status != CertIssued && cert.Status != CertRevoked && cert.Status != CertExpired {
			return ErrBadSnapshot
		}
		certCopy := cert
		records[cert.Serial] = &certCopy
		requestIDs[cert.RequestID] = cert.Serial
		if cert.Serial > maxSerial {
			maxSerial = cert.Serial
		}
	}
	if len(envelope.Certificates) > 0 && envelope.NextSerial <= maxSerial {
		return ErrBadSnapshot
	}

	roles := make(map[string][]string, len(envelope.Roles))
	for role, principals := range envelope.Roles {
		if isBlank(role) {
			return ErrBadSnapshot
		}
		roles[role] = append([]string(nil), principals...)
	}

	a.roles = roles
	a.records = records
	a.requestIDs = requestIDs
	a.nextSerial = envelope.NextSerial
	return nil
}

// currentTimeLocked returns the module clock, falling back to the wall clock
// when no fixed clock has been installed. The caller must hold a.mu.
func (a *SshCertAuthority) currentTimeLocked() time.Time {
	if a.now.IsZero() {
		return time.Now()
	}
	return a.now
}

func (a *SshCertAuthority) activeCountLocked(now time.Time) int {
	active := 0
	for _, record := range a.records {
		if record.Status != CertRevoked && now.Before(record.ExpiresAt) {
			active++
		}
	}
	return active
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func containsPrincipal(principals []string, target string) bool {
	return containsString(principals, target)
}

func copyStringMap(input map[string]string) map[string]string {
	if input == nil {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func copyStringSlice(input []string) []string {
	if input == nil {
		return nil
	}
	return append([]string(nil), input...)
}

func cloneCertificate(record *Certificate) Certificate {
	if record == nil {
		return Certificate{}
	}
	clone := *record
	clone.CriticalOptions = copyStringMap(record.CriticalOptions)
	clone.Extensions = copyStringSlice(record.Extensions)
	return clone
}
