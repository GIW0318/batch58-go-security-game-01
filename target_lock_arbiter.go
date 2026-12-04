package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Sentinel errors reported by the target lock arbiter.
var (
	ErrInvalidPlayer      = errors.New("invalid player")
	ErrNoCandidate        = errors.New("no eligible candidate")
	ErrCandidateBudget    = errors.New("candidate budget exceeded")
	ErrDuplicateCandidate = errors.New("duplicate candidate")
	ErrAlreadyLocked      = errors.New("player already has a lock")
	ErrNoLock             = errors.New("player has no lock")
	ErrTargetNotEligible  = errors.New("target not eligible")
	ErrSwitchCooldown     = errors.New("switch cooldown active")
	ErrLockLost           = errors.New("lock lost")
	ErrBadSnapshot        = errors.New("malformed lock snapshot")
)

// Lock status values.
const (
	LockNone  = "none"
	LockHeld  = "held"
	LockGrace = "grace"
)

// LockConfig carries range, grace, cooldown and candidate budget.
type LockConfig struct {
	MaxRange            int
	GraceTicks          uint64
	SwitchCooldownTicks uint64
	MaxCandidates       int
}

// Candidate is one entity offered during a lock refresh.
type Candidate struct {
	EntityID string
	Distance int
	Alive    bool
	Visible  bool
	Stealth  bool
}

// LockView is the visible lock state of one player.
type LockView struct {
	PlayerID       string
	TargetID       string
	Status         string
	SinceTick      uint64
	GraceUntilTick uint64
	LastSwitchTick uint64
	HasSwitched    bool
}

type lockRecord struct {
	targetID       string
	status         string
	sinceTick      uint64
	graceUntilTick uint64
	lastSwitchTick uint64
	hasSwitched    bool
	candidates     []Candidate
}

// TargetLockArbiter owns per-player target locks and grace windows.
type TargetLockArbiter struct {
	cfg LockConfig
	mu  sync.Mutex

	players map[string]*lockRecord
}

// NewTargetLockArbiter builds an empty lock arbiter.
func NewTargetLockArbiter(cfg LockConfig) *TargetLockArbiter {
	return &TargetLockArbiter{
		cfg:     cfg,
		players: make(map[string]*lockRecord),
	}
}

// Config returns the configuration the arbiter was built with.
func (a *TargetLockArbiter) Config() LockConfig {
	return a.cfg
}

