package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Policy modes carried by a transport security policy.
const (
	PolicyModeNone    = "none"
	PolicyModeTesting = "testing"
	PolicyModeEnforce = "enforce"
)

// Verdict reason labels returned by Authorize.
const (
	ReasonNoPolicy         = "no-policy"
	ReasonTestingUnmatched = "testing-unmatched"
	ReasonMXNotCovered     = "mx-not-covered"
	ReasonInvalidMX        = "invalid-mx"
	ReasonPolicyNone       = "none-policy"
	ReasonMatch            = "matched"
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

const (
	snapshotFormat  = "gsb/batch58-go-safety-net-05/mta-sts-policy-gate"
	snapshotVersion = 1
)

// snapshotEnvelope is the whole-cache representation used by Snapshot/Restore.
type snapshotEnvelope struct {
	Format   string    `json:"format"`
	Version  int       `json:"version"`
	Policies []Policy  `json:"policies"`
	Stats    GateStats `json:"stats"`
}

// MtaStsPolicyGate owns per-domain transport security policies.
type MtaStsPolicyGate struct {
	cfg      GateConfig
	now      time.Time
	mu       sync.Mutex
	policies map[string]*Policy
	stats    GateStats
}

// NewMtaStsPolicyGate builds an empty gate with the given limits.
func NewMtaStsPolicyGate(cfg GateConfig) *MtaStsPolicyGate {
	return &MtaStsPolicyGate{
		cfg:      cfg,
		policies: make(map[string]*Policy),
	}
}

// Config returns the limits the gate was built with.
func (g *MtaStsPolicyGate) Config() GateConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry decisions. All time reads
// go through this clock; the process wall clock is never consulted.
func (g *MtaStsPolicyGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// normalizeName lower-cases a domain/host and removes its trailing dot.
func normalizeName(value string) string {
	return strings.TrimRight(strings.ToLower(value), ".")
}

func containsWhitespace(value string) bool {
	return strings.IndexFunc(value, unicode.IsSpace) >= 0
}

func hasEmptyLabel(name string) bool {
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			return true
		}
	}
	return false
}

// normalizeDomain validates and canonicalizes a recipient domain key.
func normalizeDomain(domain string) (string, bool) {
	normalized := normalizeName(domain)
	if normalized == "" ||
		strings.ContainsRune(normalized, '*') ||
		containsWhitespace(normalized) ||
		hasEmptyLabel(normalized) {
		return "", false
	}
	return normalized, true
}

// normalizeMXPattern validates and canonicalizes one MX host pattern.
// A wildcard may only occupy the left-most label as "*.example.com";
// any other placement of '*' is rejected.
func normalizeMXPattern(pattern string) (string, error) {
	normalized := normalizeName(pattern)
	if normalized == "" || containsWhitespace(normalized) || hasEmptyLabel(normalized) {
		return "", ErrInvalidPolicy
	}
	if strings.ContainsRune(normalized, '*') {
		if !strings.HasPrefix(normalized, "*.") || strings.Count(normalized, "*") != 1 {
			return "", ErrInvalidPolicy
		}
		base := normalized[2:]
		if base == "" || hasEmptyLabel(base) {
			return "", ErrInvalidPolicy
		}
	}
	return normalized, nil
}

func validMode(mode string) bool {
	switch mode {
	case PolicyModeNone, PolicyModeTesting, PolicyModeEnforce:
		return true
	default:
		return false
	}
}

// clonePolicy returns a copy whose pattern slice is independent.
func clonePolicy(policy Policy) Policy {
	copied := policy
	if policy.MXPatterns != nil {
		copied.MXPatterns = append([]string(nil), policy.MXPatterns...)
	}
	return copied
}

// samePolicyContent reports whether two policies are the same declaration:
// same domain, id, mode, effective age cap and ordered host patterns.
// Absolute timestamps are intentionally excluded so an idempotent reinstall
// keeps the original expiry.
func samePolicyContent(current, candidate Policy) bool {
	if current.Domain != candidate.Domain ||
		current.Mode != candidate.Mode ||
		current.PolicyID != candidate.PolicyID ||
		current.MaxAge != candidate.MaxAge ||
		len(current.MXPatterns) != len(candidate.MXPatterns) {
		return false
	}
	for i := range current.MXPatterns {
		if current.MXPatterns[i] != candidate.MXPatterns[i] {
			return false
		}
	}
	return true
}

