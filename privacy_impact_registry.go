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

const snapshotSchemaVersion = 1

// PrivacyImpactRegistry owns activities, assessments and condition expiry.
type PrivacyImpactRegistry struct {
	cfg         PrivacyConfig
	now         time.Time
	mu          sync.Mutex
	activities  map[string]ProcessingActivity
	assessments map[string]PrivacyAssessment
	orders      map[string]uint64
	nextOrder   uint64
	latest      map[string]string
}

type privacySnapshot struct {
	SchemaVersion    int                           `json:"schemaVersion"`
	Config           PrivacyConfig                 `json:"config"`
	Activities       map[string]ProcessingActivity `json:"activities"`
	Assessments      map[string]PrivacyAssessment  `json:"assessments"`
	AssessmentOrders map[string]uint64             `json:"assessmentOrders"`
	NextOrder        uint64                        `json:"nextOrder"`
}

// NewPrivacyImpactRegistry builds an empty registry with the given limits.
func NewPrivacyImpactRegistry(cfg PrivacyConfig) *PrivacyImpactRegistry {
	return &PrivacyImpactRegistry{
		cfg:         cfg,
		now:         time.Now().UTC(),
		activities:  make(map[string]ProcessingActivity),
		assessments: make(map[string]PrivacyAssessment),
		orders:      make(map[string]uint64),
		latest:      make(map[string]string),
	}
}

