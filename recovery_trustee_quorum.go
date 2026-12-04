package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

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

const snapshotVersion = 1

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

type recoveryCaseState struct {
	CaseID         string
	SubjectID      string
	Trustees       []string
	TrusteeSet     map[string]struct{}
	RequiredQuorum int
	EvidenceDigest string
	Status         string
	OpenedAt       time.Time
	Deadline       time.Time
	ApprovedAt     time.Time
	GrantID        string
	UsedAssertions map[string]struct{}
	ActiveVouches  map[string]string
}

type snapshotEnvelope struct {
	Version  int            `json:"version"`
	GrantSeq uint64         `json:"grant_seq"`
	Cases    []snapshotCase `json:"cases"`
}

type snapshotCase struct {
	CaseID         string            `json:"case_id"`
	SubjectID      string            `json:"subject_id"`
	Trustees       []string          `json:"trustees"`
	RequiredQuorum int               `json:"required_quorum"`
	EvidenceDigest string            `json:"evidence_digest"`
	Status         string            `json:"status"`
	OpenedAt       time.Time         `json:"opened_at"`
	Deadline       time.Time         `json:"deadline"`
	ApprovedAt     time.Time         `json:"approved_at"`
	GrantID        string            `json:"grant_id"`
	UsedAssertions map[string]bool   `json:"used_assertions"`
	ActiveVouches  map[string]string `json:"active_vouches"`
}

// RecoveryTrusteeQuorum owns recovery cases and trustee confirmations.
type RecoveryTrusteeQuorum struct {
	cfg      QuorumConfig
	now      time.Time
	mu       sync.Mutex
	cases    map[string]*recoveryCaseState
	grantSeq uint64
}

// NewRecoveryTrusteeQuorum builds an empty quorum guard.
func NewRecoveryTrusteeQuorum(cfg QuorumConfig) *RecoveryTrusteeQuorum {
	return &RecoveryTrusteeQuorum{
		cfg:   cfg,
		cases: make(map[string]*recoveryCaseState),
	}
}

// Config returns the limits the guard was built with.
func (q *RecoveryTrusteeQuorum) Config() QuorumConfig {
	return q.cfg
}

// SetNow moves the module clock used for windows and deadlines.
func (q *RecoveryTrusteeQuorum) SetNow(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.now = now
}

func (q *RecoveryTrusteeQuorum) clockLocked() time.Time {
	if q.now.IsZero() {
		return time.Now()
	}
	return q.now
}

func cloneStrings(values []string) []string {
	return append([]string(nil), values...)
}

func summarizeCase(caseState *recoveryCaseState) RecoveryCase {
	return RecoveryCase{
		CaseID:         caseState.CaseID,
		SubjectID:      caseState.SubjectID,
		Trustees:       cloneStrings(caseState.Trustees),
		RequiredQuorum: caseState.RequiredQuorum,
		VouchCount:     len(caseState.ActiveVouches),
		Status:         caseState.Status,
		OpenedAt:       caseState.OpenedAt,
		Deadline:       caseState.Deadline,
		ApprovedAt:     caseState.ApprovedAt,
		GrantID:        caseState.GrantID,
	}
}

func (q *RecoveryTrusteeQuorum) newGrantIDLocked() string {
	q.grantSeq++
	var randomBytes [12]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return fmt.Sprintf("recovery-grant-%d-%d", q.grantSeq, time.Now().UnixNano())
	}
	return fmt.Sprintf("recovery-grant-%06d-%s", q.grantSeq, hex.EncodeToString(randomBytes[:]))
}

