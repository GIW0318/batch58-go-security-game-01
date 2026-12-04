package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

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

// Verdict reasons for well-formed packets that the table refuses to admit.
const (
	ReasonUnsolicited    = "unsolicited"
	ReasonInvalidNewFlow = "invalid-new-flow"
	ReasonSourceBudget   = "source_budget"
	ReasonTableBudget    = "table_budget"
)

const snapshotVersion = 1

// validTCPFlags is the closed set of TCP flags the table understands.
var validTCPFlags = map[string]bool{
	"SYN":     true,
	"SYN-ACK": true,
	"ACK":     true,
	"FIN":     true,
	"RST":     true,
}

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

// snapshotEnvelope is the on-disk/exported representation of the whole table.
type snapshotEnvelope struct {
	Version  int         `json:"version"`
	Flows    []FlowEntry `json:"flows"`
	Admitted int         `json:"admitted"`
	Denied   int         `json:"denied"`
}

// FlowStateWarden owns the flow table and all state transitions. All mutable
// state is guarded by mu so that concurrent first packets for the same key
// create exactly one entry and every transition plus its counters commit in
// one critical section.
type FlowStateWarden struct {
	cfg      FlowConfig
	now      time.Time
	mu       sync.Mutex
	flows    map[FlowKey]FlowEntry
	admitted int
	denied   int
}

// NewFlowStateWarden builds an empty flow table with the given limits.
func NewFlowStateWarden(cfg FlowConfig) *FlowStateWarden {
	return &FlowStateWarden{
		cfg:   cfg,
		flows: make(map[FlowKey]FlowEntry),
	}
}

// Config returns the limits the table was built with.
func (w *FlowStateWarden) Config() FlowConfig {
	return w.cfg
}

// SetNow moves the module clock used for all deadlines.
func (w *FlowStateWarden) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

// currentTimeLocked returns the clock time used for deadlines. The caller must
// hold w.mu. A warden that never received SetNow falls back to the wall clock
// so the table remains usable outside deterministic tests.
func (w *FlowStateWarden) currentTimeLocked() time.Time {
	if w.now.IsZero() {
		return time.Now()
	}
	return w.now
}

// validatePacket enforces the five-tuple, direction and flag grammar. It never
// touches table state.
func validatePacket(packet FlowPacket) error {
	key := packet.Key
	if strings.TrimSpace(key.SourceAddr) == "" || strings.TrimSpace(key.DestAddr) == "" {
		return ErrInvalidFlow
	}
	if key.SourcePort < 1 || key.SourcePort > 65535 ||
		key.DestPort < 1 || key.DestPort > 65535 {
		return ErrInvalidFlow
	}
	switch key.Protocol {
	case "tcp":
		if !validTCPFlags[packet.TCPFlags] {
			return ErrInvalidFlow
		}
	case "udp":
		if packet.TCPFlags != "" {
			return ErrInvalidFlow
		}
	default:
		return ErrInvalidFlow
	}
	if packet.Direction != "out" && packet.Direction != "in" {
		return ErrInvalidFlow
	}
	return nil
}

// isInitiatorFirstPacket reports whether a well-formed packet is the first
// packet of a new flow on the initiator (outbound) side: a TCP SYN or a
// flag-less UDP datagram.
func isInitiatorFirstPacket(packet FlowPacket) bool {
	if packet.Direction != "out" {
		return false
	}
	switch packet.Key.Protocol {
	case "tcp":
		return packet.TCPFlags == "SYN"
	case "udp":
		return packet.TCPFlags == ""
	default:
		return false
	}
}

// isReturnHandshake reports whether a return (inbound) packet completes the
// handshake of a flow still in the new state: TCP SYN-ACK or the first UDP
// reply.
func isReturnHandshake(packet FlowPacket) bool {
	if packet.Direction != "in" {
		return false
	}
	switch packet.Key.Protocol {
	case "tcp":
		return packet.TCPFlags == "SYN-ACK"
	case "udp":
		return packet.TCPFlags == ""
	default:
		return false
	}
}

// pruneExpiredLocked deletes every entry whose absolute deadline has reached.
// A deadline equal to the current time is already expired. The caller must
// hold w.mu; it returns the number of removed entries.
func (w *FlowStateWarden) pruneExpiredLocked(now time.Time) int {
	removed := 0
	for key, entry := range w.flows {
		if !entry.ExpiresAt.After(now) {
			delete(w.flows, key)
			removed++
		}
	}
	return removed
}

// denyLocked records a verdict-level rejection and returns the verdict. The
// caller must hold w.mu.
func (w *FlowStateWarden) denyLocked(reason string) FlowVerdict {
	w.denied++
	return FlowVerdict{Allowed: false, Reason: reason}
}

