package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the SYN backlog guard.
var (
	ErrInvalidRequest     = errors.New("invalid handshake request")
	ErrNoHalfOpen         = errors.New("no half-open entry or challenge")
	ErrCookieMismatch     = errors.New("challenge cookie mismatch")
	ErrEstablishedLimit   = errors.New("established connection limit reached")
	ErrAlreadyEstablished = errors.New("connection already established")
	ErrBadSnapshot        = errors.New("malformed backlog snapshot")
)

// Handshake verdicts returned by Syn.
const (
	VerdictHalfOpen  = "half-open"
	VerdictChallenge = "challenge"
	VerdictDrop      = "drop"
)

// SynGuardConfig carries the backlog, source and challenge limits.
type SynGuardConfig struct {
	MaxHalfOpen    int
	MaxEstablished int
	PerSourceLimit int
	MaxChallenges  int
	HalfOpenTTL    time.Duration
}

// SynRequest is one incoming handshake attempt.
type SynRequest struct {
	SourceAddr   string
	SourcePrefix string
	DestPort     int
	Sequence     uint32
}

// SynDecision is the admission verdict for one handshake attempt.
type SynDecision struct {
	Verdict string
	Cookie  string
	Reason  string
	EntryID string
}

// AckProof is one handshake acknowledgement presented by the peer.
type AckProof struct {
	SourceAddr string
	DestPort   int
	Cookie     string
}

// AckResult reports a connection promoted to established.
type AckResult struct {
	Established bool
	EntryID     string
}

// SourceStats is the per-prefix occupancy view.
type SourceStats struct {
	Prefix      string
	HalfOpen    int
	Established int
}

// GuardStats is the whole-guard occupancy view.
type GuardStats struct {
	HalfOpen    int
	Established int
	Challenges  int
	Drops       uint64
}

type connectionKey struct {
	sourceAddr string
	destPort   int
}

type halfOpenEntry struct {
	id           string
	sourceAddr   string
	sourcePrefix string
	destPort     int
	sequence     uint32
	createdAt    time.Time
}

type establishedEntry struct {
	id            string
	sourceAddr    string
	sourcePrefix  string
	destPort      int
	sequence      uint32
	createdAt     time.Time
	establishedAt time.Time
}

type challengeTicket struct {
	id           string
	cookie       string
	sourceAddr   string
	sourcePrefix string
	destPort     int
	sequence     uint32
	createdAt    time.Time
}

// SynBacklogGuard owns the half-open table, established table, challenge
// tickets and per-prefix occupancy counts.
type SynBacklogGuard struct {
	cfg SynGuardConfig

	now time.Time
	mu  sync.Mutex

	halfOpen    map[connectionKey]*halfOpenEntry
	established map[connectionKey]*establishedEntry
	challenges  map[connectionKey]*challengeTicket
	nextID      uint64
	drops       uint64
}

// NewSynBacklogGuard builds an empty guard with the given limits.
func NewSynBacklogGuard(cfg SynGuardConfig) *SynBacklogGuard {
	return &SynBacklogGuard{
		cfg:         cfg,
		now:         time.Now(),
		halfOpen:    make(map[connectionKey]*halfOpenEntry),
		established: make(map[connectionKey]*establishedEntry),
		challenges:  make(map[connectionKey]*challengeTicket),
	}
}

