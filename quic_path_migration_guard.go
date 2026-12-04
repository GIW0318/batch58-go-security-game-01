package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the path guard.
var (
	ErrInvalidPath         = errors.New("invalid path")
	ErrPathExists          = errors.New("path already registered")
	ErrPathLimit           = errors.New("open path limit reached")
	ErrPathNotFound        = errors.New("path not found")
	ErrPathState           = errors.New("path in wrong state")
	ErrInvalidProbe        = errors.New("invalid probe challenge")
	ErrProbePending        = errors.New("another probe is pending")
	ErrProbeMissing        = errors.New("no probe outstanding")
	ErrProbeExpired        = errors.New("probe expired")
	ErrChallengeMismatch   = errors.New("probe challenge mismatch")
	ErrNotValidated        = errors.New("path not validated")
	ErrAlreadyActive       = errors.New("path already active")
	ErrMigrationLimit      = errors.New("migration attempt limit reached")
	ErrAmplificationBudget = errors.New("amplification budget exceeded")
	ErrInvalidBytes        = errors.New("invalid byte count")
	ErrActivePath          = errors.New("cannot retire the active path")
	ErrBadSnapshot         = errors.New("malformed path snapshot")
)

// Path status values.
const (
	PathProbing   = "probing"
	PathValidated = "validated"
	PathActive    = "active"

	snapshotVersion = 1
)

// PathGuardConfig carries the hard limits of one connection.
type PathGuardConfig struct {
	MaxOpenPaths         int
	MaxMigrationAttempts int
	AmplificationFactor  int
	ProbeTTL             time.Duration
}

// PathState is the observable state of one candidate path.
type PathState struct {
	PathID         string
	Address        string
	Status         string
	ReceivedBytes  int64
	SentBytes      int64
	CIDSeq         uint64
	HasProbe       bool
	ProbeDigest    string
	ProbeExpiresAt time.Time
	ValidatedAt    time.Time
}

// PathProbe is the one-time challenge issued for a path.
type PathProbe struct {
	PathID          string
	ChallengeDigest string
	ExpiresAt       time.Time
}

type pathRecord struct {
	id             string
	address        string
	status         string
	receivedBytes  int64
	sentBytes      int64
	cidSeq         uint64
	probeDigest    string
	probeExpiresAt time.Time
	validatedAt    time.Time
}

func (p *pathRecord) state() PathState {
	return PathState{
		PathID:         p.id,
		Address:        p.address,
		Status:         p.status,
		ReceivedBytes:  p.receivedBytes,
		SentBytes:      p.sentBytes,
		CIDSeq:         p.cidSeq,
		HasProbe:       p.probeDigest != "",
		ProbeDigest:    p.probeDigest,
		ProbeExpiresAt: p.probeExpiresAt,
		ValidatedAt:    p.validatedAt,
	}
}

func (p *pathRecord) clearProbe() {
	p.probeDigest = ""
	p.probeExpiresAt = time.Time{}
}

type snapshotPath struct {
	PathID         string    `json:"path_id"`
	Address        string    `json:"address"`
	Status         string    `json:"status"`
	ReceivedBytes  int64     `json:"received_bytes"`
	SentBytes      int64     `json:"sent_bytes"`
	CIDSeq         uint64    `json:"cid_seq"`
	ProbeDigest    string    `json:"probe_digest"`
	ProbeExpiresAt time.Time `json:"probe_expires_at"`
	ValidatedAt    time.Time `json:"validated_at"`
}

type snapshotEnvelope struct {
	Version           int            `json:"version"`
	ActivePathID      string         `json:"active_path_id"`
	NextCIDSeq        uint64         `json:"next_cid_seq"`
	MigrationAttempts int            `json:"migration_attempts"`
	Paths             []snapshotPath `json:"paths"`
}

// QuicPathMigrationGuard owns the candidate paths of a single connection.
type QuicPathMigrationGuard struct {
	cfg PathGuardConfig

	mu             sync.Mutex
	now            time.Time
	paths          map[string]*pathRecord
	retiredIDs     map[string]struct{}
	activePathID   string
	nextCIDSeq     uint64
	migrationCount int
}

