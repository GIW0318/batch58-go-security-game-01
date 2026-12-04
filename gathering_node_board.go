package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg BoardConfig
	mu  sync.Mutex
}

// NewGatheringNodeBoard builds an empty board with the given limits.
func NewGatheringNodeBoard(cfg BoardConfig) *GatheringNodeBoard {
	return &GatheringNodeBoard{cfg: cfg}
}

// Config returns the limits the board was built with.
func (b *GatheringNodeBoard) Config() BoardConfig {
	return b.cfg
}

// RegisterNode adds one gathering node definition.
func (b *GatheringNodeBoard) RegisterNode(def NodeDef) error {
	return errNotImplemented
}

// Tick returns the current logical tick.
func (b *GatheringNodeBoard) Tick() uint64 {
	return 0
}

// AdvanceTo moves the logical clock and settles expiries and respawns.
func (b *GatheringNodeBoard) AdvanceTo(tick uint64) ([]NodeEvent, error) {
	return nil, errNotImplemented
}

// Claim marks one ready node as occupied by a player.
func (b *GatheringNodeBoard) Claim(nodeID, playerID string) (Claim, error) {
	return Claim{}, errNotImplemented
}

// Release returns one claimed node to the ready state.
func (b *GatheringNodeBoard) Release(nodeID, playerID string) error {
	return errNotImplemented
}

// Harvest depletes one claimed node and credits the player yield budget.
func (b *GatheringNodeBoard) Harvest(nodeID, playerID string) (HarvestResult, error) {
	return HarvestResult{}, errNotImplemented
}

// Node returns the state of one node.
func (b *GatheringNodeBoard) Node(nodeID string) (NodeState, bool) {
	return NodeState{}, false
}

// PendingClaims returns the number of claimed nodes of one player.
func (b *GatheringNodeBoard) PendingClaims(playerID string) int {
	return 0
}

// PlayerYield returns the used and remaining yield budget of one player.
func (b *GatheringNodeBoard) PlayerYield(playerID string) (int, int) {
	return 0, 0
}

// ResetBudget clears the used yield of one player.
func (b *GatheringNodeBoard) ResetBudget(playerID string) error {
	return errNotImplemented
}

// Events returns a copy of the retained board events.
func (b *GatheringNodeBoard) Events() []NodeEvent {
	return nil
}

// ClearEvents drops every retained board event.
func (b *GatheringNodeBoard) ClearEvents() {
}

// NodeCount returns the number of registered nodes.
func (b *GatheringNodeBoard) NodeCount() int {
	return 0
}

// Snapshot exports the tick, node states, budgets and retained events.
func (b *GatheringNodeBoard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole board state from a snapshot.
func (b *GatheringNodeBoard) Restore(data []byte) error {
	return errNotImplemented
}
