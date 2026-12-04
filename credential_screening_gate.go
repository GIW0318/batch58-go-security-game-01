package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	snapshotKind    = "credential-screening-gate"
	snapshotVersion = 1
)

// Sentinel errors reported by the screening gate.
var (
	ErrInvalidRequest        = errors.New("invalid screening request")
	ErrShardInvalid          = errors.New("invalid corpus shard")
	ErrShardStale            = errors.New("shard generation is stale")
	ErrShardBudget           = errors.New("shard cache budget reached")
	ErrShardUnavailable      = errors.New("required shard unavailable")
	ErrCredentialCompromised = errors.New("credential found in corpus")
	ErrRequestExists         = errors.New("screening request already issued")
	ErrTenantQuota           = errors.New("tenant screening quota reached")
	ErrTicketNotFound        = errors.New("screening ticket not found")
	ErrTicketExpired         = errors.New("screening ticket expired")
	ErrTicketConsumed        = errors.New("screening ticket already consumed")
	ErrTicketStale           = errors.New("screening ticket shard is stale")
	ErrBadSnapshot           = errors.New("malformed screening snapshot")
)

// Ticket status values.
const (
	TicketPending  = "pending"
	TicketConsumed = "consumed"
	TicketExpired  = "expired"
	TicketStale    = "stale"
)

// ScreeningConfig carries prefix shape, threshold and budgets.
type ScreeningConfig struct {
	PrefixLength        int
	MatchThreshold      int
	TicketTTL           time.Duration
	MaxTicketsPerTenant int
	MaxShards           int
}

// CorpusShard is one loaded prefix bucket.
type CorpusShard struct {
	Prefix     string
	Generation uint64
	Entries    map[string]int
}

// ShardInfo is the cached shard summary.
type ShardInfo struct {
	Prefix     string
	Generation uint64
	EntryCount int
	LoadedAt   time.Time
}

// ScreeningRequest asks whether one secret may be used.
type ScreeningRequest struct {
	TenantID         string
	PrincipalID      string
	Secret           string
	CorpusGeneration uint64
	RequestID        string
}

// ScreeningTicket is a one-time allowed conclusion.
type ScreeningTicket struct {
	TicketID    string
	TenantID    string
	PrincipalID string
	Prefix      string
	Suffix      string
	Generation  uint64
	IssuedAt    time.Time
	ExpiresAt   time.Time
	Status      string
}

// ScreeningDecision is the committed conclusion for one ticket.
type ScreeningDecision struct {
	TicketID    string
	TenantID    string
	PrincipalID string
	Prefix      string
	Generation  uint64
	Allowed     bool
	MatchCount  int
	DecidedAt   time.Time
}

// ScreeningStats counts shards, tickets and verdicts.
type ScreeningStats struct {
	ShardCount     int
	TicketCount    int
	BlockedScreens int
	AllowedScreens int
}

type shardRecord struct {
	info    ShardInfo
	entries map[string]int
}

type ticketRecord struct {
	ticket     ScreeningTicket
	matchCount int
}

type requestKey struct {
	tenantID  string
	requestID string
}

// CredentialScreeningGate owns corpus shards and screening tickets.
type CredentialScreeningGate struct {
	cfg           ScreeningConfig
	now           time.Time
	mu            sync.Mutex
	shards        map[string]*shardRecord
	tickets       map[string]*ticketRecord
	requests      map[requestKey]string
	tenantPending map[string]int
	blocked       int
	allowed       int
}

// NewCredentialScreeningGate builds an empty screening gate.
func NewCredentialScreeningGate(cfg ScreeningConfig) *CredentialScreeningGate {
	return &CredentialScreeningGate{
		cfg:           cfg,
		now:           time.Now(),
		shards:        make(map[string]*shardRecord),
		tickets:       make(map[string]*ticketRecord),
		requests:      make(map[requestKey]string),
		tenantPending: make(map[string]int),
	}
}

// Config returns the configuration the gate was built with.
func (g *CredentialScreeningGate) Config() ScreeningConfig {
	return g.cfg
}

