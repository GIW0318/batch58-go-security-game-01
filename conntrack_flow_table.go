package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg FlowTableConfig
	now time.Time
	mu  sync.Mutex
}

// NewConntrackFlowTable builds an empty flow table with the given limits.
func NewConntrackFlowTable(cfg FlowTableConfig) *ConntrackFlowTable {
	return &ConntrackFlowTable{cfg: cfg}
}

// Config returns the limits the table was built with.
func (t *ConntrackFlowTable) Config() FlowTableConfig {
	return t.cfg
}

// SetNow moves the module clock used for idle decisions.
func (t *ConntrackFlowTable) SetNow(now time.Time) {
	t.now = now
}

// Observe admits or refreshes one packet and returns the flow verdict.
func (t *ConntrackFlowTable) Observe(pkt Packet) (FlowDecision, error) {
	return FlowDecision{}, errNotImplemented
}

// Lookup returns one flow located by either direction of its key.
func (t *ConntrackFlowTable) Lookup(key FlowKey) (FlowRecord, bool) {
	return FlowRecord{}, false
}

// CloseFlow removes one flow located by either direction of its key.
func (t *ConntrackFlowTable) CloseFlow(key FlowKey) bool {
	return false
}

// SweepExpired removes idle-expired flows and reports how many were removed.
func (t *ConntrackFlowTable) SweepExpired() int {
	return 0
}

// FlowCount returns the number of live flow entries.
func (t *ConntrackFlowTable) FlowCount() int {
	return 0
}

// Stats returns the table counters.
func (t *ConntrackFlowTable) Stats() FlowStats {
	return FlowStats{}
}

// Snapshot exports every flow with its state and absolute expiry.
func (t *ConntrackFlowTable) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table state from a snapshot.
func (t *ConntrackFlowTable) Restore(data []byte) error {
	return errNotImplemented
}
