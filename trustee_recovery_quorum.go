package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

type trusteeRecord struct {
	subject    string
	trustees   []string
	threshold  int
	generation uint64
}

type caseRecord struct {
	id          string
	subject     string
	reason      string
	status      string
	openedTick  uint64
	expiresTick uint64
	approvals   map[string]struct{}
	threshold   int
	generation  uint64
	grantID     string
}

type grantRecord struct {
	id                    string
	subject               string
	caseID                string
	credentialFingerprint string
	issuedTick            uint64
	active                bool
}

// TrusteeRecoveryQuorum arbitrates trustee approvals for account recovery.
type TrusteeRecoveryQuorum struct {
	mu        sync.Mutex
	cfg       Config
	tick      uint64
	nextCase  uint64
	nextGrant uint64
	trustees  map[string]*trusteeRecord
	cases     map[string]*caseRecord
	grants    map[string]*grantRecord
	grantIDs  []string
}

// NewTrusteeRecoveryQuorum creates an empty quorum registry.
func NewTrusteeRecoveryQuorum(cfg Config) *TrusteeRecoveryQuorum {
	return &TrusteeRecoveryQuorum{
		cfg:      cfg,
		trustees: make(map[string]*trusteeRecord),
		cases:    make(map[string]*caseRecord),
		grants:   make(map[string]*grantRecord),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxTrustees > 0 && cfg.MaxActiveCases > 0 && cfg.WindowTicks > 0
}

func addSaturating(a, b uint64) uint64 {
	if a > ^uint64(0)-b {
		return ^uint64(0)
	}
	return a + b
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func copyStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func normalizeTrustees(trustees []string) ([]string, bool) {
	seen := make(map[string]struct{}, len(trustees))
	for _, trustee := range trustees {
		trustee = strings.TrimSpace(trustee)
		if trustee == "" {
			return nil, false
		}
		seen[trustee] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for trustee := range seen {
		out = append(out, trustee)
	}
	sort.Strings(out)
	return out, true
}

func (q *TrusteeRecoveryQuorum) configOK() bool {
	return validConfig(q.cfg)
}

func (q *TrusteeRecoveryQuorum) expireCase(c *caseRecord) {
	if (c.status == CaseOpen || c.status == CaseApproved) && q.tick >= c.expiresTick {
		c.status = CaseExpired
	}
}

func (q *TrusteeRecoveryQuorum) expireAll() {
	for _, c := range q.cases {
		q.expireCase(c)
	}
}

func (c *caseRecord) view() CaseView {
	return CaseView{
		ID:          c.id,
		Subject:     c.subject,
		Reason:      c.reason,
		Status:      c.status,
		OpenedTick:  c.openedTick,
		ExpiresTick: c.expiresTick,
		Approvals:   sortedKeys(c.approvals),
		Threshold:   c.threshold,
		Generation:  c.generation,
		GrantID:     c.grantID,
	}
}

func (g *grantRecord) view() Grant {
	return Grant{
		ID:                    g.id,
		Subject:               g.subject,
		CaseID:                g.caseID,
		CredentialFingerprint: g.credentialFingerprint,
		IssuedTick:            g.issuedTick,
		Active:                g.active,
	}
}

func (q *TrusteeRecoveryQuorum) approvalState(c *caseRecord) ApprovalState {
	approved := len(c.approvals)
	remaining := c.threshold - approved
	if remaining < 0 {
		remaining = 0
	}
	return ApprovalState{
		CaseID:    c.id,
		Approved:  approved,
		Threshold: c.threshold,
		Remaining: remaining,
		Status:    c.status,
	}
}

func (q *TrusteeRecoveryQuorum) trusteeRecord(subject string) (*trusteeRecord, bool) {
	record, ok := q.trustees[subject]
	return record, ok
}

func (q *TrusteeRecoveryQuorum) caseActiveForSubject(subject string) (*caseRecord, bool) {
	for _, c := range q.cases {
		if c.subject == subject && (c.status == CaseOpen || c.status == CaseApproved) {
			return c, true
		}
	}
	return nil, false
}

func (q *TrusteeRecoveryQuorum) activeCaseCount() int {
	count := 0
	for _, c := range q.cases {
		if c.status == CaseOpen || c.status == CaseApproved {
			count++
		}
	}
	return count
}

func (q *TrusteeRecoveryQuorum) nextCaseID() string {
	for {
		q.nextCase++
		id := fmt.Sprintf("case-%d", q.nextCase)
		if _, ok := q.cases[id]; !ok {
			return id
		}
	}
}

func (q *TrusteeRecoveryQuorum) nextGrantID() string {
	for {
		q.nextGrant++
		id := fmt.Sprintf("grant-%d", q.nextGrant)
		if _, ok := q.grants[id]; !ok {
			return id
		}
	}
}

// Config returns the configured limits.
func (q *TrusteeRecoveryQuorum) Config() Config {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// SetTick advances the logical tick.
func (q *TrusteeRecoveryQuorum) SetTick(tick uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return ErrInvalidConfig
	}
	if tick <= q.tick {
		return ErrTickOrder
	}
	q.tick = tick
	q.expireAll()
	return nil
}

// CurrentTick returns the logical tick.
func (q *TrusteeRecoveryQuorum) CurrentTick() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.tick
}

// SetTrustees replaces the trustee set and voids in-flight cases.
func (q *TrusteeRecoveryQuorum) SetTrustees(subject string, trustees []string, threshold int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return ErrInvalidConfig
	}
	if strings.TrimSpace(subject) == "" {
		return ErrInvalidSubject
	}
	subject = strings.TrimSpace(subject)
	set, ok := normalizeTrustees(trustees)
	if !ok || len(set) < 3 {
		return ErrInvalidTrustees
	}
	if len(set) > q.cfg.MaxTrustees {
		return ErrTrusteeLimit
	}
	if threshold < 2 || threshold > len(set) {
		return ErrThreshold
	}

	generation := uint64(1)
	if current, ok := q.trustees[subject]; ok {
		generation = current.generation + 1
	}

	q.expireAll()
	for _, c := range q.cases {
		if c.subject != subject {
			continue
		}
		if c.status == CaseOpen || c.status == CaseApproved {
			c.status = CaseVoided
		}
	}
	q.trustees[subject] = &trusteeRecord{
		subject:    subject,
		trustees:   set,
		threshold:  threshold,
		generation: generation,
	}
	return nil
}

// Trustees returns the current trustee configuration of a subject.
func (q *TrusteeRecoveryQuorum) Trustees(subject string) (TrusteeSet, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	subject = strings.TrimSpace(subject)
	record, ok := q.trusteeRecord(subject)
	if !ok {
		return TrusteeSet{}, false
	}
	return TrusteeSet{
		Subject:    record.subject,
		Trustees:   copyStrings(record.trustees),
		Threshold:  record.threshold,
		Generation: record.generation,
	}, true
}

// RevokeTrustee removes one trustee and withdraws that trustee's approvals.
func (q *TrusteeRecoveryQuorum) RevokeTrustee(subject, trusteeID string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return 0, ErrInvalidConfig
	}
	if strings.TrimSpace(subject) == "" {
		return 0, ErrInvalidSubject
	}
	subject = strings.TrimSpace(subject)
	record, ok := q.trusteeRecord(subject)
	if !ok {
		return 0, ErrNoTrustees
	}
	trusteeID = strings.TrimSpace(trusteeID)
	if !containsString(record.trustees, trusteeID) {
		return 0, ErrNotTrustee
	}

	remaining := make([]string, 0, len(record.trustees)-1)
	for _, trustee := range record.trustees {
		if trustee != trusteeID {
			remaining = append(remaining, trustee)
		}
	}
	if len(remaining) < record.threshold {
		return 0, ErrQuorumUnreachable
	}

	q.expireAll()
	changed := 0
	for _, c := range q.cases {
		if c.subject != subject || c.status != CaseOpen && c.status != CaseApproved {
			continue
		}
		if _, approved := c.approvals[trusteeID]; !approved {
			continue
		}
		delete(c.approvals, trusteeID)
		changed++
		if len(c.approvals) >= c.threshold {
			c.status = CaseApproved
		} else {
			c.status = CaseOpen
		}
	}
	record.trustees = remaining
	return changed, nil
}

