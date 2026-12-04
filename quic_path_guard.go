package task

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the path guard.
var (
	ErrInvalidConfig       = errors.New("invalid path guard config")
	ErrInvalidPath         = errors.New("invalid path request")
	ErrPathExists          = errors.New("path already registered")
	ErrPathLimit           = errors.New("path table is full")
	ErrUnknownPath         = errors.New("path not found")
	ErrPathState           = errors.New("path is in the wrong state")
	ErrTokenMismatch       = errors.New("path challenge mismatch")
	ErrPathNotValidated    = errors.New("path is not validated")
	ErrPathExpired         = errors.New("path validation expired")
	ErrAmplificationBudget = errors.New("path amplification budget exceeded")
	ErrInvalidBytes        = errors.New("invalid byte count")
	ErrBadSnapshot         = errors.New("malformed path snapshot")
)

// Path state values.
const (
	PathPending    = "pending"
	PathValidating = "validating"
	PathValidated  = "validated"
	PathActive     = "active"
	PathFailed     = "failed"
	PathRetired    = "retired"
)

// PathConfig carries the path limit, amplification factor and challenge limits.
type PathConfig struct {
	MaxPaths            int
	AmplificationFactor int
	ValidationTTL       int64
	MaxAttempts         int
}

// PeerAddress is the remote address carried by one candidate path.
type PeerAddress struct {
	Host string
	Port int
}

// PathInfo is the stored state of one candidate path.
type PathInfo struct {
	ID            string
	Host          string
	Port          int
	State         string
	Challenge     string
	Deadline      int64
	ReceivedBytes int64
	SentBytes     int64
	Attempts      int
	Consumed      bool
}

// Challenge is one path validation challenge returned to the caller.
type Challenge struct {
	PathID   string
	Token    string
	Deadline int64
}

// PathStats is a read-only summary of the path table.
type PathStats struct {
	Paths      int
	Active     string
	Pending    int
	Validating int
	Validated  int
	Retired    int
	Failed     int
}

type pathRecord struct {
	info PathInfo
}

// QuicPathGuard validates candidate paths before they carry connection traffic.
type QuicPathGuard struct {
	cfg      PathConfig
	mu       sync.Mutex
	paths    map[string]*pathRecord
	activeID string
}

// NewQuicPathGuard validates the configuration and builds an empty guard.
func NewQuicPathGuard(cfg PathConfig) (*QuicPathGuard, error) {
	if !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &QuicPathGuard{
		cfg:   cfg,
		paths: make(map[string]*pathRecord),
	}, nil
}

// Config returns the configuration the guard was built with.
func (g *QuicPathGuard) Config() PathConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Open registers one candidate path in the pending state.
func (g *QuicPathGuard) Open(id string, addr PeerAddress) (PathInfo, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(addr.Host) == "" || addr.Port < 1 || addr.Port > 65535 {
		return PathInfo{}, ErrInvalidPath
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.paths[id]; ok {
		return PathInfo{}, ErrPathExists
	}
	if len(g.paths) >= g.cfg.MaxPaths {
		return PathInfo{}, ErrPathLimit
	}

	info := PathInfo{
		ID:    id,
		Host:  addr.Host,
		Port:  addr.Port,
		State: PathPending,
	}
	g.paths[id] = &pathRecord{info: info}
	return info, nil
}

// Challenge issues a fresh validation challenge for one pending or validating path.
func (g *QuicPathGuard) Challenge(id, token string, now int64) (Challenge, error) {
	if strings.TrimSpace(token) == "" || now < 0 {
		return Challenge{}, ErrInvalidPath
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return Challenge{}, ErrUnknownPath
	}
	if rec.info.State != PathPending && rec.info.State != PathValidating {
		return Challenge{}, ErrPathState
	}

	rec.info.State = PathValidating
	rec.info.Challenge = token
	rec.info.Deadline = saturatingAdd(now, g.cfg.ValidationTTL)
	rec.info.Attempts = 0
	rec.info.Consumed = false

	return Challenge{
		PathID:   id,
		Token:    token,
		Deadline: rec.info.Deadline,
	}, nil
}

// Receive checks one challenge response and marks the path validated on success.
func (g *QuicPathGuard) Receive(id, token string, now int64) (PathInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return PathInfo{}, ErrUnknownPath
	}
	if rec.info.State != PathValidating {
		return PathInfo{}, ErrPathState
	}
	if now >= rec.info.Deadline {
		rec.info.State = PathFailed
		return PathInfo{}, ErrPathExpired
	}
	if subtle.ConstantTimeCompare([]byte(rec.info.Challenge), []byte(token)) != 1 {
		rec.info.Attempts++
		if rec.info.Attempts >= g.cfg.MaxAttempts {
			rec.info.State = PathFailed
		}
		return PathInfo{}, ErrTokenMismatch
	}

	rec.info.State = PathValidated
	rec.info.Consumed = true
	return rec.info, nil
}