// SetNow moves the module clock used for ticket expiry.
func (g *CredentialScreeningGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (g *CredentialScreeningGate) expectedSuffixLength() int {
	return 64 - g.cfg.PrefixLength
}

func (g *CredentialScreeningGate) validateShard(shard CorpusShard) error {
	if len(shard.Prefix) != g.cfg.PrefixLength || !isLowerHex(shard.Prefix) || shard.Generation == 0 {
		return ErrShardInvalid
	}
	suffixLength := g.expectedSuffixLength()
	for suffix, count := range shard.Entries {
		if len(suffix) != suffixLength || count <= 0 {
			return ErrShardInvalid
		}
	}
	return nil
}

// LoadShard installs one prefix bucket at a strictly newer generation.
func (g *CredentialScreeningGate) LoadShard(shard CorpusShard) error {
	if err := g.validateShard(shard); err != nil {
		return err
	}

	entries := make(map[string]int, len(shard.Entries))
	for suffix, count := range shard.Entries {
		entries[suffix] = count
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if current, ok := g.shards[shard.Prefix]; ok {
		if shard.Generation <= current.info.Generation {
			return ErrShardStale
		}
	} else if len(g.shards) >= g.cfg.MaxShards {
		return ErrShardBudget
	}

	g.shards[shard.Prefix] = &shardRecord{
		info: ShardInfo{
			Prefix:     shard.Prefix,
			Generation: shard.Generation,
			EntryCount: len(entries),
			LoadedAt:   g.now,
		},
		entries: entries,
	}

	for _, ticket := range g.tickets {
		if ticket.ticket.Prefix == shard.Prefix &&
			(ticket.ticket.Status == TicketPending || ticket.ticket.Status == TicketStale) {
			ticket.ticket.Status = TicketStale
		}
	}
	return nil
}

// ShardStatus returns the cached summary for one prefix.
func (g *CredentialScreeningGate) ShardStatus(prefix string) (ShardInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	shard, ok := g.shards[prefix]
	if !ok {
		return ShardInfo{}, false
	}
	return shard.info, true
}

// ShardCount returns the number of cached prefix buckets.
func (g *CredentialScreeningGate) ShardCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.shards)
}

func newTicketID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return "ticket-" + hex.EncodeToString(buf)
}

// Screen screens one secret and issues a one-time ticket when allowed.
func (g *CredentialScreeningGate) Screen(req ScreeningRequest) (ScreeningTicket, error) {
	if blank(req.TenantID) || blank(req.PrincipalID) || blank(req.Secret) || blank(req.RequestID) || req.CorpusGeneration == 0 {
		return ScreeningTicket{}, ErrInvalidRequest
	}
	if g.cfg.PrefixLength < 0 || g.cfg.PrefixLength > 64 {
		return ScreeningTicket{}, ErrInvalidRequest
	}

	sum := sha256.Sum256([]byte(req.Secret))
	full := hex.EncodeToString(sum[:])
	prefix := full[:g.cfg.PrefixLength]
	suffix := full[g.cfg.PrefixLength:]
	key := requestKey{tenantID: req.TenantID, requestID: req.RequestID}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.requests[key]; exists {
		return ScreeningTicket{}, ErrRequestExists
	}

	shard, ok := g.shards[prefix]
	if !ok || shard.info.Generation < req.CorpusGeneration {
		return ScreeningTicket{}, ErrShardUnavailable
	}

	matchCount, hit := shard.entries[suffix]
	if !hit {
		matchCount = 0
	}
	if hit && matchCount >= g.cfg.MatchThreshold {
		g.blocked++
		return ScreeningTicket{}, ErrCredentialCompromised
	}

	if g.tenantPending[req.TenantID] >= g.cfg.MaxTicketsPerTenant {
		return ScreeningTicket{}, ErrTenantQuota
	}

	ticketID := newTicketID()
	ticket := ScreeningTicket{
		TicketID:    ticketID,
		TenantID:    req.TenantID,
		PrincipalID: req.PrincipalID,
		Prefix:      prefix,
		Suffix:      suffix,
		Generation:  shard.info.Generation,
		IssuedAt:    g.now,
		ExpiresAt:   g.now.Add(g.cfg.TicketTTL),
		Status:      TicketPending,
	}
	g.tickets[ticketID] = &ticketRecord{ticket: ticket, matchCount: matchCount}
	g.requests[key] = ticketID
	g.tenantPending[req.TenantID]++
	g.allowed++
	return ticket, nil
}

// Commit consumes one screening ticket.
func (g *CredentialScreeningGate) Commit(ticketID string) (ScreeningDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tickets[ticketID]
	if !ok {
		return ScreeningDecision{}, ErrTicketNotFound
	}
	ticket := &record.ticket

	if ticket.Status == TicketConsumed {
		return ScreeningDecision{}, ErrTicketConsumed
	}
	if !g.now.Before(ticket.ExpiresAt) || ticket.Status == TicketExpired {
		ticket.Status = TicketExpired
		return ScreeningDecision{}, ErrTicketExpired
	}

	shard, ok := g.shards[ticket.Prefix]
	if ticket.Status == TicketStale || !ok || shard.info.Generation != ticket.Generation {
		ticket.Status = TicketStale
		return ScreeningDecision{}, ErrTicketStale
	}

	ticket.Status = TicketConsumed
	if count := g.tenantPending[ticket.TenantID]; count > 0 {
		if count == 1 {
			delete(g.tenantPending, ticket.TenantID)
		} else {
			g.tenantPending[ticket.TenantID] = count - 1
		}
	}

	return ScreeningDecision{
		TicketID:    ticket.TicketID,
		TenantID:    ticket.TenantID,
		PrincipalID: ticket.PrincipalID,
		Prefix:      ticket.Prefix,
		Generation:  ticket.Generation,
		Allowed:     true,
		MatchCount:  record.matchCount,
		DecidedAt:   g.now,
	}, nil
}

