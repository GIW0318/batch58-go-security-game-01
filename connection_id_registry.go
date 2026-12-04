package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sentinel errors reported by the connection identifier registry.
var (
	ErrInvalidConnection = errors.New("invalid connection identifier")
	ErrInvalidPrefix     = errors.New("invalid routing prefix")
	ErrConnectionExists  = errors.New("connection already open")
	ErrPrefixInUse       = errors.New("routing prefix already in use")
	ErrUnknownConnection = errors.New("connection not open")
	ErrConnectionLimit   = errors.New("connection budget reached")
	ErrCIDBudget         = errors.New("connection identifier budget reached")
	ErrUnknownCID        = errors.New("connection identifier not issued")
	ErrCIDRetired        = errors.New("connection identifier retired")
	ErrResetTokenExists  = errors.New("reset token already issued")
	ErrBadSnapshot       = errors.New("malformed connection identifier snapshot")
)

// CIDConfig carries the hard limits of one registry.
type CIDConfig struct {
	MaxActivePerConnection int
	MaxConnections         int
}

// ConnectionHandle identifies one open connection and its generation.
type ConnectionHandle struct {
	ConnectionID string
	Generation   int
	RoutePrefix  string
}

// ConnectionID is one issued connection identifier.
type ConnectionID struct {
	Value        string
	ConnectionID string
	Generation   int
}

// CIDStats reports registry counters.
type CIDStats struct {
	Connections  int
	ActiveCIDs   int
	IssuedTotal  int64
	RetiredTotal int64
}

const (
	snapshotVersion = 1
	cidSeqWidth     = 8
)

// prefixPattern accepts exactly eight lowercase hexadecimal characters.
var prefixPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

// cidValuePattern captures the routing prefix and the decimal sequence of a
// well-formed identifier: <8 lowercase hex>-<at least 8 digits>.
var cidValuePattern = regexp.MustCompile(`^([0-9a-f]{8})-([0-9]{8,})$`)

// cidRecord is the durable identity state of one issued identifier. Every
// identifier ever issued stays in the global index so that Resolve can tell
// "never issued" apart from "retired" and so that generations never mix.
type cidRecord struct {
	value      string
	seq        int64
	connID     string
	generation int
	retired    bool
}

// connState is the live state of one open connection generation.
type connState struct {
	id         string
	generation int
	prefix     string
	token      string
	hasToken   bool
	active     []string // active CID values, oldest issued first
}

// snapshotFile is the versioned, self-contained serialization of a registry.
type snapshotFile struct {
	Version      int            `json:"version"`
	Seq          int64          `json:"seq"`
	IssuedTotal  int64          `json:"issuedTotal"`
	RetiredTotal int64          `json:"retiredTotal"`
	Generations  map[string]int `json:"generations"`
	Connections  []snapshotConn `json:"connections"`
	CIDs         []snapshotCID  `json:"cids"`
}

type snapshotConn struct {
	ID         string   `json:"id"`
	Prefix     string   `json:"prefix"`
	Generation int      `json:"generation"`
	Token      string   `json:"token"`
	HasToken   bool     `json:"hasToken"`
	Active     []string `json:"active"`
}

type snapshotCID struct {
	Value      string `json:"value"`
	Seq        int64  `json:"seq"`
	ConnID     string `json:"connID"`
	Generation int    `json:"generation"`
	Retired    bool   `json:"retired"`
}

// ConnectionIDRegistry owns open connections, their routing prefixes and
// the identifiers issued for each generation. All state is guarded by mu;
// in particular Migrate performs issue and retirement inside one critical
// section so the two steps are atomic with respect to concurrent callers.
type ConnectionIDRegistry struct {
	cfg CIDConfig
	mu  sync.Mutex

	// conns holds only currently open connections keyed by connection id.
	conns map[string]*connState
	// prefixOwner maps each occupied routing prefix to its open connection.
	prefixOwner map[string]string
	// cids is the global resolve index of every identifier ever issued.
	cids map[string]*cidRecord
	// lastGen remembers the highest generation opened for every connection id,
	// including ids whose connection is currently closed.
	lastGen map[string]int

	// nextSeq is the last globally assigned identifier sequence number. It is
	// monotonic and is restored as part of snapshots, so sequences are never
	// reused across restore boundaries.
	nextSeq int64

	issuedTotal  int64
	retiredTotal int64
}

// NewConnectionIDRegistry builds an empty registry with the given limits.
func NewConnectionIDRegistry(cfg CIDConfig) *ConnectionIDRegistry {
	return &ConnectionIDRegistry{
		cfg:         cfg,
		conns:       make(map[string]*connState),
		prefixOwner: make(map[string]string),
		cids:        make(map[string]*cidRecord),
		lastGen:     make(map[string]int),
	}
}

