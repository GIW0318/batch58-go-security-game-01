package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the privacy impact registry.
var (
	ErrInvalidActivity      = errors.New("invalid processing activity")
	ErrActivityExists       = errors.New("activity version already registered")
	ErrStaleActivityVersion = errors.New("activity version does not advance")
	ErrActivityNotFound     = errors.New("processing activity not found")
	ErrInvalidAssessment    = errors.New("invalid assessment request")
	ErrAssessmentExists     = errors.New("assessment identifier already used")
	ErrVersionMismatch      = errors.New("assessment does not target the current activity version")
	ErrActiveAssessment     = errors.New("an active assessment already exists for this version")
	ErrAssessmentNotFound   = errors.New("assessment not found")
	ErrAlreadyDecided       = errors.New("assessment already has a decision")
	ErrAssessmentSuperseded = errors.New("assessment was superseded by a newer activity version")
	ErrInvalidDecision      = errors.New("invalid decision or condition")
	ErrConditionsRequired   = errors.New("high risk approval requires a condition")
	ErrConditionBudget      = errors.New("condition budget exhausted")
	ErrBadSnapshot          = errors.New("malformed privacy registry snapshot")
)

// Activity states returned by Status.
const (
	ActivityUnassessed   = "unassessed"
	ActivityUnderReview  = "under_assessment"
	ActivityApproved     = "approved"
	ActivityReassessment = "reassessment_required"
	ActivityExpired      = "expired"
)

// Assessment states.
const (
	AssessmentSubmitted  = "submitted"
	AssessmentApproved   = "approved"
	AssessmentRejected   = "rejected"
	AssessmentSuperseded = "superseded"
	AssessmentExpired    = "expired"
)

// PrivacyConfig carries the condition budget.
type PrivacyConfig struct {
	MaxConditions int
}

// ProcessingActivity is one version of a data processing activity.
type ProcessingActivity struct {
	ActivityID  string
	Version     int
	RiskLevel   string
	DataClasses []string
}

// AssessmentRequest asks to open one assessment for the current activity
// version.
type AssessmentRequest struct {
	AssessmentID    string
	ActivityID      string
	ActivityVersion int
	Assessor        string
	Measures        []string
}

// PrivacyCondition is one approval condition with an absolute expiry.
type PrivacyCondition struct {
	Code      string
	ExpiresAt time.Time
}

// DecisionRequest records one terminal decision on a submitted assessment.
type DecisionRequest struct {
	AssessmentID string
	Approver     string
	Outcome      string
	Conditions   []PrivacyCondition
}

// PrivacyAssessment is the stored assessment record.
type PrivacyAssessment struct {
	AssessmentID    string
	ActivityID      string
	ActivityVersion int
	Assessor        string
	Measures        []string
	State           string
	SubmittedAt     time.Time
	DecidedAt       time.Time
	Approver        string
	Outcome         string
	Conditions      []PrivacyCondition
	SupersededBy    string
}

// ActivityStatus is the effective state of one activity.
type ActivityStatus struct {
	ActivityID     string
	Version        int
	State          string
	AssessmentID   string
	EffectiveUntil time.Time
	Conditions     []PrivacyCondition
}

// PrivacyImpactRegistry owns activities, assessments and condition expiry.
type PrivacyImpactRegistry struct {
	cfg PrivacyConfig
	now time.Time
	mu  sync.Mutex
}

// NewPrivacyImpactRegistry builds an empty registry with the given limits.
func NewPrivacyImpactRegistry(cfg PrivacyConfig) *PrivacyImpactRegistry {
	return &PrivacyImpactRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *PrivacyImpactRegistry) Config() PrivacyConfig {
	return r.cfg
}

// SetNow moves the module clock used for condition expiry.
func (r *PrivacyImpactRegistry) SetNow(now time.Time) {
	r.now = now
}

// RegisterActivity registers a new activity version and supersedes older
// assessments when the version advances.
func (r *PrivacyImpactRegistry) RegisterActivity(activity ProcessingActivity) error {
	return errNotImplemented
}

// Submit opens one assessment for the current activity version.
func (r *PrivacyImpactRegistry) Submit(req AssessmentRequest) (PrivacyAssessment, error) {
	return PrivacyAssessment{}, errNotImplemented
}

// Decide records one terminal decision on a submitted assessment.
func (r *PrivacyImpactRegistry) Decide(req DecisionRequest) (PrivacyAssessment, error) {
	return PrivacyAssessment{}, errNotImplemented
}

// Status returns the effective state of one activity.
func (r *PrivacyImpactRegistry) Status(activityID string) (ActivityStatus, bool) {
	return ActivityStatus{}, false
}

// Assessment returns one assessment copy.
func (r *PrivacyImpactRegistry) Assessment(assessmentID string) (PrivacyAssessment, bool) {
	return PrivacyAssessment{}, false
}

// ReassessDue lists activity identifiers that need a new assessment.
func (r *PrivacyImpactRegistry) ReassessDue() []string {
	return nil
}

// ExpireConditions marks approved assessments with expired conditions and
// returns how many changed.
func (r *PrivacyImpactRegistry) ExpireConditions() int {
	return 0
}

// ActivityCount returns the number of registered activities.
func (r *PrivacyImpactRegistry) ActivityCount() int {
	return 0
}

// Snapshot exports activities, assessments and their absolute times.
func (r *PrivacyImpactRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *PrivacyImpactRegistry) Restore(data []byte) error {
	return errNotImplemented
}
