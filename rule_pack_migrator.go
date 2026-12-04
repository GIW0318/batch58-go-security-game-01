package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the migrator.
var (
	ErrInvalidRule    = errors.New("invalid rule")
	ErrRuleExists     = errors.New("rule already exists")
	ErrUnknownRule    = errors.New("unknown rule")
	ErrInvalidFinding = errors.New("invalid finding")
	ErrFindingExists  = errors.New("finding already exists")
	ErrUnknownFinding = errors.New("unknown finding")
	ErrWaiverExists   = errors.New("waiver already exists")
	ErrInvalidWaiver  = errors.New("invalid waiver")
	ErrWaiverExpired  = errors.New("waiver already expired")
	ErrPackVersion    = errors.New("pack version mismatch")
	ErrPlanIncomplete = errors.New("migration plan incomplete")
	ErrPlanTooLarge   = errors.New("migration plan too large")
	ErrMappingInvalid = errors.New("mapping invalid")
	ErrBadSnapshot    = errors.New("malformed snapshot")
)

// Severity values accepted for rules and findings.
const (
	SeverityLow      = "low"
	SeverityMedium   = "medium"
	SeverityHigh     = "high"
	SeverityCritical = "critical"
)

// Mapping kinds.
const (
	MappingRename = "rename"
	MappingMerge  = "merge"
	MappingSplit  = "split"
	MappingRetire = "retire"
)

// Finding status values and the close reason used for retired rules.
const (
	FindingOpen        = "open"
	FindingClosed      = "closed"
	CloseReasonRetired = "rule-retired"
)

// MigratorConfig carries the hard limits of one migration.
type MigratorConfig struct {
	MaxSuccessorsPerRule int
	MaxMigrationEntries  int
}

// RuleRecord is one detection rule in a given pack version.
type RuleRecord struct {
	RuleID      string
	PackVersion int
	Severity    string
}

// Finding is one detection conclusion keyed by rule and fingerprint.
type Finding struct {
	RuleID      string
	Fingerprint string
	Severity    string
	Status      string
	CloseReason string
}

// Waiver suppresses one finding until an absolute expiry time.
type Waiver struct {
	RuleID      string
	Fingerprint string
	ExpiresAt   time.Time
}

// RuleMapping rewrites one old rule into zero or more new rules.
type RuleMapping struct {
	OldRuleID string
	Kind      string
	NewRules  []RuleRecord
}

// MigrationPlan is one single-step pack upgrade.
type MigrationPlan struct {
	FromVersion int
	ToVersion   int
	Mappings    []RuleMapping
}

// MigrationResult reports what one migration rewrote.
type MigrationResult struct {
	FromVersion    int
	ToVersion      int
	FindingsMoved  int
	FindingsMerged int
	FindingsClosed int
	WaiversMoved   int
	WaiversDropped int
}

type entryKey struct {
	RuleID      string
	Fingerprint string
}

type rulePackSnapshot struct {
	Version  int
	Rules    []RuleRecord
	Findings []Finding
	Waivers  []Waiver
}

// RulePackMigrator owns the versioned rule catalog, findings and waivers.
type RulePackMigrator struct {
	cfg MigratorConfig
	now time.Time

	mu       sync.Mutex
	version  int
	rules    map[string]RuleRecord
	findings map[entryKey]Finding
	waivers  map[entryKey]Waiver
}

// NewRulePackMigrator builds an empty catalog at pack version one.
func NewRulePackMigrator(cfg MigratorConfig) *RulePackMigrator {
	if cfg.MaxSuccessorsPerRule <= 0 {
		cfg.MaxSuccessorsPerRule = 8
	}
	if cfg.MaxMigrationEntries <= 0 {
		cfg.MaxMigrationEntries = 256
	}
	return &RulePackMigrator{
		cfg:      cfg,
		version:  1,
		rules:    make(map[string]RuleRecord),
		findings: make(map[entryKey]Finding),
		waivers:  make(map[entryKey]Waiver),
	}
}

// Config returns the limits the migrator was built with.
func (m *RulePackMigrator) Config() MigratorConfig {
	return m.cfg
}

