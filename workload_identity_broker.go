package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// clockSkewTolerance is the maximum amount by which an evidence issuance
// timestamp may run ahead of the injected clock.
const clockSkewTolerance = 5 * time.Second

// snapshotFormatVersion identifies the JSON snapshot envelope layout.
const snapshotFormatVersion = 1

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

// policyRecord stores one registered policy and its required selector set.
type policyRecord struct {
	ID       string
	Required []Selector
	MaxTTL   int
}

// sourceRecord stores one registered evidence source and its freshness budget.
type sourceRecord struct {
	ID       string
	MaxAge   int
	Disabled bool
}

// policySnapshot is the serializable form of a policy record.
type policySnapshot struct {
	ID       string     `json:"id"`
	Required []Selector `json:"required"`
	MaxTTL   int        `json:"maxTTLSeconds"`
}

// sourceSnapshot is the serializable form of an evidence source record.
type sourceSnapshot struct {
	ID       string `json:"id"`
	MaxAge   int    `json:"maxAgeSeconds"`
	Disabled bool   `json:"disabled"`
}

// snapshotEnvelope is the complete broker state persisted by Snapshot.
type snapshotEnvelope struct {
	Version        int              `json:"version"`
	ActivePolicyID string           `json:"activePolicyID"`
	Policies       []policySnapshot `json:"policies"`
	Sources        []sourceSnapshot `json:"sources"`
	Credentials    []Credential     `json:"credentials"`
	NextGeneration map[string]int   `json:"nextGeneration"`
	CredentialSeq  int              `json:"credentialSeq"`
}

// WorkloadIdentityBroker owns policies, evidence sources and credentials.
//
// All state transitions happen under a single mutex so that generation
// advancement, supersession and revocation are atomic per workload.
type WorkloadIdentityBroker struct {
	cfg AttestConfig
	now time.Time
	mu  sync.Mutex

	activePolicyID string
	policies       map[string]*policyRecord
	sources        map[string]*sourceRecord
	credentials    map[string]*Credential
	current        map[string]string // workloadID -> credentialID of its latest generation
	nextGeneration map[string]int    // workloadID -> next generation to assign
	credentialSeq  int
}

// NewWorkloadIdentityBroker validates the config and builds an empty broker.
func NewWorkloadIdentityBroker(cfg AttestConfig) (*WorkloadIdentityBroker, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &WorkloadIdentityBroker{
		cfg:            cfg,
		policies:       make(map[string]*policyRecord),
		sources:        make(map[string]*sourceRecord),
		credentials:    make(map[string]*Credential),
		current:        make(map[string]string),
		nextGeneration: make(map[string]int),
	}, nil
}

func validateConfig(cfg AttestConfig) error {
	if strings.TrimSpace(cfg.TrustDomain) == "" {
		return fmt.Errorf("%w: trust domain must not be empty", ErrInvalidConfig)
	}
	if cfg.MaxTTLSeconds <= 0 {
		return fmt.Errorf("%w: max TTL seconds must be positive", ErrInvalidConfig)
	}
	if cfg.MaxSelectors <= 0 {
		return fmt.Errorf("%w: max selectors must be positive", ErrInvalidConfig)
	}
	if cfg.MaxEvidenceAgeSeconds <= 0 {
		return fmt.Errorf("%w: max evidence age seconds must be positive", ErrInvalidConfig)
	}
	if cfg.MaxWorkloads <= 0 {
		return fmt.Errorf("%w: max workloads must be positive", ErrInvalidConfig)
	}
	return nil
}

// Config returns the validated configuration.
func (b *WorkloadIdentityBroker) Config() AttestConfig {
	return b.cfg
}

