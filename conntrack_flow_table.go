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

// Sentinel errors reported by the conntrack flow table.
var (
	ErrInvalidPacket = errors.New("invalid packet")
	ErrInvalidConfig = errors.New("invalid flow table config")
	ErrNoFlow        = errors.New("no matching flow")
	ErrBadSnapshot   = errors.New("malformed flow table snapshot")
)

// Protocol values.
const (
	ProtoTCP = "tcp"
	ProtoUDP = "udp"
)

// TCP flag bits used by Packet.
const (
	FlagSYN uint8 = 1 << iota
	FlagACK
	FlagFIN
	FlagRST
)

// Flow state values.
const (
	FlowNew         = "new"
	FlowEstablished = "established"
	FlowClosing     = "closing"
	FlowClosed      = "closed"
)

const snapshotVersion = 1

// FlowTableConfig carries the table budget and per-protocol idle lifetimes.
type FlowTableConfig struct {
	MaxFlows    int
	TCPIdle     time.Duration
	UDPIdle     time.Duration
	ClosingIdle time.Duration
}

// FlowKey is one directional five-tuple.
type FlowKey struct {
	Proto   string
	SrcAddr string
	SrcPort int
	DstAddr string
	DstPort int
}

// Packet is one observed packet without payload.
type Packet struct {
	Proto   string
	SrcAddr string
	SrcPort int
	DstAddr string
	DstPort int
	Flags   uint8
	Bytes   int64
}

// FlowDecision is the verdict returned for one observed packet.
type FlowDecision struct {
	Key       FlowKey
	State     string
	Created   bool
	Evicted   bool
	Closed    bool
	ExpiresAt time.Time
}

// FlowRecord is the stored state of one bidirectional flow.
type FlowRecord struct {
	Key        FlowKey
	State      string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	Packets    int
	Bytes      int64
}

// FlowStats is the table-level counter summary.
type FlowStats struct {
	Active  int
	Created int
	Evicted int
	Expired int
}

// ConntrackFlowTable owns bidirectional flows and their idle lifetimes.
type ConntrackFlowTable struct {
	cfg   FlowTableConfig
	now   time.Time
	flows map[FlowKey]FlowRecord
	stats FlowStats
	mu    sync.Mutex
}

type tableSnapshot struct {
	Version int          `json:"version"`
	Flows   []FlowRecord `json:"flows"`
	Stats   FlowStats    `json:"stats"`
}

// NewConntrackFlowTable builds an empty flow table with the given limits.
func NewConntrackFlowTable(cfg FlowTableConfig) *ConntrackFlowTable {
	return &ConntrackFlowTable{
		cfg:   cfg,
		now:   time.Now(),
		flows: make(map[FlowKey]FlowRecord),
	}
}

// Config returns the limits the table was built with.
func (t *ConntrackFlowTable) Config() FlowTableConfig {
	return t.cfg
}

// SetNow moves the module clock used for idle decisions.
func (t *ConntrackFlowTable) SetNow(now time.Time) {
	t.mu.Lock()
	t.now = now
	t.mu.Unlock()
}

// Observe admits or refreshes one packet and returns the flow verdict.
func (t *ConntrackFlowTable) Observe(pkt Packet) (FlowDecision, error) {
	if !validConfig(t.cfg) {
		return FlowDecision{}, ErrInvalidConfig
	}
	if err := validatePacket(pkt); err != nil {
		return FlowDecision{}, err
	}

	key := canonicalKey(FlowKey{
		Proto:   pkt.Proto,
		SrcAddr: pkt.SrcAddr,
		SrcPort: pkt.SrcPort,
		DstAddr: pkt.DstAddr,
		DstPort: pkt.DstPort,
	})

	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now
	record, exists := t.flows[key]
	if exists && expired(record, now) {
		delete(t.flows, key)
		t.stats.Expired++
		exists = false
	}

	if pkt.Proto == ProtoUDP {
		return t.observeUDP(key, record, exists, pkt, now), nil
	}
	decision, err := t.observeTCP(key, record, exists, pkt, now)
	return decision, err
}