// Config returns the limits the guard was built with.
func (g *SynBacklogGuard) Config() SynGuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for expiry decisions.
func (g *SynBacklogGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// Syn admits, challenges or drops one handshake attempt.
func (g *SynBacklogGuard) Syn(req SynRequest) (SynDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(req.SourceAddr) == "" ||
		strings.TrimSpace(req.SourcePrefix) == "" ||
		req.DestPort < 1 || req.DestPort > 65535 {
		return SynDecision{}, ErrInvalidRequest
	}

	key := connectionKey{sourceAddr: req.SourceAddr, destPort: req.DestPort}

	if entry, ok := g.halfOpen[key]; ok {
		return SynDecision{Verdict: VerdictHalfOpen, EntryID: entry.id}, nil
	}
	if entry, ok := g.established[key]; ok {
		// A retransmitted SYN for an established connection is still
		// keyed by the same entry and must not create new state.
		return SynDecision{Verdict: VerdictHalfOpen, EntryID: entry.id}, nil
	}
	if ticket, ok := g.challenges[key]; ok {
		return SynDecision{
			Verdict: VerdictChallenge,
			Cookie:  ticket.cookie,
			EntryID: ticket.id,
		}, nil
	}

	halfOpenFull := len(g.halfOpen) >= g.cfg.MaxHalfOpen
	sourceFull := g.sourceOccupancyLocked(req.SourcePrefix) >= g.cfg.PerSourceLimit
	if !halfOpenFull && !sourceFull {
		g.nextID++
		entry := &halfOpenEntry{
			id:           fmt.Sprintf("ho-%d", g.nextID),
			sourceAddr:   req.SourceAddr,
			sourcePrefix: req.SourcePrefix,
			destPort:     req.DestPort,
			sequence:     req.Sequence,
			createdAt:    g.now,
		}
		g.halfOpen[key] = entry
		return SynDecision{Verdict: VerdictHalfOpen, EntryID: entry.id}, nil
	}

	if len(g.challenges) < g.cfg.MaxChallenges {
		g.nextID++
		id := fmt.Sprintf("ch-%d", g.nextID)
		ticket := &challengeTicket{
			id:           id,
			cookie:       makeCookie(req.SourceAddr, req.SourcePrefix, req.DestPort, req.Sequence, g.nextID),
			sourceAddr:   req.SourceAddr,
			sourcePrefix: req.SourcePrefix,
			destPort:     req.DestPort,
			sequence:     req.Sequence,
			createdAt:    g.now,
		}
		g.challenges[key] = ticket
		return SynDecision{Verdict: VerdictChallenge, Cookie: ticket.cookie, EntryID: ticket.id}, nil
	}

	g.drops++
	reason := "challenge"
	if sourceFull {
		reason = "source"
	}
	return SynDecision{Verdict: VerdictDrop, Reason: reason}, nil
}

// Ack promotes one half-open entry or validates one challenge cookie.
func (g *SynBacklogGuard) Ack(proof AckProof) (AckResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	key := connectionKey{sourceAddr: proof.SourceAddr, destPort: proof.DestPort}
	if _, ok := g.established[key]; ok {
		return AckResult{}, ErrAlreadyEstablished
	}

	if entry, ok := g.halfOpen[key]; ok {
		if len(g.established) >= g.cfg.MaxEstablished {
			return AckResult{}, ErrEstablishedLimit
		}
		delete(g.halfOpen, key)
		g.established[key] = &establishedEntry{
			id:            entry.id,
			sourceAddr:    entry.sourceAddr,
			sourcePrefix:  entry.sourcePrefix,
			destPort:      entry.destPort,
			sequence:      entry.sequence,
			createdAt:     entry.createdAt,
			establishedAt: g.now,
		}
		return AckResult{Established: true, EntryID: entry.id}, nil
	}

	if ticket, ok := g.challenges[key]; ok {
		if proof.Cookie != ticket.cookie {
			return AckResult{}, ErrCookieMismatch
		}
		if len(g.established) >= g.cfg.MaxEstablished {
			return AckResult{}, ErrEstablishedLimit
		}
		delete(g.challenges, key)
		g.established[key] = &establishedEntry{
			id:            ticket.id,
			sourceAddr:    ticket.sourceAddr,
			sourcePrefix:  ticket.sourcePrefix,
			destPort:      ticket.destPort,
			sequence:      ticket.sequence,
			createdAt:     ticket.createdAt,
			establishedAt: g.now,
		}
		return AckResult{Established: true, EntryID: ticket.id}, nil
	}

	return AckResult{}, ErrNoHalfOpen
}

// Close removes one half-open or established connection.
func (g *SynBacklogGuard) Close(sourceAddr string, destPort int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	key := connectionKey{sourceAddr: sourceAddr, destPort: destPort}
	if _, ok := g.halfOpen[key]; ok {
		delete(g.halfOpen, key)
		return true
	}
	if _, ok := g.established[key]; ok {
		delete(g.established, key)
		return true
	}
	return false
}

// SweepExpired removes expired half-open entries and challenge tickets.
func (g *SynBacklogGuard) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for key, entry := range g.halfOpen {
		if g.expiredLocked(entry.createdAt) {
			delete(g.halfOpen, key)
			removed++
		}
	}
	for key, ticket := range g.challenges {
		if g.expiredLocked(ticket.createdAt) {
			delete(g.challenges, key)
			removed++
		}
	}
	return removed
}