// Migrate makes one validated path active and retires the previous active path.
func (g *QuicPathGuard) Migrate(id string) (PathInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return PathInfo{}, ErrUnknownPath
	}

	switch rec.info.State {
	case PathValidated:
	case PathActive:
		if g.activeID == "" {
			g.activeID = id
		}
		return rec.info, nil
	case PathPending, PathValidating:
		return PathInfo{}, ErrPathNotValidated
	default:
		return PathInfo{}, ErrPathState
	}

	if g.activeID != "" && g.activeID != id {
		if old, exists := g.paths[g.activeID]; exists {
			old.info.State = PathRetired
		}
	}
	rec.info.State = PathActive
	g.activeID = id
	return rec.info, nil
}

// RecordReceived accounts bytes received on one path.
func (g *QuicPathGuard) RecordReceived(id string, bytes int64) error {
	if bytes <= 0 {
		return ErrInvalidBytes
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return ErrUnknownPath
	}
	if !pathCanReceive(rec.info.State) {
		return ErrPathState
	}
	rec.info.ReceivedBytes = saturatingAdd(rec.info.ReceivedBytes, bytes)
	return nil
}

// AllowSend checks the anti-amplification budget and accounts the sent bytes.
func (g *QuicPathGuard) AllowSend(id string, bytes int64) (bool, error) {
	if bytes <= 0 {
		return false, ErrInvalidBytes
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return false, ErrUnknownPath
	}

	switch rec.info.State {
	case PathPending, PathValidating:
		budget := amplificationBudget(rec.info.ReceivedBytes, g.cfg.AmplificationFactor)
		if rec.info.SentBytes > budget || bytes > budget-rec.info.SentBytes {
			return false, ErrAmplificationBudget
		}
		rec.info.SentBytes = saturatingAdd(rec.info.SentBytes, bytes)
		return true, nil
	case PathValidated, PathActive:
		rec.info.SentBytes = saturatingAdd(rec.info.SentBytes, bytes)
		return true, nil
	default:
		return false, ErrPathState
	}
}

// Expire fails every validating path whose challenge deadline has passed.
func (g *QuicPathGuard) Expire(now int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	expired := 0
	for _, rec := range g.paths {
		if rec.info.State == PathValidating && now >= rec.info.Deadline {
			rec.info.State = PathFailed
			expired++
		}
	}
	return expired
}

// Retire permanently removes one path from service.
func (g *QuicPathGuard) Retire(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return ErrUnknownPath
	}
	if rec.info.State == PathRetired {
		return ErrPathState
	}
	rec.info.State = PathRetired
	if g.activeID == id {
		g.activeID = ""
	}
	return nil
}

// Path returns one path state.
func (g *QuicPathGuard) Path(id string) (PathInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.paths[id]
	if !ok {
		return PathInfo{}, false
	}
	return rec.info, true
}

