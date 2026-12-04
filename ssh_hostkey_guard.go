package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the host key guard.
var (
	ErrInvalidHostKey    = errors.New("invalid host key")
	ErrHostBudget        = errors.New("host budget exceeded")
	ErrKeyBudget         = errors.New("key budget exceeded")
	ErrHostNotFound      = errors.New("host not found")
	ErrKeyNotFound       = errors.New("host key not found")
	ErrNoPendingRotation = errors.New("no matching pending rotation")
	ErrRotationConflict  = errors.New("another rotation is already pending")
	ErrKeyRevoked        = errors.New("host key is revoked")
	ErrPinExists         = errors.New("host key is already pinned")
	ErrBadConfig         = errors.New("invalid host key config")
	ErrBadSnapshot       = errors.New("malformed host key snapshot")
)

// HostKeyConfig carries the accepted algorithms and the hard budgets.
type HostKeyConfig struct {
	AllowedAlgorithms []string
	MaxHosts          int
	MaxKeysPerHost    int
	PendingTTL        time.Duration
}

// HostVerdict is the outcome of observing one host key.
type HostVerdict string

// Verdict values reported by Observe.
const (
	VerdictFirstUse          HostVerdict = "first-use"
	VerdictPinned            HostVerdict = "pinned"
	VerdictRotationPending   HostVerdict = "rotation-pending"
	VerdictBlocked           HostVerdict = "blocked"
	VerdictRevoked           HostVerdict = "revoked"
	VerdictAlgorithmRejected HostVerdict = "algorithm-rejected"
)

// HostKey is one host key presented by a server.
type HostKey struct {
	Host        string
	Algorithm   string
	Fingerprint string
}

// PinRecord is one pinned host key of an algorithm.
type PinRecord struct {
	Host        string
	Algorithm   string
	Fingerprint string
	PinnedAt    time.Time
}

// PendingRotation is one unapproved key change of a host and algorithm.
type PendingRotation struct {
	Host        string
	Algorithm   string
	Fingerprint string
	SeenAt      time.Time
}

// HostState is the guard view of one host.
type HostState struct {
	Host    string
	Pins    []PinRecord
	Pending *PendingRotation
	Blocked []string
	Revoked []string
}

// HostKeyStats reports cumulative counters.
type HostKeyStats struct {
	Hosts   int
	Pins    int
	Pending int
	Revoked int
	Blocked int
}

// snapshotVersion is the only on-disk snapshot format accepted by Restore.
const snapshotVersion = 1

// hostRecord is the internal mutable state of one host. Pins are keyed by
// algorithm so that the algorithms of a host are tracked independently.
type hostRecord struct {
	pins    map[string]PinRecord
	pending *PendingRotation
	blocked map[string]struct{}
	revoked map[string]struct{}
}

// snapshotEnvelope is the versioned, self-contained snapshot document.
type snapshotEnvelope struct {
	Version int            `json:"version"`
	Config  HostKeyConfig  `json:"config"`
	Stats   HostKeyStats   `json:"stats"`
	Hosts   []snapshotHost `json:"hosts"`
}

type snapshotHost struct {
	Host    string           `json:"host"`
	Pins    []PinRecord      `json:"pins"`
	Pending *PendingRotation `json:"pending,omitempty"`
	Blocked []string         `json:"blocked,omitempty"`
	Revoked []string         `json:"revoked,omitempty"`
}

// SSHHostKeyGuard owns host key pins, pending rotations and tombstones.
type SSHHostKeyGuard struct {
	cfg   HostKeyConfig
	mu    sync.Mutex
	now   time.Time
	hosts map[string]*hostRecord
}

// NewSSHHostKeyGuard builds an empty guard with the given limits.
func NewSSHHostKeyGuard(cfg HostKeyConfig) *SSHHostKeyGuard {
	return &SSHHostKeyGuard{
		cfg:   cfg,
		hosts: make(map[string]*hostRecord),
	}
}

// Config returns the limits the guard was built with.
func (g *SSHHostKeyGuard) Config() HostKeyConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the module clock used for pending expiry.
func (g *SSHHostKeyGuard) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// currentTime returns the injected clock, falling back to wall-clock time.
// Callers must hold g.mu.
func (g *SSHHostKeyGuard) currentTime() time.Time {
	if g.now.IsZero() {
		return time.Now().UTC()
	}
	return g.now
}

// algorithmAllowed reports whether algorithm is accepted by the config. An
// empty allow list means every algorithm is accepted. Callers must hold g.mu.
func (g *SSHHostKeyGuard) algorithmAllowed(algorithm string) bool {
	if len(g.cfg.AllowedAlgorithms) == 0 {
		return true
	}
	for _, allowed := range g.cfg.AllowedAlgorithms {
		if strings.TrimSpace(allowed) == algorithm {
			return true
		}
	}
	return false
}

