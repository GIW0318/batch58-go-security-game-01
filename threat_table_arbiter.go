package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the threat table.
var (
	ErrInvalidActor       = errors.New("invalid actor")
	ErrActorExists        = errors.New("actor already in encounter")
	ErrActorLimit         = errors.New("actor limit reached")
	ErrActorNotFound      = errors.New("actor not in encounter")
	ErrInvalidAmount      = errors.New("invalid threat amount")
	ErrInvalidPercent     = errors.New("invalid threat percentage")
	ErrInsufficientThreat = errors.New("insufficient threat to transfer")
	ErrSameActor          = errors.New("source and target actor are the same")
	ErrTauntActive        = errors.New("another taunt is active")
	ErrInvalidTaunt       = errors.New("invalid taunt duration")
	ErrBadSnapshot        = errors.New("malformed threat snapshot")
)

// ThreatConfig carries the participant ceiling, personal cap and switch ratio.
type ThreatConfig struct {
	MaxActors         int
	MaxThreatPerActor int64
	SwitchPercent     int64
}

// ThreatEntry is one row of the ordered threat table.
type ThreatEntry struct {
	ActorID  string
	Threat   int64
	JoinSeq  int
	Taunting bool
}

type actorThreat struct {
	threat  int64
	joinSeq int
}

// ThreatTableArbiter owns one encounter's threat table.
type ThreatTableArbiter struct {
	cfg ThreatConfig

	mu          sync.Mutex
	now         time.Time
	actors      map[string]*actorThreat
	target      string
	nextJoinSeq int
	tauntActor  string
	tauntUntil  time.Time
}

const snapshotVersion = 1

type threatSnapshot struct {
	Version     int                   `json:"version"`
	Actors      []threatSnapshotActor `json:"actors"`
	Target      string                `json:"target"`
	NextJoinSeq int                   `json:"nextJoinSeq"`
	TauntActor  string                `json:"tauntActor"`
	TauntUntil  time.Time             `json:"tauntUntil"`
}

type threatSnapshotActor struct {
	ActorID string `json:"actorID"`
	Threat  int64  `json:"threat"`
	JoinSeq int    `json:"joinSeq"`
}

// NewThreatTableArbiter builds an empty encounter.
func NewThreatTableArbiter(cfg ThreatConfig) *ThreatTableArbiter {
	return &ThreatTableArbiter{
		cfg:    cfg,
		actors: make(map[string]*actorThreat),
	}
}

// Config returns the encounter configuration.
func (t *ThreatTableArbiter) Config() ThreatConfig {
	return t.cfg
}