// OpenCase creates one pending recovery case.
func (q *RecoveryTrusteeQuorum) OpenCase(req CaseRequest) (RecoveryCase, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.cases == nil {
		q.cases = make(map[string]*recoveryCaseState)
	}

	if req.CaseID == "" || req.SubjectID == "" || req.EvidenceDigest == "" {
		return RecoveryCase{}, ErrInvalidCase
	}
	if len(req.Trustees) < 2 || len(req.Trustees) > q.cfg.MaxTrustees {
		return RecoveryCase{}, ErrInvalidCase
	}
	if req.RequiredQuorum < 2 || req.RequiredQuorum > len(req.Trustees) {
		return RecoveryCase{}, ErrInvalidCase
	}

	trusteeSet := make(map[string]struct{}, len(req.Trustees))
	for _, trusteeID := range req.Trustees {
		if trusteeID == "" || trusteeID == req.SubjectID {
			return RecoveryCase{}, ErrInvalidCase
		}
		if _, exists := trusteeSet[trusteeID]; exists {
			return RecoveryCase{}, ErrTrusteeDuplicate
		}
		trusteeSet[trusteeID] = struct{}{}
	}

	if _, exists := q.cases[req.CaseID]; exists {
		return RecoveryCase{}, ErrCaseExists
	}

	pendingForSubject := 0
	for _, existing := range q.cases {
		if existing.SubjectID == req.SubjectID && existing.Status == CasePending {
			pendingForSubject++
		}
	}
	if q.cfg.MaxOpenPerSubject > 0 && pendingForSubject >= q.cfg.MaxOpenPerSubject {
		return RecoveryCase{}, ErrSubjectLimit
	}

	openedAt := q.clockLocked()
	caseState := &recoveryCaseState{
		CaseID:         req.CaseID,
		SubjectID:      req.SubjectID,
		Trustees:       cloneStrings(req.Trustees),
		TrusteeSet:     trusteeSet,
		RequiredQuorum: req.RequiredQuorum,
		EvidenceDigest: req.EvidenceDigest,
		Status:         CasePending,
		OpenedAt:       openedAt,
		Deadline:       openedAt.Add(q.cfg.VouchWindow),
		UsedAssertions: make(map[string]struct{}),
		ActiveVouches:  make(map[string]string),
	}
	q.cases[req.CaseID] = caseState

	return summarizeCase(caseState), nil
}

// Vouch records one trustee confirmation.
func (q *RecoveryTrusteeQuorum) Vouch(req VouchRequest) (VouchReceipt, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	caseState, exists := q.cases[req.CaseID]
	if !exists {
		return VouchReceipt{}, ErrCaseNotFound
	}

	now := q.clockLocked()
	if caseState.Status == CasePending && !now.Before(caseState.Deadline) {
		caseState.Status = CaseExpired
		return VouchReceipt{}, ErrCaseExpired
	}

	switch caseState.Status {
	case CaseExpired:
		return VouchReceipt{}, ErrCaseExpired
	case CaseCancelled:
		return VouchReceipt{}, ErrCaseCancelled
	case CaseApproved:
		return VouchReceipt{}, ErrCaseClosed
	}

	if _, known := caseState.TrusteeSet[req.TrusteeID]; !known {
		return VouchReceipt{}, ErrTrusteeUnknown
	}
	if _, alreadyVouched := caseState.ActiveVouches[req.TrusteeID]; alreadyVouched {
		return VouchReceipt{}, ErrAlreadyVouched
	}
	if _, assertionUsed := caseState.UsedAssertions[req.AssertionID]; assertionUsed {
		return VouchReceipt{}, ErrAssertionReused
	}

	nextCount := len(caseState.ActiveVouches) + 1
	willApprove := nextCount >= caseState.RequiredQuorum
	grantID := ""
	if willApprove {
		grantID = q.newGrantIDLocked()
	}

	caseState.UsedAssertions[req.AssertionID] = struct{}{}
	caseState.ActiveVouches[req.TrusteeID] = req.AssertionID
	acceptedCount := len(caseState.ActiveVouches)

	receipt := VouchReceipt{
		CaseID:         caseState.CaseID,
		TrusteeID:      req.TrusteeID,
		AcceptedCount:  acceptedCount,
		RequiredQuorum: caseState.RequiredQuorum,
		Status:         caseState.Status,
	}

	if willApprove {
		caseState.Status = CaseApproved
		caseState.ApprovedAt = now
		caseState.GrantID = grantID
		receipt.Status = CaseApproved
		receipt.GrantID = grantID
	}

	return receipt, nil
}

// WithdrawVouch removes one trustee confirmation before approval.
func (q *RecoveryTrusteeQuorum) WithdrawVouch(caseID, trusteeID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	caseState, exists := q.cases[caseID]
	if !exists {
		return ErrCaseNotFound
	}

	switch caseState.Status {
	case CaseApproved:
		return ErrCaseClosed
	case CaseCancelled:
		return ErrCaseCancelled
	case CaseExpired:
		return ErrCaseExpired
	}

	if _, valid := caseState.ActiveVouches[trusteeID]; !valid {
		return ErrVouchNotFound
	}
	delete(caseState.ActiveVouches, trusteeID)
	return nil
}