// Config returns the limits the registry was built with.
func (r *PrivacyImpactRegistry) Config() PrivacyConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for condition expiry.
func (r *PrivacyImpactRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// RegisterActivity registers a new activity version and supersedes older
// assessments when the version advances.
func (r *PrivacyImpactRegistry) RegisterActivity(activity ProcessingActivity) error {
	if !validActivity(activity) {
		return ErrInvalidActivity
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	current, exists := r.activities[activity.ActivityID]
	if exists {
		switch {
		case activity.Version == current.Version:
			return ErrActivityExists
		case activity.Version < current.Version:
			return ErrStaleActivityVersion
		}
	}

	activity = cloneActivity(activity)
	r.activities[activity.ActivityID] = activity

	if exists {
		supersededBy := fmt.Sprintf("%s@%d", activity.ActivityID, activity.Version)
		for id, assessment := range r.assessments {
			if assessment.ActivityID != activity.ActivityID || assessment.State == AssessmentSuperseded {
				continue
			}
			assessment.State = AssessmentSuperseded
			assessment.SupersededBy = supersededBy
			r.assessments[id] = assessment
		}
	}

	return nil
}

// Submit opens one assessment for the current activity version.
func (r *PrivacyImpactRegistry) Submit(req AssessmentRequest) (PrivacyAssessment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	activity, ok := r.activities[req.ActivityID]
	if !ok {
		return PrivacyAssessment{}, ErrActivityNotFound
	}
	if !nonBlank(req.AssessmentID) || !nonBlank(req.Assessor) {
		return PrivacyAssessment{}, ErrInvalidAssessment
	}
	if _, exists := r.assessments[req.AssessmentID]; exists {
		return PrivacyAssessment{}, ErrAssessmentExists
	}
	if req.ActivityVersion != activity.Version {
		return PrivacyAssessment{}, ErrVersionMismatch
	}

	for _, assessment := range r.assessments {
		if assessment.ActivityID != req.ActivityID || assessment.ActivityVersion != req.ActivityVersion {
			continue
		}
		if assessment.State == AssessmentSubmitted ||
			(assessment.State == AssessmentApproved && !expiredAt(assessment.Conditions, r.now)) {
			return PrivacyAssessment{}, ErrActiveAssessment
		}
	}

	assessment := PrivacyAssessment{
		AssessmentID:    req.AssessmentID,
		ActivityID:      req.ActivityID,
		ActivityVersion: req.ActivityVersion,
		Assessor:        req.Assessor,
		Measures:        cloneStrings(req.Measures),
		State:           AssessmentSubmitted,
		SubmittedAt:     r.now,
	}
	r.nextOrder++
	r.orders[assessment.AssessmentID] = r.nextOrder
	r.assessments[assessment.AssessmentID] = assessment
	r.latest[assessment.ActivityID] = assessment.AssessmentID

	return cloneAssessment(assessment), nil
}

// Decide records one terminal decision on a submitted assessment.
func (r *PrivacyImpactRegistry) Decide(req DecisionRequest) (PrivacyAssessment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	assessment, ok := r.assessments[req.AssessmentID]
	if !ok {
		return PrivacyAssessment{}, ErrAssessmentNotFound
	}
	switch assessment.State {
	case AssessmentSubmitted:
	case AssessmentSuperseded:
		return PrivacyAssessment{}, ErrAssessmentSuperseded
	default:
		return PrivacyAssessment{}, ErrAlreadyDecided
	}

	if !nonBlank(req.Approver) || (req.Outcome != AssessmentApproved && req.Outcome != AssessmentRejected) {
		return PrivacyAssessment{}, ErrInvalidDecision
	}
	if req.Outcome == AssessmentRejected && len(req.Conditions) > 0 {
		return PrivacyAssessment{}, ErrInvalidDecision
	}

	conditions := cloneConditions(req.Conditions)
	if req.Outcome == AssessmentApproved {
		activity := r.activities[assessment.ActivityID]
		if activity.RiskLevel == "high" && len(conditions) == 0 {
			return PrivacyAssessment{}, ErrConditionsRequired
		}
		if len(conditions) > r.conditionBudget() {
			return PrivacyAssessment{}, ErrConditionBudget
		}
		seenCodes := make(map[string]struct{}, len(conditions))
		for _, condition := range conditions {
			if !nonBlank(condition.Code) || !condition.ExpiresAt.After(r.now) {
				return PrivacyAssessment{}, ErrInvalidDecision
			}
			if _, duplicate := seenCodes[condition.Code]; duplicate {
				return PrivacyAssessment{}, ErrInvalidDecision
			}
			seenCodes[condition.Code] = struct{}{}
		}
	}

	assessment.State = req.Outcome
	assessment.DecidedAt = r.now
	assessment.Approver = req.Approver
	assessment.Outcome = req.Outcome
	if req.Outcome == AssessmentRejected {
		assessment.Conditions = nil
	} else {
		assessment.Conditions = conditions
	}
	r.assessments[assessment.AssessmentID] = assessment

	return cloneAssessment(assessment), nil
}

// Status returns the effective state of one activity.
func (r *PrivacyImpactRegistry) Status(activityID string) (ActivityStatus, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statusLocked(activityID)
}

// Assessment returns one assessment copy.
func (r *PrivacyImpactRegistry) Assessment(assessmentID string) (PrivacyAssessment, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	assessment, ok := r.assessments[assessmentID]
	if !ok {
		return PrivacyAssessment{}, false
	}
	return cloneAssessment(assessment), true
}

// ReassessDue lists activity identifiers that need a new assessment.
func (r *PrivacyImpactRegistry) ReassessDue() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	due := make([]string, 0)
	for activityID := range r.activities {
		status, _ := r.statusLocked(activityID)
		switch status.State {
		case ActivityUnassessed, ActivityReassessment, ActivityExpired:
			due = append(due, activityID)
		}
	}
	sort.Strings(due)
	return due
}

// ExpireConditions marks approved assessments with expired conditions and
// returns how many changed.
func (r *PrivacyImpactRegistry) ExpireConditions() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	changed := 0
	for id, assessment := range r.assessments {
		if assessment.State == AssessmentApproved && expiredAt(assessment.Conditions, r.now) {
			assessment.State = AssessmentExpired
			r.assessments[id] = assessment
			changed++
		}
	}
	return changed
}

// ActivityCount returns the number of registered activities.
func (r *PrivacyImpactRegistry) ActivityCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.activities)
}