// InstallPolicy validates and stores one policy for its recipient domain.
// Validation happens before any state change; installs for the same domain
// are serialized so a domain always ends with exactly one policy.
func (g *MtaStsPolicyGate) InstallPolicy(req PolicyRequest) (Policy, error) {
	domain, ok := normalizeDomain(req.Domain)
	if !ok {
		return Policy{}, ErrInvalidPolicy
	}
	if !validMode(req.Mode) || req.MaxAge <= 0 || strings.TrimSpace(req.PolicyID) == "" {
		return Policy{}, ErrInvalidPolicy
	}

	patterns := make([]string, 0, len(req.MXPatterns))
	for _, rawPattern := range req.MXPatterns {
		pattern, err := normalizeMXPattern(rawPattern)
		if err != nil {
			return Policy{}, err
		}
		patterns = append(patterns, pattern)
	}
	if req.Mode != PolicyModeNone && len(patterns) == 0 {
		return Policy{}, ErrInvalidPolicy
	}
	if len(patterns) > g.cfg.MaxMXPatterns {
		return Policy{}, ErrPatternLimit
	}

	maxAge := req.MaxAge
	if maxAge > g.cfg.MaxAgeCap {
		maxAge = g.cfg.MaxAgeCap
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.policies == nil {
		g.policies = make(map[string]*Policy)
	}

	candidate := Policy{
		Domain:      domain,
		Mode:        req.Mode,
		PolicyID:    req.PolicyID,
		MaxAge:      maxAge,
		MXPatterns:  patterns,
		InstalledAt: g.now,
		ExpiresAt:   g.now.Add(maxAge),
	}

	if existing, exists := g.policies[domain]; exists {
		if samePolicyContent(*existing, candidate) {
			return clonePolicy(*existing), nil
		}
		stored := candidate
		g.policies[domain] = &stored
		g.stats.Replaced++
		return clonePolicy(stored), nil
	}

	if len(g.policies) >= g.cfg.MaxPolicies {
		return Policy{}, ErrPolicyLimit
	}

	stored := candidate
	g.policies[domain] = &stored
	g.stats.Installed++
	return clonePolicy(stored), nil
}

// Lookup returns the live policy of one recipient domain. A policy whose
// absolute expiry has been reached is treated as absent. The returned value
// is a deep copy so callers cannot mutate the cache.
func (g *MtaStsPolicyGate) Lookup(domain string) (Policy, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	key := normalizeName(domain)
	policy, exists := g.policies[key]
	if !exists {
		return Policy{}, false
	}
	if !g.now.Before(policy.ExpiresAt) {
		return Policy{}, false
	}
	return clonePolicy(*policy), true
}

// validNextHop reports whether an MX host is usable for comparison: it must
// be non-empty and contain no whitespace.
func validNextHop(host string) bool {
	if host == "" || containsWhitespace(host) {
		return false
	}
	return normalizeName(host) != ""
}

// patternMatches reports whether a normalized next-hop host is covered by a
// normalized MX pattern. Exact patterns require full equality. A wildcard
// pattern ("*.example.com") covers subordinate names only and never the
// apex domain itself (the name to the left of the wildcard is empty there).
func patternMatches(host, pattern string) bool {
	if base, isWildcard := strings.CutPrefix(pattern, "*."); isWildcard {
		if base == "" || host == base {
			return false
		}
		return strings.HasSuffix(host, "."+base)
	}
	return host == pattern
}

func matchAnyPattern(host string, patterns []string) (string, bool) {
	for _, pattern := range patterns {
		if patternMatches(host, pattern) {
			return pattern, true
		}
	}
	return "", false
}

// Authorize decides whether one next-hop host may receive mail for a domain.
func (g *MtaStsPolicyGate) Authorize(domain, mxHost string) DeliveryVerdict {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validNextHop(mxHost) {
		g.stats.Denied++
		return DeliveryVerdict{
			Allowed: false,
			Mode:    PolicyModeNone,
			Reason:  ReasonInvalidMX,
		}
	}

	host := normalizeName(mxHost)
	key := normalizeName(domain)

	policy, exists := g.policies[key]
	if !exists || !g.now.Before(policy.ExpiresAt) {
		g.stats.Allowed++
		return DeliveryVerdict{
			Allowed: true,
			Mode:    PolicyModeNone,
			Reason:  ReasonNoPolicy,
		}
	}

	switch policy.Mode {
	case PolicyModeNone:
		// A none-mode policy never enforces host coverage, even when it
		// carries MX patterns.
		g.stats.Allowed++
		return DeliveryVerdict{
			Allowed: true,
			Mode:    PolicyModeNone,
			Reason:  ReasonPolicyNone,
		}

	case PolicyModeTesting:
		if pattern, matched := matchAnyPattern(host, policy.MXPatterns); matched {
			g.stats.Allowed++
			return DeliveryVerdict{
				Allowed:        true,
				Mode:           PolicyModeTesting,
				MatchedPattern: pattern,
				Reason:         ReasonMatch,
			}
		}
		g.stats.Allowed++
		return DeliveryVerdict{
			Allowed: true,
			Mode:    PolicyModeTesting,
			Reason:  ReasonTestingUnmatched,
		}

	case PolicyModeEnforce:
		if pattern, matched := matchAnyPattern(host, policy.MXPatterns); matched {
			g.stats.Allowed++
			return DeliveryVerdict{
				Allowed:        true,
				Mode:           PolicyModeEnforce,
				MatchedPattern: pattern,
				Reason:         ReasonMatch,
			}
		}
		g.stats.Denied++
		return DeliveryVerdict{
			Allowed: false,
			Mode:    PolicyModeEnforce,
			Reason:  ReasonMXNotCovered,
		}

	default:
		g.stats.Allowed++
		return DeliveryVerdict{
			Allowed: true,
			Mode:    PolicyModeNone,
			Reason:  ReasonNoPolicy,
		}
	}
}

// Expire removes every policy whose absolute expiry has been reached and
// returns the number removed. Repeated calls return zero.
func (g *MtaStsPolicyGate) Expire() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for domain, policy := range g.policies {
		if !g.now.Before(policy.ExpiresAt) {
			delete(g.policies, domain)
			removed++
		}
	}
	g.stats.Expired += removed
	return removed
}

