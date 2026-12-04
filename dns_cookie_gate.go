package task

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the cookie gate.
var (
	ErrInvalidRequest = errors.New("invalid cookie request")
	ErrBadSnapshot    = errors.New("malformed cookie snapshot")
)

// Cookie verdict values.
const (
	CookieValid       = "valid"
	CookieRefresh     = "refresh"
	CookieExpired     = "expired"
	CookieInvalid     = "invalid"
	CookieQuarantined = "quarantined"
)

// CookieConfig carries lifetimes and bad-cookie limits.
type CookieConfig struct {
	CookieTTL        time.Duration
	SecretOverlap    time.Duration
	BadCookieBudget  int
	QuarantineWindow time.Duration
}

// CookieRequest is one verification attempt.
type CookieRequest struct {
	ClientAddr   string
	ClientCookie string
	ServerCookie string
}

// CookieGrant is a freshly issued server cookie.
type CookieGrant struct {
	ServerCookie string
	Epoch        int
	IssuedAt     time.Time
	ExpiresAt    time.Time
}

// CookieVerdict is the result of one verification.
type CookieVerdict struct {
	Status    string
	Epoch     int
	ExpiresAt time.Time
	RefreshBy time.Time
}

// CookieStats holds gate counters.
type CookieStats struct {
	Issued      int
	Verified    int
	Valid       int
	Refresh     int
	Expired     int
	Invalid     int
	Quarantined int
	Rotations   int
	Records     int
}

// DnsCookieGate owns issued server cookies and per-source bad-cookie state.
type DnsCookieGate struct {
	cfg               CookieConfig
	now               time.Time
	mu                sync.Mutex
	epoch             int
	previousRetiredAt time.Time
	retiredAt         map[int]time.Time
	seq               int
	records           map[string]cookieRecord
	bad               map[string]int
	quarantine        map[string]time.Time
	stats             CookieStats
}

type cookieRecord struct {
	ServerCookie string
	ClientAddr   string
	ClientCookie string
	Epoch        int
	IssuedAt     time.Time
	ExpiresAt    time.Time
}

// NewDnsCookieGate builds an empty gate with the given limits.
func NewDnsCookieGate(cfg CookieConfig) *DnsCookieGate {
	return &DnsCookieGate{
		cfg:        cfg,
		now:        time.Now(),
		epoch:      1,
		retiredAt:  make(map[int]time.Time),
		records:    make(map[string]cookieRecord),
		bad:        make(map[string]int),
		quarantine: make(map[string]time.Time),
	}
}