// ActivePath returns the currently active path.
func (g *QuicPathGuard) ActivePath() (PathInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.activeID == "" {
		return PathInfo{}, false
	}
	rec, ok := g.paths[g.activeID]
	if !ok {
		return PathInfo{}, false
	}
	return rec.info, true
}

// Stats returns the current path counts.
func (g *QuicPathGuard) Stats() PathStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := PathStats{Paths: len(g.paths), Active: g.activeID}
	for _, rec := range g.paths {
		switch rec.info.State {
		case PathPending:
			stats.Pending++
		case PathValidating:
			stats.Validating++
		case PathValidated:
			stats.Validated++
		case PathActive:
			stats.Active = rec.info.ID
		case PathFailed:
			stats.Failed++
		case PathRetired:
			stats.Retired++
		}
	}
	return stats
}

// Snapshot exports the configuration and every path state.
func (g *QuicPathGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	payload := snapshotPayload{
		Config: g.cfg,
		Active: g.activeID,
		Paths:  make([]PathInfo, 0, len(g.paths)),
	}
	for _, rec := range g.paths {
		payload.Paths = append(payload.Paths, rec.info)
	}
	g.mu.Unlock()

	sort.Slice(payload.Paths, func(i, j int) bool {
		return payload.Paths[i].ID < payload.Paths[j].ID
	})
	return json.Marshal(payload)
}

// Restore replaces the guard state from a snapshot.
func (g *QuicPathGuard) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	paths := make(map[string]*pathRecord, len(payload.Paths))
	for _, info := range payload.Paths {
		paths[info.ID] = &pathRecord{info: info}
	}

	g.mu.Lock()
	g.cfg = payload.Config
	g.paths = paths
	g.activeID = payload.Active
	g.mu.Unlock()
	return nil
}

type snapshotPayload struct {
	Config PathConfig `json:"config"`
	Active string     `json:"active"`
	Paths  []PathInfo `json:"paths"`
}

func validConfig(cfg PathConfig) bool {
	return cfg.MaxPaths > 0 && cfg.AmplificationFactor >= 1 && cfg.ValidationTTL > 0 && cfg.MaxAttempts > 0
}

func validPathState(state string) bool {
	switch state {
	case PathPending, PathValidating, PathValidated, PathActive, PathFailed, PathRetired:
		return true
	default:
		return false
	}
}

func pathCanReceive(state string) bool {
	switch state {
	case PathPending, PathValidating, PathValidated, PathActive:
		return true
	default:
		return false
	}
}

func validateSnapshot(payload snapshotPayload) error {
	if !validConfig(payload.Config) || payload.Paths == nil || len(payload.Paths) > payload.Config.MaxPaths {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(payload.Paths))
	activeID := ""
	for _, info := range payload.Paths {
		if strings.TrimSpace(info.ID) == "" || strings.TrimSpace(info.Host) == "" || info.Port < 1 || info.Port > 65535 {
			return ErrBadSnapshot
		}
		if _, ok := seen[info.ID]; ok {
			return ErrBadSnapshot
		}
		seen[info.ID] = struct{}{}
		if !validPathState(info.State) || info.ReceivedBytes < 0 || info.SentBytes < 0 || info.Attempts < 0 {
			return ErrBadSnapshot
		}
		if info.State == PathActive {
			if activeID != "" {
				return ErrBadSnapshot
			}
			activeID = info.ID
		}
	}

	if payload.Active != activeID {
		return ErrBadSnapshot
	}
	return nil
}

func saturatingAdd(a, b int64) int64 {
	const maxInt64 = int64(^uint64(0) >> 1)
	if b > maxInt64-a {
		return maxInt64
	}
	return a + b
}

func amplificationBudget(received int64, factor int) int64 {
	const maxInt64 = int64(^uint64(0) >> 1)
	if received == 0 {
		return 0
	}
	if factor <= 0 || received > maxInt64/int64(factor) {
		return maxInt64
	}
	return received * int64(factor)
}