// SetNow moves the module clock used for evidence and expiry decisions.
func (b *WorkloadIdentityBroker) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// RegisterPolicy stores one required-selector policy.
func (b *WorkloadIdentityBroker) RegisterPolicy(policyID string, required []Selector, maxTTLSeconds int) error {
	if strings.TrimSpace(policyID) == "" {
		return fmt.Errorf("%w: policy id is empty", ErrInvalidRequest)
	}
	if len(required) == 0 {
		return fmt.Errorf("%w: at least one required selector is required", ErrInvalidRequest)
	}
	if len(required) > b.cfg.MaxSelectors {
		return fmt.Errorf("%w: required selector count %d exceeds max %d", ErrInvalidRequest, len(required), b.cfg.MaxSelectors)
	}
	normalized := make([]Selector, 0, len(required))
	keys := make(map[string]struct{}, len(required))
	for _, selector := range required {
		if strings.TrimSpace(selector.Key) == "" {
			return fmt.Errorf("%w: selector key is empty", ErrInvalidRequest)
		}
		if _, duplicate := keys[selector.Key]; duplicate {
			return fmt.Errorf("%w: duplicate selector key %q", ErrInvalidRequest, selector.Key)
		}
		keys[selector.Key] = struct{}{}
		normalized = append(normalized, Selector{Key: selector.Key, Value: selector.Value})
	}
	if maxTTLSeconds <= 0 {
		return fmt.Errorf("%w: policy TTL must be positive", ErrInvalidRequest)
	}
	if maxTTLSeconds > b.cfg.MaxTTLSeconds {
		return fmt.Errorf("%w: policy TTL %d exceeds global max %d", ErrInvalidRequest, maxTTLSeconds, b.cfg.MaxTTLSeconds)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.policies[policyID]; exists {
		return fmt.Errorf("%w: %q", ErrPolicyExists, policyID)
	}
	b.policies[policyID] = &policyRecord{
		ID:       policyID,
		Required: normalized,
		MaxTTL:   maxTTLSeconds,
	}
	return nil
}

// SetActivePolicy switches the policy used for later attestations.
func (b *WorkloadIdentityBroker) SetActivePolicy(policyID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.policies[policyID]; !exists {
		return fmt.Errorf("%w: %q", ErrPolicyNotFound, policyID)
	}
	b.activePolicyID = policyID
	return nil
}

// RegisterEvidenceSource stores one trusted evidence source and its max age.
func (b *WorkloadIdentityBroker) RegisterEvidenceSource(sourceID string, maxAgeSeconds int) error {
	if strings.TrimSpace(sourceID) == "" {
		return fmt.Errorf("%w: evidence source id is empty", ErrInvalidRequest)
	}
	if maxAgeSeconds <= 0 {
		return fmt.Errorf("%w: source max age must be positive", ErrInvalidRequest)
	}
	if maxAgeSeconds > b.cfg.MaxEvidenceAgeSeconds {
		return fmt.Errorf("%w: source max age %d exceeds global max %d", ErrInvalidRequest, maxAgeSeconds, b.cfg.MaxEvidenceAgeSeconds)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.sources[sourceID]; exists {
		return fmt.Errorf("%w: %q", ErrSourceExists, sourceID)
	}
	b.sources[sourceID] = &sourceRecord{ID: sourceID, MaxAge: maxAgeSeconds}
	return nil
}

// DisableEvidenceSource stops later attestations from one source. Disabling an
// already disabled source is a successful no-op.
func (b *WorkloadIdentityBroker) DisableEvidenceSource(sourceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	source, exists := b.sources[sourceID]
	if !exists {
		return fmt.Errorf("%w: %q", ErrSourceNotFound, sourceID)
	}
	source.Disabled = true
	return nil
}

// Attest issues or rotates one workload identity credential.
func (b *WorkloadIdentityBroker) Attest(req AttestRequest) (Credential, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now

	policy, exists := b.policies[b.activePolicyID]
	if b.activePolicyID == "" || !exists {
		return Credential{}, fmt.Errorf("%w: no active policy", ErrNoActivePolicy)
	}
	source, exists := b.sources[req.SourceID]
	if !exists {
		return Credential{}, fmt.Errorf("%w: %q", ErrSourceNotFound, req.SourceID)
	}
	if source.Disabled {
		return Credential{}, fmt.Errorf("%w: %q", ErrSourceDisabled, req.SourceID)
	}
	if strings.TrimSpace(req.WorkloadID) == "" {
		return Credential{}, fmt.Errorf("%w: workload id is empty", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.EvidenceID) == "" {
		return Credential{}, fmt.Errorf("%w: evidence id is empty", ErrInvalidRequest)
	}
	if len(req.Selectors) > b.cfg.MaxSelectors {
		return Credential{}, fmt.Errorf("%w: selector count %d exceeds max %d", ErrInvalidRequest, len(req.Selectors), b.cfg.MaxSelectors)
	}

	evidenceValues := make(map[string]string, len(req.Selectors))
	for _, selector := range req.Selectors {
		if strings.TrimSpace(selector.Key) == "" {
			return Credential{}, fmt.Errorf("%w: selector key is empty", ErrInvalidRequest)
		}
		if _, duplicate := evidenceValues[selector.Key]; duplicate {
			return Credential{}, fmt.Errorf("%w: duplicate selector key %q", ErrInvalidRequest, selector.Key)
		}
		evidenceValues[selector.Key] = selector.Value
	}
	for _, required := range policy.Required {
		value, present := evidenceValues[required.Key]
		if !present || value != required.Value {
			return Credential{}, fmt.Errorf("%w: required selector %q=%q not satisfied", ErrSelectorMismatch, required.Key, required.Value)
		}
	}

	maxEvidenceAge := source.MaxAge
	if b.cfg.MaxEvidenceAgeSeconds < maxEvidenceAge {
		maxEvidenceAge = b.cfg.MaxEvidenceAgeSeconds
	}
	age := now.Sub(req.EvidenceIssuedAt)
	if age < -clockSkewTolerance {
		return Credential{}, fmt.Errorf("%w: evidence issued %.0f second(s) in the future", ErrEvidenceFuture, (-age).Seconds())
	}
	if age > time.Duration(maxEvidenceAge)*time.Second {
		return Credential{}, fmt.Errorf("%w: evidence age %.0f second(s) exceeds allowed %d", ErrEvidenceStale, age.Seconds(), maxEvidenceAge)
	}

	maxTTL := policy.MaxTTL
	if b.cfg.MaxTTLSeconds < maxTTL {
		maxTTL = b.cfg.MaxTTLSeconds
	}
	if req.TTLSeconds < 1 || req.TTLSeconds > maxTTL {
		return Credential{}, fmt.Errorf("%w: ttl %d outside allowed range [1,%d]", ErrTTLExceeded, req.TTLSeconds, maxTTL)
	}

	if _, known := b.nextGeneration[req.WorkloadID]; !known && len(b.nextGeneration) >= b.cfg.MaxWorkloads {
		return Credential{}, fmt.Errorf("%w: max %d workloads", ErrWorkloadLimit, b.cfg.MaxWorkloads)
	}

	generation := b.nextGeneration[req.WorkloadID]
	if generation == 0 {
		generation = 1
	}
	b.nextGeneration[req.WorkloadID] = generation + 1

	// Rotation is atomic with generation assignment: the previous current
	// generation of this workload is superseded before the new record is
	// published. Revoked predecessors stay revoked and are not re-marked.
	if previousID, hasCurrent := b.current[req.WorkloadID]; hasCurrent {
		if previous := b.credentials[previousID]; previous != nil && !previous.Revoked && !previous.Superseded {
			previous.Superseded = true
		}
	}

	b.credentialSeq++
	credentialID := fmt.Sprintf("cred-%d", b.credentialSeq)
	record := Credential{
		CredentialID: credentialID,
		WorkloadID:   req.WorkloadID,
		Identity:     "spiffe://" + b.cfg.TrustDomain + "/" + req.WorkloadID,
		Selectors:    cloneSelectors(req.Selectors),
		Generation:   generation,
		IssuedAt:     now,
		ExpiresAt:    now.Add(time.Duration(req.TTLSeconds) * time.Second),
	}
	b.credentials[credentialID] = &record
	b.current[req.WorkloadID] = credentialID

	return cloneCredential(record), nil
}

// Verify checks one presented credential against the registry.
//
// The check order is fixed: existence, binding, revocation, supersession,
// expiry.
func (b *WorkloadIdentityBroker) Verify(presented PresentedCredential) (Credential, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	stored, exists := b.credentials[presented.CredentialID]
	if !exists {
		return Credential{}, fmt.Errorf("%w: %q", ErrCredentialNotFound, presented.CredentialID)
	}
	if stored.WorkloadID != presented.WorkloadID || stored.Identity != presented.Identity {
		return Credential{}, ErrCredentialBinding
	}
	if stored.Revoked {
		return Credential{}, fmt.Errorf("%w: %q", ErrCredentialRevoked, stored.CredentialID)
	}
	if stored.Superseded {
		return Credential{}, fmt.Errorf("%w: %q", ErrCredentialSuperseded, stored.CredentialID)
	}
	if !b.now.Before(stored.ExpiresAt) {
		return Credential{}, fmt.Errorf("%w: %q expired at %s", ErrCredentialExpired, stored.CredentialID, stored.ExpiresAt.Format(time.RFC3339))
	}
	return cloneCredential(*stored), nil
}

// Revoke marks one credential permanently revoked. Revocation is terminal
// and never touches other generations of the same workload.
func (b *WorkloadIdentityBroker) Revoke(credentialID string, reason string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	stored, exists := b.credentials[credentialID]
	if !exists {
		return fmt.Errorf("%w: %q", ErrCredentialNotFound, credentialID)
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("%w: revoke reason is empty", ErrInvalidRequest)
	}
	if stored.Revoked {
		return fmt.Errorf("%w: %q", ErrAlreadyRevoked, credentialID)
	}
	stored.Revoked = true
	stored.RevokeReason = reason
	stored.RevokedAt = b.now
	return nil
}

// RevokeByWorkload revokes only the current active credential of a workload.
// Superseded generations and already revoked records are not counted.
func (b *WorkloadIdentityBroker) RevokeByWorkload(workloadID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	credentialID, exists := b.current[workloadID]
	if !exists {
		return 0
	}
	stored := b.credentials[credentialID]
	if stored == nil || stored.Revoked || stored.Superseded {
		return 0
	}
	stored.Revoked = true
	stored.RevokeReason = "revoked by workload"
	stored.RevokedAt = b.now
	return 1
}

// Lookup returns one credential record by identifier as a defensive copy.
func (b *WorkloadIdentityBroker) Lookup(credentialID string) (Credential, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stored, exists := b.credentials[credentialID]
	if !exists {
		return Credential{}, false
	}
	return cloneCredential(*stored), true
}

// ActiveCount returns the number of credentials in the active lifecycle state
// (neither revoked nor superseded). Each workload has at most one such record.
func (b *WorkloadIdentityBroker) ActiveCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	count := 0
	for _, credential := range b.credentials {
		if !credential.Revoked && !credential.Superseded {
			count++
		}
	}
	return count
}

// Snapshot exports policies, the active policy, evidence sources, credential
// records and per-workload generation counters as JSON.
func (b *WorkloadIdentityBroker) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := snapshotEnvelope{
		Version:        snapshotFormatVersion,
		ActivePolicyID: b.activePolicyID,
		NextGeneration: make(map[string]int, len(b.nextGeneration)),
		CredentialSeq:  b.credentialSeq,
	}
	for workloadID, nextGeneration := range b.nextGeneration {
		snapshot.NextGeneration[workloadID] = nextGeneration
	}

	policyIDs := make([]string, 0, len(b.policies))
	for policyID := range b.policies {
		policyIDs = append(policyIDs, policyID)
	}
	sort.Strings(policyIDs)
	for _, policyID := range policyIDs {
		policy := b.policies[policyID]
		snapshot.Policies = append(snapshot.Policies, policySnapshot{
			ID:       policy.ID,
			Required: cloneSelectors(policy.Required),
			MaxTTL:   policy.MaxTTL,
		})
	}

	sourceIDs := make([]string, 0, len(b.sources))
	for sourceID := range b.sources {
		sourceIDs = append(sourceIDs, sourceID)
	}
	sort.Strings(sourceIDs)
	for _, sourceID := range sourceIDs {
		source := b.sources[sourceID]
		snapshot.Sources = append(snapshot.Sources, sourceSnapshot{
			ID:       source.ID,
			MaxAge:   source.MaxAge,
			Disabled: source.Disabled,
		})
	}

	credentialIDs := make([]string, 0, len(b.credentials))
	for credentialID := range b.credentials {
		credentialIDs = append(credentialIDs, credentialID)
	}
	sort.Strings(credentialIDs)
	for _, credentialID := range credentialIDs {
		snapshot.Credentials = append(snapshot.Credentials, cloneCredential(*b.credentials[credentialID]))
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole broker state from a snapshot. Any malformed or
// inconsistent payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (b *WorkloadIdentityBroker) Restore(data []byte) error {
	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotFormatVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}

	policies := make(map[string]*policyRecord, len(snapshot.Policies))
	for _, entry := range snapshot.Policies {
		if strings.TrimSpace(entry.ID) == "" {
			return fmt.Errorf("%w: policy with empty id", ErrBadSnapshot)
		}
		if _, duplicate := policies[entry.ID]; duplicate {
			return fmt.Errorf("%w: duplicate policy %q", ErrBadSnapshot, entry.ID)
		}
		if len(entry.Required) == 0 {
			return fmt.Errorf("%w: policy %q has no required selectors", ErrBadSnapshot, entry.ID)
		}
		keys := make(map[string]struct{}, len(entry.Required))
		required := make([]Selector, 0, len(entry.Required))
		for _, selector := range entry.Required {
			if strings.TrimSpace(selector.Key) == "" {
				return fmt.Errorf("%w: policy %q has empty selector key", ErrBadSnapshot, entry.ID)
			}
			if _, duplicate := keys[selector.Key]; duplicate {
				return fmt.Errorf("%w: policy %q has duplicate selector key %q", ErrBadSnapshot, entry.ID, selector.Key)
			}
			keys[selector.Key] = struct{}{}
			required = append(required, Selector{Key: selector.Key, Value: selector.Value})
		}
		if entry.MaxTTL <= 0 || entry.MaxTTL > b.cfg.MaxTTLSeconds {
			return fmt.Errorf("%w: policy %q has invalid TTL %d", ErrBadSnapshot, entry.ID, entry.MaxTTL)
		}
		policies[entry.ID] = &policyRecord{ID: entry.ID, Required: required, MaxTTL: entry.MaxTTL}
	}
	if snapshot.ActivePolicyID != "" {
		if _, exists := policies[snapshot.ActivePolicyID]; !exists {
			return fmt.Errorf("%w: active policy %q is missing", ErrBadSnapshot, snapshot.ActivePolicyID)
		}
	}

	sources := make(map[string]*sourceRecord, len(snapshot.Sources))
	for _, entry := range snapshot.Sources {
		if strings.TrimSpace(entry.ID) == "" {
			return fmt.Errorf("%w: source with empty id", ErrBadSnapshot)
		}
		if _, duplicate := sources[entry.ID]; duplicate {
			return fmt.Errorf("%w: duplicate source %q", ErrBadSnapshot, entry.ID)
		}
		if entry.MaxAge <= 0 || entry.MaxAge > b.cfg.MaxEvidenceAgeSeconds {
			return fmt.Errorf("%w: source %q has invalid max age %d", ErrBadSnapshot, entry.ID, entry.MaxAge)
		}
		sources[entry.ID] = &sourceRecord{ID: entry.ID, MaxAge: entry.MaxAge, Disabled: entry.Disabled}
	}

	credentials := make(map[string]*Credential, len(snapshot.Credentials))
	for index := range snapshot.Credentials {
		credential := cloneCredential(snapshot.Credentials[index])
		if credential.CredentialID == "" {
			return fmt.Errorf("%w: credential with empty id", ErrBadSnapshot)
		}
		if _, duplicate := credentials[credential.CredentialID]; duplicate {
			return fmt.Errorf("%w: duplicate credential id %q", ErrBadSnapshot, credential.CredentialID)
		}
		credentials[credential.CredentialID] = &credential
	}

	nextGeneration := make(map[string]int, len(snapshot.NextGeneration))
	for workloadID, next := range snapshot.NextGeneration {
		if strings.TrimSpace(workloadID) == "" || next < 1 {
			return fmt.Errorf("%w: invalid generation counter for %q", ErrBadSnapshot, workloadID)
		}
		nextGeneration[workloadID] = next
	}

	current := make(map[string]string)
	for credentialID, credential := range credentials {
		latestID, exists := current[credential.WorkloadID]
		if !exists || credential.Generation > credentials[latestID].Generation {
			current[credential.WorkloadID] = credentialID
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.activePolicyID = snapshot.ActivePolicyID
	b.policies = policies
	b.sources = sources
	b.credentials = credentials
	b.current = current
	b.nextGeneration = nextGeneration
	b.credentialSeq = snapshot.CredentialSeq
	return nil
}

func cloneSelectors(selectors []Selector) []Selector {
	cloned := make([]Selector, len(selectors))
	copy(cloned, selectors)
	return cloned
}

func cloneCredential(credential Credential) Credential {
	credential.Selectors = cloneSelectors(credential.Selectors)
	return credential
}