// SetNow moves the module clock used for taunt expiry.
func (t *ThreatTableArbiter) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// JoinEncounter adds one participant with zero threat.
func (t *ThreatTableArbiter) JoinEncounter(actorID string) error {
	if strings.TrimSpace(actorID) == "" {
		return ErrInvalidActor
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	if _, ok := t.actors[actorID]; ok {
		return ErrActorExists
	}
	if len(t.actors) >= t.cfg.MaxActors {
		return ErrActorLimit
	}

	t.nextJoinSeq++
	t.actors[actorID] = &actorThreat{joinSeq: t.nextJoinSeq}
	return nil
}

// LeaveEncounter removes one participant and repairs the target.
func (t *ThreatTableArbiter) LeaveEncounter(actorID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	if _, ok := t.actors[actorID]; !ok {
		return ErrActorNotFound
	}

	delete(t.actors, actorID)
	if t.tauntActor == actorID {
		t.tauntActor = ""
		t.tauntUntil = time.Time{}
	}
	if t.target == actorID {
		t.target = ""
		t.chooseHighestTarget()
	}
	return nil
}

// AddThreat adds threat with the personal cap applied.
func (t *ThreatTableArbiter) AddThreat(actorID string, amount int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	actor, ok := t.actors[actorID]
	if !ok {
		return ErrActorNotFound
	}
	if amount <= 0 {
		return ErrInvalidAmount
	}

	limit := t.threatLimit()
	if actor.threat < limit {
		room := limit - actor.threat
		if amount >= room {
			actor.threat = limit
		} else {
			actor.threat += amount
		}
	}

	if t.tauntActor == "" {
		t.reevaluateTarget()
	}
	return nil
}

// DropThreat reduces the actor's threat by a whole percentage.
func (t *ThreatTableArbiter) DropThreat(actorID string, percent int) error {
	if percent < 0 || percent > 100 {
		return ErrInvalidPercent
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	actor, ok := t.actors[actorID]
	if !ok {
		return ErrActorNotFound
	}

	reduction := (actor.threat/100)*int64(percent) + (actor.threat%100)*int64(percent)/100
	actor.threat -= reduction

	if t.tauntActor == "" {
		t.reevaluateTarget()
	}
	return nil
}

// TransferThreat moves threat atomically between two participants.
func (t *ThreatTableArbiter) TransferThreat(fromID, toID string, amount int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	from, ok := t.actors[fromID]
	if !ok {
		return ErrActorNotFound
	}
	to, ok := t.actors[toID]
	if !ok {
		return ErrActorNotFound
	}
	if fromID == toID {
		return ErrSameActor
	}
	if amount <= 0 {
		return ErrInvalidAmount
	}
	if from.threat < amount {
		return ErrInsufficientThreat
	}

	from.threat -= amount
	limit := t.threatLimit()
	if to.threat < limit {
		room := limit - to.threat
		if amount >= room {
			to.threat = limit
		} else {
			to.threat += amount
		}
	}

	if t.tauntActor == "" {
		t.reevaluateTarget()
	}
	return nil
}

// Taunt forces the target for the given duration.
func (t *ThreatTableArbiter) Taunt(actorID string, duration time.Duration) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	if _, ok := t.actors[actorID]; !ok {
		return ErrActorNotFound
	}
	if duration <= 0 {
		return ErrInvalidTaunt
	}
	if t.tauntActor != "" {
		return ErrTauntActive
	}

	t.tauntActor = actorID
	t.tauntUntil = t.now.Add(duration)
	t.target = actorID
	return nil
}

// CurrentTarget returns the actor the encounter is currently attacking.
func (t *ThreatTableArbiter) CurrentTarget() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	if t.tauntActor != "" {
		return t.tauntActor
	}
	if _, ok := t.actors[t.target]; !ok {
		t.target = ""
		t.chooseHighestTarget()
	}
	return t.target
}

// ThreatOf returns one actor's current threat.
func (t *ThreatTableArbiter) ThreatOf(actorID string) (int64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	actor, ok := t.actors[actorID]
	if !ok {
		return 0, false
	}
	return actor.threat, true
}

// Table returns the deterministic threat ordering.
func (t *ThreatTableArbiter) Table() []ThreatEntry {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	rows := make([]ThreatEntry, 0, len(t.actors))
	for actorID, actor := range t.actors {
		rows = append(rows, ThreatEntry{
			ActorID:  actorID,
			Threat:   actor.threat,
			JoinSeq:  actor.joinSeq,
			Taunting: t.tauntActor != "" && actorID == t.tauntActor,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Threat != rows[j].Threat {
			return rows[i].Threat > rows[j].Threat
		}
		return rows[i].JoinSeq < rows[j].JoinSeq
	})
	return rows
}

// Reset clears the whole encounter and returns the removed participant count.
func (t *ThreatTableArbiter) Reset() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	count := len(t.actors)
	t.actors = make(map[string]*actorThreat)
	t.target = ""
	t.nextJoinSeq = 0
	t.tauntActor = ""
	t.tauntUntil = time.Time{}
	return count
}

