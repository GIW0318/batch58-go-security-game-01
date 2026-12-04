package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the streak reward book.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrAlreadyCheckedIn   = errors.New("already checked in today")
	ErrDayOutOfOrder      = errors.New("day out of order")
	ErrUnknownPlayer      = errors.New("unknown player")
	ErrMakeupUnavailable  = errors.New("makeup unavailable")
	ErrMakeupLimit        = errors.New("makeup limit reached")
	ErrMakeupOutOfWindow  = errors.New("makeup day out of window")
	ErrMilestoneUnreached = errors.New("milestone not reached")
	ErrAlreadyClaimed     = errors.New("milestone already claimed")
	ErrClaimOutOfOrder    = errors.New("claim out of order")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

const dateLayout = "2006-01-02"

// StreakConfig carries the cycle length and makeup limits.
type StreakConfig struct {
	CycleLength       int
	MaxMakeupPerCycle int
	MakeupWindowDays  int
}

// StreakState is the per-player view of the current streak cycle.
type StreakState struct {
	PlayerID   string
	Streak     int
	Cycle      int
	LastDay    string
	Claimed    []int
	MakeupUsed int
}

// RewardGrant is the result of one successful milestone claim.
type RewardGrant struct {
	GrantID   string
	PlayerID  string
	Milestone int
	Day       string
	Streak    int
}

// playerRecord is the internal mutable per-player bookkeeping.
type playerRecord struct {
	PlayerID   string `json:"player_id"`
	Streak     int    `json:"streak"`
	Cycle      int    `json:"cycle"`
	LastDay    string `json:"last_day"`
	Claimed    []int  `json:"claimed,omitempty"`
	MakeupUsed int    `json:"makeup_used"`
}

// snapshotPayload is the on-wire shape of Snapshot/Restore.
type snapshotPayload struct {
	Version int                     `json:"version"`
	Players map[string]playerRecord `json:"players"`
}

// StreakRewardBook owns per-player streak records and milestone claims.
type StreakRewardBook struct {
	cfg     StreakConfig
	now     time.Time
	mu      sync.Mutex
	players map[string]*playerRecord
}

// NewStreakRewardBook builds an empty book with the given limits.
func NewStreakRewardBook(cfg StreakConfig) *StreakRewardBook {
	return &StreakRewardBook{
		cfg:     cfg,
		players: make(map[string]*playerRecord),
	}
}

// Config returns the limits the book was built with.
func (b *StreakRewardBook) Config() StreakConfig {
	return b.cfg
}