// SetNow moves the module clock used for waiver expiry decisions.
func (m *RulePackMigrator) SetNow(now time.Time) {
	m.mu.Lock()
	m.now = now
	m.mu.Unlock()
}

// CurrentVersion returns the active pack version.
func (m *RulePackMigrator) CurrentVersion() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

// RuleCount returns how many rule records the catalog holds.
func (m *RulePackMigrator) RuleCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rules)
}

// FindingCount returns how many findings the catalog holds.
func (m *RulePackMigrator) FindingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.findings)
}

// WaiverCount returns how many waivers the catalog holds.
func (m *RulePackMigrator) WaiverCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.waivers)
}

func validSeverity(severity string) bool {
	switch severity {
	case SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return true
	default:
		return false
	}
}

func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func validRule(rule RuleRecord) bool {
	return validID(rule.RuleID) && validSeverity(rule.Severity)
}

func validFindingStatus(status string) bool {
	return status == FindingOpen || status == FindingClosed
}

// RegisterRule adds one rule to the active pack version.
func (m *RulePackMigrator) RegisterRule(rule RuleRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !validRule(rule) || rule.PackVersion != m.version {
		return ErrInvalidRule
	}
	if _, ok := m.rules[rule.RuleID]; ok {
		return ErrRuleExists
	}
	m.rules[rule.RuleID] = rule
	return nil
}

// AddFinding adds one detection conclusion for a known rule.
func (m *RulePackMigrator) AddFinding(f Finding) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !validID(f.RuleID) || !validID(f.Fingerprint) {
		return ErrInvalidFinding
	}
	rule, ok := m.rules[f.RuleID]
	if !ok {
		return ErrUnknownRule
	}
	key := entryKey{RuleID: f.RuleID, Fingerprint: f.Fingerprint}
	if _, ok := m.findings[key]; ok {
		return ErrFindingExists
	}

	status := f.Status
	if status == "" {
		status = FindingOpen
	}
	if !validFindingStatus(status) {
		return ErrInvalidFinding
	}

	f.Severity = rule.Severity
	f.Status = status
	m.findings[key] = f
	return nil
}

// AddWaiver adds one unexpired waiver for a known finding.
func (m *RulePackMigrator) AddWaiver(w Waiver) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !validID(w.RuleID) || !validID(w.Fingerprint) {
		return ErrInvalidWaiver
	}
	key := entryKey{RuleID: w.RuleID, Fingerprint: w.Fingerprint}
	if _, ok := m.findings[key]; !ok {
		return ErrUnknownFinding
	}
	if !w.ExpiresAt.After(m.now) {
		return ErrWaiverExpired
	}
	if _, ok := m.waivers[key]; ok {
		return ErrWaiverExists
	}
	m.waivers[key] = w
	return nil
}

// LookupFinding returns one finding by rule and fingerprint.
func (m *RulePackMigrator) LookupFinding(ruleID, fingerprint string) (Finding, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	finding, ok := m.findings[entryKey{RuleID: ruleID, Fingerprint: fingerprint}]
	return finding, ok
}

// LookupWaiver returns one waiver by rule and fingerprint.
func (m *RulePackMigrator) LookupWaiver(ruleID, fingerprint string) (Waiver, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	waiver, ok := m.waivers[entryKey{RuleID: ruleID, Fingerprint: fingerprint}]
	return waiver, ok
}

func validMappingKind(kind string) bool {
	switch kind {
	case MappingRename, MappingMerge, MappingSplit, MappingRetire:
		return true
	default:
		return false
	}
}