// OpenCase opens one time bounded recovery case.
func (q *TrusteeRecoveryQuorum) OpenCase(subject, reason string) (CaseView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return CaseView{}, ErrInvalidConfig
	}
	if strings.TrimSpace(subject) == "" {
		return CaseView{}, ErrInvalidSubject
	}
	subject = strings.TrimSpace(subject)
	if strings.TrimSpace(reason) == "" {
		return CaseView{}, ErrInvalidCase
	}
	record, ok := q.trusteeRecord(subject)
	if !ok {
		return CaseView{}, ErrNoTrustees
	}

	q.expireAll()
	if _, active := q.caseActiveForSubject(subject); active {
		return CaseView{}, ErrCaseActive
	}
	if q.activeCaseCount() >= q.cfg.MaxActiveCases {
		return CaseView{}, ErrCaseLimit
	}

	id := q.nextCaseID()
	c := &caseRecord{
		id:          id,
		subject:     subject,
		reason:      reason,
		status:      CaseOpen,
		openedTick:  q.tick,
		expiresTick: addSaturating(q.tick, q.cfg.WindowTicks),
		approvals:   make(map[string]struct{}),
		threshold:   record.threshold,
		generation:  record.generation,
	}
	q.cases[id] = c
	return c.view(), nil
}

// Approve records one trustee approval for a case.
func (q *TrusteeRecoveryQuorum) Approve(caseID, trusteeID string) (ApprovalState, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return ApprovalState{}, ErrInvalidConfig
	}
	c, ok := q.cases[caseID]
	if !ok {
		return ApprovalState{}, ErrCaseNotFound
	}
	q.expireCase(c)
	switch c.status {
	case CaseExpired:
		return ApprovalState{}, ErrCaseExpired
	case CaseVoided:
		return ApprovalState{}, ErrCaseStale
	case CaseCompleted, CaseCanceled:
		return ApprovalState{}, ErrCaseClosed
	}

	record, ok := q.trusteeRecord(c.subject)
	if !ok || record.generation != c.generation {
		return ApprovalState{}, ErrCaseStale
	}
	trusteeID = strings.TrimSpace(trusteeID)
	if !containsString(record.trustees, trusteeID) {
		return ApprovalState{}, ErrNotTrustee
	}
	if _, approved := c.approvals[trusteeID]; approved {
		return q.approvalState(c), nil
	}

	c.approvals[trusteeID] = struct{}{}
	if len(c.approvals) >= c.threshold {
		c.status = CaseApproved
	} else {
		c.status = CaseOpen
	}
	return q.approvalState(c), nil
}