// NewQuicPathMigrationGuard builds an empty guard with the given limits.
func NewQuicPathMigrationGuard(cfg PathGuardConfig) *QuicPathMigrationGuard {
	return &QuicPathMigrationGuard{
		cfg:        cfg,
		paths:      make(map[string]*pathRecord),
		retiredIDs: make(map[string]struct{}),
		nextCIDSeq: 1,
	}
}

// Config returns the limits the guard was built with.
func (g *QuicPathMigrationGuard) Config() PathGuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for probe expiry decisions.
func (g *QuicPathMigrationGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func challengeDigest(challenge string) string {
	sum := sha256.Sum256([]byte(challenge))
	return hex.EncodeToString(sum[:])
}

func amplificationLimit(receivedBytes int64, factor int) int64 {
	if receivedBytes <= 0 || factor <= 0 {
		return 0
	}
	limitFactor := int64(factor)
	if receivedBytes > math.MaxInt64/limitFactor {
		return math.MaxInt64
	}
	return receivedBytes * limitFactor
}

func (g *QuicPathMigrationGuard) allocateCIDSeqLocked() uint64 {
	if g.nextCIDSeq == 0 {
		g.nextCIDSeq = 1
	}
	seq := g.nextCIDSeq
	g.nextCIDSeq++
	return seq
}

func (g *QuicPathMigrationGuard) pendingProbeExistsLocked() bool {
	for _, path := range g.paths {
		if path.probeDigest != "" {
			return true
		}
	}
	return false
}

// OpenPath registers a candidate path in probing state.
func (g *QuicPathMigrationGuard) OpenPath(pathID, address string) (PathState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(pathID) || isBlank(address) {
		return PathState{}, ErrInvalidPath
	}
	if _, exists := g.paths[pathID]; exists {
		return PathState{}, ErrPathExists
	}
	if _, retired := g.retiredIDs[pathID]; retired {
		return PathState{}, ErrPathExists
	}
	if len(g.paths) >= g.cfg.MaxOpenPaths {
		return PathState{}, ErrPathLimit
	}

	path := &pathRecord{
		id:      pathID,
		address: address,
		status:  PathProbing,
		cidSeq:  g.allocateCIDSeqLocked(),
	}
	g.paths[pathID] = path
	return path.state(), nil
}

// ProbePath issues the single outstanding path validation challenge.
func (g *QuicPathMigrationGuard) ProbePath(pathID, challenge string) (PathProbe, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(challenge) {
		return PathProbe{}, ErrInvalidProbe
	}
	path, exists := g.paths[pathID]
	if !exists {
		return PathProbe{}, ErrPathNotFound
	}
	if g.pendingProbeExistsLocked() {
		return PathProbe{}, ErrProbePending
	}
	if path.status != PathProbing {
		return PathProbe{}, ErrPathState
	}

	expiresAt := g.now.Add(g.cfg.ProbeTTL)
	path.probeDigest = challengeDigest(challenge)
	path.probeExpiresAt = expiresAt
	return PathProbe{
		PathID:          pathID,
		ChallengeDigest: path.probeDigest,
		ExpiresAt:       expiresAt,
	}, nil
}

// ValidatePath consumes the outstanding challenge exactly once.
func (g *QuicPathMigrationGuard) ValidatePath(pathID, challenge string) (PathState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	path, exists := g.paths[pathID]
	if !exists {
		return PathState{}, ErrPathNotFound
	}
	if path.status != PathProbing || path.probeDigest == "" {
		return PathState{}, ErrProbeMissing
	}
	if !g.now.Before(path.probeExpiresAt) {
		path.clearProbe()
		return PathState{}, ErrProbeExpired
	}
	if path.probeDigest != challengeDigest(challenge) {
		path.clearProbe()
		return PathState{}, ErrChallengeMismatch
	}

	path.clearProbe()
	path.status = PathValidated
	path.validatedAt = g.now
	return path.state(), nil
}

// Migrate switches the active path to a validated candidate.
func (g *QuicPathMigrationGuard) Migrate(pathID string) (PathState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	path, exists := g.paths[pathID]
	if !exists {
		return PathState{}, ErrPathNotFound
	}
	if path.status == PathActive || g.activePathID == pathID {
		return PathState{}, ErrAlreadyActive
	}
	if path.status != PathValidated {
		return PathState{}, ErrNotValidated
	}
	if g.migrationCount >= g.cfg.MaxMigrationAttempts {
		return PathState{}, ErrMigrationLimit
	}

	if previous := g.paths[g.activePathID]; previous != nil && previous.id != pathID {
		previous.status = PathValidated
	}
	path.status = PathActive
	g.activePathID = pathID
	g.migrationCount++
	path.cidSeq = g.allocateCIDSeqLocked()
	return path.state(), nil
}

// RecordReceived accounts bytes received on a path.
func (g *QuicPathMigrationGuard) RecordReceived(pathID string, n int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if n <= 0 {
		return ErrInvalidBytes
	}
	path, exists := g.paths[pathID]
	if !exists {
		return ErrPathNotFound
	}
	path.receivedBytes += n
	return nil
}

// RecordSend accounts bytes sent on a path and enforces the anti-amplification budget.
func (g *QuicPathMigrationGuard) RecordSend(pathID string, n int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if n <= 0 {
		return ErrInvalidBytes
	}
	path, exists := g.paths[pathID]
	if !exists {
		return ErrPathNotFound
	}

	if path.status == PathProbing {
		limit := amplificationLimit(path.receivedBytes, g.cfg.AmplificationFactor)
		remaining := limit - path.sentBytes
		if path.sentBytes > limit || n > remaining {
			return ErrAmplificationBudget
		}
	}
	path.sentBytes += n
	return nil
}

// SendBudget reports the remaining send allowance, or -1 for a validated path.
func (g *QuicPathMigrationGuard) SendBudget(pathID string) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	path, exists := g.paths[pathID]
	if !exists {
		return 0, ErrPathNotFound
	}
	if path.status != PathProbing {
		return -1, nil
	}

	limit := amplificationLimit(path.receivedBytes, g.cfg.AmplificationFactor)
	if path.sentBytes >= limit {
		return 0, nil
	}
	return limit - path.sentBytes, nil
}