// HalfOpenCount returns the current half-open table size.
func (g *SynBacklogGuard) HalfOpenCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.halfOpen)
}

// EstablishedCount returns the current established table size.
func (g *SynBacklogGuard) EstablishedCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.established)
}

// SourceStats returns the occupancy of one source prefix.
func (g *SynBacklogGuard) SourceStats(prefix string) SourceStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := SourceStats{Prefix: prefix}
	for _, entry := range g.halfOpen {
		if entry.sourcePrefix == prefix {
			stats.HalfOpen++
		}
	}
	for _, entry := range g.established {
		if entry.sourcePrefix == prefix {
			stats.Established++
		}
	}
	return stats
}

// Stats returns a summary of the guard occupancy.
func (g *SynBacklogGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GuardStats{
		HalfOpen:    len(g.halfOpen),
		Established: len(g.established),
		Challenges:  len(g.challenges),
		Drops:       g.drops,
	}
}

const (
	snapshotFormat  = "syn-backlog-guard"
	snapshotVersion = 1
)

type snapshotHalfOpen struct {
	ID           string    `json:"id"`
	SourceAddr   string    `json:"source_addr"`
	SourcePrefix string    `json:"source_prefix"`
	DestPort     int       `json:"dest_port"`
	Sequence     uint32    `json:"sequence"`
	CreatedAt    time.Time `json:"created_at"`
}

type snapshotEstablished struct {
	ID            string    `json:"id"`
	SourceAddr    string    `json:"source_addr"`
	SourcePrefix  string    `json:"source_prefix"`
	DestPort      int       `json:"dest_port"`
	Sequence      uint32    `json:"sequence"`
	CreatedAt     time.Time `json:"created_at"`
	EstablishedAt time.Time `json:"established_at"`
}

type snapshotChallenge struct {
	ID           string    `json:"id"`
	Cookie       string    `json:"cookie"`
	SourceAddr   string    `json:"source_addr"`
	SourcePrefix string    `json:"source_prefix"`
	DestPort     int       `json:"dest_port"`
	Sequence     uint32    `json:"sequence"`
	CreatedAt    time.Time `json:"created_at"`
}

type backlogSnapshot struct {
	Format      string                `json:"format"`
	Version     int                   `json:"version"`
	HalfOpen    []snapshotHalfOpen    `json:"half_open"`
	Established []snapshotEstablished `json:"established"`
	Challenges  []snapshotChallenge   `json:"challenges"`
	NextID      uint64                `json:"next_id"`
	Drops       uint64                `json:"drops"`
}

