package task

import (
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the indicator window.
var (
	ErrInvalidIndicator   = errors.New("invalid threat indicator")
	ErrInvalidObservation = errors.New("invalid observation")
	ErrRevisionStale      = errors.New("indicator revision is stale")
	ErrAlreadyWithdrawn   = errors.New("indicator revision already withdrawn")
	ErrIndicatorLimit     = errors.New("active indicator limit reached")
	ErrInvalidSuppression = errors.New("invalid suppression scope")
	ErrBadSnapshot        = errors.New("malformed indicator snapshot")
)

// Indicator status values.
const (
	IndicatorActive    = "active"
	IndicatorWithdrawn = "withdrawn"
	IndicatorExpired   = "expired"
)

const snapshotVersion = 1

// IndicatorConfig carries the matching budgets and the retention horizon.
type IndicatorConfig struct {
	MaxActive                int
	MaxMatchesPerObservation int
	MaxHitsPerIndicator      int
	Retention                time.Duration
}

// Indicator is one threat indicator revision submitted for registration.
type Indicator struct {
	ID         string
	Revision   int
	Kind       string
	Value      string
	Confidence int
	ValidFrom  time.Time
	ValidUntil time.Time
	Tenant     string
	Hosts      []string
}

// IndicatorRecord is the stored state of one indicator revision.
type IndicatorRecord struct {
	ID         string
	Revision   int
	Kind       string
	Value      string
	Confidence int
	ValidFrom  time.Time
	ValidUntil time.Time
	Tenant     string
	Hosts      []string
	Status     string
	Hits       int
}

// Observation is one telemetry event evaluated against active indicators.
type Observation struct {
	Host       string
	Tenant     string
	Kind       string
	Value      string
	ObservedAt time.Time
}

// IndicatorMatch is one accepted indicator hit for an observation.
type IndicatorMatch struct {
	IndicatorID string
	Revision    int
	Kind        string
	Value       string
	Confidence  int
	ObservedAt  time.Time
}

// Suppression is a host or tenant scoped allowlist entry.
type Suppression struct {
	Host      string
	Tenant    string
	Kind      string
	Reason    string
	ExpiresAt time.Time
}

// IndicatorStats summarises the window counters.
type IndicatorStats struct {
	Registered   int
	Active       int
	Matches      int
	Suppressions int
	Truncated    int
}

// indicatorState keeps one stored revision together with its lifecycle flags.
type indicatorState struct {
	record       IndicatorRecord
	withdrawn    bool
	retiredAt    time.Time
	supersededAt time.Time
}

// suppressionEntry is one stored scope allowlist entry.
type suppressionEntry struct {
	scope Suppression
}

type snapshotDocument struct {
	Version      int            `json:"version"`
	Now          time.Time      `json:"now"`
	Current      map[string]int `json:"current"`
	Revisions    []snapshotRev  `json:"revisions"`
	Suppressions []Suppression  `json:"suppressions"`
	Matches      int            `json:"matches"`
	Truncated    int            `json:"truncated"`
}

type snapshotRev struct {
	ID           string    `json:"id"`
	Revision     int       `json:"revision"`
	Kind         string    `json:"kind"`
	Value        string    `json:"value"`
	Confidence   int       `json:"confidence"`
	ValidFrom    time.Time `json:"valid_from"`
	ValidUntil   time.Time `json:"valid_until"`
	Tenant       string    `json:"tenant"`
	Hosts        []string  `json:"hosts"`
	Withdrawn    bool      `json:"withdrawn"`
	Hits         int       `json:"hits"`
	RetiredAt    time.Time `json:"retired_at"`
	SupersededAt time.Time `json:"superseded_at"`
}

// ThreatIndicatorWindow owns indicator revisions and their matching budgets.
type ThreatIndicatorWindow struct {
	cfg          IndicatorConfig
	now          time.Time
	mu           sync.Mutex
	curRev       map[string]int
	revisions    map[string]map[int]*indicatorState
	suppressions []suppressionEntry
	matchesTotal int
	truncated    int
}

// NewThreatIndicatorWindow builds an empty window with the given budgets.
func NewThreatIndicatorWindow(cfg IndicatorConfig) *ThreatIndicatorWindow {
	return &ThreatIndicatorWindow{
		cfg:          cfg,
		curRev:       make(map[string]int),
		revisions:    make(map[string]map[int]*indicatorState),
		suppressions: make([]suppressionEntry, 0),
	}
}

// Config returns the budgets the window was built with.
func (w *ThreatIndicatorWindow) Config() IndicatorConfig {
	return w.cfg
}

// SetNow moves the module clock used for window decisions.
func (w *ThreatIndicatorWindow) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

func validIndicatorKind(kind string) bool {
	switch kind {
	case "domain", "ip", "sha256":
		return true
	default:
		return false
	}
}

func cleanHosts(hosts []string) []string {
	cleaned := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if host = strings.TrimSpace(host); host != "" {
			cleaned = append(cleaned, host)
		}
	}
	return cleaned
}

