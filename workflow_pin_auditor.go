package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Severity values used by audit findings.
const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
)

// Finding codes emitted by the auditor.
const (
	CodeUnpinnedAction    = "unpinned-action"
	CodeUntrustedSource   = "untrusted-source"
	CodeLocalAction       = "local-action"
	CodeSensitiveWrite    = "sensitive-trigger-write"
	CodeFindingsTruncated = "findings-truncated"
)

// Sentinel errors reported by the auditor.
var (
	ErrInvalidWorkflow = errors.New("invalid workflow")
	ErrInvalidPolicy   = errors.New("invalid audit policy")
	ErrInvalidWaiver   = errors.New("invalid waiver")
	ErrUnknownReport   = errors.New("report not found")
	ErrBadSnapshot     = errors.New("malformed auditor snapshot")
)

// AuditPolicy is the revisioned rule set used by the auditor.
type AuditPolicy struct {
	Revision          string
	RequireSHA        bool
	TrustedPublishers []string
	AllowLocalActions bool
	MaxFindings       int
	SensitiveTriggers []string
}

// StepSpec is one ordered workflow step.
type StepSpec struct {
	Index int
	Uses  string
	Run   string
}

// JobSpec is one workflow job.
type JobSpec struct {
	ID    string
	Steps []StepSpec
}

// WorkflowSpec is the audited workflow input.
type WorkflowSpec struct {
	ID          string
	Trigger     string
	Permissions map[string]string
	Jobs        []JobSpec
}

// Finding is one stable audit result.
type Finding struct {
	Code        string
	Severity    string
	StepIndex   int
	Target      string
	Fingerprint string
	Waived      bool
}

// AuditReport is the cached result for one workflow.
type AuditReport struct {
	WorkflowID     string
	WorkflowDigest string
	PolicyRevision string
	Findings       []Finding
	GeneratedAt    time.Time
}

// Waiver suppresses one finding fingerprint until an absolute time.
type Waiver struct {
	Fingerprint string
	Reason      string
	ExpiresAt   time.Time
}

// AuditorStats counts audits, findings and waivers.
type AuditorStats struct {
	Audits   int
	Findings int
	Waived   int
	Blocked  int
}

// WorkflowPinAuditor audits workflow action references against a policy.
type WorkflowPinAuditor struct {
	policy AuditPolicy
	now    time.Time
	mu     sync.Mutex
}

// NewWorkflowPinAuditor builds an auditor with the given policy.
func NewWorkflowPinAuditor(policy AuditPolicy) *WorkflowPinAuditor {
	return &WorkflowPinAuditor{policy: policy}
}

// Policy returns the active audit policy.
func (a *WorkflowPinAuditor) Policy() AuditPolicy {
	return a.policy
}

// SetPolicy replaces the policy; the revision must change.
func (a *WorkflowPinAuditor) SetPolicy(policy AuditPolicy) error {
	return errNotImplemented
}

// SetNow moves the module clock used for waiver expiry.
func (a *WorkflowPinAuditor) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// Audit evaluates one workflow and caches its report.
func (a *WorkflowPinAuditor) Audit(wf WorkflowSpec) (AuditReport, error) {
	return AuditReport{}, errNotImplemented
}

// Report returns the cached report of one workflow.
func (a *WorkflowPinAuditor) Report(workflowID string) (AuditReport, bool) {
	return AuditReport{}, false
}

// Waive registers a time-bound suppression for one finding fingerprint.
func (a *WorkflowPinAuditor) Waive(workflowID, fingerprint, reason string, ttl time.Duration) error {
	return errNotImplemented
}

// Waivers returns the live waivers of one workflow.
func (a *WorkflowPinAuditor) Waivers(workflowID string) []Waiver {
	return nil
}

// WorkflowCount returns the number of cached reports.
func (a *WorkflowPinAuditor) WorkflowCount() int {
	return 0
}

// Stats returns the counters of the auditor.
func (a *WorkflowPinAuditor) Stats() AuditorStats {
	return AuditorStats{}
}

// Snapshot exports reports, waivers, policy and counters.
func (a *WorkflowPinAuditor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole auditor state from a snapshot.
func (a *WorkflowPinAuditor) Restore(data []byte) error {
	return errNotImplemented
}
