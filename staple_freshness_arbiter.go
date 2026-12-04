package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the staple arbiter.
var (
	ErrInvalidConfig = errors.New("invalid arbiter config")
	ErrInvalidStaple = errors.New("invalid staple")
	ErrInvalidChain  = errors.New("invalid certificate chain")
	ErrStapleLimit   = errors.New("staple limit reached for certificate")
	ErrChainTooLong  = errors.New("certificate chain too long")
	ErrTickOrder     = errors.New("tick order violation")
	ErrBadSnapshot   = errors.New("malformed staple snapshot")
)

// Staple status values.
const (
	StapleGood    = "good"
	StapleRevoked = "revoked"
	StapleUnknown = "unknown"
)

// Staple verdict reasons.
const (
	ReasonOK            = "ok"
	ReasonStapleMissing = "staple-missing"
	ReasonRevoked       = "revoked"
	ReasonUnknown       = "unknown"
)

// Config carries the hard limits and clock policy.
type Config struct {
	MaxStaplesPerCert int
	MaxChainLength    int
	ClockSkewTicks    uint64
	RequireStaple     bool
}

// Staple is one submitted certificate status statement.
type Staple struct {
	CertFingerprint     string
	Serial              string
	Status              string
	ThisUpdate          uint64
	NextUpdate          uint64
	ResponderID         string
	ResponderAuthorized bool
}

// StapleView is the stored form of a staple.
type StapleView struct {
	CertFingerprint     string
	Serial              string
	Status              string
	ThisUpdate          uint64
	NextUpdate          uint64
	ResponderID         string
	ResponderAuthorized bool
}

// ChainCert is one certificate to evaluate.
type ChainCert struct {
	Fingerprint string
	Serial      string
	MustStaple  bool
}

// ChainRequest is one certificate chain presented by a peer.
type ChainRequest struct {
	Leaf                   ChainCert
	Intermediates          []ChainCert
	TrustAnchorFingerprint string
}

// ChainVerdict is the policy verdict of one chain.
type ChainVerdict struct {
	Allowed bool
	Reason  string
	Used    []StapleView
}

// ArbiterStats summarizes the staple table.
type ArbiterStats struct {
	Staples int
	Certs   int
	Tick    uint64
}

// StapleFreshnessArbiter evaluates certificate staples per chain.
type StapleFreshnessArbiter struct {
	mu  sync.Mutex
	cfg Config
}

// NewStapleFreshnessArbiter creates an empty arbiter.
func NewStapleFreshnessArbiter(cfg Config) *StapleFreshnessArbiter {
	return &StapleFreshnessArbiter{cfg: cfg}
}

// Config returns the configured limits.
func (a *StapleFreshnessArbiter) Config() Config {
	return a.cfg
}

// SetTick advances the logical tick.
func (a *StapleFreshnessArbiter) SetTick(tick uint64) error {
	return errNotImplemented
}

// CurrentTick returns the logical tick.
func (a *StapleFreshnessArbiter) CurrentTick() uint64 {
	return 0
}

// SubmitStaple stores or replaces one staple.
func (a *StapleFreshnessArbiter) SubmitStaple(st Staple) (StapleView, error) {
	return StapleView{}, errNotImplemented
}

// EvaluateChain evaluates one certificate chain against stored staples.
func (a *StapleFreshnessArbiter) EvaluateChain(req ChainRequest) (ChainVerdict, error) {
	return ChainVerdict{}, errNotImplemented
}

// Staples returns the stored staples of one certificate instance.
func (a *StapleFreshnessArbiter) Staples(certFingerprint, serial string) ([]StapleView, bool) {
	return nil, false
}

// PurgeExpired removes staples whose freshness window has ended.
func (a *StapleFreshnessArbiter) PurgeExpired() int {
	return 0
}

// Stats returns staple counters.
func (a *StapleFreshnessArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot serializes the whole staple table.
func (a *StapleFreshnessArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole staple table from a snapshot.
func (a *StapleFreshnessArbiter) Restore(data []byte) error {
	return errNotImplemented
}
