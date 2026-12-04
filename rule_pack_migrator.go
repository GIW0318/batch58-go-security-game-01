package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// RulePackMigrator owns the versioned rule catalog, findings and waivers.
type RulePackMigrator struct {
	cfg MigratorConfig
	now time.Time
	mu  sync.Mutex
}

// NewRulePackMigrator builds an empty catalog at pack version one.
func NewRulePackMigrator(cfg MigratorConfig) *RulePackMigrator {
	if cfg.MaxSuccessorsPerRule <= 0 {
		cfg.MaxSuccessorsPerRule = 8
	}
	if cfg.MaxMigrationEntries <= 0 {
		cfg.MaxMigrationEntries = 256
	}
	return &RulePackMigrator{cfg: cfg}
}

// Config returns the limits the migrator was built with.
func (m *RulePackMigrator) Config() MigratorConfig {
	return m.cfg
}

// SetNow moves the module clock used for waiver expiry decisions.
func (m *RulePackMigrator) SetNow(now time.Time) {
	m.now = now
}

// CurrentVersion returns the active pack version.
func (m *RulePackMigrator) CurrentVersion() int {
	return 0
}

// RuleCount returns how many rule records the catalog holds.
func (m *RulePackMigrator) RuleCount() int {
	return 0
}

// FindingCount returns how many findings the catalog holds.
func (m *RulePackMigrator) FindingCount() int {
	return 0
}

// WaiverCount returns how many waivers the catalog holds.
func (m *RulePackMigrator) WaiverCount() int {
	return 0
}

// RegisterRule adds one rule to the active pack version.
func (m *RulePackMigrator) RegisterRule(rule RuleRecord) error {
	return errNotImplemented
}

// AddFinding adds one detection conclusion for a known rule.
func (m *RulePackMigrator) AddFinding(f Finding) error {
	return errNotImplemented
}

// AddWaiver adds one unexpired waiver for a known finding.
func (m *RulePackMigrator) AddWaiver(w Waiver) error {
	return errNotImplemented
}

// LookupFinding returns one finding by rule and fingerprint.
func (m *RulePackMigrator) LookupFinding(ruleID, fingerprint string) (Finding, bool) {
	return Finding{}, false
}

// LookupWaiver returns one waiver by rule and fingerprint.
func (m *RulePackMigrator) LookupWaiver(ruleID, fingerprint string) (Waiver, bool) {
	return Waiver{}, false
}

// Apply performs one single-step migration atomically.
func (m *RulePackMigrator) Apply(plan MigrationPlan) (MigrationResult, error) {
	return MigrationResult{}, errNotImplemented
}

// Snapshot exports the version, catalog, findings and waivers.
func (m *RulePackMigrator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole catalog from a snapshot.
func (m *RulePackMigrator) Restore(data []byte) error {
	return errNotImplemented
}
