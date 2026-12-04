package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading policies and evaluating requests.
var (
	ErrInvalidPolicy  = errors.New("invalid policy")
	ErrPolicyNotFound = errors.New("policy not found")
	ErrPolicyBudget   = errors.New("policy budget exhausted")
	ErrInvalidRequest = errors.New("invalid resource request")
	ErrBadSnapshot    = errors.New("malformed policy snapshot")
)

// Resource categories accepted by the arbiter.
const (
	ResourceScript   = "script"
	ResourceStyle    = "style"
	ResourceImage    = "img"
	ResourceConnect  = "connect"
	ResourceFont     = "font"
	ResourceFrame    = "frame"
	ResourceAncestor = "frame-ancestors"
)

// CspConfig carries the document origin and the policy and violation budgets.
type CspConfig struct {
	DocumentOrigin string
	MaxPolicies    int
	MaxViolations  int
}

// CspPolicy is one content security policy.
type CspPolicy struct {
	Name       string
	ReportOnly bool
	Directives map[string][]string
}

// CspRequest is one resource load to evaluate.
type CspRequest struct {
	ResourceType     string
	URL              string
	Nonce            string
	Integrity        string
	Inline           bool
	TrustedInitiator bool
}

// CspVerdict is the result of evaluating one request.
type CspVerdict struct {
	Allowed    bool
	Directive  string
	Policy     string
	Reason     string
	ReportOnly bool
}

// CspViolation is one recorded policy denial.
type CspViolation struct {
	Policy       string
	ResourceType string
	URL          string
	Directive    string
	Reason       string
}

// CspSourceArbiter owns policies, violation records and evaluation.
type CspSourceArbiter struct {
	cfg CspConfig
	mu  sync.Mutex
}

// NewCspSourceArbiter builds an empty arbiter with the given limits.
func NewCspSourceArbiter(cfg CspConfig) *CspSourceArbiter {
	return &CspSourceArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *CspSourceArbiter) Config() CspConfig {
	return a.cfg
}

// SetPolicy inserts or replaces one policy by name.
func (a *CspSourceArbiter) SetPolicy(policy CspPolicy) error {
	return errNotImplemented
}

// RemovePolicy removes one policy by name.
func (a *CspSourceArbiter) RemovePolicy(name string) error {
	return errNotImplemented
}

// Policies returns the registered policy names in sorted order.
func (a *CspSourceArbiter) Policies() []string {
	return nil
}

// Evaluate decides one resource load against every registered policy.
func (a *CspSourceArbiter) Evaluate(req CspRequest) (CspVerdict, error) {
	return CspVerdict{}, errNotImplemented
}

// EffectiveDirective returns the directive a resource type resolves to in a
// policy, including the default-src fallback.
func (a *CspSourceArbiter) EffectiveDirective(policyName, resourceType string) (string, bool) {
	return "", false
}

// Violations returns a copy of the recorded violations.
func (a *CspSourceArbiter) Violations() []CspViolation {
	return nil
}

// ResetViolations clears the record and returns how many entries were removed.
func (a *CspSourceArbiter) ResetViolations() int {
	return 0
}

// ViolationDrops returns the number of violations dropped after the record
// reached its budget.
func (a *CspSourceArbiter) ViolationDrops() int {
	return 0
}

// Snapshot exports policies, violations and the drop counter.
func (a *CspSourceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CspSourceArbiter) Restore(data []byte) error {
	return errNotImplemented
}