// TenantTicketCount returns the outstanding tickets of one tenant.
func (g *CredentialScreeningGate) TenantTicketCount(tenantID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tenantPending[tenantID]
}

// SweepExpired removes expired outstanding tickets.
func (g *CredentialScreeningGate) SweepExpired() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	removed := 0
	for ticketID, record := range g.tickets {
		if record.ticket.Status == TicketConsumed {
			continue
		}
		if g.now.Before(record.ticket.ExpiresAt) {
			continue
		}
		delete(g.tickets, ticketID)
		if count := g.tenantPending[record.ticket.TenantID]; count > 0 {
			if count == 1 {
				delete(g.tenantPending, record.ticket.TenantID)
			} else {
				g.tenantPending[record.ticket.TenantID] = count - 1
			}
		}
		removed++
	}
	return removed
}

// Stats returns shard, ticket and verdict counters.
func (g *CredentialScreeningGate) Stats() ScreeningStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return ScreeningStats{
		ShardCount:     len(g.shards),
		TicketCount:    len(g.tickets),
		BlockedScreens: g.blocked,
		AllowedScreens: g.allowed,
	}
}

type snapshotShard struct {
	Generation uint64         `json:"generation"`
	LoadedAt   time.Time      `json:"loaded_at"`
	Entries    map[string]int `json:"entries"`
}

