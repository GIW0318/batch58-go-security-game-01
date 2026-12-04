package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the trustee quorum.
var (
	ErrInvalidConfig     = errors.New("invalid quorum config")
	ErrInvalidSubject    = errors.New("invalid subject")
	ErrInvalidTrustees   = errors.New("invalid trustee set")
	ErrThreshold         = errors.New("invalid quorum threshold")
	ErrTrusteeLimit      = errors.New("trustee limit reached")
	ErrQuorumUnreachable = errors.New("quorum would become unreachable")
	ErrNotTrustee        = errors.New("not a current trustee")
	ErrNoTrustees        = errors.New("subject has no trustees")
	ErrInvalidCase       = errors.New("invalid recovery case")
	ErrCaseLimit         = errors.New("active case limit reached")
	ErrCaseActive        = errors.New("subject already has an active case")
	ErrCaseNotFound      = errors.New("recovery case not found")
	ErrCaseClosed        = errors.New("recovery case already closed")
	ErrCaseExpired       = errors.New("recovery case expired")
	ErrCaseStale         = errors.New("recovery case belongs to an old trustee generation")
	ErrQuorumNotMet      = errors.New("quorum not met")
	ErrInvalidGrant      = errors.New("invalid recovery grant")
	ErrTickOrder         = errors.New("tick order violation")
	ErrBadSnapshot       = errors.New("malformed quorum snapshot")
)

// Config carries the hard limits of the quorum registry.
type Config struct {
	MaxTrustees    int
	MaxActiveCases int
	WindowTicks    uint64
}

// TrusteeSet is the current trustee configuration of one subject.
type TrusteeSet struct {
	Subject    string
	Trustees   []string
	Threshold  int
	Generation uint64
}

// CaseView is the observable state of one recovery case.
type CaseView struct {
	ID          string
	Subject     string
	Reason      string
	Status      string
	OpenedTick  uint64
	ExpiresTick uint64
	Approvals   []string
	Threshold   int
	Generation  uint64
	GrantID     string
}

// ApprovalState is the result of one trustee approval.
type ApprovalState struct {
	CaseID    string
	Approved  int
	Threshold int
	Remaining int
	Status    string
}

// Grant is one one-shot recovery grant.
type Grant struct {
	ID                    string
	Subject               string
	CaseID                string
	CredentialFingerprint string
	IssuedTick            uint64
	Active                bool
}

// QuorumStats summarizes the registry.
type QuorumStats struct {
	Subjects     int
	ActiveCases  int
	Completed    int
	ActiveGrants int
}

// Case status values.
const (
	CaseOpen      = "open"
	CaseApproved  = "approved"
	CaseCompleted = "completed"
	CaseExpired   = "expired"
	CaseCanceled  = "canceled"
	CaseVoided    = "voided"
)

// TrusteeRecoveryQuorum arbitrates trustee approvals for account recovery.
type TrusteeRecoveryQuorum struct {
	mu  sync.Mutex
	cfg Config
}

// NewTrusteeRecoveryQuorum creates an empty quorum registry.
func NewTrusteeRecoveryQuorum(cfg Config) *TrusteeRecoveryQuorum {
	return &TrusteeRecoveryQuorum{cfg: cfg}
}

// Config returns the configured limits.
func (q *TrusteeRecoveryQuorum) Config() Config {
	return q.cfg
}

// SetTick advances the logical tick.
func (q *TrusteeRecoveryQuorum) SetTick(tick uint64) error {
	return errNotImplemented
}

// CurrentTick returns the logical tick.
func (q *TrusteeRecoveryQuorum) CurrentTick() uint64 {
	return 0
}

// SetTrustees replaces the trustee set and voids in-flight cases.
func (q *TrusteeRecoveryQuorum) SetTrustees(subject string, trustees []string, threshold int) error {
	return errNotImplemented
}

// Trustees returns the current trustee configuration of a subject.
func (q *TrusteeRecoveryQuorum) Trustees(subject string) (TrusteeSet, bool) {
	return TrusteeSet{}, false
}

// RevokeTrustee removes one trustee and withdraws that trustee's approvals.
func (q *TrusteeRecoveryQuorum) RevokeTrustee(subject, trusteeID string) (int, error) {
	return 0, errNotImplemented
}

// OpenCase opens one time bounded recovery case.
func (q *TrusteeRecoveryQuorum) OpenCase(subject, reason string) (CaseView, error) {
	return CaseView{}, errNotImplemented
}

// Approve records one trustee approval for a case.
func (q *TrusteeRecoveryQuorum) Approve(caseID, trusteeID string) (ApprovalState, error) {
	return ApprovalState{}, errNotImplemented
}

// Cancel closes an open case without issuing a grant.
func (q *TrusteeRecoveryQuorum) Cancel(caseID, actor string) error {
	return errNotImplemented
}

// Complete issues a one-shot recovery grant when quorum is met.
func (q *TrusteeRecoveryQuorum) Complete(caseID, credentialFingerprint string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Case returns one case view.
func (q *TrusteeRecoveryQuorum) Case(caseID string) (CaseView, bool) {
	return CaseView{}, false
}

// Grant returns one recovery grant.
func (q *TrusteeRecoveryQuorum) Grant(grantID string) (Grant, bool) {
	return Grant{}, false
}

// ActiveGrants returns active recovery grants of one subject.
func (q *TrusteeRecoveryQuorum) ActiveGrants(subject string) []Grant {
	return nil
}

// Stats returns registry counters.
func (q *TrusteeRecoveryQuorum) Stats() QuorumStats {
	return QuorumStats{}
}

// Snapshot serializes the whole registry.
func (q *TrusteeRecoveryQuorum) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (q *TrusteeRecoveryQuorum) Restore(data []byte) error {
	return errNotImplemented
}