// Acquire establishes the deterministic nearest eligible lock.
func (a *TargetLockArbiter) Acquire(playerID string, tick uint64, candidates []Candidate) (LockView, error) {
	if playerID == "" {
		return LockView{}, ErrInvalidPlayer
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.players[playerID]; ok {
		return LockView{}, ErrAlreadyLocked
	}
	if err := a.validateCandidates(candidates); err != nil {
		return LockView{}, err
	}

	targetID, ok := selectTarget(candidates, a.cfg)
	if !ok {
		return LockView{}, ErrNoCandidate
	}

	a.ensurePlayers()
	record := &lockRecord{
		targetID:   targetID,
		status:     LockHeld,
		sinceTick:  tick,
		candidates: cloneCandidates(candidates),
	}
	a.players[playerID] = record
	return makeLockView(playerID, record), nil
}

// Refresh advances one lock at the given tick.
func (a *TargetLockArbiter) Refresh(playerID string, tick uint64, candidates []Candidate) (LockView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.players[playerID]
	if !ok {
		return LockView{}, ErrNoLock
	}
	if err := a.validateCandidates(candidates); err != nil {
		return LockView{}, err
	}

	record.candidates = cloneCandidates(candidates)
	target, present := findCandidate(candidates, record.targetID)
	if !present {
		return a.enterOrExpireGrace(playerID, record, tick)
	}

	if !target.Alive || target.Stealth {
		delete(a.players, playerID)
		return LockView{}, ErrLockLost
	}

	if !isEligible(target, a.cfg) {
		return a.enterOrExpireGrace(playerID, record, tick)
	}

	record.status = LockHeld
	record.graceUntilTick = 0
	return makeLockView(playerID, record), nil
}

// Switch changes the locked target under the cooldown rule.
func (a *TargetLockArbiter) Switch(playerID, targetID string, tick uint64) (LockView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.players[playerID]
	if !ok {
		return LockView{}, ErrNoLock
	}
	if record.status != LockHeld && record.status != LockGrace {
		return LockView{}, ErrNoLock
	}
	if targetID == record.targetID {
		return makeLockView(playerID, record), nil
	}

	target, ok := findCandidate(record.candidates, targetID)
	if !ok || !isEligible(target, a.cfg) {
		return LockView{}, ErrTargetNotEligible
	}
	if record.hasSwitched && !switchReady(record.lastSwitchTick, tick, a.cfg.SwitchCooldownTicks) {
		return LockView{}, ErrSwitchCooldown
	}

	record.targetID = targetID
	record.status = LockHeld
	record.graceUntilTick = 0
	record.lastSwitchTick = tick
	record.hasSwitched = true
	return makeLockView(playerID, record), nil
}

// Release clears one existing lock.
func (a *TargetLockArbiter) Release(playerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.players[playerID]; !ok {
		return ErrNoLock
	}
	delete(a.players, playerID)
	return nil
}

// InspectLock returns the current lock state of one player.
func (a *TargetLockArbiter) InspectLock(playerID string) (LockView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.players[playerID]
	if !ok {
		return LockView{}, false
	}
	return makeLockView(playerID, record), true
}

// ResetPlayer clears one player idempotently.
func (a *TargetLockArbiter) ResetPlayer(playerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	delete(a.players, playerID)
	return nil
}

// ActiveCount returns the number of held or grace locks.
func (a *TargetLockArbiter) ActiveCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	count := 0
	for _, record := range a.players {
		if record.status == LockHeld || record.status == LockGrace {
			count++
		}
	}
	return count
}

// PlayerCount returns the number of tracked players.
func (a *TargetLockArbiter) PlayerCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.players)
}

