package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors reported by the gathering node board.
var (
	ErrInvalidNode    = errors.New("invalid gathering node definition")
	ErrInvalidPlayer  = errors.New("invalid gathering player")
	ErrNodeExists     = errors.New("gathering node already registered")
	ErrNodeLimit      = errors.New("gathering node limit reached")
	ErrUnknownNode    = errors.New("gathering node not found")
	ErrNodeBusy       = errors.New("gathering node is not ready")
	ErrNotClaimant    = errors.New("player is not the node claimant")
	ErrNodeNotClaimed = errors.New("gathering node is not claimed")
	ErrClaimLimit     = errors.New("pending claim limit reached")
	ErrYieldBudget    = errors.New("player yield budget exceeded")
	ErrTickRegression = errors.New("tick regression")
	ErrBadSnapshot    = errors.New("malformed gathering node snapshot")
)

// Node status values.
const (
	NodeReady      = "ready"
	NodeClaimed    = "claimed"
	NodeDepleted   = "depleted"
	NodeRespawning = "respawning"
)

// Event kind values.
const (
	EventClaimed      = "claimed"
	EventReleased     = "released"
	EventHarvested    = "harvested"
	EventClaimExpired = "claim_expired"
	EventRespawned    = "respawned"
)

// BoardConfig carries the hard limits of the node board.
type BoardConfig struct {
	MaxNodes           int
	MaxClaimsPerPlayer int
	YieldBudget        int
	EventLogLimit      int
}

// NodeDef describes one gathering node.
type NodeDef struct {
	NodeID       string
	Yield        int
	ClaimTicks   uint64
	RespawnTicks uint64
}

// NodeState is the read-only state of one gathering node.
type NodeState struct {
	NodeID         string
	Status         string
	Claimant       string
	ClaimedAt      uint64
	ClaimExpiresAt uint64
	DepletedAt     uint64
	ReadyAt        uint64
}

// Claim is the result of one successful node claim.
type Claim struct {
	NodeID    string
	PlayerID  string
	ClaimedAt uint64
	ExpiresAt uint64
}

// HarvestResult reports one successful harvest.
type HarvestResult struct {
	NodeID         string
	PlayerID       string
	Yield          int
	YieldUsed      int
	YieldRemaining int
	ReadyAt        uint64
}

// NodeEvent is emitted when a claim, harvest, expiry or respawn happens.
type NodeEvent struct {
	Tick     uint64
	NodeID   string
	Kind     string
	PlayerID string
}

// GatheringNodeBoard owns node occupancy and per-player yield budgets.
type GatheringNodeBoard struct {
	cfg    BoardConfig
	mu     sync.Mutex
	tick   uint64
	nodes  map[string]*node
	yields map[string]int
	events []NodeEvent
}

// node is the mutable internal state of one gathering node.
type node struct {
	def            NodeDef
	status         string
	claimant       string
	claimedAt      uint64
	claimExpiresAt uint64
	depletedAt     uint64
	readyAt        uint64
}

func (n *node) snapshotState() NodeState {
	return NodeState{
		NodeID:         n.def.NodeID,
		Status:         n.status,
		Claimant:       n.claimant,
		ClaimedAt:      n.claimedAt,
		ClaimExpiresAt: n.claimExpiresAt,
		DepletedAt:     n.depletedAt,
		ReadyAt:        n.readyAt,
	}
}

func (n *node) clearClaim() {
	n.claimant = ""
	n.claimedAt = 0
	n.claimExpiresAt = 0
}

// nodeSnapshot pairs a node definition with its runtime state on disk.
type nodeSnapshot struct {
	Def   NodeDef   `json:"def"`
	State NodeState `json:"state"`
}

// boardSnapshot is the full serializable board state.
type boardSnapshot struct {
	Tick   uint64         `json:"tick"`
	Nodes  []nodeSnapshot `json:"nodes"`
	Yields map[string]int `json:"yields"`
	Events []NodeEvent    `json:"events"`
}

// NewGatheringNodeBoard builds an empty board with the given limits.
func NewGatheringNodeBoard(cfg BoardConfig) *GatheringNodeBoard {
	return &GatheringNodeBoard{
		cfg:    cfg,
		nodes:  make(map[string]*node),
		yields: make(map[string]int),
	}
}

