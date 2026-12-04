package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the taint flow ledger.
var (
	ErrInvalidObject  = errors.New("invalid taint object")
	ErrObjectExists   = errors.New("taint object already exists")
	ErrObjectNotFound = errors.New("taint object not found")
	ErrMarkerUnknown  = errors.New("unknown sensitivity marker")
	ErrMarkerLimit    = errors.New("marker limit reached")
	ErrObjectLimit    = errors.New("object limit reached")
	ErrInvalidGrant   = errors.New("invalid declassification grant")
	ErrGrantNotFound  = errors.New("declassification grant not found")
	ErrGrantExpired   = errors.New("declassification grant expired")
	ErrGrantRevoked   = errors.New("declassification grant revoked")
	ErrGrantLimit     = errors.New("grant limit reached")
	ErrTaintBlocked   = errors.New("taint blocked at sink")
	ErrBadSnapshot    = errors.New("malformed taint snapshot")
)

// FlowConfig carries the ledger limits and the recognised marker universe.
type FlowConfig struct {
	MaxObjects          int
	MaxMarkersPerObject int
	MaxGrants           int
	KnownMarkers        []string
}

// ObjectInput is one taint object submitted for registration.
type ObjectInput struct {
	ID      string
	Markers []string
	Origin  string
}

// ObjectRecord is the stored taint state of one object.
type ObjectRecord struct {
	ID        string
	Markers   []string
	Origin    string
	CreatedAt time.Time
}

// DeclassGrant is one request to remove markers from a single object.
type DeclassGrant struct {
	ID        string
	ObjectID  string
	Markers   []string
	Approver  string
	ExpiresAt time.Time
}

// GrantRecord is the stored state of one declassification grant.
type GrantRecord struct {
	ID        string
	ObjectID  string
	Markers   []string
	Approver  string
	IssuedAt  time.Time
	ExpiresAt time.Time
	Revoked   bool
}

// SinkSpec describes the markers a downstream sink may receive.
type SinkSpec struct {
	Name    string
	Allowed []string
}

// Admission is the sink decision for one object.
type Admission struct {
	Sink     string
	ObjectID string
	Allowed  bool
	Blocked  []string
}

// FlowStats summarises the ledger counters.
type FlowStats struct {
	Objects      int
	Grants       int
	Declassified int
	Blocked      int
}

// TaintFlowLedger owns objects, marker propagation and declassification grants.
type TaintFlowLedger struct {
	cfg FlowConfig
	now time.Time
	mu  sync.Mutex
}

// NewTaintFlowLedger builds an empty ledger with the given limits.
func NewTaintFlowLedger(cfg FlowConfig) *TaintFlowLedger {
	copied := cfg
	copied.KnownMarkers = append([]string(nil), cfg.KnownMarkers...)
	return &TaintFlowLedger{cfg: copied}
}

// Config returns the limits the ledger was built with.
func (l *TaintFlowLedger) Config() FlowConfig {
	out := l.cfg
	out.KnownMarkers = append([]string(nil), l.cfg.KnownMarkers...)
	return out
}

// SetNow moves the module clock used for grant decisions.
func (l *TaintFlowLedger) SetNow(now time.Time) {
	l.now = now
}

// Register stores one source object with its initial marker set.
func (l *TaintFlowLedger) Register(obj ObjectInput) (ObjectRecord, error) {
	return ObjectRecord{}, errNotImplemented
}

// Derive creates a child object whose markers join its parent and extra set.
func (l *TaintFlowLedger) Derive(parentID, childID string, extra []string) (ObjectRecord, error) {
	return ObjectRecord{}, errNotImplemented
}

// Grant issues one declassification grant for markers on a single object.
func (l *TaintFlowLedger) Grant(grant DeclassGrant) (GrantRecord, error) {
	return GrantRecord{}, errNotImplemented
}

// Declassify applies one live grant to its target object.
func (l *TaintFlowLedger) Declassify(objectID, grantID string) (ObjectRecord, error) {
	return ObjectRecord{}, errNotImplemented
}

// RevokeGrant marks one grant as revoked.
func (l *TaintFlowLedger) RevokeGrant(grantID string) error {
	return errNotImplemented
}

// TaintOf returns the current marker set of one object.
func (l *TaintFlowLedger) TaintOf(objectID string) ([]string, bool) {
	return nil, false
}

// Admit checks whether one object may reach the given sink.
func (l *TaintFlowLedger) Admit(objectID string, sink SinkSpec) (Admission, error) {
	return Admission{}, errNotImplemented
}

// SweepExpiredGrants removes grants whose expiry has been reached.
func (l *TaintFlowLedger) SweepExpiredGrants() int {
	return 0
}

// ObjectCount returns the number of stored objects.
func (l *TaintFlowLedger) ObjectCount() int {
	return 0
}

// GrantCount returns the number of stored grants, including revoked ones.
func (l *TaintFlowLedger) GrantCount() int {
	return 0
}

// Snapshot exports objects, grants and absolute grant expiry.
func (l *TaintFlowLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *TaintFlowLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current ledger counters.
func (l *TaintFlowLedger) Stats() FlowStats {
	return FlowStats{}
}