func (t *ConntrackFlowTable) observeUDP(key FlowKey, record FlowRecord, exists bool, pkt Packet, now time.Time) FlowDecision {
	if !exists {
		evicted := t.makeRoom()
		record = FlowRecord{
			Key:        key,
			State:      FlowEstablished,
			CreatedAt:  now,
			LastSeenAt: now,
			ExpiresAt:  now.Add(t.cfg.UDPIdle),
			Packets:    1,
			Bytes:      pkt.Bytes,
		}
		t.flows[key] = record
		t.stats.Created++
		return FlowDecision{Key: key, State: record.State, Created: true, Evicted: evicted, ExpiresAt: record.ExpiresAt}
	}

	record.State = FlowEstablished
	record.LastSeenAt = now
	record.ExpiresAt = now.Add(t.cfg.UDPIdle)
	record.Packets++
	record.Bytes += pkt.Bytes
	t.flows[key] = record
	return FlowDecision{Key: key, State: record.State, ExpiresAt: record.ExpiresAt}
}

func (t *ConntrackFlowTable) observeTCP(key FlowKey, record FlowRecord, exists bool, pkt Packet, now time.Time) (FlowDecision, error) {
	if !exists {
		if pkt.Flags&FlagSYN == 0 || pkt.Flags&FlagACK != 0 || pkt.Flags&(FlagFIN|FlagRST) != 0 {
			return FlowDecision{Key: key}, ErrNoFlow
		}

		evicted := t.makeRoom()
		record = FlowRecord{
			Key:        key,
			State:      FlowNew,
			CreatedAt:  now,
			LastSeenAt: now,
			ExpiresAt:  now.Add(t.cfg.TCPIdle),
			Packets:    1,
			Bytes:      pkt.Bytes,
		}
		t.flows[key] = record
		t.stats.Created++
		return FlowDecision{Key: key, State: record.State, Created: true, Evicted: evicted, ExpiresAt: record.ExpiresAt}, nil
	}

	if pkt.Flags&FlagRST != 0 {
		delete(t.flows, key)
		return FlowDecision{Key: key, State: FlowClosed, Closed: true}, nil
	}

	record.LastSeenAt = now
	record.Packets++
	record.Bytes += pkt.Bytes

	if pkt.Flags&FlagFIN != 0 {
		if record.State != FlowClosing {
			record.State = FlowClosing
			record.ExpiresAt = now.Add(t.cfg.ClosingIdle)
		}
		t.flows[key] = record
		return FlowDecision{Key: key, State: record.State, ExpiresAt: record.ExpiresAt}, nil
	}

	if record.State == FlowClosing {
		t.flows[key] = record
		return FlowDecision{Key: key, State: record.State, ExpiresAt: record.ExpiresAt}, nil
	}

	if record.State == FlowNew && pkt.Flags&FlagSYN != 0 && pkt.Flags&FlagACK == 0 {
		record.ExpiresAt = now.Add(t.cfg.TCPIdle)
		t.flows[key] = record
		return FlowDecision{Key: key, State: record.State, ExpiresAt: record.ExpiresAt}, nil
	}

	record.State = FlowEstablished
	record.ExpiresAt = now.Add(t.cfg.TCPIdle)
	t.flows[key] = record
	return FlowDecision{Key: key, State: record.State, ExpiresAt: record.ExpiresAt}, nil
}

// Lookup returns one flow located by either direction of its key.
func (t *ConntrackFlowTable) Lookup(key FlowKey) (FlowRecord, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	record, ok := t.flows[canonicalKey(key)]
	return record, ok
}

// CloseFlow removes one flow located by either direction of its key.
func (t *ConntrackFlowTable) CloseFlow(key FlowKey) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	key = canonicalKey(key)
	if _, ok := t.flows[key]; !ok {
		return false
	}
	delete(t.flows, key)
	return true
}

// SweepExpired removes idle-expired flows and reports how many were removed.
func (t *ConntrackFlowTable) SweepExpired() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	removed := 0
	for key, record := range t.flows {
		if expired(record, t.now) {
			delete(t.flows, key)
			removed++
		}
	}
	t.stats.Expired += removed
	return removed
}

// FlowCount returns the number of live flow entries.
func (t *ConntrackFlowTable) FlowCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.flows)
}

// Stats returns the table counters.
func (t *ConntrackFlowTable) Stats() FlowStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	stats := t.stats
	stats.Active = len(t.flows)
	return stats
}

// Snapshot exports every flow with its state and absolute expiry.
func (t *ConntrackFlowTable) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	records := make([]FlowRecord, 0, len(t.flows))
	for _, record := range t.flows {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		return keyLess(records[i].Key, records[j].Key)
	})

	stats := t.stats
	stats.Active = len(t.flows)
	return json.Marshal(tableSnapshot{
		Version: snapshotVersion,
		Flows:   records,
		Stats:   stats,
	})
}