// prepareIndicator validates one registration and returns its stored record shape.
func prepareIndicator(ind Indicator) (IndicatorRecord, error) {
	id := strings.TrimSpace(ind.ID)
	kind := strings.TrimSpace(ind.Kind)
	value := strings.TrimSpace(ind.Value)
	tenant := strings.TrimSpace(ind.Tenant)
	if id == "" || !validIndicatorKind(kind) || value == "" {
		return IndicatorRecord{}, ErrInvalidIndicator
	}
	if ind.Confidence < 1 || ind.Confidence > 100 {
		return IndicatorRecord{}, ErrInvalidIndicator
	}
	if !ind.ValidUntil.After(ind.ValidFrom) {
		return IndicatorRecord{}, ErrInvalidIndicator
	}
	return IndicatorRecord{
		ID:         id,
		Revision:   ind.Revision,
		Kind:       kind,
		Value:      value,
		Confidence: ind.Confidence,
		ValidFrom:  ind.ValidFrom,
		ValidUntil: ind.ValidUntil,
		Tenant:     tenant,
		Hosts:      cleanHosts(ind.Hosts),
		Status:     IndicatorActive,
	}, nil
}

// validateObservation checks completeness and returns normalized scope/value parts.
func validateObservation(obs Observation) (host, tenant, kind, normalizedValue string, err error) {
	host = strings.TrimSpace(obs.Host)
	tenant = strings.TrimSpace(obs.Tenant)
	kind = strings.TrimSpace(obs.Kind)
	value := strings.TrimSpace(obs.Value)
	if host == "" || tenant == "" || !validIndicatorKind(kind) || value == "" || obs.ObservedAt.IsZero() {
		return "", "", "", "", ErrInvalidObservation
	}
	return host, tenant, kind, normalizeValue(kind, value), nil
}

// inWindow reports whether at falls in [from, until).
func inWindow(from, until, at time.Time) bool {
	return !at.Before(from) && at.Before(until)
}

// normalizeValue canonicalizes an indicator or observation value for comparison.
func normalizeValue(kind, value string) string {
	trimmed := strings.TrimSpace(value)
	switch kind {
	case "domain":
		normalized := strings.ToLower(trimmed)
		normalized = strings.TrimSuffix(normalized, ".")
		normalized = strings.TrimPrefix(normalized, ".")
		return normalized
	case "ip":
		if parsed := net.ParseIP(trimmed); parsed != nil {
			return parsed.String()
		}
		return strings.ToLower(trimmed)
	default:
		return strings.ToLower(trimmed)
	}
}

// valuesMatch implements exact equality plus domain subdomain suffix matching.
func valuesMatch(kind, indicatorValue, observedNormalized string) bool {
	indicatorNormalized := normalizeValue(kind, indicatorValue)
	if observedNormalized == indicatorNormalized {
		return true
	}
	if kind == "domain" {
		return strings.HasSuffix(observedNormalized, "."+indicatorNormalized)
	}
	return false
}

// scopeAllows enforces indicator host/tenant targeting. Empty lists mean unrestricted.
func scopeAllows(hosts []string, tenant, obsHost, obsTenant string) bool {
	if tenant != "" && tenant != obsTenant {
		return false
	}
	if len(hosts) == 0 {
		return true
	}
	for _, host := range hosts {
		if host == obsHost {
			return true
		}
	}
	return false
}

// suppressionApplies reports whether a scope entry covers the observation at at.
// The expiry instant is an open bound: at == ExpiresAt no longer suppresses.
func suppressionApplies(scope Suppression, obsHost, obsTenant string, at time.Time) bool {
	if !at.Before(scope.ExpiresAt) {
		return false
	}
	if host := strings.TrimSpace(scope.Host); host != "" && host != obsHost {
		return false
	}
	if tenant := strings.TrimSpace(scope.Tenant); tenant != "" && tenant != obsTenant {
		return false
	}
	return true
}