// Admit decides one packet and advances the flow state when appropriate.
func (w *FlowStateWarden) Admit(packet FlowPacket) (FlowVerdict, error) {
	if err := validatePacket(packet); err != nil {
		return FlowVerdict{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	now := w.currentTimeLocked()
	// Expired entries are removed at the next adjudication so budget and
	// lookup decisions only see live flows.
	w.pruneExpiredLocked(now)

	key := packet.Key
	entry, exists := w.flows[key]
	if !exists {
		return w.admitNewLocked(packet, now)
	}
	return w.admitExistingLocked(packet, entry, now)
}

// admitNewLocked handles a packet whose key has no live entry. The caller
// must hold w.mu.
func (w *FlowStateWarden) admitNewLocked(packet FlowPacket, now time.Time) (FlowVerdict, error) {
	if !isInitiatorFirstPacket(packet) {
		if packet.Direction == "in" {
			return w.denyLocked(ReasonUnsolicited), nil
		}
		return w.denyLocked(ReasonInvalidNewFlow), nil
	}

	sourceAddr := packet.Key.SourceAddr

	// Per-source budget first: a flooding source is rejected at its own cap
	// before the shared table cap is considered.
	sourceActive := 0
	for _, entry := range w.flows {
		if entry.Key.SourceAddr == sourceAddr {
			sourceActive++
		}
	}
	if sourceActive >= w.cfg.MaxPerSource {
		return w.denyLocked(ReasonSourceBudget), nil
	}

	// The table was just pruned, so len(w.flows) is the live global count.
	// At the cap we only reject the new flow; active entries are never evicted.
	if len(w.flows) >= w.cfg.MaxEntries {
		return w.denyLocked(ReasonTableBudget), nil
	}

	entry := FlowEntry{
		Key:        packet.Key,
		State:      FlowNew,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(w.cfg.NewFlowTTL),
		Packets:    1,
	}
	w.flows[packet.Key] = entry
	w.admitted++
	return FlowVerdict{Allowed: true, State: FlowNew, Entry: entry}, nil
}

// admitExistingLocked dispatches a packet for a live entry. The caller must
// hold w.mu.
func (w *FlowStateWarden) admitExistingLocked(packet FlowPacket, entry FlowEntry, now time.Time) (FlowVerdict, error) {
	switch entry.State {
	case FlowNew:
		return w.admitNewStateLocked(packet, entry, now)
	case FlowEstablished:
		return w.admitEstablishedLocked(packet, entry, now)
	case FlowClosing:
		return w.admitClosingLocked(packet, entry, now)
	default:
		// Defensive: an unknown state cannot be produced by this package.
		delete(w.flows, packet.Key)
		return w.denyLocked(ReasonUnsolicited), nil
	}
}

// admitNewStateLocked implements rule 4: only the matching return handshake
// advances a new flow; a retransmitted initiator first packet is idempotent;
// every other packet is refused.
func (w *FlowStateWarden) admitNewStateLocked(packet FlowPacket, entry FlowEntry, now time.Time) (FlowVerdict, error) {
	if isReturnHandshake(packet) {
		entry.State = FlowEstablished
		entry.LastSeenAt = now
		entry.ExpiresAt = now.Add(w.cfg.EstablishedTTL)
		entry.Packets++
		w.flows[packet.Key] = entry
		w.admitted++
		return FlowVerdict{Allowed: true, State: FlowEstablished, Entry: entry}, nil
	}

	if isInitiatorFirstPacket(packet) {
		// Duplicate SYN (or UDP first datagram) is idempotent: count the
		// retransmission but neither create a second entry nor move the
		// deadline.
		entry.Packets++
		entry.LastSeenAt = now
		w.flows[packet.Key] = entry
		w.admitted++
		return FlowVerdict{Allowed: true, State: FlowNew, Entry: entry}, nil
	}

	if packet.Direction == "in" {
		return w.denyLocked(ReasonUnsolicited), nil
	}
	return w.denyLocked(ReasonInvalidNewFlow), nil
}

// admitEstablishedLocked implements rule 5: every well-formed packet is
// admitted and slides the established deadline; FIN/RST moves the flow into
// closing with the shorter closing deadline.
func (w *FlowStateWarden) admitEstablishedLocked(packet FlowPacket, entry FlowEntry, now time.Time) (FlowVerdict, error) {
	entry.Packets++
	entry.LastSeenAt = now
	entry.ExpiresAt = now.Add(w.cfg.EstablishedTTL)
	if packet.Key.Protocol == "tcp" && (packet.TCPFlags == "FIN" || packet.TCPFlags == "RST") {
		entry.State = FlowClosing
		entry.ExpiresAt = now.Add(w.cfg.ClosingTTL)
	}
	w.flows[packet.Key] = entry
	w.admitted++
	return FlowVerdict{Allowed: true, State: entry.State, Entry: entry}, nil
}

// admitClosingLocked implements rule 6: closing flows keep admitting packets
// but their deadline is frozen and never extended.
func (w *FlowStateWarden) admitClosingLocked(packet FlowPacket, entry FlowEntry, now time.Time) (FlowVerdict, error) {
	entry.Packets++
	entry.LastSeenAt = now
	w.flows[packet.Key] = entry
	w.admitted++
	return FlowVerdict{Allowed: true, State: FlowClosing, Entry: entry}, nil
}

// Close moves one active flow into the closing state. An unknown or expired
// key returns ErrFlowNotFound; closing an already-closing flow is a no-op
// that does not extend its deadline.
func (w *FlowStateWarden) Close(key FlowKey) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := w.currentTimeLocked()
	w.pruneExpiredLocked(now)

	entry, ok := w.flows[key]
	if !ok {
		return ErrFlowNotFound
	}
	if entry.State != FlowClosing {
		entry.State = FlowClosing
		entry.ExpiresAt = now.Add(w.cfg.ClosingTTL)
		w.flows[key] = entry
	}
	return nil
}

// Lookup returns one active, unexpired flow entry. Expired entries are removed
// lazily and reported as absent.
func (w *FlowStateWarden) Lookup(key FlowKey) (FlowEntry, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	entry, ok := w.flows[key]
	if !ok {
		return FlowEntry{}, false
	}
	if !entry.ExpiresAt.After(w.currentTimeLocked()) {
		delete(w.flows, key)
		return FlowEntry{}, false
	}
	return entry, true
}

// SweepExpired removes every entry whose deadline has reached and returns the
// number removed.
func (w *FlowStateWarden) SweepExpired() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pruneExpiredLocked(w.currentTimeLocked())
}