// Apply performs one single-step migration atomically.
func (m *RulePackMigrator) Apply(plan MigrationPlan) (MigrationResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if plan.FromVersion != m.version || plan.ToVersion != m.version+1 {
		return MigrationResult{}, ErrPackVersion
	}
	if len(plan.Mappings) > m.cfg.MaxMigrationEntries {
		return MigrationResult{}, ErrPlanTooLarge
	}

	current := 0
	for _, rule := range m.rules {
		if rule.PackVersion == m.version {
			current++
		}
	}

	type targetOwner struct {
		kind string
	}
	mappingByOld := make(map[string]RuleMapping, current)
	targetOwners := make(map[string]targetOwner)
	newRules := make(map[string]RuleRecord)
	for _, mapping := range plan.Mappings {
		if !validID(mapping.OldRuleID) {
			return MigrationResult{}, ErrMappingInvalid
		}
		rule, ok := m.rules[mapping.OldRuleID]
		if !ok || rule.PackVersion != m.version {
			return MigrationResult{}, ErrMappingInvalid
		}
		if _, ok := mappingByOld[mapping.OldRuleID]; ok {
			return MigrationResult{}, ErrMappingInvalid
		}
		if !validMappingKind(mapping.Kind) {
			return MigrationResult{}, ErrMappingInvalid
		}

		switch mapping.Kind {
		case MappingRetire:
			if len(mapping.NewRules) != 0 {
				return MigrationResult{}, ErrMappingInvalid
			}
		default:
			if len(mapping.NewRules) == 0 || len(mapping.NewRules) > m.cfg.MaxSuccessorsPerRule {
				return MigrationResult{}, ErrMappingInvalid
			}
		}

		withinMapping := make(map[string]struct{}, len(mapping.NewRules))
		for _, rule := range mapping.NewRules {
			if !validRule(rule) || rule.PackVersion != plan.ToVersion {
				return MigrationResult{}, ErrMappingInvalid
			}
			if _, ok := m.rules[rule.RuleID]; ok {
				return MigrationResult{}, ErrMappingInvalid
			}
			if _, ok := withinMapping[rule.RuleID]; ok {
				return MigrationResult{}, ErrMappingInvalid
			}
			withinMapping[rule.RuleID] = struct{}{}

			if owner, ok := targetOwners[rule.RuleID]; ok {
				if owner.kind != MappingMerge || mapping.Kind != MappingMerge {
					return MigrationResult{}, ErrMappingInvalid
				}
			} else {
				targetOwners[rule.RuleID] = targetOwner{kind: mapping.Kind}
			}
			newRules[rule.RuleID] = rule
		}
		mappingByOld[mapping.OldRuleID] = mapping
	}
	if len(mappingByOld) != current {
		return MigrationResult{}, ErrPlanIncomplete
	}

	result := MigrationResult{FromVersion: plan.FromVersion, ToVersion: plan.ToVersion}
	newFindings := make(map[entryKey]Finding, len(m.findings))
	newWaivers := make(map[entryKey]Waiver, len(m.waivers))

	mergeFinding := func(key entryKey, finding Finding) {
		current, exists := newFindings[key]
		if !exists {
			newFindings[key] = finding
			return
		}
		result.FindingsMerged++
		if current.Status == FindingOpen || finding.Status == FindingOpen {
			current.Status = FindingOpen
			current.CloseReason = ""
			newFindings[key] = current
		}
	}

	for key, finding := range m.findings {
		mapping, active := mappingByOld[key.RuleID]
		if !active {
			newFindings[key] = finding
			continue
		}
		if mapping.Kind == MappingRetire {
			finding.Status = FindingClosed
			finding.CloseReason = CloseReasonRetired
			newFindings[key] = finding
			result.FindingsClosed++
			continue
		}

		result.FindingsMoved++
		for _, target := range mapping.NewRules {
			copied := Finding{
				RuleID:      target.RuleID,
				Fingerprint: finding.Fingerprint,
				Severity:    target.Severity,
				Status:      finding.Status,
				CloseReason: finding.CloseReason,
			}
			mergeFinding(entryKey{RuleID: target.RuleID, Fingerprint: finding.Fingerprint}, copied)
		}
	}

	for key, waiver := range m.waivers {
		mapping, active := mappingByOld[key.RuleID]
		if !active {
			newWaivers[key] = waiver
			continue
		}
		if !waiver.ExpiresAt.After(m.now) {
			result.WaiversDropped++
			continue
		}
		if mapping.Kind == MappingRetire {
			result.WaiversDropped++
			continue
		}

		result.WaiversMoved++
		for _, target := range mapping.NewRules {
			targetKey := entryKey{RuleID: target.RuleID, Fingerprint: waiver.Fingerprint}
			existing, exists := newWaivers[targetKey]
			if !exists {
				newWaivers[targetKey] = Waiver{
					RuleID:      target.RuleID,
					Fingerprint: waiver.Fingerprint,
					ExpiresAt:   waiver.ExpiresAt,
				}
				continue
			}

			if waiver.ExpiresAt.Before(existing.ExpiresAt) {
				newWaivers[targetKey] = Waiver{
					RuleID:      target.RuleID,
					Fingerprint: waiver.Fingerprint,
					ExpiresAt:   waiver.ExpiresAt,
				}
			}
		}
	}

	for id, rule := range newRules {
		m.rules[id] = rule
	}
	m.findings = newFindings
	m.waivers = newWaivers
	m.version = plan.ToVersion
	return result, nil
}