// SetNow moves the module clock used for day decisions.
func (b *StreakRewardBook) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// CheckIn advances one player's streak for the current UTC day.
func (b *StreakRewardBook) CheckIn(playerID string) (StreakState, error) {
	if strings.TrimSpace(playerID) == "" {
		return StreakState{}, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.players[playerID]
	if !ok {
		rec = &playerRecord{PlayerID: playerID, Cycle: 1}
		b.players[playerID] = rec
	}

	today := b.currentDay()
	if rec.LastDay == "" {
		rec.Streak = 1
		rec.Cycle = 1
		rec.LastDay = today
		return rec.toState(), nil
	}

	last, err := time.Parse(dateLayout, rec.LastDay)
	if err != nil {
		return StreakState{}, ErrDayOutOfOrder
	}
	current, err := time.Parse(dateLayout, today)
	if err != nil {
		return StreakState{}, ErrDayOutOfOrder
	}
	diff := int(current.Sub(last).Hours() / 24)

	switch {
	case diff < 0:
		return StreakState{}, ErrDayOutOfOrder
	case diff == 0:
		return StreakState{}, ErrAlreadyCheckedIn
	case diff == 1:
		if rec.Streak >= b.cfg.CycleLength {
			rec.startNewCycle()
		} else {
			rec.Streak++
		}
	default:
		rec.startNewCycle()
	}
	rec.LastDay = today
	return rec.toState(), nil
}

// Makeup fills the missing day immediately before the current streak.
func (b *StreakRewardBook) Makeup(playerID string, day string) (StreakState, error) {
	if strings.TrimSpace(playerID) == "" {
		return StreakState{}, ErrInvalidRequest
	}
	target, err := time.Parse(dateLayout, strings.TrimSpace(day))
	if err != nil {
		return StreakState{}, ErrMakeupUnavailable
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.players[playerID]
	if !ok {
		return StreakState{}, ErrUnknownPlayer
	}
	last, err := time.Parse(dateLayout, rec.LastDay)
	if err != nil {
		return StreakState{}, ErrMakeupUnavailable
	}
	current, err := time.Parse(dateLayout, b.currentDay())
	if err != nil {
		return StreakState{}, ErrMakeupUnavailable
	}

	daysBack := int(current.Sub(target).Hours() / 24)
	if daysBack <= 0 {
		return StreakState{}, ErrMakeupUnavailable
	}
	if daysBack > b.cfg.MakeupWindowDays {
		return StreakState{}, ErrMakeupOutOfWindow
	}
	expected := last.AddDate(0, 0, -rec.Streak)
	if !target.Equal(expected) {
		return StreakState{}, ErrMakeupUnavailable
	}
	if rec.MakeupUsed >= b.cfg.MaxMakeupPerCycle {
		return StreakState{}, ErrMakeupLimit
	}
	if rec.Streak+1 > b.cfg.CycleLength {
		return StreakState{}, ErrMakeupUnavailable
	}

	rec.Streak++
	rec.MakeupUsed++
	return rec.toState(), nil
}

// Claim redeems one reached milestone of the current cycle.
func (b *StreakRewardBook) Claim(playerID string, milestone int) (RewardGrant, error) {
	if strings.TrimSpace(playerID) == "" {
		return RewardGrant{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rec, ok := b.players[playerID]
	if !ok {
		return RewardGrant{}, ErrUnknownPlayer
	}
	if milestone < 1 || milestone > b.cfg.CycleLength {
		return RewardGrant{}, ErrInvalidRequest
	}
	if containsInt(rec.Claimed, milestone) {
		return RewardGrant{}, ErrAlreadyClaimed
	}
	if rec.Streak < milestone {
		return RewardGrant{}, ErrMilestoneUnreached
	}
	for smaller := 1; smaller < milestone; smaller++ {
		if smaller <= rec.Streak && !containsInt(rec.Claimed, smaller) {
			return RewardGrant{}, ErrClaimOutOfOrder
		}
	}

	rec.Claimed = append(rec.Claimed, milestone)
	return RewardGrant{
		GrantID:   fmt.Sprintf("grant:%s:c%d:m%d", playerID, rec.Cycle, milestone),
		PlayerID:  playerID,
		Milestone: milestone,
		Day:       b.currentDay(),
		Streak:    rec.Streak,
	}, nil
}

// State returns a copy of one player's streak state.
func (b *StreakRewardBook) State(playerID string) (StreakState, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rec, ok := b.players[playerID]
	if !ok {
		return StreakState{}, false
	}
	return rec.toState(), true
}

// PlayerCount returns the number of tracked players.
func (b *StreakRewardBook) PlayerCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.players)
}

// Snapshot exports every player record.
func (b *StreakRewardBook) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	payload := snapshotPayload{
		Version: 1,
		Players: make(map[string]playerRecord, len(b.players)),
	}
	for id, rec := range b.players {
		payload.Players[id] = *rec
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole book state from a snapshot.
func (b *StreakRewardBook) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Players == nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*playerRecord, len(payload.Players))
	for id, rec := range payload.Players {
		if strings.TrimSpace(id) == "" || rec.Streak < 1 || rec.Cycle < 1 {
			return ErrBadSnapshot
		}
		if _, err := time.Parse(dateLayout, rec.LastDay); err != nil {
			return ErrBadSnapshot
		}
		clone := rec
		clone.PlayerID = id
		restored[id] = &clone
	}

	b.mu.Lock()
	b.players = restored
	b.mu.Unlock()
	return nil
}

func (b *StreakRewardBook) currentDay() string {
	return b.now.UTC().Format(dateLayout)
}

func (r *playerRecord) startNewCycle() {
	r.Cycle++
	r.Streak = 1
	r.Claimed = nil
	r.MakeupUsed = 0
}

func (r *playerRecord) toState() StreakState {
	var claimed []int
	if len(r.Claimed) > 0 {
		claimed = append([]int(nil), r.Claimed...)
	}
	return StreakState{
		PlayerID:   r.PlayerID,
		Streak:     r.Streak,
		Cycle:      r.Cycle,
		LastDay:    r.LastDay,
		Claimed:    claimed,
		MakeupUsed: r.MakeupUsed,
	}
}

func containsInt(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