// activeCountAt counts current, non-withdrawn revisions inside the window at at.
func (w *ThreatIndicatorWindow) activeCountAt(at time.Time) int {
	count := 0
	for id, revision := range w.curRev {
		state := w.revisions[id][revision]
		if state == nil || state.withdrawn {
			continue
		}
		if inWindow(state.record.ValidFrom, state.record.ValidUntil, at) {
			count++
		}
	}
	return count
}

// publicRecord returns a defensive copy with the lifecycle status derived at the clock.
func (w *ThreatIndicatorWindow) publicRecord(state *indicatorState) IndicatorRecord {
	record := state.record
	record.Hosts = append([]string(nil), state.record.Hosts...)
	switch {
	case state.withdrawn:
		record.Status = IndicatorWithdrawn
	case !w.now.IsZero() && !w.now.Before(record.ValidUntil):
		record.Status = IndicatorExpired
	default:
		record.Status = IndicatorActive
	}
	return record
}

// Register stores one indicator revision, replacing a lower revision.
func (w *ThreatIndicatorWindow) Register(ind Indicator) (IndicatorRecord, error) {
	record, err := prepareIndicator(ind)
	if err != nil {
		return IndicatorRecord{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	id := record.ID
	currentRevision, known := w.curRev[id]
	if !known {
		if w.activeCountAt(w.now) >= w.cfg.MaxActive {
			return IndicatorRecord{}, ErrIndicatorLimit
		}
		w.curRev[id] = record.Revision
	} else {
		if record.Revision <= currentRevision {
			return IndicatorRecord{}, ErrRevisionStale
		}
		if previous := w.revisions[id][currentRevision]; previous != nil {
			previous.supersededAt = w.now
		}
		w.curRev[id] = record.Revision
	}
	if w.revisions[id] == nil {
		w.revisions[id] = make(map[int]*indicatorState)
	}
	state := &indicatorState{record: record}
	w.revisions[id][record.Revision] = state
	return w.publicRecord(state), nil
}

// Withdraw marks one current indicator revision as withdrawn.
func (w *ThreatIndicatorWindow) Withdraw(indicatorID string, revision int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	currentRevision, ok := w.curRev[indicatorID]
	if !ok || revision != currentRevision {
		return ErrRevisionStale
	}
	state := w.revisions[indicatorID][currentRevision]
	if state == nil {
		return ErrRevisionStale
	}
	if state.withdrawn {
		return ErrAlreadyWithdrawn
	}
	state.withdrawn = true
	state.record.Status = IndicatorWithdrawn
	state.retiredAt = w.now
	return nil
}

// Lookup returns one indicator record located by indicator ID.
func (w *ThreatIndicatorWindow) Lookup(indicatorID string) (IndicatorRecord, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	currentRevision, ok := w.curRev[indicatorID]
	if !ok {
		return IndicatorRecord{}, false
	}
	state := w.revisions[indicatorID][currentRevision]
	if state == nil {
		return IndicatorRecord{}, false
	}
	return w.publicRecord(state), true
}

type matchCandidate struct {
	state      *indicatorState
	id         string
	confidence int
}

// Match evaluates one observation against active indicators and suppressions.
func (w *ThreatIndicatorWindow) Match(obs Observation) ([]IndicatorMatch, error) {
	host, tenant, kind, normalizedValue, err := validateObservation(obs)
	if err != nil {
		return nil, err
	}
	observedAt := obs.ObservedAt

	w.mu.Lock()
	defer w.mu.Unlock()

	for _, entry := range w.suppressions {
		if suppressionApplies(entry.scope, host, tenant, observedAt) {
			return make([]IndicatorMatch, 0), nil
		}
	}

	candidates := make([]matchCandidate, 0)
	for id, revision := range w.curRev {
		state := w.revisions[id][revision]
		if state == nil || state.withdrawn {
			continue
		}
		record := state.record
		if record.Kind != kind {
			continue
		}
		if !inWindow(record.ValidFrom, record.ValidUntil, observedAt) {
			continue
		}
		if !scopeAllows(record.Hosts, record.Tenant, host, tenant) {
			continue
		}
		if !valuesMatch(record.Kind, record.Value, normalizedValue) {
			continue
		}
		if record.Hits >= w.cfg.MaxHitsPerIndicator {
			continue
		}
		candidates = append(candidates, matchCandidate{
			state:      state,
			id:         id,
			confidence: record.Confidence,
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].confidence != candidates[j].confidence {
			return candidates[i].confidence > candidates[j].confidence
		}
		return candidates[i].id < candidates[j].id
	})

	maxPerObservation := w.cfg.MaxMatchesPerObservation
	if maxPerObservation < 0 {
		maxPerObservation = 0
	}
	if len(candidates) > maxPerObservation {
		w.truncated += len(candidates) - maxPerObservation
		candidates = candidates[:maxPerObservation]
	}

	matches := make([]IndicatorMatch, 0, len(candidates))
	for _, candidate := range candidates {
		record := &candidate.state.record
		record.Hits++
		w.matchesTotal++
		matches = append(matches, IndicatorMatch{
			IndicatorID: candidate.id,
			Revision:    record.Revision,
			Kind:        record.Kind,
			Value:       record.Value,
			Confidence:  record.Confidence,
			ObservedAt:  observedAt,
		})
	}
	return matches, nil
}

// Suppress registers one host or tenant scoped allowlist entry.
func (w *ThreatIndicatorWindow) Suppress(scope Suppression) error {
	scope.Host = strings.TrimSpace(scope.Host)
	scope.Tenant = strings.TrimSpace(scope.Tenant)
	scope.Kind = strings.TrimSpace(scope.Kind)
	scope.Reason = strings.TrimSpace(scope.Reason)
	if scope.Host == "" && scope.Tenant == "" {
		return ErrInvalidSuppression
	}
	if scope.ExpiresAt.IsZero() {
		return ErrInvalidSuppression
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.suppressions = append(w.suppressions, suppressionEntry{scope: scope})
	return nil
}

// ActiveCount returns the number of indicators valid at the module clock.
func (w *ThreatIndicatorWindow) ActiveCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.activeCountAt(w.now)
}

// MatchCount returns the accepted hit count of the current indicator revision.
func (w *ThreatIndicatorWindow) MatchCount(indicatorID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	currentRevision, ok := w.curRev[indicatorID]
	if !ok {
		return 0
	}
	state := w.revisions[indicatorID][currentRevision]
	if state == nil {
		return 0
	}
	return state.record.Hits
}

// SweepExpired removes terminal records past the configured retention horizon.
func (w *ThreatIndicatorWindow) SweepExpired() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	removed := 0
	for id, revisions := range w.revisions {
		for revision, state := range revisions {
			if !w.sweepable(state, w.curRev[id] == revision, w.now) {
				continue
			}
			delete(revisions, revision)
			removed++
			if w.curRev[id] == revision {
				delete(w.curRev, id)
			}
		}
		if len(revisions) == 0 {
			delete(w.revisions, id)
		}
	}
	return removed
}

func (w *ThreatIndicatorWindow) sweepable(state *indicatorState, isCurrent bool, now time.Time) bool {
	retention := w.cfg.Retention
	if state.withdrawn {
		end := state.retiredAt
		if end.IsZero() {
			end = state.record.ValidUntil
		}
		return pastRetention(end, retention, now)
	}
	if !now.IsZero() && !now.Before(state.record.ValidUntil) {
		return pastRetention(state.record.ValidUntil, retention, now)
	}
	if !isCurrent && !state.supersededAt.IsZero() {
		return pastRetention(state.supersededAt, retention, now)
	}
	return false
}

func pastRetention(end time.Time, retention time.Duration, now time.Time) bool {
	if retention <= 0 {
		return true
	}
	if end.IsZero() || now.IsZero() {
		return false
	}
	return !now.Before(end.Add(retention))
}

// SuppressionCount returns the number of stored suppression entries.
func (w *ThreatIndicatorWindow) SuppressionCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.suppressions)
}