// Config returns the limits the registry was built with.
func (r *ConnectionIDRegistry) Config() CIDConfig {
	return r.cfg
}

// OpenConnection opens one connection that owns a routing prefix.
func (r *ConnectionIDRegistry) OpenConnection(connID, routePrefix string) (ConnectionHandle, error) {
	if strings.TrimSpace(connID) == "" {
		return ConnectionHandle{}, ErrInvalidConnection
	}
	if !prefixPattern.MatchString(routePrefix) {
		return ConnectionHandle{}, ErrInvalidPrefix
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.conns[connID]; exists {
		return ConnectionHandle{}, ErrConnectionExists
	}
	if owner := r.prefixOwner[routePrefix]; owner != "" && owner != connID {
		return ConnectionHandle{}, ErrPrefixInUse
	}
	if len(r.conns) >= r.cfg.MaxConnections {
		return ConnectionHandle{}, ErrConnectionLimit
	}

	generation := r.lastGen[connID] + 1
	r.lastGen[connID] = generation

	conn := &connState{
		id:         connID,
		generation: generation,
		prefix:     routePrefix,
	}
	r.conns[connID] = conn
	r.prefixOwner[routePrefix] = connID

	return ConnectionHandle{
		ConnectionID: connID,
		Generation:   generation,
		RoutePrefix:  routePrefix,
	}, nil
}

// CloseConnection retires every active identifier of one connection and
// releases its routing prefix. The connection id may be opened again with
// the next generation.
func (r *ConnectionIDRegistry) CloseConnection(connID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return ErrUnknownConnection
	}

	for _, value := range conn.active {
		record := r.cids[value]
		if record != nil && !record.retired {
			record.retired = true
			r.retiredTotal++
		}
	}

	delete(r.conns, connID)
	delete(r.prefixOwner, conn.prefix)
	return nil
}

// Connection returns the open connection summary.
func (r *ConnectionIDRegistry) Connection(connID string) (ConnectionHandle, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return ConnectionHandle{}, false
	}
	return ConnectionHandle{
		ConnectionID: conn.id,
		Generation:   conn.generation,
		RoutePrefix:  conn.prefix,
	}, true
}

// IssueCID issues one new active identifier for a connection.
func (r *ConnectionIDRegistry) IssueCID(connID string) (ConnectionID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return ConnectionID{}, ErrUnknownConnection
	}
	return r.issueCIDLocked(conn)
}

// Migrate issues a fresh identifier and then retires the oldest active one in
// the same critical section. When the per-connection budget would be
// exceeded by the new identifier, no state is changed at all.
func (r *ConnectionIDRegistry) Migrate(connID string) (ConnectionID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return ConnectionID{}, ErrUnknownConnection
	}

	// Issue first. issueCIDLocked performs the budget check before touching
	// any state, so a budget failure leaves every active identifier intact.
	issued, err := r.issueCIDLocked(conn)
	if err != nil {
		return ConnectionID{}, err
	}

	// The freshly issued value is appended at the end, so active[0] is the
	// oldest active identifier and is the migration target.
	oldest := conn.active[0]
	r.retireCIDLocked(conn, oldest)

	return issued, nil
}

// RetireCID retires one active identifier owned by the named connection.
func (r *ConnectionIDRegistry) RetireCID(connID, cid string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return ErrUnknownConnection
	}

	record, known := r.cids[cid]
	if !known || record.connID != connID {
		return ErrUnknownCID
	}
	if record.retired {
		return ErrCIDRetired
	}

	r.retireCIDLocked(conn, cid)
	return nil
}

// Resolve maps an identifier to the connection and generation it was issued
// for. The global index is the single resolution entry point, so retired
// identifiers (including those from older generations of a reopened id) can
// never be resolved onto the current generation.
func (r *ConnectionIDRegistry) Resolve(cid string) (ConnectionID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.cids[cid]
	if !ok {
		return ConnectionID{}, ErrUnknownCID
	}
	if record.retired {
		return ConnectionID{}, ErrCIDRetired
	}

	return ConnectionID{
		Value:        record.value,
		ConnectionID: record.connID,
		Generation:   record.generation,
	}, nil
}

// ResetToken issues the single reset token of an open connection generation.
func (r *ConnectionIDRegistry) ResetToken(connID string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return "", ErrUnknownConnection
	}
	if conn.hasToken {
		return "", ErrResetTokenExists
	}

	token, err := newResetToken()
	if err != nil {
		return "", err
	}
	conn.token = token
	conn.hasToken = true
	return token, nil
}