// RetirePath removes a non-active path and releases any pending probe slot.
func (g *QuicPathMigrationGuard) RetirePath(pathID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	path, exists := g.paths[pathID]
	if !exists {
		return false, nil
	}
	if g.activePathID == pathID || path.status == PathActive {
		return false, ErrActivePath
	}

	delete(g.paths, pathID)
	g.retiredIDs[pathID] = struct{}{}
	return true, nil
}

// Path returns one path state.
func (g *QuicPathMigrationGuard) Path(pathID string) (PathState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	path, exists := g.paths[pathID]
	if !exists {
		return PathState{}, false
	}
	return path.state(), true
}

// ActivePath returns the active path identifier or an empty string.
func (g *QuicPathMigrationGuard) ActivePath() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.activePathID
}

// PathCount returns the number of registered paths.
func (g *QuicPathMigrationGuard) PathCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.paths)
}

// Snapshot exports every path with counters and absolute probe expiry.
func (g *QuicPathMigrationGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	paths := make([]snapshotPath, 0, len(g.paths))
	for _, path := range g.paths {
		paths = append(paths, snapshotPath{
			PathID:         path.id,
			Address:        path.address,
			Status:         path.status,
			ReceivedBytes:  path.receivedBytes,
			SentBytes:      path.sentBytes,
			CIDSeq:         path.cidSeq,
			ProbeDigest:    path.probeDigest,
			ProbeExpiresAt: path.probeExpiresAt,
			ValidatedAt:    path.validatedAt,
		})
	}
	sort.Slice(paths, func(i, j int) bool {
		return paths[i].PathID < paths[j].PathID
	})

	snapshot := snapshotEnvelope{
		Version:           snapshotVersion,
		ActivePathID:      g.activePathID,
		NextCIDSeq:        g.nextCIDSeq,
		MigrationAttempts: g.migrationCount,
		Paths:             paths,
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func decodeSnapshot(snapshot *snapshotEnvelope, cfg PathGuardConfig) (map[string]*pathRecord, string, uint64, int, error) {
	if snapshot.Version != snapshotVersion || snapshot.NextCIDSeq == 0 || snapshot.MigrationAttempts < 0 {
		return nil, "", 0, 0, ErrBadSnapshot
	}

	paths := make(map[string]*pathRecord, len(snapshot.Paths))
	cidSeen := make(map[uint64]string, len(snapshot.Paths))
	probeCount := 0
	activeCount := 0
	maxCIDSeq := uint64(0)

	for i := range snapshot.Paths {
		item := &snapshot.Paths[i]
		if isBlank(item.PathID) || isBlank(item.Address) {
			return nil, "", 0, 0, ErrBadSnapshot
		}
		if _, exists := paths[item.PathID]; exists {
			return nil, "", 0, 0, ErrBadSnapshot
		}
		if item.ReceivedBytes < 0 || item.SentBytes < 0 || item.CIDSeq == 0 {
			return nil, "", 0, 0, ErrBadSnapshot
		}
		if _, exists := cidSeen[item.CIDSeq]; exists {
			return nil, "", 0, 0, ErrBadSnapshot
		}
		cidSeen[item.CIDSeq] = item.PathID
		if item.CIDSeq > maxCIDSeq {
			maxCIDSeq = item.CIDSeq
		}

		switch item.Status {
		case PathProbing, PathValidated, PathActive:
		default:
			return nil, "", 0, 0, ErrBadSnapshot
		}

		if item.ProbeDigest != "" {
			probeCount++
			if item.Status != PathProbing {
				return nil, "", 0, 0, ErrBadSnapshot
			}
		} else if !item.ProbeExpiresAt.IsZero() {
			return nil, "", 0, 0, ErrBadSnapshot
		}

		if item.Status == PathProbing && !item.ValidatedAt.IsZero() {
			return nil, "", 0, 0, ErrBadSnapshot
		}
		if item.Status != PathProbing && item.ValidatedAt.IsZero() {
			return nil, "", 0, 0, ErrBadSnapshot
		}
		if item.Status == PathActive {
			activeCount++
		}

		paths[item.PathID] = &pathRecord{
			id:             item.PathID,
			address:        item.Address,
			status:         item.Status,
			receivedBytes:  item.ReceivedBytes,
			sentBytes:      item.SentBytes,
			cidSeq:         item.CIDSeq,
			probeDigest:    item.ProbeDigest,
			probeExpiresAt: item.ProbeExpiresAt,
			validatedAt:    item.ValidatedAt,
		}
	}

	if probeCount > 1 || activeCount > 1 {
		return nil, "", 0, 0, ErrBadSnapshot
	}
	if snapshot.ActivePathID != "" {
		activePath, exists := paths[snapshot.ActivePathID]
		if !exists || activePath.status != PathActive {
			return nil, "", 0, 0, ErrBadSnapshot
		}
	} else if activeCount != 0 {
		return nil, "", 0, 0, ErrBadSnapshot
	}
	if snapshot.NextCIDSeq <= maxCIDSeq {
		return nil, "", 0, 0, ErrBadSnapshot
	}
	if cfg.MaxOpenPaths >= 0 && len(paths) > cfg.MaxOpenPaths {
		return nil, "", 0, 0, ErrBadSnapshot
	}
	if cfg.MaxMigrationAttempts >= 0 && snapshot.MigrationAttempts > cfg.MaxMigrationAttempts {
		return nil, "", 0, 0, ErrBadSnapshot
	}

	return paths, snapshot.ActivePathID, snapshot.NextCIDSeq, snapshot.MigrationAttempts, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *QuicPathMigrationGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	paths, activePathID, nextCIDSeq, migrationCount, err := decodeSnapshot(&snapshot, g.cfg)
	if err != nil {
		return err
	}

	g.paths = paths
	g.activePathID = activePathID
	g.nextCIDSeq = nextCIDSeq
	g.migrationCount = migrationCount
	g.retiredIDs = make(map[string]struct{})
	return nil
}