// Cancel closes an open case without issuing a grant.
func (q *TrusteeRecoveryQuorum) Cancel(caseID, actor string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return ErrInvalidConfig
	}
	c, ok := q.cases[caseID]
	if !ok {
		return ErrCaseNotFound
	}
	q.expireCase(c)
	switch c.status {
	case CaseExpired:
		return ErrCaseExpired
	case CaseVoided:
		return ErrCaseStale
	case CaseCompleted, CaseCanceled:
		return ErrCaseClosed
	}

	record, ok := q.trusteeRecord(c.subject)
	if !ok || record.generation != c.generation {
		return ErrCaseStale
	}
	actor = strings.TrimSpace(actor)
	if actor != c.subject && !containsString(record.trustees, actor) {
		return ErrNotTrustee
	}
	c.status = CaseCanceled
	return nil
}

// Complete issues a one-shot recovery grant when quorum is met.
func (q *TrusteeRecoveryQuorum) Complete(caseID, credentialFingerprint string) (Grant, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return Grant{}, ErrInvalidConfig
	}
	c, ok := q.cases[caseID]
	if !ok {
		return Grant{}, ErrCaseNotFound
	}
	q.expireCase(c)
	switch c.status {
	case CaseExpired:
		return Grant{}, ErrCaseExpired
	case CaseVoided:
		return Grant{}, ErrCaseStale
	case CaseCompleted, CaseCanceled:
		return Grant{}, ErrCaseClosed
	}

	record, ok := q.trusteeRecord(c.subject)
	if !ok || record.generation != c.generation {
		return Grant{}, ErrCaseStale
	}
	if len(c.approvals) < c.threshold {
		c.status = CaseOpen
		return Grant{}, ErrQuorumNotMet
	}
	if strings.TrimSpace(credentialFingerprint) == "" {
		return Grant{}, ErrInvalidGrant
	}

	c.status = CaseApproved
	grantID := q.nextGrantID()
	g := &grantRecord{
		id:                    grantID,
		subject:               c.subject,
		caseID:                c.id,
		credentialFingerprint: credentialFingerprint,
		issuedTick:            q.tick,
		active:                true,
	}
	q.grants[grantID] = g
	q.grantIDs = append(q.grantIDs, grantID)
	c.status = CaseCompleted
	c.grantID = grantID
	return g.view(), nil
}

// Case returns one case view.
func (q *TrusteeRecoveryQuorum) Case(caseID string) (CaseView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	c, ok := q.cases[caseID]
	if !ok {
		return CaseView{}, false
	}
	q.expireCase(c)
	return c.view(), true
}

// Grant returns one recovery grant.
func (q *TrusteeRecoveryQuorum) Grant(grantID string) (Grant, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	g, ok := q.grants[grantID]
	if !ok {
		return Grant{}, false
	}
	return g.view(), true
}