// hostLocked returns the record for host, creating an empty one when needed.
// Callers must hold g.mu.
func (g *SSHHostKeyGuard) hostLocked(host string) *hostRecord {
	h := g.hosts[host]
	if h == nil {
		h = &hostRecord{
			pins:    make(map[string]PinRecord),
			blocked: make(map[string]struct{}),
			revoked: make(map[string]struct{}),
		}
		g.hosts[host] = h
	}
	return h
}

// hostHasRecords reports whether a host still owns any tracked record.
func hostHasRecords(h *hostRecord) bool {
	return h != nil && (len(h.pins) > 0 || h.pending != nil ||
		len(h.blocked) > 0 || len(h.revoked) > 0)
}

// hostCountLocked counts hosts carrying at least one record. Callers hold g.mu.
func (g *SSHHostKeyGuard) hostCountLocked() int {
	count := 0
	for _, h := range g.hosts {
		if hostHasRecords(h) {
			count++
		}
	}
	return count
}

// statsLocked computes the counters from the current state. Callers hold g.mu.
func (g *SSHHostKeyGuard) statsLocked() HostKeyStats {
	var stats HostKeyStats
	for _, h := range g.hosts {
		if !hostHasRecords(h) {
			continue
		}
		stats.Hosts++
		stats.Pins += len(h.pins)
		if h.pending != nil {
			stats.Pending++
		}
		stats.Blocked += len(h.blocked)
		stats.Revoked += len(h.revoked)
	}
	return stats
}