// Stats returns the current window counters.
func (w *ThreatIndicatorWindow) Stats() IndicatorStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return IndicatorStats{
		Registered:   len(w.curRev),
		Active:       w.activeCountAt(w.now),
		Matches:      w.matchesTotal,
		Suppressions: len(w.suppressions),
		Truncated:    w.truncated,
	}
}

// Snapshot exports indicators, revisions, suppressions and hit counters.
func (w *ThreatIndicatorWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	doc := snapshotDocument{
		Version:      snapshotVersion,
		Now:          w.now,
		Current:      make(map[string]int, len(w.curRev)),
		Revisions:    make([]snapshotRev, 0),
		Suppressions: make([]Suppression, 0, len(w.suppressions)),
		Matches:      w.matchesTotal,
		Truncated:    w.truncated,
	}
	for id, revision := range w.curRev {
		doc.Current[id] = revision
	}
	for id, revisions := range w.revisions {
		for revision, state := range revisions {
			doc.Revisions = append(doc.Revisions, snapshotRev{
				ID:           id,
				Revision:     revision,
				Kind:         state.record.Kind,
				Value:        state.record.Value,
				Confidence:   state.record.Confidence,
				ValidFrom:    state.record.ValidFrom,
				ValidUntil:   state.record.ValidUntil,
				Tenant:       state.record.Tenant,
				Hosts:        append([]string(nil), state.record.Hosts...),
				Withdrawn:    state.withdrawn,
				Hits:         state.record.Hits,
				RetiredAt:    state.retiredAt,
				SupersededAt: state.supersededAt,
			})
		}
	}
	sort.Slice(doc.Revisions, func(i, j int) bool {
		if doc.Revisions[i].ID != doc.Revisions[j].ID {
			return doc.Revisions[i].ID < doc.Revisions[j].ID
		}
		return doc.Revisions[i].Revision < doc.Revisions[j].Revision
	})
	for _, entry := range w.suppressions {
		doc.Suppressions = append(doc.Suppressions, entry.scope)
	}
	return json.Marshal(doc)
}