// ActiveGrants returns active recovery grants of one subject.
func (q *TrusteeRecoveryQuorum) ActiveGrants(subject string) []Grant {
	q.mu.Lock()
	defer q.mu.Unlock()
	subject = strings.TrimSpace(subject)
	grants := make([]Grant, 0)
	for _, grantID := range q.grantIDs {
		g, ok := q.grants[grantID]
		if !ok || !g.active || g.subject != subject {
			continue
		}
		grants = append(grants, g.view())
	}
	return grants
}

// Stats returns registry counters.
func (q *TrusteeRecoveryQuorum) Stats() QuorumStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.expireAll()
	stats := QuorumStats{Subjects: len(q.trustees)}
	for _, c := range q.cases {
		switch c.status {
		case CaseOpen, CaseApproved:
			stats.ActiveCases++
		case CaseCompleted:
			stats.Completed++
		}
	}
	for _, g := range q.grants {
		if g.active {
			stats.ActiveGrants++
		}
	}
	return stats
}

type trusteeSnapshot struct {
	Subject    string   `json:"subject"`
	Trustees   []string `json:"trustees"`
	Threshold  int      `json:"threshold"`
	Generation uint64   `json:"generation"`
}

type caseSnapshot struct {
	ID          string   `json:"id"`
	Subject     string   `json:"subject"`
	Reason      string   `json:"reason"`
	Status      string   `json:"status"`
	OpenedTick  uint64   `json:"opened_tick"`
	ExpiresTick uint64   `json:"expires_tick"`
	Approvals   []string `json:"approvals"`
	Threshold   int      `json:"threshold"`
	Generation  uint64   `json:"generation"`
	GrantID     string   `json:"grant_id"`
}

type grantSnapshot struct {
	ID                    string `json:"id"`
	Subject               string `json:"subject"`
	CaseID                string `json:"case_id"`
	CredentialFingerprint string `json:"credential_fingerprint"`
	IssuedTick            uint64 `json:"issued_tick"`
	Active                bool   `json:"active"`
}

type quorumSnapshot struct {
	Version   int               `json:"version"`
	Config    Config            `json:"config"`
	Tick      uint64            `json:"tick"`
	NextCase  uint64            `json:"next_case"`
	NextGrant uint64            `json:"next_grant"`
	Trustees  []trusteeSnapshot `json:"trustees"`
	Cases     []caseSnapshot    `json:"cases"`
	Grants    []grantSnapshot   `json:"grants"`
}

const snapshotVersion = 1