// ResetTokenOf returns the reset token already issued for an open connection.
func (r *ConnectionIDRegistry) ResetTokenOf(connID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok || !conn.hasToken {
		return "", false
	}
	return conn.token, true
}

// ActiveCIDs lists the active identifiers of a connection, oldest first.
func (r *ConnectionIDRegistry) ActiveCIDs(connID string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	conn, ok := r.conns[connID]
	if !ok {
		return nil, ErrUnknownConnection
	}

	active := make([]string, len(conn.active))
	copy(active, conn.active)
	return active, nil
}

// Snapshot exports the whole registry state as a versioned JSON document.
func (r *ConnectionIDRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	doc := snapshotFile{
		Version:      snapshotVersion,
		Seq:          r.nextSeq,
		IssuedTotal:  r.issuedTotal,
		RetiredTotal: r.retiredTotal,
		Generations:  make(map[string]int, len(r.lastGen)),
	}
	for connID, generation := range r.lastGen {
		doc.Generations[connID] = generation
	}

	connIDs := make([]string, 0, len(r.conns))
	for connID := range r.conns {
		connIDs = append(connIDs, connID)
	}
	sort.Strings(connIDs)
	for _, connID := range connIDs {
		conn := r.conns[connID]
		doc.Connections = append(doc.Connections, snapshotConn{
			ID:         conn.id,
			Prefix:     conn.prefix,
			Generation: conn.generation,
			Token:      conn.token,
			HasToken:   conn.hasToken,
			Active:     append([]string(nil), conn.active...),
		})
	}

	values := make([]string, 0, len(r.cids))
	for value := range r.cids {
		values = append(values, value)
	}
	sort.Strings(values)
	for _, value := range values {
		record := r.cids[value]
		doc.CIDs = append(doc.CIDs, snapshotCID{
			Value:      record.value,
			Seq:        record.seq,
			ConnID:     record.connID,
			Generation: record.generation,
			Retired:    record.retired,
		})
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole registry from a snapshot. Every validation and
// construction step happens on local data; the live registry is swapped only
// after the payload is proven well-formed, so a bad snapshot leaves the
// current content untouched.
func (r *ConnectionIDRegistry) Restore(data []byte) error {
	var doc snapshotFile
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}

	conns, prefixOwner, cids, lastGen, maxSeq, err := buildStateFromSnapshot(&doc)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.conns = conns
	r.prefixOwner = prefixOwner
	r.cids = cids
	r.lastGen = lastGen
	if doc.Seq > maxSeq {
		r.nextSeq = doc.Seq
	} else {
		r.nextSeq = maxSeq
	}
	r.issuedTotal = doc.IssuedTotal
	r.retiredTotal = doc.RetiredTotal
	return nil
}

// Stats reports registry counters.
func (r *ConnectionIDRegistry) Stats() CIDStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	activeCIDs := 0
	for _, conn := range r.conns {
		activeCIDs += len(conn.active)
	}
	return CIDStats{
		Connections:  len(r.conns),
		ActiveCIDs:   activeCIDs,
		IssuedTotal:  r.issuedTotal,
		RetiredTotal: r.retiredTotal,
	}
}

// issueCIDLocked assigns the next global sequence and appends a new active
// identifier. The caller must hold r.mu. The budget check happens before any
// mutation, so a rejected issuance never consumes a sequence or evicts CIDs.
func (r *ConnectionIDRegistry) issueCIDLocked(conn *connState) (ConnectionID, error) {
	if len(conn.active) >= r.cfg.MaxActivePerConnection {
		return ConnectionID{}, ErrCIDBudget
	}

	r.nextSeq++
	seq := r.nextSeq
	value := formatCIDValue(conn.prefix, seq)

	record := &cidRecord{
		value:      value,
		seq:        seq,
		connID:     conn.id,
		generation: conn.generation,
	}
	r.cids[value] = record
	conn.active = append(conn.active, value)
	r.issuedTotal++

	return ConnectionID{
		Value:        value,
		ConnectionID: conn.id,
		Generation:   conn.generation,
	}, nil
}

// retireCIDLocked marks one active identifier retired and removes it from the
// connection's ordered active list. Retiring an already-retired or unknown
// value is a no-op; callers enforce the public error semantics.
func (r *ConnectionIDRegistry) retireCIDLocked(conn *connState, value string) {
	record := r.cids[value]
	if record == nil || record.retired {
		return
	}
	record.retired = true
	r.retiredTotal++

	for index, active := range conn.active {
		if active == value {
			conn.active = append(conn.active[:index], conn.active[index+1:]...)
			return
		}
	}
}