// FlowCount returns the number of active, unexpired entries.
func (w *FlowStateWarden) FlowCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pruneExpiredLocked(w.currentTimeLocked())
	return len(w.flows)
}

// CountBySource returns the number of active entries started by one source
// address (the SourceAddr recorded from the initiator five-tuple).
func (w *FlowStateWarden) CountBySource(sourceAddr string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pruneExpiredLocked(w.currentTimeLocked())

	count := 0
	for _, entry := range w.flows {
		if entry.Key.SourceAddr == sourceAddr {
			count++
		}
	}
	return count
}

// Stats returns active counts by state and the cumulative admit/deny totals.
func (w *FlowStateWarden) Stats() FlowStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pruneExpiredLocked(w.currentTimeLocked())

	stats := FlowStats{
		Active:   len(w.flows),
		Admitted: w.admitted,
		Denied:   w.denied,
	}
	for _, entry := range w.flows {
		switch entry.State {
		case FlowNew:
			stats.New++
		case FlowEstablished:
			stats.Established++
		case FlowClosing:
			stats.Closing++
		}
	}
	return stats
}

// Snapshot exports every stored flow together with the cumulative counters as
// a versioned JSON payload. Each flow keeps its state, initiator source (the
// key source address), last activity and absolute deadline.
func (w *FlowStateWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	snapshot := snapshotEnvelope{
		Version:  snapshotVersion,
		Flows:    make([]FlowEntry, 0, len(w.flows)),
		Admitted: w.admitted,
		Denied:   w.denied,
	}
	for _, entry := range w.flows {
		snapshot.Flows = append(snapshot.Flows, entry)
	}
	w.mu.Unlock()

	return json.Marshal(snapshot)
}

// Restore replaces the whole table and counters from a snapshot. A corrupt or
// unsupported payload returns ErrBadSnapshot without mutating the current
// table, so a failed restore leaves existing content intact.
func (w *FlowStateWarden) Restore(data []byte) error {
	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	flows := make(map[FlowKey]FlowEntry, len(snapshot.Flows))
	for _, entry := range snapshot.Flows {
		if !validSnapshotEntry(entry) {
			return ErrBadSnapshot
		}
		flows[entry.Key] = entry
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.flows = flows
	w.admitted = snapshot.Admitted
	w.denied = snapshot.Denied
	return nil
}

// validSnapshotEntry guards against structurally valid but semantically
// impossible snapshot records.
func validSnapshotEntry(entry FlowEntry) bool {
	key := entry.Key
	if strings.TrimSpace(key.SourceAddr) == "" || strings.TrimSpace(key.DestAddr) == "" {
		return false
	}
	if key.SourcePort < 1 || key.SourcePort > 65535 ||
		key.DestPort < 1 || key.DestPort > 65535 {
		return false
	}
	if key.Protocol != "tcp" && key.Protocol != "udp" {
		return false
	}
	switch entry.State {
	case FlowNew, FlowEstablished, FlowClosing:
	default:
		return false
	}
	if entry.CreatedAt.IsZero() || entry.ExpiresAt.IsZero() || entry.Packets < 1 {
		return false
	}
	return true
}