// Restore replaces the whole table state from a snapshot.
func (t *ConntrackFlowTable) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap tableSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrBadSnapshot
	}
	if snap.Flows == nil || snap.Version != snapshotVersion || snap.Stats.Created < 0 || snap.Stats.Evicted < 0 || snap.Stats.Expired < 0 {
		return ErrBadSnapshot
	}

	flows := make(map[FlowKey]FlowRecord, len(snap.Flows))
	for _, record := range snap.Flows {
		if !validRecord(record) {
			return ErrBadSnapshot
		}
		if _, duplicate := flows[record.Key]; duplicate {
			return ErrBadSnapshot
		}
		flows[record.Key] = record
	}

	stats := snap.Stats
	stats.Active = len(flows)
	evicted := 0
	if validConfig(t.cfg) {
		for len(flows) > t.cfg.MaxFlows {
			victim := oldestKey(flows)
			delete(flows, victim)
			evicted++
		}
		stats.Evicted += evicted
		stats.Active = len(flows)
	}

	t.mu.Lock()
	t.flows = flows
	t.stats = stats
	t.mu.Unlock()
	return nil
}

func validConfig(cfg FlowTableConfig) bool {
	return cfg.MaxFlows > 0 && cfg.TCPIdle > 0 && cfg.UDPIdle > 0 && cfg.ClosingIdle > 0
}

func validatePacket(pkt Packet) error {
	if pkt.Proto != ProtoTCP && pkt.Proto != ProtoUDP {
		return ErrInvalidPacket
	}
	if pkt.SrcAddr == "" || pkt.DstAddr == "" {
		return ErrInvalidPacket
	}
	if pkt.SrcPort < 1 || pkt.SrcPort > 65535 || pkt.DstPort < 1 || pkt.DstPort > 65535 {
		return ErrInvalidPacket
	}
	if pkt.Proto == ProtoUDP && pkt.Flags != 0 {
		return ErrInvalidPacket
	}
	if pkt.Bytes < 0 {
		return ErrInvalidPacket
	}
	return nil
}

func validRecord(record FlowRecord) bool {
	if !validPacketKey(record.Key) {
		return false
	}
	if canonicalKey(record.Key) != record.Key {
		return false
	}
	if record.CreatedAt.IsZero() || record.LastSeenAt.IsZero() || record.ExpiresAt.IsZero() {
		return false
	}
	if record.LastSeenAt.Before(record.CreatedAt) {
		return false
	}
	if record.Packets < 1 || record.Bytes < 0 {
		return false
	}
	switch record.Key.Proto {
	case ProtoUDP:
		return record.State == FlowEstablished
	case ProtoTCP:
		return record.State == FlowNew || record.State == FlowEstablished || record.State == FlowClosing
	default:
		return false
	}
}

func validPacketKey(key FlowKey) bool {
	if key.Proto != ProtoTCP && key.Proto != ProtoUDP {
		return false
	}
	if key.SrcAddr == "" || key.DstAddr == "" {
		return false
	}
	return key.SrcPort >= 1 && key.SrcPort <= 65535 && key.DstPort >= 1 && key.DstPort <= 65535
}

func canonicalKey(key FlowKey) FlowKey {
	reverse := FlowKey{
		Proto:   key.Proto,
		SrcAddr: key.DstAddr,
		SrcPort: key.DstPort,
		DstAddr: key.SrcAddr,
		DstPort: key.SrcPort,
	}
	if keyLess(key, reverse) {
		return key
	}
	return reverse
}

func keyLess(a, b FlowKey) bool {
	if a.Proto != b.Proto {
		return a.Proto < b.Proto
	}
	if a.SrcAddr != b.SrcAddr {
		return a.SrcAddr < b.SrcAddr
	}
	if a.SrcPort != b.SrcPort {
		return a.SrcPort < b.SrcPort
	}
	if a.DstAddr != b.DstAddr {
		return a.DstAddr < b.DstAddr
	}
	return a.DstPort < b.DstPort
}

func expired(record FlowRecord, now time.Time) bool {
	return !record.ExpiresAt.After(now)
}

func (t *ConntrackFlowTable) makeRoom() bool {
	if len(t.flows) < t.cfg.MaxFlows {
		return false
	}
	key := oldestKey(t.flows)
	delete(t.flows, key)
	t.stats.Evicted++
	return true
}

func oldestKey(flows map[FlowKey]FlowRecord) FlowKey {
	var victim FlowKey
	found := false
	for key, record := range flows {
		if !found || record.LastSeenAt.Before(flows[victim].LastSeenAt) ||
			(record.LastSeenAt.Equal(flows[victim].LastSeenAt) && keyLess(key, victim)) {
			victim = key
			found = true
		}
	}
	return victim
}