// Config returns the limits the gate was built with.
func (g *DnsCookieGate) Config() CookieConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry and quarantine.
func (g *DnsCookieGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// Issue creates a server cookie bound to one source and client cookie.
func (g *DnsCookieGate) Issue(clientAddr, clientCookie string) (CookieGrant, error) {
	if strings.TrimSpace(clientAddr) == "" || strings.TrimSpace(clientCookie) == "" {
		return CookieGrant{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	token, err := g.newServerCookie()
	if err != nil {
		return CookieGrant{}, err
	}

	issuedAt := g.now
	expiresAt := issuedAt.Add(g.cfg.CookieTTL)
	record := cookieRecord{
		ServerCookie: token,
		ClientAddr:   clientAddr,
		ClientCookie: clientCookie,
		Epoch:        g.epoch,
		IssuedAt:     issuedAt,
		ExpiresAt:    expiresAt,
	}
	g.records[token] = record
	g.stats.Records = len(g.records)
	g.seq++
	g.stats.Issued++

	return CookieGrant{
		ServerCookie: token,
		Epoch:        record.Epoch,
		IssuedAt:     issuedAt,
		ExpiresAt:    expiresAt,
	}, nil
}

// Verify checks one client/server cookie pair for one source.
func (g *DnsCookieGate) Verify(req CookieRequest) (CookieVerdict, error) {
	if strings.TrimSpace(req.ClientAddr) == "" || strings.TrimSpace(req.ClientCookie) == "" {
		return CookieVerdict{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.activeQuarantine(req.ClientAddr, g.now); ok {
		g.stats.Verified++
		g.stats.Quarantined++
		return CookieVerdict{Status: CookieQuarantined}, nil
	}

	g.stats.Verified++

	record, ok := g.records[req.ServerCookie]
	if !ok {
		return g.invalidVerdict(req.ClientAddr, g.now)
	}

	refreshBy := record.IssuedAt.Add(record.ExpiresAt.Sub(record.IssuedAt) / 2)
	verdict := CookieVerdict{
		Epoch:     record.Epoch,
		ExpiresAt: record.ExpiresAt,
		RefreshBy: refreshBy,
	}

	staleEpoch := record.Epoch > g.epoch ||
		record.Epoch < g.epoch-1 ||
		(record.Epoch == g.epoch-1 && g.now.After(g.previousRetiredAt))
	if staleEpoch || !g.now.Before(record.ExpiresAt) {
		g.stats.Expired++
		verdict.Status = CookieExpired
		return verdict, nil
	}

	if record.ClientAddr != req.ClientAddr || record.ClientCookie != req.ClientCookie {
		return g.invalidVerdict(req.ClientAddr, g.now)
	}

	delete(g.bad, req.ClientAddr)
	if !g.now.Before(refreshBy) {
		g.stats.Refresh++
		verdict.Status = CookieRefresh
		return verdict, nil
	}

	g.stats.Valid++
	verdict.Status = CookieValid
	return verdict, nil
}

// RotateSecret advances the cookie secret epoch.
func (g *DnsCookieGate) RotateSecret() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.epoch++
	g.previousRetiredAt = g.now.Add(g.cfg.SecretOverlap)
	g.retiredAt[g.epoch-1] = g.previousRetiredAt
	g.stats.Rotations++
	return g.epoch
}

// BadCount returns the current consecutive bad-cookie count of one source.
func (g *DnsCookieGate) BadCount(clientAddr string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.clearExpiredQuarantine(clientAddr, g.now)
	return g.bad[clientAddr]
}

// QuarantineUntil reports whether one source is quarantined.
func (g *DnsCookieGate) QuarantineUntil(clientAddr string) (time.Time, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	until, ok := g.activeQuarantine(clientAddr, g.now)
	if !ok {
		return time.Time{}, false
	}
	return until, true
}

// SweepExpired removes records retired past the overlap window.
func (g *DnsCookieGate) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for token, record := range g.records {
		expiredPastOverlap := g.now.After(record.ExpiresAt.Add(g.cfg.SecretOverlap))
		retiredAt := g.previousRetiredAt
		if deadline, ok := g.retiredAt[record.Epoch]; ok {
			retiredAt = deadline
		}
		olderThanPreviousEpoch := record.Epoch < g.epoch-1 && g.now.After(retiredAt)
		if expiredPastOverlap || olderThanPreviousEpoch {
			delete(g.records, token)
			removed++
		}
	}
	g.stats.Records = len(g.records)
	return removed
}

// Stats returns gate counters.
func (g *DnsCookieGate) Stats() CookieStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Records = len(g.records)
	return stats
}

// Snapshot serialises issued cookies, per-source counters and quarantine.
func (g *DnsCookieGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := cookieSnapshot{
		Version:           cookieSnapshotVersion,
		Epoch:             g.epoch,
		PreviousRetiredAt: g.previousRetiredAt,
		RetiredAt:         g.retiredAt,
		Seq:               g.seq,
		Records:           g.records,
		Bad:               g.bad,
		Quarantine:        g.quarantine,
		Stats:             g.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the gate state from a snapshot.
func (g *DnsCookieGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var input cookieSnapshotInput
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if !input.complete() {
		return ErrBadSnapshot
	}

	snapshot := cookieSnapshot{
		Version:           *input.Version,
		Epoch:             *input.Epoch,
		PreviousRetiredAt: *input.PreviousRetiredAt,
		RetiredAt:         *input.RetiredAt,
		Seq:               *input.Seq,
		Records:           *input.Records,
		Bad:               *input.Bad,
		Quarantine:        *input.Quarantine,
		Stats:             *input.Stats,
	}
	if !validCookieSnapshot(&snapshot) {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if snapshot.Records == nil {
		snapshot.Records = make(map[string]cookieRecord)
	}
	if snapshot.Bad == nil {
		snapshot.Bad = make(map[string]int)
	}
	if snapshot.Quarantine == nil {
		snapshot.Quarantine = make(map[string]time.Time)
	}
	if snapshot.RetiredAt == nil {
		snapshot.RetiredAt = make(map[int]time.Time)
	}
	g.epoch = snapshot.Epoch
	g.previousRetiredAt = snapshot.PreviousRetiredAt
	g.retiredAt = snapshot.RetiredAt
	g.seq = snapshot.Seq
	g.records = snapshot.Records
	g.bad = snapshot.Bad
	g.quarantine = snapshot.Quarantine
	g.stats = snapshot.Stats
	g.stats.Records = len(g.records)
	return nil
}

const cookieSnapshotVersion = 1

type cookieSnapshot struct {
	Version           int                     `json:"version"`
	Epoch             int                     `json:"epoch"`
	PreviousRetiredAt time.Time               `json:"previous_retired_at"`
	RetiredAt         map[int]time.Time       `json:"retired_at"`
	Seq               int                     `json:"seq"`
	Records           map[string]cookieRecord `json:"records"`
	Bad               map[string]int          `json:"bad"`
	Quarantine        map[string]time.Time    `json:"quarantine"`
	Stats             CookieStats             `json:"stats"`
}

type cookieSnapshotInput struct {
	Version           *int                     `json:"version"`
	Epoch             *int                     `json:"epoch"`
	PreviousRetiredAt *time.Time               `json:"previous_retired_at"`
	RetiredAt         *map[int]time.Time       `json:"retired_at"`
	Seq               *int                     `json:"seq"`
	Records           *map[string]cookieRecord `json:"records"`
	Bad               *map[string]int          `json:"bad"`
	Quarantine        *map[string]time.Time    `json:"quarantine"`
	Stats             *CookieStats             `json:"stats"`
}

func (input cookieSnapshotInput) complete() bool {
	return input.Version != nil &&
		input.Epoch != nil &&
		input.PreviousRetiredAt != nil &&
		input.RetiredAt != nil &&
		input.Seq != nil &&
		input.Records != nil &&
		input.Bad != nil &&
		input.Quarantine != nil &&
		input.Stats != nil
}

func (g *DnsCookieGate) newServerCookie() (string, error) {
	for {
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		token := hex.EncodeToString(buf)
		if _, exists := g.records[token]; !exists {
			return token, nil
		}
	}
}

func (g *DnsCookieGate) invalidVerdict(clientAddr string, now time.Time) (CookieVerdict, error) {
	g.stats.Invalid++
	g.bad[clientAddr]++
	if g.cfg.BadCookieBudget > 0 && g.bad[clientAddr] >= g.cfg.BadCookieBudget {
		g.quarantine[clientAddr] = now.Add(g.cfg.QuarantineWindow)
	}
	return CookieVerdict{Status: CookieInvalid}, nil
}

func (g *DnsCookieGate) activeQuarantine(clientAddr string, now time.Time) (time.Time, bool) {
	until, ok := g.quarantine[clientAddr]
	if !ok {
		return time.Time{}, false
	}
	if !now.Before(until) {
		g.clearExpiredQuarantine(clientAddr, now)
		return time.Time{}, false
	}
	return until, true
}

func (g *DnsCookieGate) clearExpiredQuarantine(clientAddr string, now time.Time) {
	until, ok := g.quarantine[clientAddr]
	if !ok || now.Before(until) {
		return
	}
	delete(g.quarantine, clientAddr)
	delete(g.bad, clientAddr)
}

func validCookieSnapshot(snapshot *cookieSnapshot) bool {
	if snapshot.Version != cookieSnapshotVersion || snapshot.Epoch < 1 || snapshot.Seq < 0 {
		return false
	}
	if !validStats(snapshot.Stats) {
		return false
	}
	for token, record := range snapshot.Records {
		if token == "" || record.ServerCookie != token ||
			strings.TrimSpace(record.ClientAddr) == "" ||
			strings.TrimSpace(record.ClientCookie) == "" ||
			record.Epoch < 1 || record.Epoch > snapshot.Epoch {
			return false
		}
	}
	for source, count := range snapshot.Bad {
		if strings.TrimSpace(source) == "" || count < 0 {
			return false
		}
	}
	for source := range snapshot.Quarantine {
		if strings.TrimSpace(source) == "" {
			return false
		}
	}
	for epoch := range snapshot.RetiredAt {
		if epoch < 1 || epoch >= snapshot.Epoch {
			return false
		}
	}
	return true
}

func validStats(stats CookieStats) bool {
	return stats.Issued >= 0 &&
		stats.Verified >= 0 &&
		stats.Valid >= 0 &&
		stats.Refresh >= 0 &&
		stats.Expired >= 0 &&
		stats.Invalid >= 0 &&
		stats.Quarantined >= 0 &&
		stats.Rotations >= 0 &&
		stats.Records >= 0
}
