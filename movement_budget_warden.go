package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"sync"
)

const snapshotVersion = 1

// Sentinel errors reported by the movement warden.
var (
	ErrInvalidConfig    = errors.New("invalid warden config")
	ErrInvalidPlayer    = errors.New("invalid player id")
	ErrPlayerExists     = errors.New("player already joined")
	ErrPlayerLimit      = errors.New("player limit reached")
	ErrUnknownPlayer    = errors.New("unknown player")
	ErrTickOrder        = errors.New("tick order violation")
	ErrStaleTick        = errors.New("stale move tick")
	ErrTickGap          = errors.New("move tick gap too large")
	ErrInvalidMove      = errors.New("invalid move payload")
	ErrOverBudget       = errors.New("movement budget exceeded")
	ErrTeleportRequired = errors.New("teleport grant required")
	ErrTeleportExpired  = errors.New("teleport grant expired")
	ErrTeleportTarget   = errors.New("teleport target mismatch")
	ErrBadSnapshot      = errors.New("malformed warden snapshot")
)

// Config carries the hard limits of one authoritative warden.
type Config struct {
	MaxPlayers          int
	UnitsPerTick        float64
	BurstTicks          int
	MaxTickGap          uint64
	TeleportWindowTicks uint64
}

// MoveInput is one position update reported by a client.
type MoveInput struct {
	PlayerID        string
	Tick            uint64
	X               float64
	Y               float64
	Teleport        bool
	TeleportGrantID string
}

// MoveResult is the verdict of one position update.
type MoveResult struct {
	Accepted        bool
	X               float64
	Y               float64
	Tick            uint64
	RemainingBudget float64
	CorrectionX     float64
	CorrectionY     float64
	TeleportUsed    bool
}

// Position is the authoritative state of one player.
type Position struct {
	PlayerID        string
	X               float64
	Y               float64
	Tick            uint64
	RemainingBudget float64
}

// TeleportGrant is one server-issued jump permission.
type TeleportGrant struct {
	ID          string
	PlayerID    string
	TargetX     float64
	TargetY     float64
	ExpiresTick uint64
}

// WardenStats summarizes accepted and rejected traffic.
type WardenStats struct {
	Players     int
	Accepted    int
	Rejected    int
	Teleports   int
	CurrentTick uint64
}

type playerState struct {
	authority     Position
	correction    Position
	hasCorrection bool
}

type positionSnapshot struct {
	PlayerID        string  `json:"player_id"`
	X               float64 `json:"x"`
	Y               float64 `json:"y"`
	Tick            uint64  `json:"tick"`
	RemainingBudget float64 `json:"remaining_budget"`
}

type playerSnapshot struct {
	Authority  positionSnapshot  `json:"authority"`
	Correction *positionSnapshot `json:"correction,omitempty"`
}

type grantSnapshot struct {
	ID          string  `json:"id"`
	PlayerID    string  `json:"player_id"`
	TargetX     float64 `json:"target_x"`
	TargetY     float64 `json:"target_y"`
	ExpiresTick uint64  `json:"expires_tick"`
}

type statsSnapshot struct {
	Accepted  int `json:"accepted"`
	Rejected  int `json:"rejected"`
	Teleports int `json:"teleports"`
}

type snapshotEnvelope struct {
	Version     int              `json:"version"`
	Config      Config           `json:"config"`
	CurrentTick uint64           `json:"current_tick"`
	NextGrantID uint64           `json:"next_grant_id"`
	Players     []playerSnapshot `json:"players"`
	Grants      []grantSnapshot  `json:"grants"`
	Stats       statsSnapshot    `json:"stats"`
}

// MovementBudgetWarden is the authoritative movement arbiter.
type MovementBudgetWarden struct {
	mu          sync.Mutex
	cfg         Config
	currentTick uint64
	nextGrantID uint64
	players     map[string]*playerState
	grants      map[string]TeleportGrant
	accepted    int
	rejected    int
	teleports   int
}

// NewMovementBudgetWarden creates an empty warden.
func NewMovementBudgetWarden(cfg Config) *MovementBudgetWarden {
	return &MovementBudgetWarden{
		cfg:     cfg,
		players: make(map[string]*playerState),
		grants:  make(map[string]TeleportGrant),
	}
}

// Config returns the configured limits.
func (w *MovementBudgetWarden) Config() Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// SetTick advances the logical tick.
func (w *MovementBudgetWarden) SetTick(tick uint64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateConfig(w.cfg); err != nil {
		return err
	}
	if tick < w.currentTick {
		return ErrTickOrder
	}
	w.currentTick = tick
	return nil
}

// CurrentTick returns the logical tick.
func (w *MovementBudgetWarden) CurrentTick() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.currentTick
}