// Snapshot exports activities, assessments and their absolute times.
func (r *PrivacyImpactRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := privacySnapshot{
		SchemaVersion:    snapshotSchemaVersion,
		Config:           r.cfg,
		Activities:       cloneActivityMap(r.activities),
		Assessments:      cloneAssessmentMap(r.assessments),
		AssessmentOrders: cloneOrderMap(r.orders),
		NextOrder:        r.nextOrder,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole registry state from a snapshot.
func (r *PrivacyImpactRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot privacySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.SchemaVersion != snapshotSchemaVersion ||
		snapshot.Activities == nil ||
		snapshot.Assessments == nil ||
		snapshot.AssessmentOrders == nil {
		return ErrBadSnapshot
	}

	activities := cloneActivityMap(snapshot.Activities)
	assessments := cloneAssessmentMap(snapshot.Assessments)
	orders := cloneOrderMap(snapshot.AssessmentOrders)
	latest := make(map[string]string)
	seenOrders := make(map[uint64]struct{}, len(orders))
	var maxOrder uint64

	for activityID, activity := range activities {
		if activityID != activity.ActivityID || !validActivity(activity) {
			return ErrBadSnapshot
		}
	}
	for assessmentID, assessment := range assessments {
		if assessmentID != assessment.AssessmentID || !validStoredAssessment(assessment) {
			return ErrBadSnapshot
		}
		activity, ok := activities[assessment.ActivityID]
		if !ok || assessment.ActivityVersion > activity.Version {
			return ErrBadSnapshot
		}

		order, ok := orders[assessmentID]
		if !ok || order == 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := seenOrders[order]; duplicate {
			return ErrBadSnapshot
		}
		seenOrders[order] = struct{}{}
		if order > maxOrder {
			maxOrder = order
		}
		if currentID, exists := latest[assessment.ActivityID]; !exists || order > orders[currentID] {
			latest[assessment.ActivityID] = assessmentID
		}
	}
	for assessmentID := range orders {
		if _, ok := assessments[assessmentID]; !ok {
			return ErrBadSnapshot
		}
	}
	if snapshot.NextOrder < maxOrder {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for id, assessment := range assessments {
		if assessment.State == AssessmentApproved && expiredAt(assessment.Conditions, r.now) {
			assessment.State = AssessmentExpired
			assessments[id] = assessment
		}
	}

	r.cfg = snapshot.Config
	r.activities = activities
	r.assessments = assessments
	r.orders = orders
	r.nextOrder = snapshot.NextOrder
	r.latest = latest
	return nil
}

func (r *PrivacyImpactRegistry) statusLocked(activityID string) (ActivityStatus, bool) {
	activity, ok := r.activities[activityID]
	if !ok {
		return ActivityStatus{}, false
	}

	status := ActivityStatus{ActivityID: activityID, Version: activity.Version}
	latestID, hasAssessment := r.latest[activityID]
	if !hasAssessment {
		status.State = ActivityUnassessed
		return status, true
	}

	assessment, ok := r.assessments[latestID]
	if !ok {
		status.State = ActivityUnassessed
		return status, true
	}
	if assessment.ActivityVersion != activity.Version {
		status.State = ActivityReassessment
		return status, true
	}

	status.AssessmentID = assessment.AssessmentID
	switch assessment.State {
	case AssessmentSubmitted:
		status.State = ActivityUnderReview
	case AssessmentApproved:
		status.Conditions = cloneConditions(assessment.Conditions)
		status.EffectiveUntil = earliestExpiry(assessment.Conditions)
		if expiredAt(assessment.Conditions, r.now) {
			status.State = ActivityExpired
		} else {
			status.State = ActivityApproved
		}
	case AssessmentRejected:
		status.State = ActivityReassessment
	case AssessmentExpired:
		status.State = ActivityExpired
		status.Conditions = cloneConditions(assessment.Conditions)
		status.EffectiveUntil = earliestExpiry(assessment.Conditions)
	case AssessmentSuperseded:
		status.State = ActivityReassessment
	default:
		status.State = ActivityReassessment
	}
	return status, true
}

func (r *PrivacyImpactRegistry) conditionBudget() int {
	if r.cfg.MaxConditions < 0 {
		return 0
	}
	return r.cfg.MaxConditions
}

func validActivity(activity ProcessingActivity) bool {
	if !nonBlank(activity.ActivityID) || activity.Version < 1 {
		return false
	}
	switch activity.RiskLevel {
	case "low", "medium", "high":
	default:
		return false
	}
	if len(activity.DataClasses) == 0 {
		return false
	}
	for _, dataClass := range activity.DataClasses {
		if !nonBlank(dataClass) {
			return false
		}
	}
	return true
}

func validStoredAssessment(assessment PrivacyAssessment) bool {
	if !nonBlank(assessment.AssessmentID) || !nonBlank(assessment.ActivityID) ||
		!nonBlank(assessment.Assessor) || assessment.ActivityVersion < 1 {
		return false
	}

	switch assessment.State {
	case AssessmentSubmitted:
		if assessment.Approver != "" || assessment.Outcome != "" || len(assessment.Conditions) > 0 {
			return false
		}
	case AssessmentApproved:
		if !nonBlank(assessment.Approver) || assessment.Outcome != AssessmentApproved {
			return false
		}
	case AssessmentRejected:
		if !nonBlank(assessment.Approver) || assessment.Outcome != AssessmentRejected || len(assessment.Conditions) > 0 {
			return false
		}
	case AssessmentExpired:
		if !nonBlank(assessment.Approver) || assessment.Outcome != AssessmentApproved {
			return false
		}
	case AssessmentSuperseded:
	default:
		return false
	}

	seenCodes := make(map[string]struct{}, len(assessment.Conditions))
	for _, condition := range assessment.Conditions {
		if !nonBlank(condition.Code) || condition.ExpiresAt.IsZero() {
			return false
		}
		if _, duplicate := seenCodes[condition.Code]; duplicate {
			return false
		}
		seenCodes[condition.Code] = struct{}{}
	}
	return true
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func expiredAt(conditions []PrivacyCondition, now time.Time) bool {
	for _, condition := range conditions {
		if !condition.ExpiresAt.After(now) {
			return true
		}
	}
	return false
}

func earliestExpiry(conditions []PrivacyCondition) time.Time {
	var earliest time.Time
	for _, condition := range conditions {
		if earliest.IsZero() || condition.ExpiresAt.Before(earliest) {
			earliest = condition.ExpiresAt
		}
	}
	return earliest
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneConditions(conditions []PrivacyCondition) []PrivacyCondition {
	if conditions == nil {
		return nil
	}
	return append([]PrivacyCondition(nil), conditions...)
}

func cloneActivity(activity ProcessingActivity) ProcessingActivity {
	activity.DataClasses = cloneStrings(activity.DataClasses)
	return activity
}

func cloneAssessment(assessment PrivacyAssessment) PrivacyAssessment {
	assessment.Measures = cloneStrings(assessment.Measures)
	assessment.Conditions = cloneConditions(assessment.Conditions)
	return assessment
}

func cloneActivityMap(source map[string]ProcessingActivity) map[string]ProcessingActivity {
	result := make(map[string]ProcessingActivity, len(source))
	for id, activity := range source {
		result[id] = cloneActivity(activity)
	}
	return result
}

func cloneAssessmentMap(source map[string]PrivacyAssessment) map[string]PrivacyAssessment {
	result := make(map[string]PrivacyAssessment, len(source))
	for id, assessment := range source {
		result[id] = cloneAssessment(assessment)
	}
	return result
}

func cloneOrderMap(source map[string]uint64) map[string]uint64 {
	result := make(map[string]uint64, len(source))
	for id, order := range source {
		result[id] = order
	}
	return result
}
