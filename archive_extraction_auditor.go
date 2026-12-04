package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the extraction auditor.
var (
	ErrInvalidPlanID = errors.New("invalid plan identifier")
	ErrInvalidPlan   = errors.New("plan has no entries")
	ErrInvalidRoot   = errors.New("invalid extraction root")
	ErrPlanExists    = errors.New("plan already exists with different entries")
	ErrPlanNotFound  = errors.New("plan not found")
	ErrPlanRejected  = errors.New("plan has rejected entries")
	ErrPlanState     = errors.New("plan is in the wrong state")
	ErrBadSnapshot   = errors.New("malformed extraction snapshot")
)

// Entry kind values.
const (
	EntryFile     = "file"
	EntryDir      = "dir"
	EntrySymlink  = "symlink"
	EntryHardlink = "hardlink"
)

// Plan status values.
const (
	PlanPending   = "pending"
	PlanCommitted = "committed"
	PlanRejected  = "rejected"
	PlanAborted   = "aborted"
)

// ArchiveAuditConfig carries the root and the extraction budgets.
type ArchiveAuditConfig struct {
	Root          string
	MaxEntries    int
	MaxTotalBytes int64
	MaxDepth      int
	MaxLinkHops   int
	CaseFold      bool
}

// ArchiveEntry is one declared archive member.
type ArchiveEntry struct {
	Name   string
	Kind   string
	Target string
	Size   int64
	Mode   uint32
}

// ResolvedEntry is an accepted member with its final on-disk landing point.
type ResolvedEntry struct {
	Name     string
	Kind     string
	Resolved string
	Target   string
	Size     int64
	Mode     uint32
}

// Rejection records why one declared member was refused.
type Rejection struct {
	Name   string
	Code   string
	Detail string
}

// AuditReport is the complete audit result for one plan.
type AuditReport struct {
	PlanID     string
	Status     string
	Entries    []ResolvedEntry
	Rejections []Rejection
	TotalBytes int64
}

// ArchiveExtractionAuditor audits extraction manifests before they are committed.
type ArchiveExtractionAuditor struct {
	cfg ArchiveAuditConfig
	mu  sync.Mutex
}

// NewArchiveExtractionAuditor builds an auditor with the given root and budgets.
func NewArchiveExtractionAuditor(cfg ArchiveAuditConfig) *ArchiveExtractionAuditor {
	return &ArchiveExtractionAuditor{cfg: cfg}
}

// Config returns the auditor configuration.
func (a *ArchiveExtractionAuditor) Config() ArchiveAuditConfig {
	return a.cfg
}

// BeginPlan audits a declared member list and records the resulting plan.
func (a *ArchiveExtractionAuditor) BeginPlan(planID string, entries []ArchiveEntry) (AuditReport, error) {
	return AuditReport{}, errNotImplemented
}

// Commit marks a clean pending plan as committed.
func (a *ArchiveExtractionAuditor) Commit(planID string) error {
	return errNotImplemented
}

// Abort discards a pending plan.
func (a *ArchiveExtractionAuditor) Abort(planID string) error {
	return errNotImplemented
}

// Report returns the stored report for one plan.
func (a *ArchiveExtractionAuditor) Report(planID string) (AuditReport, bool) {
	return AuditReport{}, false
}

// PlanCount returns the number of audited plans.
func (a *ArchiveExtractionAuditor) PlanCount() int {
	return 0
}

// CommittedCount returns the number of committed plans.
func (a *ArchiveExtractionAuditor) CommittedCount() int {
	return 0
}

// Snapshot exports every plan and its immutable report.
func (a *ArchiveExtractionAuditor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces all plans from a snapshot.
func (a *ArchiveExtractionAuditor) Restore(data []byte) error {
	return errNotImplemented
}