func formatCIDValue(prefix string, seq int64) string {
	return fmt.Sprintf("%s-%0*d", prefix, cidSeqWidth, seq)
}

func newResetToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// buildStateFromSnapshot validates a decoded snapshot and constructs the new
// maps. It never touches the receiver.
func buildStateFromSnapshot(doc *snapshotFile) (
	map[string]*connState,
	map[string]string,
	map[string]*cidRecord,
	map[string]int,
	int64,
	error,
) {
	if doc.Version != snapshotVersion {
		return nil, nil, nil, nil, 0, ErrBadSnapshot
	}
	if doc.Seq < 0 || doc.IssuedTotal < 0 || doc.RetiredTotal < 0 {
		return nil, nil, nil, nil, 0, ErrBadSnapshot
	}

	lastGen := make(map[string]int, len(doc.Generations))
	for connID, generation := range doc.Generations {
		if strings.TrimSpace(connID) == "" || generation < 1 {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		lastGen[connID] = generation
	}

	cids := make(map[string]*cidRecord, len(doc.CIDs))
	seqs := make(map[int64]struct{}, len(doc.CIDs))
	var maxSeq int64
	var retiredCount int64
	for _, item := range doc.CIDs {
		prefix, seq, ok := parseCIDValue(item.Value)
		if !ok || prefix == "" {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if item.Seq != seq || item.Seq < 1 {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if strings.TrimSpace(item.ConnID) == "" || item.Generation < 1 {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if _, dup := cids[item.Value]; dup {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if _, dup := seqs[seq]; dup {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		seqs[seq] = struct{}{}
		if seq > maxSeq {
			maxSeq = seq
		}
		if item.Retired {
			retiredCount++
		}
		cids[item.Value] = &cidRecord{
			value:      item.Value,
			seq:        seq,
			connID:     item.ConnID,
			generation: item.Generation,
			retired:    item.Retired,
		}
	}

	conns := make(map[string]*connState, len(doc.Connections))
	prefixOwner := make(map[string]string, len(doc.Connections))
	for _, item := range doc.Connections {
		if strings.TrimSpace(item.ID) == "" || !prefixPattern.MatchString(item.Prefix) || item.Generation < 1 {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if _, dup := conns[item.ID]; dup {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if owner := prefixOwner[item.Prefix]; owner != "" {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if item.HasToken && item.Token == "" {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}

		active := make([]string, 0, len(item.Active))
		seenActive := make(map[string]struct{}, len(item.Active))
		for _, value := range item.Active {
			record, known := cids[value]
			if !known || record.connID != item.ID || record.generation != item.Generation || record.retired {
				return nil, nil, nil, nil, 0, ErrBadSnapshot
			}
			if _, dup := seenActive[value]; dup {
				return nil, nil, nil, nil, 0, ErrBadSnapshot
			}
			seenActive[value] = struct{}{}
			active = append(active, value)
		}

		conns[item.ID] = &connState{
			id:         item.ID,
			generation: item.Generation,
			prefix:     item.Prefix,
			token:      item.Token,
			hasToken:   item.HasToken,
			active:     active,
		}
		prefixOwner[item.Prefix] = item.ID
		if item.Generation > lastGen[item.ID] {
			lastGen[item.ID] = item.Generation
		}
	}

	// Every non-retired record belonging to an open connection must be listed
	// in that connection's active set, and vice versa (checked above).
	for _, record := range cids {
		conn, open := conns[record.connID]
		if !open {
			continue
		}
		listed := false
		for _, value := range conn.active {
			if value == record.value {
				listed = true
				break
			}
		}
		if record.retired && listed {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if !record.retired && !listed {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
		if record.generation != conn.generation && !record.retired {
			return nil, nil, nil, nil, 0, ErrBadSnapshot
		}
	}

	if doc.IssuedTotal != int64(len(cids)) {
		return nil, nil, nil, nil, 0, ErrBadSnapshot
	}
	if doc.RetiredTotal != retiredCount {
		return nil, nil, nil, nil, 0, ErrBadSnapshot
	}
	if doc.Seq < maxSeq {
		return nil, nil, nil, nil, 0, ErrBadSnapshot
	}

	return conns, prefixOwner, cids, lastGen, maxSeq, nil
}

// parseCIDValue splits a well-formed identifier into its prefix and sequence.
func parseCIDValue(value string) (string, int64, bool) {
	matches := cidValuePattern.FindStringSubmatch(value)
	if matches == nil {
		return "", 0, false
	}
	seq, err := strconv.ParseInt(matches[2], 10, 64)
	if err != nil || seq < 1 {
		return "", 0, false
	}
	return matches[1], seq, true
}