// Snapshot exports the version, catalog, findings and waivers.
func (m *RulePackMigrator) Snapshot() ([]byte, error) {
	m.mu.Lock()
	data := rulePackSnapshot{
		Version:  m.version,
		Rules:    make([]RuleRecord, 0, len(m.rules)),
		Findings: make([]Finding, 0, len(m.findings)),
		Waivers:  make([]Waiver, 0, len(m.waivers)),
	}
	for _, rule := range m.rules {
		data.Rules = append(data.Rules, rule)
	}
	for _, finding := range m.findings {
		data.Findings = append(data.Findings, finding)
	}
	for _, waiver := range m.waivers {
		data.Waivers = append(data.Waivers, waiver)
	}
	m.mu.Unlock()

	sort.Slice(data.Rules, func(i, j int) bool {
		return data.Rules[i].RuleID < data.Rules[j].RuleID
	})
	sort.Slice(data.Findings, func(i, j int) bool {
		if data.Findings[i].RuleID != data.Findings[j].RuleID {
			return data.Findings[i].RuleID < data.Findings[j].RuleID
		}
		return data.Findings[i].Fingerprint < data.Findings[j].Fingerprint
	})
	sort.Slice(data.Waivers, func(i, j int) bool {
		if data.Waivers[i].RuleID != data.Waivers[j].RuleID {
			return data.Waivers[i].RuleID < data.Waivers[j].RuleID
		}
		return data.Waivers[i].Fingerprint < data.Waivers[j].Fingerprint
	})

	return json.Marshal(data)
}

func snapshotState(data rulePackSnapshot) (int, map[string]RuleRecord, map[entryKey]Finding, map[entryKey]Waiver, error) {
	if data.Version < 1 {
		return 0, nil, nil, nil, ErrBadSnapshot
	}

	rules := make(map[string]RuleRecord, len(data.Rules))
	for _, rule := range data.Rules {
		if !validRule(rule) || rule.PackVersion < 1 || rule.PackVersion > data.Version {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := rules[rule.RuleID]; ok {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		rules[rule.RuleID] = rule
	}

	findings := make(map[entryKey]Finding, len(data.Findings))
	for _, finding := range data.Findings {
		if _, ok := rules[finding.RuleID]; !ok || !validID(finding.Fingerprint) || !validFindingStatus(finding.Status) {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		key := entryKey{RuleID: finding.RuleID, Fingerprint: finding.Fingerprint}
		if _, ok := findings[key]; ok {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		findings[key] = finding
	}

	waivers := make(map[entryKey]Waiver, len(data.Waivers))
	for _, waiver := range data.Waivers {
		if !validID(waiver.RuleID) || !validID(waiver.Fingerprint) {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		key := entryKey{RuleID: waiver.RuleID, Fingerprint: waiver.Fingerprint}
		if _, ok := findings[key]; !ok {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := waivers[key]; ok {
			return 0, nil, nil, nil, ErrBadSnapshot
		}
		waivers[key] = waiver
	}

	return data.Version, rules, findings, waivers, nil
}

// Restore replaces the whole catalog from a snapshot.
func (m *RulePackMigrator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var decoded rulePackSnapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		return ErrBadSnapshot
	}
	version, rules, findings, waivers, err := snapshotState(decoded)
	if err != nil {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	m.version = version
	m.rules = rules
	m.findings = findings
	m.waivers = waivers
	m.mu.Unlock()
	return nil
}
