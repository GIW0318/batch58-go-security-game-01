package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Exposure states.
const (
	ExposureOpen      = "open"
	ExposureVerified  = "verified"
	ExposureDismissed = "dismissed"
	ExposureRevoked   = "revoked"
)

// Sentinel errors reported by the secret exposure registry.
var (
	ErrInvalidFinding      = errors.New("invalid finding")
	ErrFingerprintConflict = errors.New("fingerprint reported with another rule")
	ErrExposureLimit       = errors.New("exposure budget reached")
	ErrLocationLimit       = errors.New("location budget reached")
	ErrUnknownFingerprint  = errors.New("fingerprint not registered")
	ErrInvalidEvidence     = errors.New("invalid verification evidence")
	ErrExposureRevoked     = errors.New("exposure already revoked")
	ErrExposureDismissed   = errors.New("exposure already dismissed")
	ErrNotVerified         = errors.New("exposure is not verified")
	ErrInvalidSuppression  = errors.New("invalid suppression")
	ErrSuppressionExists   = errors.New("suppression already registered")
	ErrUnknownSuppression  = errors.New("suppression not registered")
	ErrBadSnapshot         = errors.New("malformed exposure snapshot")
)

// ExposureConfig carries the hard limits of one registry.
type ExposureConfig struct {
	MaxExposures            int
	MaxLocationsPerExposure int
}

// Finding is one scanner hit.
type Finding struct {
	RuleID      string
	Fingerprint string
	Path        string
	Line        int
	Commit      string
}

// Location is one place a secret was observed.
type Location struct {
	Path   string
	Line   int
	Commit string
}

// Verification is one evidence-backed conclusion about an exposure.
type Verification struct {
	Evidence string
	Valid    bool
}

// Exposure is the merged record of one secret fingerprint.
type Exposure struct {
	Fingerprint string
	RuleID      string
	State       string
	Revision    int
	Locations   []Location
	Evidence    string
}

// Suppression hides findings under one path prefix until an absolute time.
type Suppression struct {
	ID         string
	RuleID     string
	PathPrefix string
	ExpiresAt  time.Time
}

// ExposureStats reports registry counters.
type ExposureStats struct {
	Exposures     int
	Locations     int
	Suppressions  int
	Reports       int
	Verifications int
}

// exposureRecord is the mutable internal form of one Exposure.
type exposureRecord struct {
	Fingerprint string
	RuleID      string
	State       string
	Revision    int
	Evidence    string
	Locations   []Location
}

// snapshotExposure is the JSON shape of one persisted exposure.
type snapshotExposure struct {
	Fingerprint string     `json:"fingerprint"`
	RuleID      string     `json:"rule"`
	State       string     `json:"state"`
	Revision    int        `json:"revision"`
	Evidence    string     `json:"evidence"`
	Locations   []Location `json:"locations"`
}

// snapshotData is the whole-registry payload written by Snapshot.
type snapshotData struct {
	Version      int                `json:"version"`
	Exposures    []snapshotExposure `json:"exposures"`
	Suppressions []Suppression      `json:"suppressions"`
	Stats        ExposureStats      `json:"stats"`
}

// SecretExposureRegistry merges findings by fingerprint, tracks the
// verification state machine and evaluates path suppressions.
type SecretExposureRegistry struct {
	cfg           ExposureConfig
	mu            sync.Mutex
	now           time.Time
	exposures     map[string]*exposureRecord
	suppressions  map[string]*Suppression
	reports       int
	verifications int
}

// NewSecretExposureRegistry builds an empty registry with the given limits.
func NewSecretExposureRegistry(cfg ExposureConfig) *SecretExposureRegistry {
	return &SecretExposureRegistry{
		cfg:          cfg,
		exposures:    make(map[string]*exposureRecord),
		suppressions: make(map[string]*Suppression),
	}
}

// Config returns the limits the registry was built with.
func (r *SecretExposureRegistry) Config() ExposureConfig {
	return r.cfg
}