// ReplaceTrustee swaps one trustee before approval.
func (q *RecoveryTrusteeQuorum) ReplaceTrustee(caseID, oldTrustee, newTrustee string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	caseState, exists := q.cases[caseID]
	if !exists {
		return ErrCaseNotFound
	}

	switch caseState.Status {
	case CaseApproved:
		return ErrCaseClosed
	case CaseCancelled:
		return ErrCaseCancelled
	case CaseExpired:
		return ErrCaseExpired
	}

	if _, oldKnown := caseState.TrusteeSet[oldTrustee]; !oldKnown {
		return ErrTrusteeUnknown
	}
	if newTrustee == "" || newTrustee == caseState.SubjectID {
		return ErrInvalidCase
	}
	if _, newPresent := caseState.TrusteeSet[newTrustee]; newPresent {
		return ErrTrusteeDuplicate
	}

	delete(caseState.ActiveVouches, oldTrustee)
	delete(caseState.TrusteeSet, oldTrustee)
	caseState.TrusteeSet[newTrustee] = struct{}{}
	for index, trusteeID := range caseState.Trustees {
		if trusteeID == oldTrustee {
			caseState.Trustees[index] = newTrustee
			break
		}
	}
	return nil
}

// CancelCase moves one pending case to cancelled.
func (q *RecoveryTrusteeQuorum) CancelCase(caseID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	caseState, exists := q.cases[caseID]
	if !exists {
		return ErrCaseNotFound
	}

	switch caseState.Status {
	case CaseApproved:
		return ErrCaseClosed
	case CaseCancelled:
		return ErrCaseCancelled
	case CaseExpired:
		return ErrCaseExpired
	case CasePending:
		caseState.Status = CaseCancelled
		return nil
	default:
		return ErrInvalidCase
	}
}

// CaseStatus returns the current case summary.
func (q *RecoveryTrusteeQuorum) CaseStatus(caseID string) (RecoveryCase, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	caseState, exists := q.cases[caseID]
	if !exists {
		return RecoveryCase{}, ErrCaseNotFound
	}
	return summarizeCase(caseState), nil
}

// VouchCount returns the number of distinct active trustees.
func (q *RecoveryTrusteeQuorum) VouchCount(caseID string) int {
	q.mu.Lock()
	defer q.mu.Unlock()

	caseState, exists := q.cases[caseID]
	if !exists {
		return 0
	}
	return len(caseState.ActiveVouches)
}

// PendingForSubject returns the number of pending cases of one subject.
func (q *RecoveryTrusteeQuorum) PendingForSubject(subjectID string) int {
	q.mu.Lock()
	defer q.mu.Unlock()

	pendingCount := 0
	for _, caseState := range q.cases {
		if caseState.SubjectID == subjectID && caseState.Status == CasePending {
			pendingCount++
		}
	}
	return pendingCount
}

// SweepExpired expires every pending case at or past its deadline.
func (q *RecoveryTrusteeQuorum) SweepExpired() int {
	q.mu.Lock()
	defer q.mu.Unlock()

	now := q.clockLocked()
	expiredCount := 0
	for _, caseState := range q.cases {
		if caseState.Status == CasePending && !now.Before(caseState.Deadline) {
			caseState.Status = CaseExpired
			expiredCount++
		}
	}
	return expiredCount
}

// CaseCount returns the number of cases in every state.
func (q *RecoveryTrusteeQuorum) CaseCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.cases)
}

