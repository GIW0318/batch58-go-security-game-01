package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
	"time"
)

// Sentinel errors reported by the federation trust ledger.
var (
	ErrInvalidConfig    = errors.New("invalid federation config")
	ErrInvalidEntity    = errors.New("invalid federation entity")
	ErrInvalidStatement = errors.New("invalid trust statement")
	ErrInvalidMark      = errors.New("invalid trust mark")
	ErrAnchorExists     = errors.New("trust anchor already registered")
	ErrStatementBudget  = errors.New("trust statement budget exhausted")
	ErrMarkBudget       = errors.New("trust mark budget exhausted")
	ErrStaleStatement   = errors.New("stale trust statement generation")
	ErrMarkExists       = errors.New("trust mark already present")
	ErrRevoked          = errors.New("federation entity revoked")
	ErrNoTrustPath      = errors.New("no trust path to an anchor")
	ErrExpiredStatement = errors.New("trust statement expired")
	ErrChainDepth       = errors.New("trust chain depth exceeded")
	ErrMarkMissing      = errors.New("required trust mark missing")
	ErrBadSnapshot      = errors.New("malformed federation snapshot")
)

// FederationConfig carries the chain depth and statement/mark budgets.
type FederationConfig struct {
	MaxChainDepth int
	MaxStatements int
	MaxMarks      int
}

// AnchorSpec is one trust anchor registration.
type AnchorSpec struct {
	EntityID  string
	Priority  int
	ExpiresAt time.Time
}

// StatementSpec is one superior-to-subordinate trust statement.
type StatementSpec struct {
	Issuer     string
	Subject    string
	Generation int64
	ExpiresAt  time.Time
}

// TrustMarkSpec is one trust mark assertion.
type TrustMarkSpec struct {
	Issuer    string
	Subject   string
	Mark      string
	ExpiresAt time.Time
}

// ChainLink is one statement selected into a resolved trust chain.
type ChainLink struct {
	Issuer     string
	Subject    string
	Generation int64
	ExpiresAt  time.Time
}

// TrustChain is the deterministic path from a leaf entity to a trust anchor.
type TrustChain struct {
	Leaf   string
	Anchor string
	Links  []ChainLink
	Marks  []string
	Depth  int
}

// EntityStatus is the queryable summary of one federation entity.
type EntityStatus struct {
	EntityID       string
	Anchor         bool
	Revoked        bool
	StatementCount int
	MarkCount      int
}

type statementPair struct {
	issuer  string
	subject string
}

type markKey struct {
	issuer  string
	subject string
	mark    string
}

type statementRecord struct {
	spec StatementSpec
}

type resolvedPath struct {
	links    []ChainLink
	entities []string
	anchor   string
	priority int
}

type snapshotAnchor struct {
	EntityID  string    `json:"entity_id"`
	Priority  int       `json:"priority"`
	ExpiresAt time.Time `json:"expires_at"`
}