// Snapshot exports every lock, grace deadline and candidate snapshot.
func (a *TargetLockArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	playerIDs := make([]string, 0, len(a.players))
	for playerID := range a.players {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)

	players := make([]lockSnapshotPlayer, 0, len(playerIDs))
	for _, playerID := range playerIDs {
		record := a.players[playerID]
		players = append(players, lockSnapshotPlayer{
			PlayerID:       playerID,
			TargetID:       record.targetID,
			Status:         record.status,
			SinceTick:      record.sinceTick,
			GraceUntilTick: record.graceUntilTick,
			LastSwitchTick: record.lastSwitchTick,
			HasSwitched:    record.hasSwitched,
			Candidates:     cloneCandidates(record.candidates),
		})
	}

	data, err := json.Marshal(lockSnapshot{
		Version: lockSnapshotVersion,
		Players: players,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *TargetLockArbiter) Restore(data []byte) error {
	players, err := a.parseSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.players = players
	return nil
}

const lockSnapshotVersion = 1

type lockSnapshot struct {
	Version int                  `json:"version"`
	Players []lockSnapshotPlayer `json:"players"`
}

type lockSnapshotPlayer struct {
	PlayerID       string      `json:"player_id"`
	TargetID       string      `json:"target_id"`
	Status         string      `json:"status"`
	SinceTick      uint64      `json:"since_tick"`
	GraceUntilTick uint64      `json:"grace_until_tick"`
	LastSwitchTick uint64      `json:"last_switch_tick"`
	HasSwitched    bool        `json:"has_switched"`
	Candidates     []Candidate `json:"candidates"`
}

func (a *TargetLockArbiter) parseSnapshot(data []byte) (map[string]*lockRecord, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var snapshot lockSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if snapshot.Version != lockSnapshotVersion || snapshot.Players == nil {
		return nil, ErrBadSnapshot
	}

	players := make(map[string]*lockRecord, len(snapshot.Players))
	for _, stored := range snapshot.Players {
		if stored.PlayerID == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := players[stored.PlayerID]; exists {
			return nil, ErrBadSnapshot
		}
		if stored.Status != LockHeld && stored.Status != LockGrace {
			return nil, ErrBadSnapshot
		}
		if stored.Status == LockHeld && stored.GraceUntilTick != 0 {
			return nil, ErrBadSnapshot
		}
		if err := a.validateCandidates(stored.Candidates); err != nil {
			return nil, err
		}
		if stored.Status == LockHeld {
			target, ok := findCandidate(stored.Candidates, stored.TargetID)
			if !ok || !isEligible(target, a.cfg) {
				return nil, ErrBadSnapshot
			}
		}
		players[stored.PlayerID] = &lockRecord{
			targetID:       stored.TargetID,
			status:         stored.Status,
			sinceTick:      stored.SinceTick,
			graceUntilTick: stored.GraceUntilTick,
			lastSwitchTick: stored.LastSwitchTick,
			hasSwitched:    stored.HasSwitched,
			candidates:     cloneCandidates(stored.Candidates),
		}
	}
	return players, nil
}

func (a *TargetLockArbiter) enterOrExpireGrace(playerID string, record *lockRecord, tick uint64) (LockView, error) {
	if record.status != LockGrace {
		record.status = LockGrace
		record.graceUntilTick = saturatingAdd(tick, a.cfg.GraceTicks)
	}
	if tick >= record.graceUntilTick {
		delete(a.players, playerID)
		return LockView{}, ErrLockLost
	}
	return makeLockView(playerID, record), nil
}

func (a *TargetLockArbiter) validateCandidates(candidates []Candidate) error {
	if len(candidates) > a.cfg.MaxCandidates {
		return ErrCandidateBudget
	}
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if _, exists := seen[candidate.EntityID]; exists {
			return ErrDuplicateCandidate
		}
		seen[candidate.EntityID] = struct{}{}
	}
	return nil
}

func (a *TargetLockArbiter) ensurePlayers() {
	if a.players == nil {
		a.players = make(map[string]*lockRecord)
	}
}

func makeLockView(playerID string, record *lockRecord) LockView {
	return LockView{
		PlayerID:       playerID,
		TargetID:       record.targetID,
		Status:         record.status,
		SinceTick:      record.sinceTick,
		GraceUntilTick: record.graceUntilTick,
		LastSwitchTick: record.lastSwitchTick,
		HasSwitched:    record.hasSwitched,
	}
}

func selectTarget(candidates []Candidate, cfg LockConfig) (string, bool) {
	var (
		bestID       string
		bestDistance int
		found        bool
	)
	for _, candidate := range candidates {
		if !isEligible(candidate, cfg) {
			continue
		}
		if !found || candidate.Distance < bestDistance ||
			(candidate.Distance == bestDistance && candidate.EntityID < bestID) {
			bestID = candidate.EntityID
			bestDistance = candidate.Distance
			found = true
		}
	}
	return bestID, found
}

func isEligible(candidate Candidate, cfg LockConfig) bool {
	return candidate.Alive &&
		candidate.Visible &&
		!candidate.Stealth &&
		candidate.Distance >= 0 &&
		candidate.Distance <= cfg.MaxRange
}

func findCandidate(candidates []Candidate, entityID string) (Candidate, bool) {
	for _, candidate := range candidates {
		if candidate.EntityID == entityID {
			return candidate, true
		}
	}
	return Candidate{}, false
}

func cloneCandidates(candidates []Candidate) []Candidate {
	cloned := append([]Candidate(nil), candidates...)
	sort.Slice(cloned, func(i, j int) bool {
		return cloned[i].EntityID < cloned[j].EntityID
	})
	return cloned
}

func switchReady(lastSwitchTick, tick, cooldown uint64) bool {
	if tick < lastSwitchTick {
		return false
	}
	return tick-lastSwitchTick >= cooldown
}

func saturatingAdd(value, delta uint64) uint64 {
	if delta > ^uint64(0)-value {
		return ^uint64(0)
	}
	return value + delta
}