// JoinPlayer registers a player at an authoritative position.
func (w *MovementBudgetWarden) JoinPlayer(playerID string, x, y float64, tick uint64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateConfig(w.cfg); err != nil {
		return err
	}
	if playerID == "" {
		return ErrInvalidPlayer
	}
	if !finiteCoordinate(x) || !finiteCoordinate(y) {
		return ErrInvalidMove
	}
	if _, exists := w.players[playerID]; exists {
		return ErrPlayerExists
	}
	if len(w.players) >= w.cfg.MaxPlayers {
		return ErrPlayerLimit
	}

	authority := Position{
		PlayerID:        playerID,
		X:               x,
		Y:               y,
		Tick:            tick,
		RemainingBudget: 0,
	}
	w.players[playerID] = &playerState{
		authority:     authority,
		correction:    authority,
		hasCorrection: true,
	}
	return nil
}

// LeavePlayer removes a player and any outstanding grant.
func (w *MovementBudgetWarden) LeavePlayer(playerID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateConfig(w.cfg); err != nil {
		return err
	}
	if _, exists := w.players[playerID]; !exists {
		return ErrUnknownPlayer
	}

	delete(w.players, playerID)
	for grantID, grant := range w.grants {
		if grant.PlayerID == playerID {
			delete(w.grants, grantID)
		}
	}
	return nil
}

// GrantTeleport issues a one-shot teleport permission.
func (w *MovementBudgetWarden) GrantTeleport(playerID string, x, y float64) (TeleportGrant, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateConfig(w.cfg); err != nil {
		return TeleportGrant{}, err
	}
	if !finiteCoordinate(x) || !finiteCoordinate(y) {
		return TeleportGrant{}, ErrInvalidMove
	}
	player, exists := w.players[playerID]
	if !exists || player == nil {
		return TeleportGrant{}, ErrUnknownPlayer
	}

	var grant TeleportGrant
	for {
		w.nextGrantID++
		grantID := "teleport-grant-" + strconv.FormatUint(w.nextGrantID, 10)
		if _, exists := w.grants[grantID]; exists {
			continue
		}
		grant = TeleportGrant{
			ID:          grantID,
			PlayerID:    playerID,
			TargetX:     x,
			TargetY:     y,
			ExpiresTick: addTicks(w.currentTick, w.cfg.TeleportWindowTicks),
		}
		break
	}
	w.grants[grant.ID] = grant
	return grant, nil
}

// SubmitMove validates one reported position update.
func (w *MovementBudgetWarden) SubmitMove(in MoveInput) (result MoveResult, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err = validateConfig(w.cfg); err != nil {
		return MoveResult{}, err
	}
	defer func() {
		if err != nil {
			w.rejected++
		}
	}()

	player, exists := w.players[in.PlayerID]
	if !exists || player == nil {
		return MoveResult{}, ErrUnknownPlayer
	}
	if !finiteCoordinate(in.X) || !finiteCoordinate(in.Y) {
		return MoveResult{}, ErrInvalidMove
	}
	if in.Tick <= player.authority.Tick {
		return MoveResult{}, ErrStaleTick
	}

	gap := in.Tick - player.authority.Tick
	if gap > w.cfg.MaxTickGap {
		return MoveResult{}, ErrTickGap
	}

	if in.Teleport {
		return w.submitTeleportLocked(player, in)
	}
	return w.submitNormalLocked(player, in, gap)
}

// Position returns the authoritative position of a player.
func (w *MovementBudgetWarden) Position(playerID string) (Position, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	player, exists := w.players[playerID]
	if !exists || player == nil {
		return Position{}, false
	}
	return player.authority, true
}

// CorrectPoint returns the latest authoritative or budget-corrected point.
func (w *MovementBudgetWarden) CorrectPoint(playerID string) (Position, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	player, exists := w.players[playerID]
	if !exists || player == nil || !player.hasCorrection {
		return Position{}, false
	}
	return player.correction, true
}

// Stats returns counters for the current session.
func (w *MovementBudgetWarden) Stats() WardenStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	return WardenStats{
		Players:     len(w.players),
		Accepted:    w.accepted,
		Rejected:    w.rejected,
		Teleports:   w.teleports,
		CurrentTick: w.currentTick,
	}
}