type snapshotStatement struct {
	Issuer     string    `json:"issuer"`
	Subject    string    `json:"subject"`
	Generation int64     `json:"generation"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type snapshotMark struct {
	Issuer    string    `json:"issuer"`
	Subject   string    `json:"subject"`
	Mark      string    `json:"mark"`
	ExpiresAt time.Time `json:"expires_at"`
}

type snapshotEnvelope struct {
	Version    int                 `json:"version"`
	Anchors    []snapshotAnchor    `json:"anchors"`
	Statements []snapshotStatement `json:"statements"`
	Marks      []snapshotMark      `json:"marks"`
	Revoked    []string            `json:"revoked"`
}

const snapshotVersion = 1

// FederationTrustLedger owns anchors, statements, trust marks and revocations.
type FederationTrustLedger struct {
	cfg FederationConfig
	now time.Time
	mu  sync.Mutex

	anchors             map[string]AnchorSpec
	statements          map[statementPair]*statementRecord
	statementsBySubject map[string][]*statementRecord
	marks               map[markKey]TrustMarkSpec
	revoked             map[string]bool
}

// NewFederationTrustLedger builds an empty ledger with the given limits.
func NewFederationTrustLedger(cfg FederationConfig) *FederationTrustLedger {
	return &FederationTrustLedger{
		cfg:                 cfg,
		anchors:             make(map[string]AnchorSpec),
		statements:          make(map[statementPair]*statementRecord),
		statementsBySubject: make(map[string][]*statementRecord),
		marks:               make(map[markKey]TrustMarkSpec),
		revoked:             make(map[string]bool),
	}
}

// Config returns the limits the ledger was built with.
func (l *FederationTrustLedger) Config() FederationConfig {
	return l.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (l *FederationTrustLedger) SetNow(now time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

// AddAnchor registers one trust anchor.
func (l *FederationTrustLedger) AddAnchor(spec AnchorSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if spec.EntityID == "" || spec.Priority < 0 || !spec.ExpiresAt.After(l.now) {
		return ErrInvalidEntity
	}
	if _, exists := l.anchors[spec.EntityID]; exists {
		return ErrAnchorExists
	}
	if l.revoked[spec.EntityID] {
		return ErrRevoked
	}
	l.anchors[spec.EntityID] = spec
	return nil
}

// AddStatement adds or supersedes one trust statement.
func (l *FederationTrustLedger) AddStatement(spec StatementSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if spec.Issuer == "" || spec.Subject == "" || spec.Issuer == spec.Subject ||
		spec.Generation < 1 || !spec.ExpiresAt.After(l.now) {
		return ErrInvalidStatement
	}

	key := statementPair{issuer: spec.Issuer, subject: spec.Subject}
	if existing, ok := l.statements[key]; ok {
		if spec.Generation <= existing.spec.Generation {
			return ErrStaleStatement
		}
		existing.spec = spec
		return nil
	}
	if len(l.statements) >= l.cfg.MaxStatements {
		return ErrStatementBudget
	}

	record := &statementRecord{spec: spec}
	l.statements[key] = record
	l.statementsBySubject[spec.Subject] = append(l.statementsBySubject[spec.Subject], record)
	return nil
}

// AddTrustMark adds one trust mark assertion.
func (l *FederationTrustLedger) AddTrustMark(spec TrustMarkSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if spec.Issuer == "" || spec.Subject == "" || spec.Mark == "" ||
		!spec.ExpiresAt.After(l.now) {
		return ErrInvalidMark
	}

	key := markKey{issuer: spec.Issuer, subject: spec.Subject, mark: spec.Mark}
	if _, exists := l.marks[key]; exists {
		return ErrMarkExists
	}
	if len(l.marks) >= l.cfg.MaxMarks {
		return ErrMarkBudget
	}
	l.marks[key] = spec
	return nil
}

// Resolve finds the deterministic trust path for one leaf entity.
func (l *FederationTrustLedger) Resolve(subject, requiredMark string) (TrustChain, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if subject == "" {
		return TrustChain{}, ErrInvalidEntity
	}
	if l.revoked[subject] {
		return TrustChain{}, ErrRevoked
	}

	var candidates []resolvedPath
	depthOnlyFailure := false
	expiredOnlyFailure := false

	var walk func(
		current string,
		entities []string,
		links []ChainLink,
		visited map[string]bool,
		expired bool,
	)
	walk = func(
		current string,
		entities []string,
		links []ChainLink,
		visited map[string]bool,
		expired bool,
	) {
		if l.revoked[current] {
			return
		}

		if anchor, isAnchor := l.anchors[current]; isAnchor {
			if !anchor.ExpiresAt.After(l.now) {
				return
			}

			depth := len(links)
			switch {
			case expired && depth > l.cfg.MaxChainDepth:
				// The candidate failed for more than one reason.
				return
			case expired:
				expiredOnlyFailure = true
				return
			case depth > l.cfg.MaxChainDepth:
				depthOnlyFailure = true
				return
			}

			candidates = append(candidates, resolvedPath{
				links:    links,
				entities: entities,
				anchor:   current,
				priority: anchor.Priority,
			})
			return
		}

		records := append([]*statementRecord(nil), l.statementsBySubject[current]...)
		sort.Slice(records, func(i, j int) bool {
			return records[i].spec.Issuer < records[j].spec.Issuer
		})

		for _, record := range records {
			issuer := record.spec.Issuer
			if visited[issuer] || l.revoked[issuer] {
				continue
			}

			nextEntities := appendPathEntity(entities, issuer)
			nextLinks := appendPathLink(links, ChainLink{
				Issuer:     issuer,
				Subject:    current,
				Generation: record.spec.Generation,
				ExpiresAt:  record.spec.ExpiresAt,
			})
			nextExpired := expired || !record.spec.ExpiresAt.After(l.now)

			visited[issuer] = true
			walk(issuer, nextEntities, nextLinks, visited, nextExpired)
			delete(visited, issuer)
		}
	}

	walk(subject, []string{subject}, nil, map[string]bool{subject: true}, false)

	if len(candidates) == 0 {
		switch {
		case depthOnlyFailure:
			return TrustChain{}, ErrChainDepth
		case expiredOnlyFailure:
			return TrustChain{}, ErrExpiredStatement
		default:
			return TrustChain{}, ErrNoTrustPath
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		left, right := candidates[i], candidates[j]
		if len(left.links) != len(right.links) {
			return len(left.links) < len(right.links)
		}
		if left.priority != right.priority {
			return left.priority < right.priority
		}
		return entitySequenceLess(left.entities, right.entities)
	})

	selected := candidates[0]
	chain := TrustChain{
		Leaf:   subject,
		Anchor: selected.anchor,
		Links:  append([]ChainLink(nil), selected.links...),
		Marks:  make([]string, 0),
		Depth:  len(selected.links),
	}

	if requiredMark != "" {
		if !l.hasMarkOnPath(subject, requiredMark, selected.entities) {
			return TrustChain{}, ErrMarkMissing
		}
		chain.Marks = append(chain.Marks, requiredMark)
	}
	return chain, nil
}

// RevokeEntity revokes one entity and reports trust statements invalidated.
func (l *FederationTrustLedger) RevokeEntity(entityID string) int {
	if entityID == "" {
		return 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.revoked[entityID] {
		return 0
	}
	l.revoked[entityID] = true

	count := 0
	for pair := range l.statements {
		if pair.issuer == entityID || pair.subject == entityID {
			count++
		}
	}
	return count
}

// Status returns the summary of one federation entity.
func (l *FederationTrustLedger) Status(entityID string) (EntityStatus, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	_, isAnchor := l.anchors[entityID]
	isRevoked := l.revoked[entityID]

	statementCount := 0
	for pair := range l.statements {
		if pair.issuer == entityID || pair.subject == entityID {
			statementCount++
		}
	}

	markCount := 0
	for key := range l.marks {
		if key.issuer == entityID || key.subject == entityID {
			markCount++
		}
	}

	if !isAnchor && !isRevoked && statementCount == 0 && markCount == 0 {
		return EntityStatus{}, false
	}
	return EntityStatus{
		EntityID:       entityID,
		Anchor:         isAnchor,
		Revoked:        isRevoked,
		StatementCount: statementCount,
		MarkCount:      markCount,
	}, true
}

// SweepExpired removes expired anchors, statements and trust marks.
func (l *FederationTrustLedger) SweepExpired() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	removed := 0
	for entityID, anchor := range l.anchors {
		if !anchor.ExpiresAt.After(l.now) {
			delete(l.anchors, entityID)
			removed++
		}
	}

	statementsChanged := false
	for pair, record := range l.statements {
		if !record.spec.ExpiresAt.After(l.now) {
			delete(l.statements, pair)
			statementsChanged = true
			removed++
		}
	}
	if statementsChanged {
		l.rebuildStatementsBySubject()
	}

	for key, mark := range l.marks {
		if !mark.ExpiresAt.After(l.now) {
			delete(l.marks, key)
			removed++
		}
	}
	return removed
}

// StatementCount returns the number of stored trust statements.
func (l *FederationTrustLedger) StatementCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.statements)
}

// Snapshot exports anchors, statements, trust marks and revocations.
func (l *FederationTrustLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:    snapshotVersion,
		Anchors:    make([]snapshotAnchor, 0, len(l.anchors)),
		Statements: make([]snapshotStatement, 0, len(l.statements)),
		Marks:      make([]snapshotMark, 0, len(l.marks)),
		Revoked:    make([]string, 0, len(l.revoked)),
	}

	for _, anchor := range l.anchors {
		envelope.Anchors = append(envelope.Anchors, snapshotAnchor{
			EntityID:  anchor.EntityID,
			Priority:  anchor.Priority,
			ExpiresAt: anchor.ExpiresAt,
		})
	}
	sort.Slice(envelope.Anchors, func(i, j int) bool {
		return envelope.Anchors[i].EntityID < envelope.Anchors[j].EntityID
	})

	for _, record := range l.statements {
		envelope.Statements = append(envelope.Statements, snapshotStatement{
			Issuer:     record.spec.Issuer,
			Subject:    record.spec.Subject,
			Generation: record.spec.Generation,
			ExpiresAt:  record.spec.ExpiresAt,
		})
	}
	sort.Slice(envelope.Statements, func(i, j int) bool {
		if envelope.Statements[i].Issuer != envelope.Statements[j].Issuer {
			return envelope.Statements[i].Issuer < envelope.Statements[j].Issuer
		}
		return envelope.Statements[i].Subject < envelope.Statements[j].Subject
	})

	for _, mark := range l.marks {
		envelope.Marks = append(envelope.Marks, snapshotMark{
			Issuer:    mark.Issuer,
			Subject:   mark.Subject,
			Mark:      mark.Mark,
			ExpiresAt: mark.ExpiresAt,
		})
	}
	sort.Slice(envelope.Marks, func(i, j int) bool {
		if envelope.Marks[i].Issuer != envelope.Marks[j].Issuer {
			return envelope.Marks[i].Issuer < envelope.Marks[j].Issuer
		}
		if envelope.Marks[i].Subject != envelope.Marks[j].Subject {
			return envelope.Marks[i].Subject < envelope.Marks[j].Subject
		}
		return envelope.Marks[i].Mark < envelope.Marks[j].Mark
	})

	for entityID := range l.revoked {
		envelope.Revoked = append(envelope.Revoked, entityID)
	}
	sort.Strings(envelope.Revoked)

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (l *FederationTrustLedger) Restore(data []byte) error {
	if len(data) == 0 || len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(envelope); err != nil {
		return ErrBadSnapshot
	}

	anchors := make(map[string]AnchorSpec, len(envelope.Anchors))
	statements := make(map[statementPair]*statementRecord, len(envelope.Statements))
	statementsBySubject := make(map[string][]*statementRecord)
	marks := make(map[markKey]TrustMarkSpec, len(envelope.Marks))
	revoked := make(map[string]bool, len(envelope.Revoked))

	for _, anchor := range envelope.Anchors {
		anchors[anchor.EntityID] = AnchorSpec{
			EntityID:  anchor.EntityID,
			Priority:  anchor.Priority,
			ExpiresAt: anchor.ExpiresAt,
		}
	}
	for _, statement := range envelope.Statements {
		record := &statementRecord{spec: StatementSpec{
			Issuer:     statement.Issuer,
			Subject:    statement.Subject,
			Generation: statement.Generation,
			ExpiresAt:  statement.ExpiresAt,
		}}
		pair := statementPair{issuer: statement.Issuer, subject: statement.Subject}
		statements[pair] = record
		statementsBySubject[statement.Subject] = append(statementsBySubject[statement.Subject], record)
	}
	for _, mark := range envelope.Marks {
		marks[markKey{issuer: mark.Issuer, subject: mark.Subject, mark: mark.Mark}] = TrustMarkSpec{
			Issuer:    mark.Issuer,
			Subject:   mark.Subject,
			Mark:      mark.Mark,
			ExpiresAt: mark.ExpiresAt,
		}
	}
	for _, entityID := range envelope.Revoked {
		revoked[entityID] = true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	for entityID := range l.revoked {
		revoked[entityID] = true
	}
	l.anchors = anchors
	l.statements = statements
	l.statementsBySubject = statementsBySubject
	l.marks = marks
	l.revoked = revoked
	return nil
}

func (l *FederationTrustLedger) rebuildStatementsBySubject() {
	bySubject := make(map[string][]*statementRecord)
	for _, record := range l.statements {
		bySubject[record.spec.Subject] = append(bySubject[record.spec.Subject], record)
	}
	l.statementsBySubject = bySubject
}

func (l *FederationTrustLedger) hasMarkOnPath(subject, requiredMark string, entities []string) bool {
	onPath := make(map[string]bool, len(entities))
	for _, entityID := range entities {
		onPath[entityID] = true
	}

	for key, mark := range l.marks {
		if key.subject == subject && key.mark == requiredMark &&
			mark.ExpiresAt.After(l.now) && !l.revoked[mark.Issuer] && onPath[mark.Issuer] {
			return true
		}
	}
	return false
}

func appendPathEntity(entities []string, entityID string) []string {
	next := make([]string, len(entities)+1)
	copy(next, entities)
	next[len(entities)] = entityID
	return next
}

func appendPathLink(links []ChainLink, link ChainLink) []ChainLink {
	next := make([]ChainLink, len(links)+1)
	copy(next, links)
	next[len(links)] = link
	return next
}

func entitySequenceLess(left, right []string) bool {
	limit := len(left)
	if len(right) < limit {
		limit = len(right)
	}
	for i := 0; i < limit; i++ {
		if left[i] != right[i] {
			return left[i] < right[i]
		}
	}
	return len(left) < len(right)
}

func validateSnapshot(envelope snapshotEnvelope) error {
	if envelope.Version != snapshotVersion ||
		envelope.Anchors == nil ||
		envelope.Statements == nil ||
		envelope.Marks == nil ||
		envelope.Revoked == nil {
		return ErrBadSnapshot
	}

	anchorIDs := make(map[string]bool, len(envelope.Anchors))
	for _, anchor := range envelope.Anchors {
		if anchor.EntityID == "" || anchor.Priority < 0 || anchor.ExpiresAt.IsZero() ||
			anchorIDs[anchor.EntityID] {
			return ErrBadSnapshot
		}
		anchorIDs[anchor.EntityID] = true
	}

	statementPairs := make(map[statementPair]bool, len(envelope.Statements))
	for _, statement := range envelope.Statements {
		if statement.Issuer == "" || statement.Subject == "" ||
			statement.Issuer == statement.Subject || statement.Generation < 1 ||
			statement.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		pair := statementPair{issuer: statement.Issuer, subject: statement.Subject}
		if statementPairs[pair] {
			return ErrBadSnapshot
		}
		statementPairs[pair] = true
	}

	markKeys := make(map[markKey]bool, len(envelope.Marks))
	for _, mark := range envelope.Marks {
		if mark.Issuer == "" || mark.Subject == "" || mark.Mark == "" || mark.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		key := markKey{issuer: mark.Issuer, subject: mark.Subject, mark: mark.Mark}
		if markKeys[key] {
			return ErrBadSnapshot
		}
		markKeys[key] = true
	}

	revokedIDs := make(map[string]bool, len(envelope.Revoked))
	for _, entityID := range envelope.Revoked {
		if entityID == "" || revokedIDs[entityID] {
			return ErrBadSnapshot
		}
		revokedIDs[entityID] = true
	}
	return nil
}
