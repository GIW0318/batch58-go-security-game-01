package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// FederationTrustLedger owns anchors, statements, trust marks and revocations.
type FederationTrustLedger struct {
	cfg FederationConfig
	now time.Time
	mu  sync.Mutex
}

// NewFederationTrustLedger builds an empty ledger with the given limits.
func NewFederationTrustLedger(cfg FederationConfig) *FederationTrustLedger {
	return &FederationTrustLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *FederationTrustLedger) Config() FederationConfig {
	return l.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (l *FederationTrustLedger) SetNow(now time.Time) {
	l.now = now
}

// AddAnchor registers one trust anchor.
func (l *FederationTrustLedger) AddAnchor(spec AnchorSpec) error {
	return errNotImplemented
}

// AddStatement adds or supersedes one trust statement.
func (l *FederationTrustLedger) AddStatement(spec StatementSpec) error {
	return errNotImplemented
}

// AddTrustMark adds one trust mark assertion.
func (l *FederationTrustLedger) AddTrustMark(spec TrustMarkSpec) error {
	return errNotImplemented
}

// Resolve finds the deterministic trust path for one leaf entity.
func (l *FederationTrustLedger) Resolve(subject, requiredMark string) (TrustChain, error) {
	return TrustChain{}, errNotImplemented
}

// RevokeEntity revokes one entity and reports trust statements invalidated.
func (l *FederationTrustLedger) RevokeEntity(entityID string) int {
	return 0
}

// Status returns the summary of one federation entity.
func (l *FederationTrustLedger) Status(entityID string) (EntityStatus, bool) {
	return EntityStatus{}, false
}

// SweepExpired removes expired anchors, statements and trust marks.
func (l *FederationTrustLedger) SweepExpired() int {
	return 0
}

// StatementCount returns the number of stored trust statements.
func (l *FederationTrustLedger) StatementCount() int {
	return 0
}

// Snapshot exports anchors, statements, trust marks and revocations.
func (l *FederationTrustLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *FederationTrustLedger) Restore(data []byte) error {
	return errNotImplemented
}