// SetNow moves the logical clock used for suppression expiry.
func (r *SecretExposureRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validateFinding(finding Finding) error {
	if isBlank(finding.RuleID) || isBlank(finding.Fingerprint) ||
		isBlank(finding.Path) || isBlank(finding.Commit) || finding.Line <= 0 {
		return ErrInvalidFinding
	}
	return nil
}

func locationEqual(location Location, path string, line int, commit string) bool {
	return location.Path == path && location.Line == line && location.Commit == commit
}

func hasLocation(locations []Location, path string, line int, commit string) bool {
	for i := range locations {
		if locationEqual(locations[i], path, line, commit) {
			return true
		}
	}
	return false
}

func cloneLocations(locations []Location) []Location {
	cloned := make([]Location, len(locations))
	copy(cloned, locations)
	return cloned
}

func viewExposure(record *exposureRecord) Exposure {
	return Exposure{
		Fingerprint: record.Fingerprint,
		RuleID:      record.RuleID,
		State:       record.State,
		Revision:    record.Revision,
		Locations:   cloneLocations(record.Locations),
		Evidence:    record.Evidence,
	}
}

func validState(state string) bool {
	switch state {
	case ExposureOpen, ExposureVerified, ExposureDismissed, ExposureRevoked:
		return true
	default:
		return false
	}
}

// suppressionActiveAt reports whether one suppression hides a location of the
// given rule and path at the supplied logical time. Expiry is absolute and
// strict: the rule is live only while now is before ExpiresAt.
func suppressionActiveAt(suppression *Suppression, ruleID, path string, now time.Time) bool {
	if !now.Before(suppression.ExpiresAt) {
		return false
	}
	if suppression.RuleID != "*" && suppression.RuleID != ruleID {
		return false
	}
	return strings.HasPrefix(path, suppression.PathPrefix)
}

// locationVisibleLocked reports whether a location is not hidden by any live
// suppression. The caller must hold r.mu.
func (r *SecretExposureRegistry) locationVisibleLocked(ruleID string, location Location, now time.Time) bool {
	for _, suppression := range r.suppressions {
		if suppressionActiveAt(suppression, ruleID, location.Path, now) {
			return false
		}
	}
	return true
}

// Report records one scanner finding and merges it by fingerprint.
func (r *SecretExposureRegistry) Report(f Finding) (Exposure, error) {
	if err := validateFinding(f); err != nil {
		return Exposure{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	record, exists := r.exposures[f.Fingerprint]
	if !exists {
		if r.cfg.MaxExposures > 0 && len(r.exposures) >= r.cfg.MaxExposures {
			return Exposure{}, ErrExposureLimit
		}
		record = &exposureRecord{
			Fingerprint: f.Fingerprint,
			RuleID:      f.RuleID,
			State:       ExposureOpen,
			Revision:    1,
			Locations: []Location{{
				Path:   f.Path,
				Line:   f.Line,
				Commit: f.Commit,
			}},
		}
		r.exposures[f.Fingerprint] = record
		r.reports++
		return viewExposure(record), nil
	}

	if record.RuleID != f.RuleID {
		return Exposure{}, ErrFingerprintConflict
	}

	// Dismissed and revoked records are terminal conclusions: every further
	// hit is absorbed and never appends a location or advances the revision.
	if record.State == ExposureDismissed || record.State == ExposureRevoked {
		r.reports++
		return viewExposure(record), nil
	}

	// An exact (path, line, commit) hit is a duplicate scan: idempotent.
	if hasLocation(record.Locations, f.Path, f.Line, f.Commit) {
		r.reports++
		return viewExposure(record), nil
	}

	if r.cfg.MaxLocationsPerExposure > 0 && len(record.Locations) >= r.cfg.MaxLocationsPerExposure {
		return Exposure{}, ErrLocationLimit
	}

	record.Locations = append(record.Locations, Location{
		Path:   f.Path,
		Line:   f.Line,
		Commit: f.Commit,
	})
	record.Revision++
	r.reports++
	return viewExposure(record), nil
}

// Lookup returns one exposure by fingerprint.
func (r *SecretExposureRegistry) Lookup(fingerprint string) (Exposure, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.exposures[fingerprint]
	if !ok {
		return Exposure{}, false
	}
	return viewExposure(record), true
}

// Locations returns the recorded locations of one fingerprint, including
// locations that are currently hidden by suppressions.
func (r *SecretExposureRegistry) Locations(fingerprint string) []Location {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.exposures[fingerprint]
	if !ok {
		return nil
	}
	return cloneLocations(record.Locations)
}

// Verify applies one evidence-backed conclusion to an exposure.
func (r *SecretExposureRegistry) Verify(fingerprint string, v Verification) (Exposure, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.exposures[fingerprint]
	if !ok {
		return Exposure{}, ErrUnknownFingerprint
	}
	if isBlank(v.Evidence) {
		return Exposure{}, ErrInvalidEvidence
	}
	switch record.State {
	case ExposureRevoked:
		return Exposure{}, ErrExposureRevoked
	case ExposureDismissed:
		return Exposure{}, ErrExposureDismissed
	}

	if v.Valid {
		record.State = ExposureVerified
	} else {
		record.State = ExposureDismissed
	}
	record.Evidence = v.Evidence
	record.Revision++
	r.verifications++
	return viewExposure(record), nil
}

// Revoke marks one verified exposure as revoked.
func (r *SecretExposureRegistry) Revoke(fingerprint string) (Exposure, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.exposures[fingerprint]
	if !ok {
		return Exposure{}, ErrUnknownFingerprint
	}
	switch record.State {
	case ExposureRevoked:
		return Exposure{}, ErrExposureRevoked
	case ExposureVerified:
		record.State = ExposureRevoked
		record.Revision++
		return viewExposure(record), nil
	default:
		return Exposure{}, ErrNotVerified
	}
}

// Suppress registers one path-prefix suppression with an absolute expiry.
func (r *SecretExposureRegistry) Suppress(s Suppression) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(s.ID) || isBlank(s.RuleID) || isBlank(s.PathPrefix) || !s.ExpiresAt.After(r.now) {
		return ErrInvalidSuppression
	}
	if _, exists := r.suppressions[s.ID]; exists {
		return ErrSuppressionExists
	}
	suppression := s
	r.suppressions[s.ID] = &suppression
	return nil
}

// RemoveSuppression removes one suppression by identifier.
func (r *SecretExposureRegistry) RemoveSuppression(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.suppressions[id]; !ok {
		return ErrUnknownSuppression
	}
	delete(r.suppressions, id)
	return nil
}

// ActiveFindings lists open or verified exposures with at least one currently
// visible location, sorted by fingerprint ascending. Visibility is recomputed
// from the logical clock on every call instead of relying on a sweep.
func (r *SecretExposureRegistry) ActiveFindings() []Exposure {
	r.mu.Lock()
	defer r.mu.Unlock()

	active := make([]Exposure, 0, len(r.exposures))
	for _, record := range r.exposures {
		if record.State != ExposureOpen && record.State != ExposureVerified {
			continue
		}
		visible := false
		for i := range record.Locations {
			if r.locationVisibleLocked(record.RuleID, record.Locations[i], r.now) {
				visible = true
				break
			}
		}
		if visible {
			active = append(active, viewExposure(record))
		}
	}
	sort.Slice(active, func(i, j int) bool {
		return active[i].Fingerprint < active[j].Fingerprint
	})
	return active
}

// SweepExpired removes suppressions whose absolute expiry has been reached and
// returns how many were removed. Repeated sweeps return zero.
func (r *SecretExposureRegistry) SweepExpired() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for id, suppression := range r.suppressions {
		if !r.now.Before(suppression.ExpiresAt) {
			delete(r.suppressions, id)
			removed++
		}
	}
	return removed
}

func (r *SecretExposureRegistry) statsLocked() ExposureStats {
	locationCount := 0
	for _, record := range r.exposures {
		locationCount += len(record.Locations)
	}
	return ExposureStats{
		Exposures:     len(r.exposures),
		Locations:     locationCount,
		Suppressions:  len(r.suppressions),
		Reports:       r.reports,
		Verifications: r.verifications,
	}
}

// Stats reports registry counters.
func (r *SecretExposureRegistry) Stats() ExposureStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statsLocked()
}

