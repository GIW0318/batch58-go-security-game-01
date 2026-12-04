package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the trustee quorum.
var (
	ErrInvalidCase      = errors.New("invalid recovery case")
	ErrCaseExists       = errors.New("case already exists")
	ErrCaseNotFound     = errors.New("case not found")
	ErrCaseClosed       = errors.New("case closed")
	ErrCaseCancelled    = errors.New("case cancelled")
	ErrCaseExpired      = errors.New("case expired")
	ErrTrusteeUnknown   = errors.New("trustee not on case")
	ErrTrusteeDuplicate = errors.New("trustee duplicated")
	ErrAlreadyVouched   = errors.New("trustee already vouched")
	ErrVouchNotFound    = errors.New("vouch not found")
	ErrAssertionReused  = errors.New("assertion already used")
	ErrSubjectLimit     = errors.New("subject pending case limit reached")
	ErrBadSnapshot      = errors.New("malformed quorum snapshot")
)

// Case status values.
const (
	CasePending   = "pending"
	CaseApproved  = "approved"
	CaseExpired   = "expired"
	CaseCancelled = "cancelled"
)

// QuorumConfig carries the trustee and pending-case limits.
type QuorumConfig struct {
	MaxTrustees       int
	MaxOpenPerSubject int
	VouchWindow       time.Duration
}

// CaseRequest opens one recovery case.
type CaseRequest struct {
	CaseID         string
	SubjectID      string
	Trustees       []string
	RequiredQuorum int
	EvidenceDigest string
}

// VouchRequest is one trustee confirmation.
type VouchRequest struct {
	CaseID         string
	TrusteeID      string
	AssertionID    string
	EvidenceDigest string
}

// RecoveryCase is the case summary returned to callers.
type RecoveryCase struct {
	CaseID         string
	SubjectID      string
	Trustees       []string
	RequiredQuorum int
	VouchCount     int
	Status         string
	OpenedAt       time.Time
	Deadline       time.Time
	ApprovedAt     time.Time
	GrantID        string
}

// VouchReceipt is the outcome of one accepted confirmation.
type VouchReceipt struct {
	CaseID         string
	TrusteeID      string
	AcceptedCount  int
	RequiredQuorum int
	Status         string
	GrantID        string
}

// RecoveryTrusteeQuorum owns recovery cases and trustee confirmations.
type RecoveryTrusteeQuorum struct {
	cfg QuorumConfig
	now time.Time
	mu  sync.Mutex
}

// NewRecoveryTrusteeQuorum builds an empty quorum guard.
func NewRecoveryTrusteeQuorum(cfg QuorumConfig) *RecoveryTrusteeQuorum {
	return &RecoveryTrusteeQuorum{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (q *RecoveryTrusteeQuorum) Config() QuorumConfig {
	return q.cfg
}

// SetNow moves the module clock used for windows and deadlines.
func (q *RecoveryTrusteeQuorum) SetNow(now time.Time) {
	q.now = now
}

// OpenCase creates one pending recovery case.
func (q *RecoveryTrusteeQuorum) OpenCase(req CaseRequest) (RecoveryCase, error) {
	return RecoveryCase{}, errNotImplemented
}

// Vouch records one trustee confirmation.
func (q *RecoveryTrusteeQuorum) Vouch(req VouchRequest) (VouchReceipt, error) {
	return VouchReceipt{}, errNotImplemented
}

// WithdrawVouch removes one trustee confirmation before approval.
func (q *RecoveryTrusteeQuorum) WithdrawVouch(caseID, trusteeID string) error {
	return errNotImplemented
}

// ReplaceTrustee swaps one trustee before approval.
func (q *RecoveryTrusteeQuorum) ReplaceTrustee(caseID, oldTrustee, newTrustee string) error {
	return errNotImplemented
}

// CancelCase moves one pending case to cancelled.
func (q *RecoveryTrusteeQuorum) CancelCase(caseID string) error {
	return errNotImplemented
}

// CaseStatus returns the current case summary.
func (q *RecoveryTrusteeQuorum) CaseStatus(caseID string) (RecoveryCase, error) {
	return RecoveryCase{}, errNotImplemented
}

// VouchCount returns the number of distinct accepted trustees.
func (q *RecoveryTrusteeQuorum) VouchCount(caseID string) int {
	return 0
}

// PendingForSubject returns the number of pending cases of one subject.
func (q *RecoveryTrusteeQuorum) PendingForSubject(subjectID string) int {
	return 0
}

// SweepExpired expires every pending case at or past its deadline.
func (q *RecoveryTrusteeQuorum) SweepExpired() int {
	return 0
}

// CaseCount returns the number of cases in every state.
func (q *RecoveryTrusteeQuorum) CaseCount() int {
	return 0
}

// Snapshot exports cases, trustees, used assertions and outcomes.
func (q *RecoveryTrusteeQuorum) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole quorum state from a snapshot.
func (q *RecoveryTrusteeQuorum) Restore(data []byte) error {
	return errNotImplemented
}