// sortedSet returns the sorted members of a fingerprint tombstone set.
func sortedSet(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// Observe records one presented host key and returns the trust verdict.
func (g *SSHHostKeyGuard) Observe(key HostKey) (HostVerdict, error) {
	host := strings.TrimSpace(key.Host)
	algorithm := strings.TrimSpace(key.Algorithm)
	fingerprint := strings.TrimSpace(key.Fingerprint)
	if host == "" || algorithm == "" || fingerprint == "" {
		return "", ErrInvalidHostKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.algorithmAllowed(algorithm) {
		return VerdictAlgorithmRejected, nil
	}

	h := g.hosts[host]

	// Tombstones win over every positive path: a blocked or revoked
	// fingerprint can never be re-accepted by a later observation.
	if h != nil {
		if _, revoked := h.revoked[fingerprint]; revoked {
			return VerdictRevoked, nil
		}
		if _, blocked := h.blocked[fingerprint]; blocked {
			return VerdictBlocked, nil
		}
	}

	if h != nil {
		if pin, pinned := h.pins[algorithm]; pinned {
			if pin.Fingerprint == fingerprint {
				return VerdictPinned, nil
			}
			// Same host and algorithm but a different fingerprint: this is a
			// key rotation that needs explicit approval.
			if h.pending != nil {
				if h.pending.Algorithm == algorithm && h.pending.Fingerprint == fingerprint {
					return VerdictRotationPending, nil
				}
				return "", ErrRotationConflict
			}
			h.pending = &PendingRotation{
				Host:        host,
				Algorithm:   algorithm,
				Fingerprint: fingerprint,
				SeenAt:      g.currentTime(),
			}
			return VerdictRotationPending, nil
		}
	}

	// First time this host+algorithm pair is seen: trust-on-first-use pin,
	// subject to the hard host and per-host key budgets.
	if h == nil {
		if g.cfg.MaxHosts > 0 && g.hostCountLocked() >= g.cfg.MaxHosts {
			return "", ErrHostBudget
		}
		h = g.hostLocked(host)
	} else if g.cfg.MaxKeysPerHost > 0 && len(h.pins) >= g.cfg.MaxKeysPerHost {
		return "", ErrKeyBudget
	}

	record := PinRecord{
		Host:        host,
		Algorithm:   algorithm,
		Fingerprint: fingerprint,
		PinnedAt:    g.currentTime(),
	}
	h.pins[algorithm] = record
	return VerdictFirstUse, nil
}

// ApproveRotation promotes one pending key change into a pin.
func (g *SSHHostKeyGuard) ApproveRotation(host, algorithm, fingerprint string) (PinRecord, error) {
	host = strings.TrimSpace(host)
	algorithm = strings.TrimSpace(algorithm)
	fingerprint = strings.TrimSpace(fingerprint)
	if host == "" || algorithm == "" || fingerprint == "" {
		return PinRecord{}, ErrInvalidHostKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	h := g.hosts[host]
	if h == nil || h.pending == nil {
		return PinRecord{}, ErrNoPendingRotation
	}
	pending := h.pending
	if pending.Algorithm != algorithm || pending.Fingerprint != fingerprint {
		return PinRecord{}, ErrNoPendingRotation
	}

	record := PinRecord{
		Host:        host,
		Algorithm:   pending.Algorithm,
		Fingerprint: pending.Fingerprint,
		PinnedAt:    g.currentTime(),
	}
	h.pins[pending.Algorithm] = record
	h.pending = nil
	return record, nil
}

// RejectRotation blocks one pending key change for its host.
func (g *SSHHostKeyGuard) RejectRotation(host, algorithm, fingerprint string) error {
	host = strings.TrimSpace(host)
	algorithm = strings.TrimSpace(algorithm)
	fingerprint = strings.TrimSpace(fingerprint)
	if host == "" || algorithm == "" || fingerprint == "" {
		return ErrInvalidHostKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	h := g.hosts[host]
	if h != nil && h.pending != nil &&
		h.pending.Algorithm == algorithm && h.pending.Fingerprint == fingerprint {
		h.blocked[fingerprint] = struct{}{}
		h.pending = nil
		return nil
	}

	// Re-rejecting a fingerprint that already sits on the host block list is
	// idempotent and must not disturb any newer pending rotation.
	if h != nil {
		if _, blocked := h.blocked[fingerprint]; blocked {
			return nil
		}
	}
	return ErrNoPendingRotation
}

// Pin explicitly pins one host key outside the first-use path.
func (g *SSHHostKeyGuard) Pin(key HostKey) (PinRecord, error) {
	host := strings.TrimSpace(key.Host)
	algorithm := strings.TrimSpace(key.Algorithm)
	fingerprint := strings.TrimSpace(key.Fingerprint)
	if host == "" || algorithm == "" || fingerprint == "" {
		return PinRecord{}, ErrInvalidHostKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	h := g.hosts[host]
	if h != nil {
		if _, revoked := h.revoked[fingerprint]; revoked {
			return PinRecord{}, ErrKeyRevoked
		}
		if existing, pinned := h.pins[algorithm]; pinned {
			if existing.Fingerprint == fingerprint {
				return existing, nil
			}
			return PinRecord{}, ErrPinExists
		}
	}

	if h == nil {
		if g.cfg.MaxHosts > 0 && g.hostCountLocked() >= g.cfg.MaxHosts {
			return PinRecord{}, ErrHostBudget
		}
		h = g.hostLocked(host)
	} else if g.cfg.MaxKeysPerHost > 0 && len(h.pins) >= g.cfg.MaxKeysPerHost {
		return PinRecord{}, ErrKeyBudget
	}

	record := PinRecord{
		Host:        host,
		Algorithm:   algorithm,
		Fingerprint: fingerprint,
		PinnedAt:    g.currentTime(),
	}
	h.pins[algorithm] = record
	return record, nil
}

// RevokeKey tombstones one host key fingerprint.
func (g *SSHHostKeyGuard) RevokeKey(host, fingerprint string) error {
	host = strings.TrimSpace(host)
	fingerprint = strings.TrimSpace(fingerprint)
	if host == "" || fingerprint == "" {
		return ErrInvalidHostKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// A revocation is itself durable host state, so a tombstone can be recorded
	// for a host that has never presented a key.
	h := g.hostLocked(host)

	for algorithm, pin := range h.pins {
		if pin.Fingerprint == fingerprint {
			delete(h.pins, algorithm)
		}
	}
	if h.pending != nil && h.pending.Fingerprint == fingerprint {
		h.pending = nil
	}
	h.revoked[fingerprint] = struct{}{}
	return nil
}

// Lookup returns the pin of one host and algorithm.
func (g *SSHHostKeyGuard) Lookup(host, algorithm string) (PinRecord, bool) {
	host = strings.TrimSpace(host)
	algorithm = strings.TrimSpace(algorithm)

	g.mu.Lock()
	defer g.mu.Unlock()

	h := g.hosts[host]
	if h == nil {
		return PinRecord{}, false
	}
	pin, ok := h.pins[algorithm]
	if !ok {
		return PinRecord{}, false
	}
	return pin, true
}

// HostState returns the full guard view of one host.
func (g *SSHHostKeyGuard) HostState(host string) (HostState, bool) {
	host = strings.TrimSpace(host)

	g.mu.Lock()
	defer g.mu.Unlock()

	h := g.hosts[host]
	if !hostHasRecords(h) {
		return HostState{}, false
	}

	state := HostState{Host: host}
	algorithms := make([]string, 0, len(h.pins))
	for algorithm := range h.pins {
		algorithms = append(algorithms, algorithm)
	}
	sort.Strings(algorithms)
	for _, algorithm := range algorithms {
		state.Pins = append(state.Pins, h.pins[algorithm])
	}
	if h.pending != nil {
		pending := *h.pending
		state.Pending = &pending
	}
	state.Blocked = sortedSet(h.blocked)
	state.Revoked = sortedSet(h.revoked)
	return state, true
}

// HostCount returns the number of tracked hosts.
func (g *SSHHostKeyGuard) HostCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hostCountLocked()
}

// SweepPending drops pending rotations older than the configured TTL.
func (g *SSHHostKeyGuard) SweepPending() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.currentTime()
	cleared := 0
	for _, h := range g.hosts {
		if h.pending == nil || g.cfg.PendingTTL <= 0 {
			continue
		}
		if now.Sub(h.pending.SeenAt) > g.cfg.PendingTTL {
			h.pending = nil
			cleared++
		}
	}
	return cleared
}

// Stats returns cumulative counters.
func (g *SSHHostKeyGuard) Stats() HostKeyStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

// Snapshot exports pins, pending rotations, tombstones and counters.
func (g *SSHHostKeyGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	hosts := make([]string, 0, len(g.hosts))
	for host := range g.hosts {
		if hostHasRecords(g.hosts[host]) {
			hosts = append(hosts, host)
		}
	}
	sort.Strings(hosts)

	doc := snapshotEnvelope{
		Version: snapshotVersion,
		Config:  g.cfg,
		Stats:   g.statsLocked(),
		Hosts:   make([]snapshotHost, 0, len(hosts)),
	}
	for _, host := range hosts {
		h := g.hosts[host]
		entry := snapshotHost{
			Host:    host,
			Blocked: sortedSet(h.blocked),
			Revoked: sortedSet(h.revoked),
		}
		algorithms := make([]string, 0, len(h.pins))
		for algorithm := range h.pins {
			algorithms = append(algorithms, algorithm)
		}
		sort.Strings(algorithms)
		for _, algorithm := range algorithms {
			entry.Pins = append(entry.Pins, h.pins[algorithm])
		}
		if h.pending != nil {
			pending := *h.pending
			entry.Pending = &pending
		}
		doc.Hosts = append(doc.Hosts, entry)
	}

	data, err := json.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. Every validation and
// construction step happens before the live state is touched, so a rejected
// snapshot leaves the guard exactly as it was.
func (g *SSHHostKeyGuard) Restore(data []byte) error {
	var doc snapshotEnvelope
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restoredHosts := make(map[string]*hostRecord, len(doc.Hosts))
	for _, entry := range doc.Hosts {
		host := strings.TrimSpace(entry.Host)
		if host == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredHosts[host]; duplicate {
			return ErrBadSnapshot
		}

		h := &hostRecord{
			pins:    make(map[string]PinRecord),
			blocked: make(map[string]struct{}),
			revoked: make(map[string]struct{}),
		}

		for _, pin := range entry.Pins {
			pinHost := strings.TrimSpace(pin.Host)
			algorithm := strings.TrimSpace(pin.Algorithm)
			fingerprint := strings.TrimSpace(pin.Fingerprint)
			if pinHost == "" || algorithm == "" || fingerprint == "" || pinHost != host {
				return ErrBadSnapshot
			}
			if _, exists := h.pins[algorithm]; exists {
				// Duplicate pin for the same host+algorithm pair.
				return ErrBadSnapshot
			}
			h.pins[algorithm] = PinRecord{
				Host:        host,
				Algorithm:   algorithm,
				Fingerprint: fingerprint,
				PinnedAt:    pin.PinnedAt,
			}
		}

		if doc.Config.MaxKeysPerHost > 0 && len(h.pins) > doc.Config.MaxKeysPerHost {
			return ErrBadSnapshot
		}

		for _, fingerprint := range entry.Blocked {
			fingerprint = strings.TrimSpace(fingerprint)
			if fingerprint == "" {
				return ErrBadSnapshot
			}
			h.blocked[fingerprint] = struct{}{}
		}
		for _, fingerprint := range entry.Revoked {
			fingerprint = strings.TrimSpace(fingerprint)
			if fingerprint == "" {
				return ErrBadSnapshot
			}
			h.revoked[fingerprint] = struct{}{}
		}

		if entry.Pending != nil {
			pending := entry.Pending
			pendingHost := strings.TrimSpace(pending.Host)
			algorithm := strings.TrimSpace(pending.Algorithm)
			fingerprint := strings.TrimSpace(pending.Fingerprint)
			if pendingHost == "" || algorithm == "" || fingerprint == "" || pendingHost != host {
				return ErrBadSnapshot
			}
			h.pending = &PendingRotation{
				Host:        host,
				Algorithm:   algorithm,
				Fingerprint: fingerprint,
				SeenAt:      pending.SeenAt,
			}
		}

		restoredHosts[host] = h
	}

	if doc.Config.MaxHosts > 0 && len(restoredHosts) > doc.Config.MaxHosts {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	g.hosts = restoredHosts
	g.cfg = doc.Config
	g.mu.Unlock()
	return nil
}
