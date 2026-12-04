package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Policy modes carried by a transport security policy.
const (
	PolicyModeNone    = "none"
	PolicyModeTesting = "testing"
	PolicyModeEnforce = "enforce"
)

// Sentinel errors reported by the policy gate.
var (
	ErrInvalidPolicy = errors.New("invalid policy")
	ErrPolicyLimit   = errors.New("policy limit reached")
	ErrPatternLimit  = errors.New("mx pattern limit reached")
	ErrBadSnapshot   = errors.New("malformed policy snapshot")
)

// GateConfig carries the hard limits of the policy cache.
type GateConfig struct {
	MaxPolicies   int
	MaxAgeCap     time.Duration
	MaxMXPatterns int
}

// PolicyRequest is one policy to install for a recipient domain.
type PolicyRequest struct {
	Domain     string
	Mode       string
	MaxAge     time.Duration
	MXPatterns []string
	PolicyID   string
}

// Policy is the stored transport security policy with absolute expiry.
type Policy struct {
	Domain      string
	Mode        string
	PolicyID    string
	MaxAge      time.Duration
	MXPatterns  []string
	InstalledAt time.Time
	ExpiresAt   time.Time
}

// DeliveryVerdict is the outcome of authorizing one next-hop host.
type DeliveryVerdict struct {
	Allowed        bool
	Mode           string
	MatchedPattern string
	Reason         string
}

// GateStats counts policy and delivery decisions.
type GateStats struct {
	Installed int
	Replaced  int
	Expired   int
	Allowed   int
	Denied    int
}

// MtaStsPolicyGate owns per-domain transport security policies.
type MtaStsPolicyGate struct {
	cfg GateConfig
	now time.Time
	mu  sync.Mutex
}

// NewMtaStsPolicyGate builds an empty gate with the given limits.
func NewMtaStsPolicyGate(cfg GateConfig) *MtaStsPolicyGate {
	return &MtaStsPolicyGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *MtaStsPolicyGate) Config() GateConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (g *MtaStsPolicyGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// InstallPolicy validates and stores one policy for its recipient domain.
func (g *MtaStsPolicyGate) InstallPolicy(req PolicyRequest) (Policy, error) {
	return Policy{}, errNotImplemented
}

// Lookup returns the live policy of one recipient domain.
func (g *MtaStsPolicyGate) Lookup(domain string) (Policy, bool) {
	return Policy{}, false
}

// Authorize decides whether one next-hop host may receive mail for a domain.
func (g *MtaStsPolicyGate) Authorize(domain, mxHost string) DeliveryVerdict {
	return DeliveryVerdict{}
}

// Expire removes every policy whose absolute expiry has been reached.
func (g *MtaStsPolicyGate) Expire() int {
	return 0
}

// RemovePolicy removes the policy of one domain.
func (g *MtaStsPolicyGate) RemovePolicy(domain string) bool {
	return false
}

// PolicyCount returns the number of stored policies.
func (g *MtaStsPolicyGate) PolicyCount() int {
	return 0
}

// Stats returns the counters of the gate.
func (g *MtaStsPolicyGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports every policy with its absolute expiry.
func (g *MtaStsPolicyGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole policy cache from a snapshot.
func (g *MtaStsPolicyGate) Restore(data []byte) error {
	return errNotImplemented
}