// Snapshot exports exposures, suppressions and audit counters.
func (r *SecretExposureRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotData{
		Version:      1,
		Exposures:    make([]snapshotExposure, 0, len(r.exposures)),
		Suppressions: make([]Suppression, 0, len(r.suppressions)),
		Stats:        r.statsLocked(),
	}

	fingerprints := make([]string, 0, len(r.exposures))
	for fingerprint := range r.exposures {
		fingerprints = append(fingerprints, fingerprint)
	}
	sort.Strings(fingerprints)
	for _, fingerprint := range fingerprints {
		record := r.exposures[fingerprint]
		payload.Exposures = append(payload.Exposures, snapshotExposure{
			Fingerprint: record.Fingerprint,
			RuleID:      record.RuleID,
			State:       record.State,
			Revision:    record.Revision,
			Evidence:    record.Evidence,
			Locations:   cloneLocations(record.Locations),
		})
	}

	ids := make([]string, 0, len(r.suppressions))
	for id := range r.suppressions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		payload.Suppressions = append(payload.Suppressions, *r.suppressions[id])
	}

	return json.MarshalIndent(payload, "", "  ")
}

// Restore replaces the whole registry from a snapshot. A malformed payload
// returns ErrBadSnapshot and leaves the current registry unchanged.
func (r *SecretExposureRegistry) Restore(data []byte) error {
	var payload snapshotData
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	exposures := make(map[string]*exposureRecord, len(payload.Exposures))
	for i := range payload.Exposures {
		item := payload.Exposures[i]
		if isBlank(item.Fingerprint) || isBlank(item.RuleID) ||
			!validState(item.State) || item.Revision < 1 || len(item.Locations) == 0 {
			return ErrBadSnapshot
		}
		for _, location := range item.Locations {
			if isBlank(location.Path) || isBlank(location.Commit) || location.Line <= 0 {
				return ErrBadSnapshot
			}
		}
		if _, duplicated := exposures[item.Fingerprint]; duplicated {
			return ErrBadSnapshot
		}
		exposures[item.Fingerprint] = &exposureRecord{
			Fingerprint: item.Fingerprint,
			RuleID:      item.RuleID,
			State:       item.State,
			Revision:    item.Revision,
			Evidence:    item.Evidence,
			Locations:   cloneLocations(item.Locations),
		}
	}

	suppressions := make(map[string]*Suppression, len(payload.Suppressions))
	for _, item := range payload.Suppressions {
		if isBlank(item.ID) || isBlank(item.RuleID) || isBlank(item.PathPrefix) || item.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, duplicated := suppressions[item.ID]; duplicated {
			return ErrBadSnapshot
		}
		suppression := item
		suppressions[item.ID] = &suppression
	}

	r.mu.Lock()
	r.exposures = exposures
	r.suppressions = suppressions
	r.reports = payload.Stats.Reports
	r.verifications = payload.Stats.Verifications
	r.mu.Unlock()
	return nil
}