type snapshotTicket struct {
	TicketID    string    `json:"ticket_id"`
	TenantID    string    `json:"tenant_id"`
	PrincipalID string    `json:"principal_id"`
	Prefix      string    `json:"prefix"`
	Suffix      string    `json:"suffix"`
	Generation  uint64    `json:"generation"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Status      string    `json:"status"`
	MatchCount  int       `json:"match_count"`
}

type snapshotRequest struct {
	TenantID  string `json:"tenant_id"`
	RequestID string `json:"request_id"`
}

type snapshotData struct {
	Kind         string                    `json:"kind"`
	Version      int                       `json:"version"`
	Now          time.Time                 `json:"now"`
	Shards       map[string]snapshotShard  `json:"shards"`
	Tickets      map[string]snapshotTicket `json:"tickets"`
	Requests     []snapshotRequest         `json:"requests"`
	TenantCounts map[string]int            `json:"tenant_counts"`
	Stats        ScreeningStats            `json:"stats"`
}

// Snapshot exports shards, tickets and tenant counters.
func (g *CredentialScreeningGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotData{
		Kind:         snapshotKind,
		Version:      snapshotVersion,
		Now:          g.now,
		Shards:       make(map[string]snapshotShard, len(g.shards)),
		Tickets:      make(map[string]snapshotTicket, len(g.tickets)),
		TenantCounts: make(map[string]int, len(g.tenantPending)),
		Stats: ScreeningStats{
			ShardCount:     len(g.shards),
			TicketCount:    len(g.tickets),
			BlockedScreens: g.blocked,
			AllowedScreens: g.allowed,
		},
	}
	for prefix, shard := range g.shards {
		entries := make(map[string]int, len(shard.entries))
		for suffix, count := range shard.entries {
			entries[suffix] = count
		}
		snap.Shards[prefix] = snapshotShard{
			Generation: shard.info.Generation,
			LoadedAt:   shard.info.LoadedAt,
			Entries:    entries,
		}
	}
	for ticketID, record := range g.tickets {
		ticket := record.ticket
		snap.Tickets[ticketID] = snapshotTicket{
			TicketID:    ticket.TicketID,
			TenantID:    ticket.TenantID,
			PrincipalID: ticket.PrincipalID,
			Prefix:      ticket.Prefix,
			Suffix:      ticket.Suffix,
			Generation:  ticket.Generation,
			IssuedAt:    ticket.IssuedAt,
			ExpiresAt:   ticket.ExpiresAt,
			Status:      ticket.Status,
			MatchCount:  record.matchCount,
		}
	}
	snap.Requests = make([]snapshotRequest, 0, len(g.requests))
	for key := range g.requests {
		snap.Requests = append(snap.Requests, snapshotRequest{
			TenantID:  key.tenantID,
			RequestID: key.requestID,
		})
	}
	sort.Slice(snap.Requests, func(i, j int) bool {
		if snap.Requests[i].TenantID != snap.Requests[j].TenantID {
			return snap.Requests[i].TenantID < snap.Requests[j].TenantID
		}
		return snap.Requests[i].RequestID < snap.Requests[j].RequestID
	})
	for tenantID, count := range g.tenantPending {
		if count > 0 {
			snap.TenantCounts[tenantID] = count
		}
	}
	return json.Marshal(snap)
}

func (g *CredentialScreeningGate) validTicketStatus(status string) bool {
	switch status {
	case TicketPending, TicketConsumed, TicketExpired, TicketStale:
		return true
	default:
		return false
	}
}

// Restore replaces the whole gate state from a snapshot.
func (g *CredentialScreeningGate) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Kind != snapshotKind || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.Shards == nil || snap.Tickets == nil || snap.Requests == nil || snap.TenantCounts == nil {
		return ErrBadSnapshot
	}

	suffixLength := g.expectedSuffixLength()
	shards := make(map[string]*shardRecord, len(snap.Shards))
	for prefix, shard := range snap.Shards {
		if len(prefix) != g.cfg.PrefixLength || !isLowerHex(prefix) || shard.Generation == 0 {
			return ErrBadSnapshot
		}
		for suffix, count := range shard.Entries {
			if len(suffix) != suffixLength || count <= 0 {
				return ErrBadSnapshot
			}
		}
		entries := make(map[string]int, len(shard.Entries))
		for suffix, count := range shard.Entries {
			entries[suffix] = count
		}
		shards[prefix] = &shardRecord{
			info: ShardInfo{
				Prefix:     prefix,
				Generation: shard.Generation,
				EntryCount: len(entries),
				LoadedAt:   shard.LoadedAt,
			},
			entries: entries,
		}
	}

	tickets := make(map[string]*ticketRecord, len(snap.Tickets))
	computedCounts := make(map[string]int)
	for ticketID, ticket := range snap.Tickets {
		if ticket.TicketID != ticketID || blank(ticketID) || blank(ticket.TenantID) ||
			blank(ticket.PrincipalID) || ticket.Generation == 0 || !g.validTicketStatus(ticket.Status) ||
			ticket.MatchCount < 0 {
			return ErrBadSnapshot
		}
		if len(ticket.Prefix) != g.cfg.PrefixLength || !isLowerHex(ticket.Prefix) ||
			len(ticket.Suffix) != suffixLength {
			return ErrBadSnapshot
		}
		tickets[ticketID] = &ticketRecord{
			ticket: ScreeningTicket{
				TicketID:    ticket.TicketID,
				TenantID:    ticket.TenantID,
				PrincipalID: ticket.PrincipalID,
				Prefix:      ticket.Prefix,
				Suffix:      ticket.Suffix,
				Generation:  ticket.Generation,
				IssuedAt:    ticket.IssuedAt,
				ExpiresAt:   ticket.ExpiresAt,
				Status:      ticket.Status,
			},
			matchCount: ticket.MatchCount,
		}
		if ticket.Status != TicketConsumed {
			computedCounts[ticket.TenantID]++
		}
	}

	for tenantID, count := range snap.TenantCounts {
		if count < 0 || computedCounts[tenantID] != count {
			return ErrBadSnapshot
		}
	}
	for tenantID, count := range computedCounts {
		if snap.TenantCounts[tenantID] != count {
			return ErrBadSnapshot
		}
	}

	requests := make(map[requestKey]string, len(snap.Requests))
	for _, request := range snap.Requests {
		if blank(request.TenantID) || blank(request.RequestID) {
			return ErrBadSnapshot
		}
		key := requestKey{tenantID: request.TenantID, requestID: request.RequestID}
		if _, exists := requests[key]; exists {
			return ErrBadSnapshot
		}
		requests[key] = ""
	}

	if snap.Stats.ShardCount < 0 || snap.Stats.TicketCount < 0 ||
		snap.Stats.BlockedScreens < 0 || snap.Stats.AllowedScreens < 0 {
		return ErrBadSnapshot
	}
	if snap.Stats.ShardCount != len(shards) || snap.Stats.TicketCount != len(tickets) {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = snap.Now
	g.shards = shards
	g.tickets = tickets
	g.requests = requests
	g.tenantPending = make(map[string]int, len(snap.TenantCounts))
	for tenantID, count := range snap.TenantCounts {
		g.tenantPending[tenantID] = count
	}
	g.blocked = snap.Stats.BlockedScreens
	g.allowed = snap.Stats.AllowedScreens
	return nil
}