// Restore replaces the whole window state from a snapshot.
func (w *ThreatIndicatorWindow) Restore(data []byte) error {
	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	revisions := make(map[string]map[int]*indicatorState)
	seen := make(map[string]struct{})
	for _, saved := range doc.Revisions {
		id := strings.TrimSpace(saved.ID)
		kind := strings.TrimSpace(saved.Kind)
		value := strings.TrimSpace(saved.Value)
		if id == "" || !validIndicatorKind(kind) || value == "" {
			return ErrBadSnapshot
		}
		if saved.Confidence < 1 || saved.Confidence > 100 {
			return ErrBadSnapshot
		}
		if !saved.ValidUntil.After(saved.ValidFrom) {
			return ErrBadSnapshot
		}
		uniqueKey := id + "\x00" + strconv.Itoa(saved.Revision)
		if _, duplicate := seen[uniqueKey]; duplicate {
			return ErrBadSnapshot
		}
		seen[uniqueKey] = struct{}{}

		record := IndicatorRecord{
			ID:         id,
			Revision:   saved.Revision,
			Kind:       kind,
			Value:      value,
			Confidence: saved.Confidence,
			ValidFrom:  saved.ValidFrom,
			ValidUntil: saved.ValidUntil,
			Tenant:     strings.TrimSpace(saved.Tenant),
			Hosts:      cleanHosts(saved.Hosts),
			Status:     IndicatorActive,
			Hits:       saved.Hits,
		}
		state := &indicatorState{
			record:       record,
			withdrawn:    saved.Withdrawn,
			retiredAt:    saved.RetiredAt,
			supersededAt: saved.SupersededAt,
		}
		if saved.Withdrawn {
			state.record.Status = IndicatorWithdrawn
		}
		if revisions[id] == nil {
			revisions[id] = make(map[int]*indicatorState)
		}
		revisions[id][saved.Revision] = state
	}

	current := make(map[string]int, len(doc.Current))
	for id, revision := range doc.Current {
		id = strings.TrimSpace(id)
		revisionStates, ok := revisions[id]
		if !ok {
			return ErrBadSnapshot
		}
		if _, ok := revisionStates[revision]; !ok {
			return ErrBadSnapshot
		}
		current[id] = revision
	}
	for id := range revisions {
		if _, ok := current[id]; !ok {
			return ErrBadSnapshot
		}
	}

	suppressions := make([]suppressionEntry, 0, len(doc.Suppressions))
	for _, saved := range doc.Suppressions {
		host := strings.TrimSpace(saved.Host)
		tenant := strings.TrimSpace(saved.Tenant)
		if host == "" && tenant == "" || saved.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		saved.Host = host
		saved.Tenant = tenant
		saved.Kind = strings.TrimSpace(saved.Kind)
		saved.Reason = strings.TrimSpace(saved.Reason)
		suppressions = append(suppressions, suppressionEntry{scope: saved})
	}
	if doc.Matches < 0 || doc.Truncated < 0 {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.revisions = revisions
	w.curRev = current
	w.suppressions = suppressions
	w.now = doc.Now
	w.matchesTotal = doc.Matches
	w.truncated = doc.Truncated
	return nil
}