// Snapshot exports cases, trustees, used assertions and outcomes.
func (q *RecoveryTrusteeQuorum) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	snapshot := snapshotEnvelope{
		Version:  snapshotVersion,
		GrantSeq: q.grantSeq,
		Cases:    make([]snapshotCase, 0, len(q.cases)),
	}

	for _, caseState := range q.cases {
		item := snapshotCase{
			CaseID:         caseState.CaseID,
			SubjectID:      caseState.SubjectID,
			Trustees:       cloneStrings(caseState.Trustees),
			RequiredQuorum: caseState.RequiredQuorum,
			EvidenceDigest: caseState.EvidenceDigest,
			Status:         caseState.Status,
			OpenedAt:       caseState.OpenedAt,
			Deadline:       caseState.Deadline,
			ApprovedAt:     caseState.ApprovedAt,
			GrantID:        caseState.GrantID,
			UsedAssertions: make(map[string]bool, len(caseState.UsedAssertions)),
			ActiveVouches:  make(map[string]string, len(caseState.ActiveVouches)),
		}
		for assertionID := range caseState.UsedAssertions {
			item.UsedAssertions[assertionID] = true
		}
		for trusteeID, assertionID := range caseState.ActiveVouches {
			item.ActiveVouches[trusteeID] = assertionID
		}
		snapshot.Cases = append(snapshot.Cases, item)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal quorum snapshot: %w", err)
	}
	return data, nil
}

func decodeSnapshotCase(item snapshotCase) (*recoveryCaseState, bool) {
	if item.CaseID == "" || item.SubjectID == "" || item.EvidenceDigest == "" {
		return nil, false
	}

	switch item.Status {
	case CasePending, CaseApproved, CaseExpired, CaseCancelled:
	default:
		return nil, false
	}

	if len(item.Trustees) < 2 || item.RequiredQuorum < 2 || item.RequiredQuorum > len(item.Trustees) {
		return nil, false
	}
	if item.OpenedAt.IsZero() || item.Deadline.IsZero() {
		return nil, false
	}

	trusteeSet := make(map[string]struct{}, len(item.Trustees))
	for _, trusteeID := range item.Trustees {
		if trusteeID == "" || trusteeID == item.SubjectID {
			return nil, false
		}
		if _, exists := trusteeSet[trusteeID]; exists {
			return nil, false
		}
		trusteeSet[trusteeID] = struct{}{}
	}

	usedAssertions := make(map[string]struct{}, len(item.UsedAssertions))
	for assertionID, present := range item.UsedAssertions {
		if assertionID == "" || !present {
			return nil, false
		}
		usedAssertions[assertionID] = struct{}{}
	}

	activeVouches := make(map[string]string, len(item.ActiveVouches))
	for trusteeID, assertionID := range item.ActiveVouches {
		if trusteeID == "" || assertionID == "" {
			return nil, false
		}
		if _, known := trusteeSet[trusteeID]; !known {
			return nil, false
		}
		if _, used := usedAssertions[assertionID]; !used {
			return nil, false
		}
		activeVouches[trusteeID] = assertionID
	}

	switch item.Status {
	case CasePending:
		if item.GrantID != "" || !item.ApprovedAt.IsZero() || len(activeVouches) >= item.RequiredQuorum {
			return nil, false
		}
	case CaseApproved:
		if item.GrantID == "" || item.ApprovedAt.IsZero() || len(activeVouches) != item.RequiredQuorum {
			return nil, false
		}
	case CaseExpired, CaseCancelled:
		if item.GrantID != "" || !item.ApprovedAt.IsZero() || len(activeVouches) >= item.RequiredQuorum {
			return nil, false
		}
	}

	return &recoveryCaseState{
		CaseID:         item.CaseID,
		SubjectID:      item.SubjectID,
		Trustees:       cloneStrings(item.Trustees),
		TrusteeSet:     trusteeSet,
		RequiredQuorum: item.RequiredQuorum,
		EvidenceDigest: item.EvidenceDigest,
		Status:         item.Status,
		OpenedAt:       item.OpenedAt,
		Deadline:       item.Deadline,
		ApprovedAt:     item.ApprovedAt,
		GrantID:        item.GrantID,
		UsedAssertions: usedAssertions,
		ActiveVouches:  activeVouches,
	}, true
}

// Restore replaces the whole quorum state from a snapshot.
func (q *RecoveryTrusteeQuorum) Restore(data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restoredCases := make(map[string]*recoveryCaseState, len(snapshot.Cases))
	for _, item := range snapshot.Cases {
		caseState, valid := decodeSnapshotCase(item)
		if !valid {
			return ErrBadSnapshot
		}
		if _, exists := restoredCases[caseState.CaseID]; exists {
			return ErrBadSnapshot
		}
		restoredCases[caseState.CaseID] = caseState
	}

	q.cases = restoredCases
	q.grantSeq = snapshot.GrantSeq
	return nil
}