// RemovePolicy removes the policy stored for one normalized domain.
func (g *MtaStsPolicyGate) RemovePolicy(domain string) bool {
	key := normalizeName(domain)
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.policies[key]; !exists {
		return false
	}
	delete(g.policies, key)
	return true
}

// PolicyCount returns the number of stored policies.
func (g *MtaStsPolicyGate) PolicyCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.policies)
}

// Stats returns the cumulative gate counters.
func (g *MtaStsPolicyGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports every policy together with its absolute expiry and the
// cumulative counters. Domains are sorted for deterministic output.
func (g *MtaStsPolicyGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	domains := make([]string, 0, len(g.policies))
	for domain := range g.policies {
		domains = append(domains, domain)
	}
	sort.Strings(domains)

	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Policies: make([]Policy, 0, len(domains)),
		Stats:    g.stats,
	}
	for _, domain := range domains {
		envelope.Policies = append(envelope.Policies, clonePolicy(*g.policies[domain]))
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole cache from a snapshot. A corrupt or unsupported
// payload yields ErrBadSnapshot without touching the current cache. Absolute
// expiry timestamps are restored as-is, so an expired policy stays hidden
// under the gate's current clock and can never be resurrected.
func (g *MtaStsPolicyGate) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*Policy, len(envelope.Policies))
	for _, entry := range envelope.Policies {
		domain, ok := normalizeDomain(entry.Domain)
		if !ok ||
			!validMode(entry.Mode) ||
			strings.TrimSpace(entry.PolicyID) == "" ||
			entry.MaxAge < 0 {
			return ErrBadSnapshot
		}

		patterns := make([]string, 0, len(entry.MXPatterns))
		for _, rawPattern := range entry.MXPatterns {
			pattern, err := normalizeMXPattern(rawPattern)
			if err != nil {
				return ErrBadSnapshot
			}
			patterns = append(patterns, pattern)
		}
		if entry.Mode != PolicyModeNone && len(patterns) == 0 {
			return ErrBadSnapshot
		}

		policy := Policy{
			Domain:      domain,
			Mode:        entry.Mode,
			PolicyID:    entry.PolicyID,
			MaxAge:      entry.MaxAge,
			MXPatterns:  patterns,
			InstalledAt: entry.InstalledAt,
			ExpiresAt:   entry.ExpiresAt,
		}
		restored[domain] = &policy
	}

	g.mu.Lock()
	g.policies = restored
	g.stats = envelope.Stats
	g.mu.Unlock()
	return nil
}
