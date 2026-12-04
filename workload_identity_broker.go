package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the workload identity broker.
var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrInvalidRequest       = errors.New("invalid request")
	ErrPolicyExists         = errors.New("policy already registered")
	ErrPolicyNotFound       = errors.New("policy not found")
	ErrNoActivePolicy       = errors.New("no active policy")
	ErrSourceExists         = errors.New("evidence source already registered")
	ErrSourceNotFound       = errors.New("evidence source not found")
	ErrSourceDisabled       = errors.New("evidence source disabled")
	ErrSelectorMismatch     = errors.New("required selector mismatch")
	ErrEvidenceStale        = errors.New("evidence too old")
	ErrEvidenceFuture       = errors.New("evidence issued in the future")
	ErrTTLExceeded          = errors.New("ttl exceeds limit")
	ErrWorkloadLimit        = errors.New("workload limit reached")
	ErrCredentialNotFound   = errors.New("credential not found")
	ErrCredentialBinding    = errors.New("credential binding mismatch")
	ErrCredentialRevoked    = errors.New("credential revoked")
	ErrCredentialSuperseded = errors.New("credential superseded")
	ErrCredentialExpired    = errors.New("credential expired")
	ErrAlreadyRevoked       = errors.New("credential already revoked")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// AttestConfig carries the trust domain and hard limits.
type AttestConfig struct {
	TrustDomain           string
	MaxTTLSeconds         int
	MaxSelectors          int
	MaxEvidenceAgeSeconds int
	MaxWorkloads          int
}

// Selector is one attestation key/value pair.
type Selector struct {
	Key   string
	Value string
}

// AttestRequest is one workload evidence submission.
type AttestRequest struct {
	WorkloadID       string
	SourceID         string
	EvidenceID       string
	EvidenceIssuedAt time.Time
	Selectors        []Selector
	TTLSeconds       int
}

// PresentedCredential is one credential presented for verification.
type PresentedCredential struct {
	CredentialID string
	WorkloadID   string
	Identity     string
}

// Credential is one issued workload identity credential.
type Credential struct {
	CredentialID string
	WorkloadID   string
	Identity     string
	Selectors    []Selector
	Generation   int
	IssuedAt     time.Time
	ExpiresAt    time.Time
	Revoked      bool
	RevokeReason string
	RevokedAt    time.Time
	Superseded   bool
}

// WorkloadIdentityBroker owns policies, evidence sources and credentials.
type WorkloadIdentityBroker struct {
	cfg AttestConfig
	now time.Time
	mu  sync.Mutex
}

// NewWorkloadIdentityBroker validates the config and builds an empty broker.
func NewWorkloadIdentityBroker(cfg AttestConfig) (*WorkloadIdentityBroker, error) {
	return nil, errNotImplemented
}

// Config returns the validated configuration.
func (b *WorkloadIdentityBroker) Config() AttestConfig {
	return b.cfg
}

// SetNow moves the module clock used for evidence and expiry decisions.
func (b *WorkloadIdentityBroker) SetNow(now time.Time) {
	b.now = now
}

// RegisterPolicy stores one required-selector policy.
func (b *WorkloadIdentityBroker) RegisterPolicy(policyID string, required []Selector, maxTTLSeconds int) error {
	return errNotImplemented
}

// SetActivePolicy switches the policy used for later attestations.
func (b *WorkloadIdentityBroker) SetActivePolicy(policyID string) error {
	return errNotImplemented
}

// RegisterEvidenceSource stores one trusted evidence source and its max age.
func (b *WorkloadIdentityBroker) RegisterEvidenceSource(sourceID string, maxAgeSeconds int) error {
	return errNotImplemented
}

// DisableEvidenceSource stops later attestations from one source.
func (b *WorkloadIdentityBroker) DisableEvidenceSource(sourceID string) error {
	return errNotImplemented
}

// Attest issues or rotates one workload identity credential.
func (b *WorkloadIdentityBroker) Attest(req AttestRequest) (Credential, error) {
	return Credential{}, errNotImplemented
}

// Verify checks one presented credential against the registry.
func (b *WorkloadIdentityBroker) Verify(presented PresentedCredential) (Credential, error) {
	return Credential{}, errNotImplemented
}

// Revoke marks one credential permanently revoked.
func (b *WorkloadIdentityBroker) Revoke(credentialID string, reason string) error {
	return errNotImplemented
}

// RevokeByWorkload revokes the active credential of one workload.
func (b *WorkloadIdentityBroker) RevokeByWorkload(workloadID string) int {
	return 0
}

// Lookup returns one credential record by identifier.
func (b *WorkloadIdentityBroker) Lookup(credentialID string) (Credential, bool) {
	return Credential{}, false
}

// ActiveCount returns the number of active credentials.
func (b *WorkloadIdentityBroker) ActiveCount() int {
	return 0
}

// Snapshot exports policies, sources, credentials and generation counters.
func (b *WorkloadIdentityBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole broker state from a snapshot.
func (b *WorkloadIdentityBroker) Restore(data []byte) error {
	return errNotImplemented
}
