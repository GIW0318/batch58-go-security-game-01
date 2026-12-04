package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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
	cfg          FlowConfig
	now          time.Time
	knownMarkers map[string]struct{}
	objects      map[string]ObjectRecord
	grants       map[string]GrantRecord
	stats        FlowStats
	mu           sync.Mutex
}

type snapshot struct {
	Version int              `json:"version"`
	Objects []snapshotObject `json:"objects"`
	Grants  []snapshotGrant  `json:"grants"`
	Stats   FlowStats        `json:"stats"`
}

type snapshotObject struct {
	ID        string    `json:"id"`
	Markers   []string  `json:"markers"`
	Origin    string    `json:"origin"`
	CreatedAt time.Time `json:"created_at"`
}

type snapshotGrant struct {
	ID        string    `json:"id"`
	ObjectID  string    `json:"object_id"`
	Markers   []string  `json:"markers"`
	Approver  string    `json:"approver"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Revoked   bool      `json:"revoked"`
}

// NewTaintFlowLedger builds an empty ledger with the given limits.
func NewTaintFlowLedger(cfg FlowConfig) *TaintFlowLedger {
	copied := cfg
	copied.KnownMarkers = append([]string(nil), cfg.KnownMarkers...)
	known := make(map[string]struct{}, len(copied.KnownMarkers))
	for _, marker := range copied.KnownMarkers {
		normalized := normalizeMarker(marker)
		if normalized != "" {
			known[normalized] = struct{}{}
		}
	}
	return &TaintFlowLedger{
		cfg:          copied,
		knownMarkers: known,
		objects:      make(map[string]ObjectRecord),
		grants:       make(map[string]GrantRecord),
	}
}

// Config returns the limits the ledger was built with.
func (l *TaintFlowLedger) Config() FlowConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.cfg
	out.KnownMarkers = append([]string(nil), l.cfg.KnownMarkers...)
	return out
}

// SetNow moves the module clock used for grant decisions.
func (l *TaintFlowLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// Register stores one source object with its initial marker set.
func (l *TaintFlowLedger) Register(obj ObjectInput) (ObjectRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if isBlank(obj.ID) || isBlank(obj.Origin) {
		return ObjectRecord{}, ErrInvalidObject
	}
	markers, err := normalizeMarkers(obj.Markers, l.knownMarkers)
	if err != nil {
		return ObjectRecord{}, err
	}
	if len(markers) > l.cfg.MaxMarkersPerObject {
		return ObjectRecord{}, ErrMarkerLimit
	}
	if _, exists := l.objects[obj.ID]; exists {
		return ObjectRecord{}, ErrObjectExists
	}
	if len(l.objects) >= l.cfg.MaxObjects {
		return ObjectRecord{}, ErrObjectLimit
	}

	record := ObjectRecord{
		ID:        obj.ID,
		Markers:   markers,
		Origin:    obj.Origin,
		CreatedAt: l.now,
	}
	l.objects[record.ID] = record
	return cloneObject(record), nil
}

// Derive creates a child object whose markers join its parent and extra set.
func (l *TaintFlowLedger) Derive(parentID, childID string, extra []string) (ObjectRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	parent, exists := l.objects[parentID]
	if !exists {
		return ObjectRecord{}, ErrObjectNotFound
	}
	if isBlank(childID) {
		return ObjectRecord{}, ErrInvalidObject
	}
	if _, exists := l.objects[childID]; exists {
		return ObjectRecord{}, ErrObjectExists
	}

	extraMarkers, err := normalizeMarkers(extra, l.knownMarkers)
	if err != nil {
		return ObjectRecord{}, err
	}
	union := make(map[string]struct{}, len(parent.Markers)+len(extraMarkers))
	for _, marker := range parent.Markers {
		union[marker] = struct{}{}
	}
	for _, marker := range extraMarkers {
		union[marker] = struct{}{}
	}
	markers := sortedMarkers(union)
	if len(markers) > l.cfg.MaxMarkersPerObject {
		return ObjectRecord{}, ErrMarkerLimit
	}
	if len(l.objects) >= l.cfg.MaxObjects {
		return ObjectRecord{}, ErrObjectLimit
	}

	record := ObjectRecord{
		ID:        childID,
		Markers:   markers,
		Origin:    parent.Origin,
		CreatedAt: l.now,
	}
	l.objects[record.ID] = record
	return cloneObject(record), nil
}

// Grant issues one declassification grant for markers on a single object.
func (l *TaintFlowLedger) Grant(grant DeclassGrant) (GrantRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if isBlank(grant.ID) || isBlank(grant.ObjectID) || isBlank(grant.Approver) || len(grant.Markers) == 0 {
		return GrantRecord{}, ErrInvalidGrant
	}
	markers, err := normalizeMarkers(grant.Markers, l.knownMarkers)
	if err != nil || len(markers) == 0 {
		return GrantRecord{}, ErrInvalidGrant
	}
	if !grant.ExpiresAt.After(l.now) {
		return GrantRecord{}, ErrInvalidGrant
	}
	if _, exists := l.grants[grant.ID]; exists {
		return GrantRecord{}, ErrInvalidGrant
	}
	object, exists := l.objects[grant.ObjectID]
	if !exists {
		return GrantRecord{}, ErrInvalidGrant
	}
	current := markerSet(object.Markers)
	for _, marker := range markers {
		if _, ok := current[marker]; !ok {
			return GrantRecord{}, ErrInvalidGrant
		}
	}
	if len(l.grants) >= l.cfg.MaxGrants {
		return GrantRecord{}, ErrGrantLimit
	}

	record := GrantRecord{
		ID:        grant.ID,
		ObjectID:  grant.ObjectID,
		Markers:   markers,
		Approver:  grant.Approver,
		IssuedAt:  l.now,
		ExpiresAt: grant.ExpiresAt,
		Revoked:   false,
	}
	l.grants[record.ID] = record
	return cloneGrant(record), nil
}

// Declassify applies one live grant to its target object.
func (l *TaintFlowLedger) Declassify(objectID, grantID string) (ObjectRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	object, exists := l.objects[objectID]
	if !exists {
		return ObjectRecord{}, ErrObjectNotFound
	}
	grant, exists := l.grants[grantID]
	if !exists {
		return ObjectRecord{}, ErrGrantNotFound
	}
	if grant.ObjectID != objectID {
		return ObjectRecord{}, ErrInvalidGrant
	}
	if grant.Revoked {
		return ObjectRecord{}, ErrGrantRevoked
	}
	if !grant.ExpiresAt.After(l.now) {
		return ObjectRecord{}, ErrGrantExpired
	}

	granted := markerSet(grant.Markers)
	remaining := make(map[string]struct{}, len(object.Markers))
	removed := false
	for _, marker := range object.Markers {
		if _, ok := granted[marker]; ok {
			removed = true
			continue
		}
		remaining[marker] = struct{}{}
	}
	object.Markers = sortedMarkers(remaining)
	l.objects[objectID] = object
	if removed {
		l.stats.Declassified++
	}
	return cloneObject(object), nil
}

// RevokeGrant marks one grant as revoked.
func (l *TaintFlowLedger) RevokeGrant(grantID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	grant, exists := l.grants[grantID]
	if !exists {
		return ErrGrantNotFound
	}
	if grant.Revoked {
		return ErrGrantRevoked
	}
	grant.Revoked = true
	l.grants[grantID] = grant
	return nil
}

// TaintOf returns the current marker set of one object.
func (l *TaintFlowLedger) TaintOf(objectID string) ([]string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	object, exists := l.objects[objectID]
	if !exists {
		return nil, false
	}
	return cloneMarkers(object.Markers), true
}

// Admit checks whether one object may reach the given sink.
func (l *TaintFlowLedger) Admit(objectID string, sink SinkSpec) (Admission, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	object, exists := l.objects[objectID]
	if !exists {
		return Admission{}, ErrObjectNotFound
	}
	if isBlank(sink.Name) {
		return Admission{}, ErrInvalidObject
	}

	allowedSet := make(map[string]struct{}, len(sink.Allowed))
	for _, marker := range sink.Allowed {
		normalized := normalizeMarker(marker)
		if normalized != "" {
			allowedSet[normalized] = struct{}{}
		}
	}
	blocked := make([]string, 0)
	for _, marker := range object.Markers {
		if _, ok := allowedSet[marker]; !ok {
			blocked = append(blocked, marker)
		}
	}
	sort.Strings(blocked)
	if len(blocked) != 0 {
		l.stats.Blocked++
		return Admission{
			Sink:     sink.Name,
			ObjectID: objectID,
			Allowed:  false,
			Blocked:  blocked,
		}, ErrTaintBlocked
	}
	return Admission{
		Sink:     sink.Name,
		ObjectID: objectID,
		Allowed:  true,
		Blocked:  []string{},
	}, nil
}

// SweepExpiredGrants removes grants whose expiry has been reached.
func (l *TaintFlowLedger) SweepExpiredGrants() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	removed := 0
	for id, grant := range l.grants {
		if grant.Revoked {
			continue
		}
		if !grant.ExpiresAt.After(l.now) {
			delete(l.grants, id)
			removed++
		}
	}
	return removed
}

// ObjectCount returns the number of stored objects.
func (l *TaintFlowLedger) ObjectCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.objects)
}

// GrantCount returns the number of stored grants, including revoked ones.
func (l *TaintFlowLedger) GrantCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.grants)
}

// Snapshot exports objects, grants and absolute grant expiry.
func (l *TaintFlowLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snap := snapshot{
		Version: 1,
		Objects: make([]snapshotObject, 0, len(l.objects)),
		Grants:  make([]snapshotGrant, 0, len(l.grants)),
		Stats:   l.stats,
	}
	objectIDs := make([]string, 0, len(l.objects))
	for id := range l.objects {
		objectIDs = append(objectIDs, id)
	}
	sort.Strings(objectIDs)
	for _, id := range objectIDs {
		object := l.objects[id]
		snap.Objects = append(snap.Objects, snapshotObject{
			ID:        object.ID,
			Markers:   cloneMarkers(object.Markers),
			Origin:    object.Origin,
			CreatedAt: object.CreatedAt,
		})
	}
	grantIDs := make([]string, 0, len(l.grants))
	for id := range l.grants {
		grantIDs = append(grantIDs, id)
	}
	sort.Strings(grantIDs)
	for _, id := range grantIDs {
		grant := l.grants[id]
		snap.Grants = append(snap.Grants, snapshotGrant{
			ID:        grant.ID,
			ObjectID:  grant.ObjectID,
			Markers:   cloneMarkers(grant.Markers),
			Approver:  grant.Approver,
			IssuedAt:  grant.IssuedAt,
			ExpiresAt: grant.ExpiresAt,
			Revoked:   grant.Revoked,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole ledger state from a snapshot.
func (l *TaintFlowLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Version != 1 || snap.Objects == nil || snap.Grants == nil {
		return ErrBadSnapshot
	}
	if snap.Stats.Objects < 0 || snap.Stats.Grants < 0 || snap.Stats.Declassified < 0 || snap.Stats.Blocked < 0 {
		return ErrBadSnapshot
	}
	if len(snap.Objects) > l.cfg.MaxObjects || len(snap.Grants) > l.cfg.MaxGrants {
		return ErrBadSnapshot
	}

	objects := make(map[string]ObjectRecord, len(snap.Objects))
	for _, item := range snap.Objects {
		if isBlank(item.ID) || isBlank(item.Origin) {
			return ErrBadSnapshot
		}
		if _, exists := objects[item.ID]; exists {
			return ErrBadSnapshot
		}
		markers, err := normalizeMarkers(item.Markers, l.knownMarkers)
		if err != nil {
			return ErrBadSnapshot
		}
		if len(markers) > l.cfg.MaxMarkersPerObject {
			return ErrBadSnapshot
		}
		objects[item.ID] = ObjectRecord{
			ID:        item.ID,
			Markers:   markers,
			Origin:    item.Origin,
			CreatedAt: item.CreatedAt,
		}
	}

	grants := make(map[string]GrantRecord, len(snap.Grants))
	for _, item := range snap.Grants {
		if isBlank(item.ID) || isBlank(item.ObjectID) || isBlank(item.Approver) || len(item.Markers) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := grants[item.ID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := objects[item.ObjectID]; !exists {
			return ErrBadSnapshot
		}
		markers, err := normalizeMarkers(item.Markers, l.knownMarkers)
		if err != nil || len(markers) == 0 {
			return ErrBadSnapshot
		}
		if len(markers) > l.cfg.MaxMarkersPerObject {
			return ErrBadSnapshot
		}
		grants[item.ID] = GrantRecord{
			ID:        item.ID,
			ObjectID:  item.ObjectID,
			Markers:   markers,
			Approver:  item.Approver,
			IssuedAt:  item.IssuedAt,
			ExpiresAt: item.ExpiresAt,
			Revoked:   item.Revoked,
		}
	}

	l.objects = objects
	l.grants = grants
	l.stats = snap.Stats
	return nil
}

// Stats returns the current ledger counters.
func (l *TaintFlowLedger) Stats() FlowStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := l.stats
	stats.Objects = len(l.objects)
	stats.Grants = len(l.grants)
	return stats
}

func normalizeMarker(marker string) string {
	return strings.ToLower(strings.TrimSpace(marker))
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func normalizeMarkers(markers []string, known map[string]struct{}) ([]string, error) {
	set := make(map[string]struct{}, len(markers))
	for _, marker := range markers {
		normalized := normalizeMarker(marker)
		if normalized == "" {
			return nil, ErrMarkerUnknown
		}
		if _, ok := known[normalized]; !ok {
			return nil, ErrMarkerUnknown
		}
		set[normalized] = struct{}{}
	}
	return sortedMarkers(set), nil
}

func markerSet(markers []string) map[string]struct{} {
	set := make(map[string]struct{}, len(markers))
	for _, marker := range markers {
		set[marker] = struct{}{}
	}
	return set
}

func sortedMarkers(set map[string]struct{}) []string {
	markers := make([]string, 0, len(set))
	for marker := range set {
		markers = append(markers, marker)
	}
	sort.Strings(markers)
	return markers
}

func cloneMarkers(markers []string) []string {
	out := make([]string, len(markers))
	copy(out, markers)
	return out
}

func cloneObject(record ObjectRecord) ObjectRecord {
	record.Markers = cloneMarkers(record.Markers)
	return record
}

func cloneGrant(record GrantRecord) GrantRecord {
	record.Markers = cloneMarkers(record.Markers)
	return record
}
