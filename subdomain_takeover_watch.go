package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported by the takeover watch.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrProviderExists = errors.New("provider already registered")
	ErrClaimShortened = errors.New("claim expiry cannot be shortened")
	ErrNotActionable  = errors.New("finding is not actionable")
	ErrBadSnapshot    = errors.New("malformed watch snapshot")
)

// Finding status values.
const (
	FindingSafe     = "safe"
	FindingUnknown  = "unknown"
	FindingDangling = "dangling"
	FindingTakeover = "takeover"
)

// Finding severity values.
const (
	SeverityNone   = "none"
	SeverityMedium = "medium"
	SeverityHigh   = "high"
)

// WatchConfig carries the upper bound for ownership claims.
type WatchConfig struct {
	MaxClaimWindow time.Duration
}

// ProviderProfile describes one third-party hosting provider.
type ProviderProfile struct {
	Suffix      string
	Claimable   bool
	Fingerprint string
	Active      bool
}

// DNSObservation is one resolved observation round for a hostname.
type DNSObservation struct {
	Name            string
	Round           uint64
	CNAME           string
	Address         string
	HTTPStatus      int
	BodyFingerprint string
}

// Finding is the stored conclusion for one hostname.
type Finding struct {
	Name           string
	Round          uint64
	Status         string
	Provider       string
	Target         string
	Address        string
	EvidenceDigest string
	ObservedAt     time.Time
	Severity       string
	Acknowledged   bool
	AckExpiresAt   time.Time
}

// SubdomainTakeoverWatch classifies hostnames that point at third-party
// endpoints and tracks ownership claims and acknowledgements.
type SubdomainTakeoverWatch struct {
	cfg WatchConfig
	now time.Time
	mu  sync.Mutex

	providers map[string]ProviderProfile
	claims    map[string]time.Time
	findings  map[string]Finding
}

const (
	snapshotKind    = "gsb/batch58-go-safety-vuln-08/subdomain_takeover_watch"
	snapshotVersion = 1
)

type watchSnapshot struct {
	Kind      string                     `json:"kind"`
	Version   int                        `json:"version"`
	Providers map[string]ProviderProfile `json:"providers"`
	Claims    map[string]time.Time       `json:"claims"`
	Findings  map[string]Finding         `json:"findings"`
}

// NewSubdomainTakeoverWatch builds an empty watch.
func NewSubdomainTakeoverWatch(cfg WatchConfig) *SubdomainTakeoverWatch {
	return &SubdomainTakeoverWatch{
		cfg:       cfg,
		providers: make(map[string]ProviderProfile),
		claims:    make(map[string]time.Time),
		findings:  make(map[string]Finding),
	}
}

// Config returns the configuration the watch was built with.
func (w *SubdomainTakeoverWatch) Config() WatchConfig {
	return w.cfg
}

// SetNow moves the module clock used for claims and acknowledgements.
func (w *SubdomainTakeoverWatch) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

// initLocked lazily allocates the state maps so the zero value is usable.
// The caller must hold w.mu.
func (w *SubdomainTakeoverWatch) initLocked() {
	if w.providers == nil {
		w.providers = make(map[string]ProviderProfile)
	}
	if w.claims == nil {
		w.claims = make(map[string]time.Time)
	}
	if w.findings == nil {
		w.findings = make(map[string]Finding)
	}
}

// currentTime returns the injected clock, falling back to the wall clock when
// no clock has been installed. The caller must hold w.mu.
func (w *SubdomainTakeoverWatch) currentTime() time.Time {
	if w.now.IsZero() {
		return time.Now()
	}
	return w.now
}

// normalizeDomain canonicalizes a DNS-ish name: surrounding whitespace and
// leading/trailing dots are removed and the result is lower-cased.
func normalizeDomain(value string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(value), "."))
}

// suffixCover reports whether name equals suffix or sits below it as a
// subdomain. Matching is suffix-based, never plain substring containment.
// Both arguments must already be normalized.
func suffixCover(name, suffix string) bool {
	return name == suffix || strings.HasSuffix(name, "."+suffix)
}