// Config returns the limits the board was built with.
func (b *GatheringNodeBoard) Config() BoardConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// RegisterNode adds one gathering node definition.
func (b *GatheringNodeBoard) RegisterNode(def NodeDef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if def.NodeID == "" || def.Yield <= 0 || def.ClaimTicks == 0 || def.RespawnTicks == 0 {
		return ErrInvalidNode
	}
	if _, exists := b.nodes[def.NodeID]; exists {
		return ErrNodeExists
	}
	if len(b.nodes) >= b.cfg.MaxNodes {
		return ErrNodeLimit
	}
	b.nodes[def.NodeID] = &node{def: def, status: NodeReady}
	return nil
}

// Tick returns the current logical tick.
func (b *GatheringNodeBoard) Tick() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tick
}

// AdvanceTo moves the logical clock one tick at a time and settles expiries
// and respawns. Claim expiries are settled before respawns on every tick, and
// nodes are always visited in ascending node identifier order.
func (b *GatheringNodeBoard) AdvanceTo(tick uint64) ([]NodeEvent, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if tick < b.tick {
		return nil, ErrTickRegression
	}
	if tick == b.tick {
		return nil, nil
	}

	ids := make([]string, 0, len(b.nodes))
	for id := range b.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	emitted := make([]NodeEvent, 0)
	for next := b.tick + 1; next <= tick; next++ {
		for _, id := range ids {
			target := b.nodes[id]
			if target.status == NodeClaimed && target.claimExpiresAt == next {
				player := target.claimant
				target.status = NodeReady
				target.clearClaim()
				ev := NodeEvent{Tick: next, NodeID: id, Kind: EventClaimExpired, PlayerID: player}
				b.appendEvent(ev)
				emitted = append(emitted, ev)
			}
		}
		for _, id := range ids {
			target := b.nodes[id]
			if target.status == NodeDepleted && target.readyAt == next {
				target.status = NodeReady
				target.depletedAt = 0
				target.readyAt = 0
				ev := NodeEvent{Tick: next, NodeID: id, Kind: EventRespawned}
				b.appendEvent(ev)
				emitted = append(emitted, ev)
			}
		}
		b.tick = next
	}
	return emitted, nil
}

// Claim marks one ready node as occupied by a player.
func (b *GatheringNodeBoard) Claim(nodeID, playerID string) (Claim, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if playerID == "" {
		return Claim{}, ErrInvalidPlayer
	}
	target, ok := b.nodes[nodeID]
	if !ok {
		return Claim{}, ErrUnknownNode
	}
	if target.status != NodeReady {
		return Claim{}, ErrNodeBusy
	}
	if b.pendingClaimsLocked(playerID) >= b.cfg.MaxClaimsPerPlayer {
		return Claim{}, ErrClaimLimit
	}
	target.status = NodeClaimed
	target.claimant = playerID
	target.claimedAt = b.tick
	target.claimExpiresAt = b.tick + target.def.ClaimTicks
	b.appendEvent(NodeEvent{Tick: b.tick, NodeID: nodeID, Kind: EventClaimed, PlayerID: playerID})
	return Claim{
		NodeID:    nodeID,
		PlayerID:  playerID,
		ClaimedAt: target.claimedAt,
		ExpiresAt: target.claimExpiresAt,
	}, nil
}

// Release returns one claimed node to the ready state.
func (b *GatheringNodeBoard) Release(nodeID, playerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	target, ok := b.nodes[nodeID]
	if !ok {
		return ErrUnknownNode
	}
	if target.status != NodeClaimed {
		return ErrNodeNotClaimed
	}
	if target.claimant != playerID {
		return ErrNotClaimant
	}
	target.status = NodeReady
	target.clearClaim()
	b.appendEvent(NodeEvent{Tick: b.tick, NodeID: nodeID, Kind: EventReleased, PlayerID: playerID})
	return nil
}

// Harvest depletes one claimed node and credits the player yield budget. The
// respawn frame is anchored on the actual harvest tick, never the claim tick.
func (b *GatheringNodeBoard) Harvest(nodeID, playerID string) (HarvestResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	target, ok := b.nodes[nodeID]
	if !ok {
		return HarvestResult{}, ErrUnknownNode
	}
	if target.status != NodeClaimed {
		return HarvestResult{}, ErrNodeNotClaimed
	}
	if target.claimant != playerID {
		return HarvestResult{}, ErrNotClaimant
	}
	used := b.yields[playerID]
	if b.cfg.YieldBudget-used < target.def.Yield {
		return HarvestResult{}, ErrYieldBudget
	}
	used += target.def.Yield
	b.yields[playerID] = used

	target.status = NodeDepleted
	target.clearClaim()
	target.depletedAt = b.tick
	target.readyAt = b.tick + target.def.RespawnTicks
	b.appendEvent(NodeEvent{Tick: b.tick, NodeID: nodeID, Kind: EventHarvested, PlayerID: playerID})
	return HarvestResult{
		NodeID:         nodeID,
		PlayerID:       playerID,
		Yield:          target.def.Yield,
		YieldUsed:      used,
		YieldRemaining: b.cfg.YieldBudget - used,
		ReadyAt:        target.readyAt,
	}, nil
}