// Snapshot serializes the whole registry.
func (q *TrusteeRecoveryQuorum) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.configOK() {
		return nil, ErrInvalidConfig
	}

	snapshot := quorumSnapshot{
		Version:   snapshotVersion,
		Config:    q.cfg,
		Tick:      q.tick,
		NextCase:  q.nextCase,
		NextGrant: q.nextGrant,
	}

	subjects := make([]string, 0, len(q.trustees))
	for subject := range q.trustees {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)
	for _, subject := range subjects {
		record := q.trustees[subject]
		snapshot.Trustees = append(snapshot.Trustees, trusteeSnapshot{
			Subject:    record.subject,
			Trustees:   copyStrings(record.trustees),
			Threshold:  record.threshold,
			Generation: record.generation,
		})
	}

	caseIDs := make([]string, 0, len(q.cases))
	for caseID := range q.cases {
		caseIDs = append(caseIDs, caseID)
	}
	sort.Strings(caseIDs)
	for _, caseID := range caseIDs {
		c := q.cases[caseID]
		snapshot.Cases = append(snapshot.Cases, caseSnapshot{
			ID:          c.id,
			Subject:     c.subject,
			Reason:      c.reason,
			Status:      c.status,
			OpenedTick:  c.openedTick,
			ExpiresTick: c.expiresTick,
			Approvals:   sortedKeys(c.approvals),
			Threshold:   c.threshold,
			Generation:  c.generation,
			GrantID:     c.grantID,
		})
	}

	for _, grantID := range q.grantIDs {
		g, ok := q.grants[grantID]
		if !ok {
			continue
		}
		snapshot.Grants = append(snapshot.Grants, grantSnapshot{
			ID:                    g.id,
			Subject:               g.subject,
			CaseID:                g.caseID,
			CredentialFingerprint: g.credentialFingerprint,
			IssuedTick:            g.issuedTick,
			Active:                g.active,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole registry from a snapshot.
func (q *TrusteeRecoveryQuorum) Restore(data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	var snapshot quorumSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || !validConfig(snapshot.Config) {
		return ErrBadSnapshot
	}

	trustees := make(map[string]*trusteeRecord, len(snapshot.Trustees))
	for _, item := range snapshot.Trustees {
		subject := strings.TrimSpace(item.Subject)
		if subject == "" || item.Subject != subject || item.Generation == 0 {
			return ErrBadSnapshot
		}
		if _, exists := trustees[subject]; exists {
			return ErrBadSnapshot
		}
		set, ok := normalizeTrustees(item.Trustees)
		if !ok || len(set) != len(item.Trustees) || len(set) < 2 || len(set) > snapshot.Config.MaxTrustees {
			return ErrBadSnapshot
		}
		if item.Threshold < 2 || item.Threshold > len(set) {
			return ErrBadSnapshot
		}
		trustees[subject] = &trusteeRecord{
			subject:    subject,
			trustees:   set,
			threshold:  item.Threshold,
			generation: item.Generation,
		}
	}

	cases := make(map[string]*caseRecord, len(snapshot.Cases))
	for _, item := range snapshot.Cases {
		if item.ID == "" || item.ID != strings.TrimSpace(item.ID) {
			return ErrBadSnapshot
		}
		if _, exists := cases[item.ID]; exists {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(item.Subject) == "" || strings.TrimSpace(item.Reason) == "" {
			return ErrBadSnapshot
		}
		record, ok := trustees[item.Subject]
		if !ok {
			return ErrBadSnapshot
		}
		switch item.Status {
		case CaseOpen, CaseApproved, CaseCompleted, CaseExpired, CaseCanceled, CaseVoided:
		default:
			return ErrBadSnapshot
		}
		if item.ExpiresTick < item.OpenedTick || item.Threshold < 2 {
			return ErrBadSnapshot
		}
		approvals := make(map[string]struct{}, len(item.Approvals))
		for _, trustee := range item.Approvals {
			if strings.TrimSpace(trustee) == "" || trustee != strings.TrimSpace(trustee) {
				return ErrBadSnapshot
			}
			if _, duplicate := approvals[trustee]; duplicate {
				return ErrBadSnapshot
			}
			approvals[trustee] = struct{}{}
		}
		if item.Status == CaseOpen || item.Status == CaseApproved {
			if item.Generation != record.generation || item.Threshold != record.threshold {
				return ErrBadSnapshot
			}
			if item.ExpiresTick != 0 && snapshot.Tick >= item.ExpiresTick {
				return ErrBadSnapshot
			}
			for trustee := range approvals {
				if !containsString(record.trustees, trustee) {
					return ErrBadSnapshot
				}
			}
			if len(approvals) >= item.Threshold && item.Status != CaseApproved {
				return ErrBadSnapshot
			}
		}
		if item.Status == CaseCompleted && item.GrantID == "" {
			return ErrBadSnapshot
		}
		cases[item.ID] = &caseRecord{
			id:          item.ID,
			subject:     item.Subject,
			reason:      item.Reason,
			status:      item.Status,
			openedTick:  item.OpenedTick,
			expiresTick: item.ExpiresTick,
			approvals:   approvals,
			threshold:   item.Threshold,
			generation:  item.Generation,
			grantID:     item.GrantID,
		}
	}

	grants := make(map[string]*grantRecord, len(snapshot.Grants))
	grantIDs := make([]string, 0, len(snapshot.Grants))
	for _, item := range snapshot.Grants {
		if item.ID == "" || item.ID != strings.TrimSpace(item.ID) {
			return ErrBadSnapshot
		}
		if _, exists := grants[item.ID]; exists {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(item.Subject) == "" || strings.TrimSpace(item.CaseID) == "" {
			return ErrBadSnapshot
		}
		c, ok := cases[item.CaseID]
		if !ok || c.grantID != item.ID || c.status != CaseCompleted || c.subject != item.Subject {
			return ErrBadSnapshot
		}
		if !item.Active {
			return ErrBadSnapshot
		}
		grants[item.ID] = &grantRecord{
			id:                    item.ID,
			subject:               item.Subject,
			caseID:                item.CaseID,
			credentialFingerprint: item.CredentialFingerprint,
			issuedTick:            item.IssuedTick,
			active:                item.Active,
		}
		grantIDs = append(grantIDs, item.ID)
	}
	for _, c := range cases {
		if c.status == CaseCompleted {
			if _, ok := grants[c.grantID]; !ok {
				return ErrBadSnapshot
			}
		} else if c.grantID != "" {
			return ErrBadSnapshot
		}
	}

	q.cfg = snapshot.Config
	q.tick = snapshot.Tick
	q.nextCase = snapshot.NextCase
	q.nextGrant = snapshot.NextGrant
	q.trustees = trustees
	q.cases = cases
	q.grants = grants
	q.grantIDs = grantIDs
	return nil
}