// evidenceDigest fingerprints exactly the evidence fields that drive
// identity: name, CNAME target, address, HTTP status and page fingerprint.
// Observation round and observation time are intentionally excluded.
func evidenceDigest(name, target, address string, status int, fingerprint string) string {
	canonical := struct {
		Name        string `json:"name"`
		Target      string `json:"target"`
		Address     string `json:"address"`
		HTTPStatus  int    `json:"http_status"`
		Fingerprint string `json:"fingerprint"`
	}{
		Name:        name,
		Target:      target,
		Address:     address,
		HTTPStatus:  status,
		Fingerprint: fingerprint,
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		// The canonical payload only contains strings and an int, so marshal
		// cannot fail. Keep a deterministic fallback rather than panicking.
		raw = []byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%s", name, target, address, status, fingerprint))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// RegisterProvider installs one provider profile keyed by its normalized
// suffix.
func (w *SubdomainTakeoverWatch) RegisterProvider(p ProviderProfile) error {
	suffix := normalizeDomain(p.Suffix)
	if suffix == "" {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.initLocked()
	if _, exists := w.providers[suffix]; exists {
		return ErrProviderExists
	}
	p.Suffix = suffix
	w.providers[suffix] = p
	return nil
}

// ClaimTarget records that the organization still owns a target. The expiry
// is absolute, must be in the future and within MaxClaimWindow, and a
// re-claim may only extend the existing deadline.
func (w *SubdomainTakeoverWatch) ClaimTarget(target string, until time.Time) error {
	key := normalizeDomain(target)
	if key == "" {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	w.initLocked()

	now := w.currentTime()
	if !until.After(now) {
		return ErrInvalidRequest
	}
	if w.cfg.MaxClaimWindow > 0 && until.After(now.Add(w.cfg.MaxClaimWindow)) {
		return ErrInvalidRequest
	}
	if existing, ok := w.claims[key]; ok && until.Before(existing) {
		return ErrClaimShortened
	}

	w.claims[key] = until
	return nil
}

// claimCoveredLocked reports whether an active ownership claim's suffix
// covers cname. The caller must hold w.mu.
func (w *SubdomainTakeoverWatch) claimCoveredLocked(cname string, now time.Time) bool {
	for target, until := range w.claims {
		if !until.After(now) {
			continue
		}
		if suffixCover(cname, target) {
			return true
		}
	}
	return false
}

// longestProviderLocked returns the registered provider whose suffix is the
// longest match for cname. The caller must hold w.mu.
func (w *SubdomainTakeoverWatch) longestProviderLocked(cname string) (ProviderProfile, bool) {
	var best ProviderProfile
	found := false
	bestLength := -1
	for suffix, profile := range w.providers {
		if suffixCover(cname, suffix) && len(suffix) > bestLength {
			best = profile
			bestLength = len(suffix)
			found = true
		}
	}
	return best, found
}

// classifyLocked derives the conclusion for an accepted observation. The
// caller must hold w.mu.
func (w *SubdomainTakeoverWatch) classifyLocked(name string, obs DNSObservation, cname string) Finding {
	now := w.currentTime()
	finding := Finding{
		Name:           name,
		Round:          obs.Round,
		Address:        obs.Address,
		EvidenceDigest: evidenceDigest(name, cname, obs.Address, obs.HTTPStatus, obs.BodyFingerprint),
		ObservedAt:     now,
	}

	// No CNAME means the hostname is not delegated to a third-party endpoint.
	if cname == "" {
		finding.Status = FindingSafe
		finding.Severity = SeverityNone
		return finding
	}
	finding.Target = cname

	// An active ownership claim over the CNAME suffix proves the delegation
	// is expected; this takes precedence over provider profiling.
	if w.claimCoveredLocked(cname, now) {
		finding.Status = FindingSafe
		finding.Severity = SeverityNone
		return finding
	}

	provider, matched := w.longestProviderLocked(cname)
	if !matched {
		finding.Status = FindingUnknown
		finding.Severity = SeverityNone
		return finding
	}
	finding.Provider = provider.Suffix

	// A registered but disabled provider yields no exploitable conclusion.
	if !provider.Active {
		finding.Status = FindingUnknown
		finding.Severity = SeverityNone
		return finding
	}

	// Providers that cannot be claimed back are simply not takeover targets.
	if !provider.Claimable {
		finding.Status = FindingSafe
		finding.Severity = SeverityNone
		return finding
	}

	// The supplier's own default/placeholder fingerprint is present: the
	// dangling delegation is real but the served page is the vendor's, not
	// an attacker's.
	if strings.Contains(obs.BodyFingerprint, provider.Fingerprint) {
		finding.Status = FindingDangling
		finding.Severity = SeverityMedium
		return finding
	}

	// A live, reachable endpoint serving content that does not carry the
	// provider fingerprint is the brand-takeover scenario.
	if obs.Address != "" && obs.HTTPStatus == 200 {
		finding.Status = FindingTakeover
		finding.Severity = SeverityHigh
		return finding
	}

	// Missing address, 404, or any other non-confirmed serving state only
	// proves the dangling delegation.
	finding.Status = FindingDangling
	finding.Severity = SeverityMedium
	return finding
}

// Observe applies one DNS observation round and returns the conclusion for
// the hostname. Round comparison and the evidence write happen in one
// critical section, so concurrent same-round calls all return the same
// stored conclusion and out-of-order older rounds never regress state.
func (w *SubdomainTakeoverWatch) Observe(obs DNSObservation) (Finding, error) {
	name := normalizeDomain(obs.Name)
	if name == "" || obs.Round == 0 {
		return Finding{}, ErrInvalidRequest
	}
	cname := normalizeDomain(obs.CNAME)

	w.mu.Lock()
	defer w.mu.Unlock()

	w.initLocked()

	previous, exists := w.findings[name]
	if exists && obs.Round <= previous.Round {
		return previous, nil
	}

	finding := w.classifyLocked(name, obs, cname)
	if exists {
		// Acknowledgement is keyed by hostname and survives new rounds until
		// it is released or swept.
		finding.Acknowledged = previous.Acknowledged
		finding.AckExpiresAt = previous.AckExpiresAt
	}
	w.findings[name] = finding
	return finding, nil
}

// Inspect returns the stored finding for one hostname.
func (w *SubdomainTakeoverWatch) Inspect(name string) (Finding, bool) {
	key := normalizeDomain(name)
	w.mu.Lock()
	defer w.mu.Unlock()
	finding, ok := w.findings[key]
	return finding, ok
}

// Acknowledge suppresses alerting for one actionable finding until an
// absolute time. It never changes the conclusion itself. Re-acknowledging
// with a shorter deadline is a no-op returning false; only an extension
// returns true.
func (w *SubdomainTakeoverWatch) Acknowledge(name string, until time.Time) (bool, error) {
	key := normalizeDomain(name)
	w.mu.Lock()
	defer w.mu.Unlock()

	w.initLocked()

	finding, ok := w.findings[key]
	if !ok {
		return false, ErrNotActionable
	}
	if finding.Status != FindingDangling && finding.Status != FindingTakeover {
		return false, ErrNotActionable
	}

	now := w.currentTime()
	if !until.After(now) {
		return false, ErrInvalidRequest
	}
	if finding.Acknowledged && !until.After(finding.AckExpiresAt) {
		return false, nil
	}

	finding.Acknowledged = true
	finding.AckExpiresAt = until
	w.findings[key] = finding
	return true, nil
}

// ReleaseAck clears the acknowledgement of one finding.
func (w *SubdomainTakeoverWatch) ReleaseAck(name string) bool {
	key := normalizeDomain(name)
	w.mu.Lock()
	defer w.mu.Unlock()

	w.initLocked()

	finding, ok := w.findings[key]
	if !ok || !finding.Acknowledged {
		return false
	}
	finding.Acknowledged = false
	finding.AckExpiresAt = time.Time{}
	w.findings[key] = finding
	return true
}

// SweepExpired removes expired ownership claims and expired
// acknowledgements and returns the number of entries removed. Historical
// conclusions are left untouched; only later observation rounds re-judge.
func (w *SubdomainTakeoverWatch) SweepExpired() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.initLocked()

	now := w.currentTime()
	removed := 0

	for target, until := range w.claims {
		if !until.After(now) {
			delete(w.claims, target)
			removed++
		}
	}

	for key, finding := range w.findings {
		if finding.Acknowledged && !finding.AckExpiresAt.After(now) {
			finding.Acknowledged = false
			finding.AckExpiresAt = time.Time{}
			w.findings[key] = finding
			removed++
		}
	}

	return removed
}

// ListFindings returns every finding sorted by hostname.
func (w *SubdomainTakeoverWatch) ListFindings() []Finding {
	w.mu.Lock()
	defer w.mu.Unlock()

	list := make([]Finding, 0, len(w.findings))
	for _, finding := range w.findings {
		list = append(list, finding)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Name < list[j].Name
	})
	return list
}

// FindingCount returns how many findings carry one status.
func (w *SubdomainTakeoverWatch) FindingCount(status string) int {
	w.mu.Lock()
	defer w.mu.Unlock()

	count := 0
	for _, finding := range w.findings {
		if finding.Status == status {
			count++
		}
	}
	return count
}

// Snapshot exports providers, claims, findings (including acknowledgement
// state, digests and rounds) as JSON.
func (w *SubdomainTakeoverWatch) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.initLocked()

	snapshot := watchSnapshot{
		Kind:      snapshotKind,
		Version:   snapshotVersion,
		Providers: make(map[string]ProviderProfile, len(w.providers)),
		Claims:    make(map[string]time.Time, len(w.claims)),
		Findings:  make(map[string]Finding, len(w.findings)),
	}
	for suffix, profile := range w.providers {
		snapshot.Providers[suffix] = profile
	}
	for target, until := range w.claims {
		snapshot.Claims[target] = until
	}
	for name, finding := range w.findings {
		snapshot.Findings[name] = finding
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole watch state from a snapshot. Empty or corrupt
// payloads return ErrBadSnapshot and leave the current state untouched.
func (w *SubdomainTakeoverWatch) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot watchSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("decode watch snapshot: %w", ErrBadSnapshot)
	}
	if snapshot.Kind != snapshotKind || snapshot.Version != snapshotVersion ||
		snapshot.Providers == nil || snapshot.Claims == nil || snapshot.Findings == nil {
		return ErrBadSnapshot
	}

	providers := make(map[string]ProviderProfile, len(snapshot.Providers))
	for key, profile := range snapshot.Providers {
		suffix := normalizeDomain(profile.Suffix)
		if key == "" || suffix == "" || suffix != key {
			return ErrBadSnapshot
		}
		profile.Suffix = key
		providers[key] = profile
	}

	claims := make(map[string]time.Time, len(snapshot.Claims))
	for key, until := range snapshot.Claims {
		if key == "" || normalizeDomain(key) != key || until.IsZero() {
			return ErrBadSnapshot
		}
		claims[key] = until
	}

	findings := make(map[string]Finding, len(snapshot.Findings))
	for key, finding := range snapshot.Findings {
		if key == "" || normalizeDomain(key) != key || finding.Name != key || finding.Round == 0 {
			return ErrBadSnapshot
		}
		findings[key] = finding
	}

	// Swap only after the decoded structure has been fully validated so a
	// bad snapshot never partially overwrites live state.
	w.mu.Lock()
	w.providers = providers
	w.claims = claims
	w.findings = findings
	w.mu.Unlock()
	return nil
}