// Snapshot exports the half-open, established and challenge tables.
func (g *SynBacklogGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := backlogSnapshot{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		HalfOpen:    make([]snapshotHalfOpen, 0, len(g.halfOpen)),
		Established: make([]snapshotEstablished, 0, len(g.established)),
		Challenges:  make([]snapshotChallenge, 0, len(g.challenges)),
		NextID:      g.nextID,
		Drops:       g.drops,
	}
	for _, entry := range g.halfOpen {
		snapshot.HalfOpen = append(snapshot.HalfOpen, snapshotHalfOpen{
			ID:           entry.id,
			SourceAddr:   entry.sourceAddr,
			SourcePrefix: entry.sourcePrefix,
			DestPort:     entry.destPort,
			Sequence:     entry.sequence,
			CreatedAt:    entry.createdAt,
		})
	}
	for _, entry := range g.established {
		snapshot.Established = append(snapshot.Established, snapshotEstablished{
			ID:            entry.id,
			SourceAddr:    entry.sourceAddr,
			SourcePrefix:  entry.sourcePrefix,
			DestPort:      entry.destPort,
			Sequence:      entry.sequence,
			CreatedAt:     entry.createdAt,
			EstablishedAt: entry.establishedAt,
		})
	}
	for _, ticket := range g.challenges {
		snapshot.Challenges = append(snapshot.Challenges, snapshotChallenge{
			ID:           ticket.id,
			Cookie:       ticket.cookie,
			SourceAddr:   ticket.sourceAddr,
			SourcePrefix: ticket.sourcePrefix,
			DestPort:     ticket.destPort,
			Sequence:     ticket.sequence,
			CreatedAt:    ticket.createdAt,
		})
	}

	sort.Slice(snapshot.HalfOpen, func(i, j int) bool {
		return snapshotHalfOpenLess(snapshot.HalfOpen[i], snapshot.HalfOpen[j])
	})
	sort.Slice(snapshot.Established, func(i, j int) bool {
		return snapshotEstablishedLess(snapshot.Established[i], snapshot.Established[j])
	})
	sort.Slice(snapshot.Challenges, func(i, j int) bool {
		return snapshotChallengeLess(snapshot.Challenges[i], snapshot.Challenges[j])
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *SynBacklogGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot backlogSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil ||
		snapshot.Format != snapshotFormat ||
		snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if len(snapshot.HalfOpen) > nonNegativeCap(g.cfg.MaxHalfOpen) ||
		len(snapshot.Established) > nonNegativeCap(g.cfg.MaxEstablished) ||
		len(snapshot.Challenges) > nonNegativeCap(g.cfg.MaxChallenges) {
		return ErrBadSnapshot
	}

	halfOpen := make(map[connectionKey]*halfOpenEntry, len(snapshot.HalfOpen))
	established := make(map[connectionKey]*establishedEntry, len(snapshot.Established))
	challenges := make(map[connectionKey]*challengeTicket, len(snapshot.Challenges))
	seenIDs := make(map[string]struct{})
	seenCookies := make(map[string]struct{})

	for _, item := range snapshot.HalfOpen {
		if !validSnapshotEntry(item.ID, item.SourceAddr, item.SourcePrefix, item.DestPort, item.CreatedAt) {
			return ErrBadSnapshot
		}
		if _, exists := seenIDs[item.ID]; exists {
			return ErrBadSnapshot
		}
		key := connectionKey{sourceAddr: item.SourceAddr, destPort: item.DestPort}
		if _, exists := halfOpen[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := established[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := challenges[key]; exists {
			return ErrBadSnapshot
		}
		seenIDs[item.ID] = struct{}{}
		halfOpen[key] = &halfOpenEntry{
			id:           item.ID,
			sourceAddr:   item.SourceAddr,
			sourcePrefix: item.SourcePrefix,
			destPort:     item.DestPort,
			sequence:     item.Sequence,
			createdAt:    item.CreatedAt,
		}
	}

	for _, item := range snapshot.Established {
		if !validSnapshotEntry(item.ID, item.SourceAddr, item.SourcePrefix, item.DestPort, item.CreatedAt) ||
			item.EstablishedAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, exists := seenIDs[item.ID]; exists {
			return ErrBadSnapshot
		}
		key := connectionKey{sourceAddr: item.SourceAddr, destPort: item.DestPort}
		if _, exists := halfOpen[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := established[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := challenges[key]; exists {
			return ErrBadSnapshot
		}
		seenIDs[item.ID] = struct{}{}
		established[key] = &establishedEntry{
			id:            item.ID,
			sourceAddr:    item.SourceAddr,
			sourcePrefix:  item.SourcePrefix,
			destPort:      item.DestPort,
			sequence:      item.Sequence,
			createdAt:     item.CreatedAt,
			establishedAt: item.EstablishedAt,
		}
	}

	for _, item := range snapshot.Challenges {
		if !validSnapshotEntry(item.ID, item.SourceAddr, item.SourcePrefix, item.DestPort, item.CreatedAt) ||
			item.Cookie == "" {
			return ErrBadSnapshot
		}
		if _, exists := seenIDs[item.ID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := seenCookies[item.Cookie]; exists {
			return ErrBadSnapshot
		}
		key := connectionKey{sourceAddr: item.SourceAddr, destPort: item.DestPort}
		if _, exists := halfOpen[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := established[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := challenges[key]; exists {
			return ErrBadSnapshot
		}
		seenIDs[item.ID] = struct{}{}
		seenCookies[item.Cookie] = struct{}{}
		challenges[key] = &challengeTicket{
			id:           item.ID,
			cookie:       item.Cookie,
			sourceAddr:   item.SourceAddr,
			sourcePrefix: item.SourcePrefix,
			destPort:     item.DestPort,
			sequence:     item.Sequence,
			createdAt:    item.CreatedAt,
		}
	}

	nextID := snapshot.NextID
	for id := range seenIDs {
		if candidate, ok := snapshotEntryNumber(id); ok && candidate > nextID {
			nextID = candidate
		}
	}

	g.mu.Lock()
	g.halfOpen = halfOpen
	g.established = established
	g.challenges = challenges
	g.nextID = nextID
	g.drops = snapshot.Drops
	g.mu.Unlock()
	return nil
}

func (g *SynBacklogGuard) sourceOccupancyLocked(prefix string) int {
	occupancy := 0
	for _, entry := range g.halfOpen {
		if entry.sourcePrefix == prefix {
			occupancy++
		}
	}
	for _, entry := range g.established {
		if entry.sourcePrefix == prefix {
			occupancy++
		}
	}
	return occupancy
}

func (g *SynBacklogGuard) expiredLocked(createdAt time.Time) bool {
	return g.now.Sub(createdAt) > g.cfg.HalfOpenTTL
}

func makeCookie(sourceAddr, sourcePrefix string, destPort int, sequence uint32, id uint64) string {
	seed := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%d", sourceAddr, sourcePrefix, destPort, sequence, id)
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:16])
}

func nonNegativeCap(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

func validSnapshotEntry(id, sourceAddr, sourcePrefix string, destPort int, createdAt time.Time) bool {
	return strings.TrimSpace(id) != "" &&
		strings.TrimSpace(sourceAddr) != "" &&
		strings.TrimSpace(sourcePrefix) != "" &&
		destPort >= 1 && destPort <= 65535 &&
		!createdAt.IsZero()
}

func snapshotEntryNumber(id string) (uint64, bool) {
	var number uint64
	if strings.HasPrefix(id, "ho-") {
		if _, err := fmt.Sscanf(id, "ho-%d", &number); err == nil {
			return number, true
		}
	}
	if strings.HasPrefix(id, "ch-") {
		if _, err := fmt.Sscanf(id, "ch-%d", &number); err == nil {
			return number, true
		}
	}
	return 0, false
}

func snapshotHalfOpenLess(a, b snapshotHalfOpen) bool {
	if a.SourceAddr != b.SourceAddr {
		return a.SourceAddr < b.SourceAddr
	}
	return a.DestPort < b.DestPort
}

func snapshotEstablishedLess(a, b snapshotEstablished) bool {
	if a.SourceAddr != b.SourceAddr {
		return a.SourceAddr < b.SourceAddr
	}
	return a.DestPort < b.DestPort
}

func snapshotChallengeLess(a, b snapshotChallenge) bool {
	if a.SourceAddr != b.SourceAddr {
		return a.SourceAddr < b.SourceAddr
	}
	return a.DestPort < b.DestPort
}