// Snapshot exports participants, threats, join order and taunt expiry.
func (t *ThreatTableArbiter) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.expireTaunt()
	actors := make([]threatSnapshotActor, 0, len(t.actors))
	for actorID, actor := range t.actors {
		actors = append(actors, threatSnapshotActor{
			ActorID: actorID,
			Threat:  actor.threat,
			JoinSeq: actor.joinSeq,
		})
	}
	sort.Slice(actors, func(i, j int) bool {
		return actors[i].JoinSeq < actors[j].JoinSeq
	})

	data, err := json.Marshal(threatSnapshot{
		Version:     snapshotVersion,
		Actors:      actors,
		Target:      t.target,
		NextJoinSeq: t.nextJoinSeq,
		TauntActor:  t.tauntActor,
		TauntUntil:  t.tauntUntil,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole encounter from a snapshot.
func (t *ThreatTableArbiter) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	actors, snapshot, err := t.parseSnapshot(data)
	if err != nil {
		return err
	}

	t.actors = actors
	t.target = snapshot.Target
	t.nextJoinSeq = snapshot.NextJoinSeq
	t.tauntActor = snapshot.TauntActor
	t.tauntUntil = snapshot.TauntUntil
	return nil
}

func (t *ThreatTableArbiter) threatLimit() int64 {
	if t.cfg.MaxThreatPerActor < 0 {
		return 0
	}
	return t.cfg.MaxThreatPerActor
}

func (t *ThreatTableArbiter) expireTaunt() {
	if t.tauntActor == "" {
		return
	}

	if _, ok := t.actors[t.tauntActor]; !ok {
		t.tauntActor = ""
		t.tauntUntil = time.Time{}
		if t.target == "" {
			t.chooseHighestTarget()
		}
		return
	}
	if t.now.Before(t.tauntUntil) {
		return
	}

	t.tauntActor = ""
	t.tauntUntil = time.Time{}
	t.reevaluateTarget()
}

func (t *ThreatTableArbiter) chooseHighestTarget() {
	bestID, _, ok := t.bestThreatActor("")
	if !ok {
		t.target = ""
		return
	}
	t.target = bestID
}

func (t *ThreatTableArbiter) reevaluateTarget() {
	current, ok := t.actors[t.target]
	if t.target == "" || !ok || current.threat <= 0 {
		t.chooseHighestTarget()
		return
	}

	bestID, bestThreat, ok := t.bestThreatActor(t.target)
	if !ok {
		return
	}
	if threatSwitchReached(bestThreat, current.threat, t.cfg.SwitchPercent) {
		t.target = bestID
	}
}

func (t *ThreatTableArbiter) bestThreatActor(exclude string) (string, int64, bool) {
	var bestID string
	var bestThreat int64
	var bestSeq int
	found := false
	for actorID, actor := range t.actors {
		if actorID == exclude {
			continue
		}
		if actor.threat <= 0 {
			continue
		}
		if !found || actor.threat > bestThreat || (actor.threat == bestThreat && actor.joinSeq < bestSeq) {
			bestID = actorID
			bestThreat = actor.threat
			bestSeq = actor.joinSeq
			found = true
		}
	}
	return bestID, bestThreat, found
}

func threatSwitchReached(challenger, current, switchPercent int64) bool {
	left := new(big.Int).Mul(big.NewInt(challenger), big.NewInt(100))
	right := new(big.Int).Mul(big.NewInt(current), big.NewInt(switchPercent))
	return left.Cmp(right) >= 0
}

func (t *ThreatTableArbiter) parseSnapshot(data []byte) (map[string]*actorThreat, threatSnapshot, error) {
	var snapshot threatSnapshot
	if len(data) == 0 {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snapshot); err != nil {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}
	if len(snapshot.Actors) > t.cfg.MaxActors {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}

	actors := make(map[string]*actorThreat, len(snapshot.Actors))
	sequences := make(map[int]struct{}, len(snapshot.Actors))
	limit := t.threatLimit()
	maxSeq := 0
	hasPositive := false
	for _, row := range snapshot.Actors {
		if strings.TrimSpace(row.ActorID) == "" {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if _, ok := actors[row.ActorID]; ok {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if row.JoinSeq <= 0 {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if _, ok := sequences[row.JoinSeq]; ok {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if row.Threat < 0 || row.Threat > limit {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if row.JoinSeq > maxSeq {
			maxSeq = row.JoinSeq
		}
		if row.Threat > 0 {
			hasPositive = true
		}
		actors[row.ActorID] = &actorThreat{threat: row.Threat, joinSeq: row.JoinSeq}
		sequences[row.JoinSeq] = struct{}{}
	}
	if snapshot.NextJoinSeq < maxSeq {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Target != "" {
		target, ok := actors[snapshot.Target]
		if !ok {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if snapshot.TauntActor == "" && target.threat <= 0 {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
	} else if hasPositive && snapshot.TauntActor == "" {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}
	if snapshot.TauntActor != "" {
		if _, ok := actors[snapshot.TauntActor]; !ok {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if snapshot.Target != snapshot.TauntActor {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
		if snapshot.TauntUntil.IsZero() {
			return nil, threatSnapshot{}, ErrBadSnapshot
		}
	} else if !snapshot.TauntUntil.IsZero() {
		return nil, threatSnapshot{}, ErrBadSnapshot
	}

	return actors, snapshot, nil
}
