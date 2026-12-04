package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the stateful flow table.
var (
	ErrInvalidFlow  = errors.New("invalid flow packet")
	ErrFlowNotFound = errors.New("flow entry not found")
	ErrBadSnapshot  = errors.New("malformed flow table snapshot")
)

// Flow states kept by the table.
const (
	FlowNew         = "new"
	FlowEstablished = "established"
	FlowClosing     = "closing"
)

// FlowConfig carries the table budget and the idle deadline of each state.
type FlowConfig struct {
	MaxEntries     int
	MaxPerSource   int
	NewFlowTTL     time.Duration
	EstablishedTTL time.Duration
	ClosingTTL     time.Duration
}

// FlowKey identifies one flow by its initiator side. Direction is carried by
// the packet, so the same key is used for both directions.
type FlowKey struct {
	SourceAddr string
	DestAddr   string
	SourcePort int
	DestPort   int
	Protocol   string
}

// FlowPacket is one packet offered to the table.
type FlowPacket struct {
	Key       FlowKey
	Direction string
	TCPFlags  string
}

// FlowEntry is the stored state of one flow.
type FlowEntry struct {
	Key        FlowKey
	State      string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	Packets    int
}

// FlowVerdict is the result of admitting one packet.
type FlowVerdict struct {
	Allowed bool
	State   string
	Reason  string
	Entry   FlowEntry
}

// FlowStats reports active entries by state and cumulative decisions.
type FlowStats struct {
	Active      int
	New         int
	Established int
	Closing     int
	Admitted    int
	Denied      int
}

// FlowStateWarden owns the flow table and all state transitions.
type FlowStateWarden struct {
	cfg FlowConfig
	now time.Time
	mu  sync.Mutex
}

// NewFlowStateWarden builds an empty flow table with the given limits.
func NewFlowStateWarden(cfg FlowConfig) *FlowStateWarden {
	return &FlowStateWarden{cfg: cfg}
}

// Config returns the limits the table was built with.
func (w *FlowStateWarden) Config() FlowConfig {
	return w.cfg
}

// SetNow moves the module clock used for all deadlines.
func (w *FlowStateWarden) SetNow(now time.Time) {
	w.now = now
}

// Admit decides one packet and advances the flow state when appropriate.
func (w *FlowStateWarden) Admit(packet FlowPacket) (FlowVerdict, error) {
	return FlowVerdict{}, errNotImplemented
}

// Close moves one active flow into the closing state.
func (w *FlowStateWarden) Close(key FlowKey) error {
	return errNotImplemented
}

// Lookup returns one active flow entry.
func (w *FlowStateWarden) Lookup(key FlowKey) (FlowEntry, bool) {
	return FlowEntry{}, false
}

// SweepExpired removes every entry whose deadline has passed.
func (w *FlowStateWarden) SweepExpired() int {
	return 0
}

// FlowCount returns the number of active, unexpired entries.
func (w *FlowStateWarden) FlowCount() int {
	return 0
}

// CountBySource returns the number of active entries started by one source.
func (w *FlowStateWarden) CountBySource(sourceAddr string) int {
	return 0
}

// Stats returns active counts and cumulative decisions.
func (w *FlowStateWarden) Stats() FlowStats {
	return FlowStats{}
}

// Snapshot exports every flow and the cumulative counters.
func (w *FlowStateWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table state from a snapshot.
func (w *FlowStateWarden) Restore(data []byte) error {
	return errNotImplemented
}