// Snapshot serializes the whole warden state.
func (w *MovementBudgetWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := validateConfig(w.cfg); err != nil {
		return nil, err
	}

	playerIDs := make([]string, 0, len(w.players))
	for playerID := range w.players {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)

	envelope := snapshotEnvelope{
		Version:     snapshotVersion,
		Config:      w.cfg,
		CurrentTick: w.currentTick,
		NextGrantID: w.nextGrantID,
		Players:     make([]playerSnapshot, 0, len(playerIDs)),
		Grants:      make([]grantSnapshot, 0, len(w.grants)),
		Stats: statsSnapshot{
			Accepted:  w.accepted,
			Rejected:  w.rejected,
			Teleports: w.teleports,
		},
	}

	for _, playerID := range playerIDs {
		player := w.players[playerID]
		item := playerSnapshot{Authority: toPositionSnapshot(player.authority)}
		if player.hasCorrection {
			correction := toPositionSnapshot(player.correction)
			item.Correction = &correction
		}
		envelope.Players = append(envelope.Players, item)
	}

	grantIDs := make([]string, 0, len(w.grants))
	for grantID := range w.grants {
		grantIDs = append(grantIDs, grantID)
	}
	sort.Strings(grantIDs)
	for _, grantID := range grantIDs {
		grant := w.grants[grantID]
		envelope.Grants = append(envelope.Grants, grantSnapshot{
			ID:          grant.ID,
			PlayerID:    grant.PlayerID,
			TargetX:     grant.TargetX,
			TargetY:     grant.TargetY,
			ExpiresTick: grant.ExpiresTick,
		})
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole warden state from a snapshot.
func (w *MovementBudgetWarden) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || !validSnapshotEnvelope(envelope) {
		return ErrBadSnapshot
	}

	players := make(map[string]*playerState, len(envelope.Players))
	for _, item := range envelope.Players {
		authority := fromPositionSnapshot(item.Authority)
		if authority.PlayerID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := players[authority.PlayerID]; duplicate {
			return ErrBadSnapshot
		}
		if authority.RemainingBudget < 0 || !finiteCoordinate(authority.X) || !finiteCoordinate(authority.Y) {
			return ErrBadSnapshot
		}
		if authority.RemainingBudget > budgetCap(envelope.Config) {
			return ErrBadSnapshot
		}

		record := &playerState{authority: authority}
		if item.Correction != nil {
			correction := fromPositionSnapshot(*item.Correction)
			if correction.PlayerID != authority.PlayerID ||
				!finiteCoordinate(correction.X) || !finiteCoordinate(correction.Y) ||
				correction.RemainingBudget < 0 {
				return ErrBadSnapshot
			}
			record.correction = correction
			record.hasCorrection = true
		} else {
			record.correction = authority
			record.hasCorrection = true
		}
		players[authority.PlayerID] = record
	}

	grants := make(map[string]TeleportGrant, len(envelope.Grants))
	for _, item := range envelope.Grants {
		if item.ID == "" || item.PlayerID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := grants[item.ID]; duplicate {
			return ErrBadSnapshot
		}
		player, exists := players[item.PlayerID]
		if !exists || player == nil {
			return ErrBadSnapshot
		}
		if !finiteCoordinate(item.TargetX) || !finiteCoordinate(item.TargetY) {
			return ErrBadSnapshot
		}
		grants[item.ID] = TeleportGrant{
			ID:          item.ID,
			PlayerID:    item.PlayerID,
			TargetX:     item.TargetX,
			TargetY:     item.TargetY,
			ExpiresTick: item.ExpiresTick,
		}
	}

	if envelope.Stats.Accepted < 0 || envelope.Stats.Rejected < 0 || envelope.Stats.Teleports < 0 {
		return ErrBadSnapshot
	}
	if len(players) > envelope.Config.MaxPlayers {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	w.cfg = envelope.Config
	w.currentTick = envelope.CurrentTick
	w.nextGrantID = envelope.NextGrantID
	w.players = players
	w.grants = grants
	w.accepted = envelope.Stats.Accepted
	w.rejected = envelope.Stats.Rejected
	w.teleports = envelope.Stats.Teleports
	w.mu.Unlock()
	return nil
}

func (w *MovementBudgetWarden) submitTeleportLocked(player *playerState, in MoveInput) (MoveResult, error) {
	if in.TeleportGrantID == "" {
		return MoveResult{}, ErrTeleportRequired
	}

	grant, exists := w.grants[in.TeleportGrantID]
	if !exists || grant.PlayerID != player.authority.PlayerID {
		return MoveResult{}, ErrTeleportRequired
	}
	if w.currentTick >= grant.ExpiresTick {
		return MoveResult{}, ErrTeleportExpired
	}
	if in.X != grant.TargetX || in.Y != grant.TargetY {
		return MoveResult{}, ErrTeleportTarget
	}

	delete(w.grants, grant.ID)
	player.authority = Position{
		PlayerID:        player.authority.PlayerID,
		X:               grant.TargetX,
		Y:               grant.TargetY,
		Tick:            in.Tick,
		RemainingBudget: 0,
	}
	player.correction = player.authority
	player.hasCorrection = true

	w.accepted++
	w.teleports++
	return MoveResult{
		Accepted:        true,
		X:               player.authority.X,
		Y:               player.authority.Y,
		Tick:            player.authority.Tick,
		RemainingBudget: 0,
		TeleportUsed:    true,
	}, nil
}

func (w *MovementBudgetWarden) submitNormalLocked(player *playerState, in MoveInput, gap uint64) (MoveResult, error) {
	available := availableBudget(player.authority.RemainingBudget, gap, w.cfg)
	distance := distanceBetween(player.authority.X, player.authority.Y, in.X, in.Y)

	if !finiteCoordinate(distance) || distance > available {
		correctionX, correctionY := truncatedPoint(
			player.authority.X, player.authority.Y, in.X, in.Y, available, distance,
		)
		correction := Position{
			PlayerID:        player.authority.PlayerID,
			X:               correctionX,
			Y:               correctionY,
			Tick:            in.Tick,
			RemainingBudget: available,
		}
		player.correction = correction
		player.hasCorrection = true

		return MoveResult{
			Accepted:        false,
			X:               player.authority.X,
			Y:               player.authority.Y,
			Tick:            player.authority.Tick,
			RemainingBudget: player.authority.RemainingBudget,
			CorrectionX:     correctionX,
			CorrectionY:     correctionY,
		}, ErrOverBudget
	}

	remaining := available - distance
	if remaining < 0 {
		remaining = 0
	}
	player.authority.X = in.X
	player.authority.Y = in.Y
	player.authority.Tick = in.Tick
	player.authority.RemainingBudget = remaining
	player.correction = player.authority
	player.hasCorrection = true

	w.accepted++
	return MoveResult{
		Accepted:        true,
		X:               in.X,
		Y:               in.Y,
		Tick:            in.Tick,
		RemainingBudget: remaining,
	}, nil
}

func validateConfig(cfg Config) error {
	if cfg.MaxPlayers <= 0 || cfg.BurstTicks <= 0 || cfg.MaxTickGap == 0 || cfg.TeleportWindowTicks == 0 {
		return ErrInvalidConfig
	}
	if !finiteCoordinate(cfg.UnitsPerTick) || cfg.UnitsPerTick <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validSnapshotEnvelope(envelope snapshotEnvelope) bool {
	if validateConfig(envelope.Config) != nil {
		return false
	}
	if len(envelope.Players) > envelope.Config.MaxPlayers {
		return false
	}
	return true
}

func finiteCoordinate(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func budgetCap(cfg Config) float64 {
	return float64(cfg.BurstTicks) * cfg.UnitsPerTick
}

func availableBudget(remaining float64, gap uint64, cfg Config) float64 {
	accrued := float64(gap) * cfg.UnitsPerTick
	available := remaining + accrued
	if cap := budgetCap(cfg); available > cap {
		return cap
	}
	return available
}

func distanceBetween(fromX, fromY, toX, toY float64) float64 {
	return math.Hypot(toX-fromX, toY-fromY)
}

func truncatedPoint(fromX, fromY, toX, toY, budget, distance float64) (float64, float64) {
	dx := toX - fromX
	dy := toY - fromY
	if finiteCoordinate(distance) && distance > 0 && finiteCoordinate(budget) {
		ratio := budget / distance
		return fromX + dx*ratio, fromY + dy*ratio
	}

	scale := math.Max(math.Abs(fromX), math.Abs(fromY))
	scale = math.Max(scale, math.Max(math.Abs(toX), math.Abs(toY)))
	if !finiteCoordinate(scale) || scale == 0 {
		return fromX, fromY
	}

	scaledX := toX/scale - fromX/scale
	scaledY := toY/scale - fromY/scale
	scaledDistance := math.Hypot(scaledX, scaledY)
	if scaledDistance == 0 {
		return fromX, fromY
	}
	directionX := scaledX / scaledDistance
	directionY := scaledY / scaledDistance
	return fromX + directionX*budget, fromY + directionY*budget
}

func addTicks(base, window uint64) uint64 {
	maxUint64 := ^uint64(0)
	if window > maxUint64-base {
		return maxUint64
	}
	return base + window
}

func toPositionSnapshot(position Position) positionSnapshot {
	return positionSnapshot{
		PlayerID:        position.PlayerID,
		X:               position.X,
		Y:               position.Y,
		Tick:            position.Tick,
		RemainingBudget: position.RemainingBudget,
	}
}

func fromPositionSnapshot(snapshot positionSnapshot) Position {
	return Position{
		PlayerID:        snapshot.PlayerID,
		X:               snapshot.X,
		Y:               snapshot.Y,
		Tick:            snapshot.Tick,
		RemainingBudget: snapshot.RemainingBudget,
	}
}