// Node returns a copy of the state of one node.
func (b *GatheringNodeBoard) Node(nodeID string) (NodeState, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	target, ok := b.nodes[nodeID]
	if !ok {
		return NodeState{}, false
	}
	return target.snapshotState(), true
}

// PendingClaims returns the number of nodes currently claimed by one player.
func (b *GatheringNodeBoard) PendingClaims(playerID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingClaimsLocked(playerID)
}

func (b *GatheringNodeBoard) pendingClaimsLocked(playerID string) int {
	count := 0
	for _, target := range b.nodes {
		if target.status == NodeClaimed && target.claimant == playerID {
			count++
		}
	}
	return count
}

// PlayerYield returns the used and remaining yield budget of one player.
func (b *GatheringNodeBoard) PlayerYield(playerID string) (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	used := b.yields[playerID]
	return used, b.cfg.YieldBudget - used
}

// ResetBudget clears the used yield of one player without touching claims.
func (b *GatheringNodeBoard) ResetBudget(playerID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if playerID == "" {
		return ErrInvalidPlayer
	}
	delete(b.yields, playerID)
	return nil
}

// Events returns a copy of the retained board events.
func (b *GatheringNodeBoard) Events() []NodeEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]NodeEvent(nil), b.events...)
}

// ClearEvents drops every retained board event.
func (b *GatheringNodeBoard) ClearEvents() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = nil
}

// NodeCount returns the number of registered nodes.
func (b *GatheringNodeBoard) NodeCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.nodes)
}

// appendEvent retains an event, dropping the oldest entry once the log limit
// is reached. Callers must hold b.mu.
func (b *GatheringNodeBoard) appendEvent(ev NodeEvent) {
	if b.cfg.EventLogLimit <= 0 {
		return
	}
	b.events = append(b.events, ev)
	if overflow := len(b.events) - b.cfg.EventLogLimit; overflow > 0 {
		b.events = append([]NodeEvent(nil), b.events[overflow:]...)
	}
}

// Snapshot exports the tick, node states, budgets and retained events using
// absolute frame numbers so restore keeps expiry and respawn frames intact.
func (b *GatheringNodeBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ids := make([]string, 0, len(b.nodes))
	for id := range b.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snap := boardSnapshot{
		Tick:   b.tick,
		Nodes:  make([]nodeSnapshot, 0, len(b.nodes)),
		Yields: make(map[string]int, len(b.yields)),
		Events: append([]NodeEvent(nil), b.events...),
	}
	for _, id := range ids {
		target := b.nodes[id]
		snap.Nodes = append(snap.Nodes, nodeSnapshot{Def: target.def, State: target.snapshotState()})
	}
	for player, used := range b.yields {
		snap.Yields[player] = used
	}
	return json.Marshal(snap)
}

// Restore replaces the whole board state from a snapshot. A malformed payload
// returns ErrBadSnapshot and leaves the existing board untouched.
func (b *GatheringNodeBoard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap boardSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	nodes := make(map[string]*node, len(snap.Nodes))
	for _, entry := range snap.Nodes {
		n := &node{def: entry.Def}
		n.status = entry.State.Status
		n.claimant = entry.State.Claimant
		n.claimedAt = entry.State.ClaimedAt
		n.claimExpiresAt = entry.State.ClaimExpiresAt
		n.depletedAt = entry.State.DepletedAt
		n.readyAt = entry.State.ReadyAt
		nodes[entry.Def.NodeID] = n
	}
	yields := make(map[string]int, len(snap.Yields))
	for player, used := range snap.Yields {
		yields[player] = used
	}
	var events []NodeEvent
	if len(snap.Events) > 0 {
		events = append([]NodeEvent(nil), snap.Events...)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.tick = snap.Tick
	b.nodes = nodes
	b.yields = yields
	b.events = events
	return nil
}
