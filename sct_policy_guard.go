package task

import (
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the certificate timestamp guard.
var (
	ErrInvalidConfig    = errors.New("invalid sct policy config")
	ErrInvalidLog       = errors.New("invalid certificate log")
	ErrInvalidCert      = errors.New("invalid certificate id")
	ErrInvalidSignature = errors.New("invalid sct signature")
	ErrInvalidTimestamp = errors.New("invalid sct timestamp")
	ErrInvalidTick      = errors.New("invalid revocation tick")
	ErrInvalidRequest   = errors.New("invalid evaluation request")
	ErrLogExists        = errors.New("certificate log already registered")
	ErrLogNotFound      = errors.New("certificate log not found")
	ErrLogRevoked       = errors.New("certificate log already revoked")
	ErrLogLimit         = errors.New("certificate log limit reached")
	ErrUnknownLog       = errors.New("unknown certificate log")
	ErrDuplicateSct     = errors.New("duplicate sct for log")
	ErrSctLimit         = errors.New("sct limit reached for certificate")
	ErrCertNotFound     = errors.New("certificate has no timestamps")
	ErrBadSnapshot      = errors.New("malformed sct snapshot")
)

// Verdict reasons.
const (
	ReasonFutureTimestamp       = "future_timestamp"
	ReasonAfterExpiry           = "after_expiry"
	ReasonRevokedLog            = "revoked_log"
	ReasonInsufficientScts      = "insufficient_scts"
	ReasonInsufficientOperators = "insufficient_operators"
)

// SctConfig carries the policy thresholds and the registry limits.
type SctConfig struct {
	MinScts        int
	MinOperators   int
	MaxLogs        int
	MaxSctsPerCert int
}

// CertificateLog is one trusted log identity.
type CertificateLog struct {
	LogID         string
	Operator      string
	RevokedAtTick int64
}

// SignedCertificateTimestamp is one timestamp submitted for a certificate.
type SignedCertificateTimestamp struct {
	LogID     string
	Timestamp int64
	Signature string
}

// SctVerdict is the policy conclusion for one certificate.
type SctVerdict struct {
	CertificateID string
	Valid         bool
	ValidSctCount int
	OperatorCount int
	Reasons       []string
}

// SctPolicyGuard owns the log registry and the submitted timestamps.
type SctPolicyGuard struct {
	cfg SctConfig
}

// NewSctPolicyGuard builds an empty guard.
func NewSctPolicyGuard(cfg SctConfig) *SctPolicyGuard {
	return &SctPolicyGuard{cfg: cfg}
}

// Config returns the policy configuration.
func (g *SctPolicyGuard) Config() SctConfig {
	return SctConfig{}
}

// RegisterLog adds one trusted log identity.
func (g *SctPolicyGuard) RegisterLog(logID, operator string) (CertificateLog, error) {
	return CertificateLog{}, errNotImplemented
}

// RevokeLog marks one log as untrusted from the given tick.
func (g *SctPolicyGuard) RevokeLog(logID string, tick int64) (CertificateLog, error) {
	return CertificateLog{}, errNotImplemented
}

// LogOf returns one registered log.
func (g *SctPolicyGuard) LogOf(logID string) (CertificateLog, bool) {
	return CertificateLog{}, false
}

// Submit attaches one signed timestamp to a certificate.
func (g *SctPolicyGuard) Submit(certID string, sct SignedCertificateTimestamp) error {
	return errNotImplemented
}

// Count returns how many timestamps are stored for one certificate.
func (g *SctPolicyGuard) Count(certID string) int {
	return 0
}

// Evaluate applies the policy to one certificate at a logical moment.
func (g *SctPolicyGuard) Evaluate(certID string, nowTick, certNotAfterTick int64) (SctVerdict, error) {
	return SctVerdict{}, errNotImplemented
}

// LogCount returns the number of registered logs.
func (g *SctPolicyGuard) LogCount() int {
	return 0
}

// RevokedLogCount returns how many logs are revoked.
func (g *SctPolicyGuard) RevokedLogCount() int {
	return 0
}

// CertCount returns how many certificates have timestamps.
func (g *SctPolicyGuard) CertCount() int {
	return 0
}

// Snapshot exports the log registry and all submitted timestamps.
func (g *SctPolicyGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the log registry and certificate timestamps from a snapshot.
func (g *SctPolicyGuard) Restore(data []byte) error {
	return errNotImplemented
}
