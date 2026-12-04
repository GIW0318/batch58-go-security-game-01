package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// StreakRewardBook owns per-player streak records and milestone claims.
type StreakRewardBook struct {
	cfg StreakConfig
	now time.Time
	mu  sync.Mutex
}

// NewStreakRewardBook builds an empty book with the given limits.
func NewStreakRewardBook(cfg StreakConfig) *StreakRewardBook {
	return &StreakRewardBook{cfg: cfg}
}

// Config returns the limits the book was built with.
func (b *StreakRewardBook) Config() StreakConfig {
	return b.cfg
}

// SetNow moves the module clock used for day decisions.
func (b *StreakRewardBook) SetNow(now time.Time) {
	b.now = now
}

// CheckIn advances one player's streak for the current UTC day.
func (b *StreakRewardBook) CheckIn(playerID string) (StreakState, error) {
	return StreakState{}, errNotImplemented
}

// Makeup fills the missing day immediately before the current streak.
func (b *StreakRewardBook) Makeup(playerID string, day string) (StreakState, error) {
	return StreakState{}, errNotImplemented
}

// Claim redeems one reached milestone of the current cycle.
func (b *StreakRewardBook) Claim(playerID string, milestone int) (RewardGrant, error) {
	return RewardGrant{}, errNotImplemented
}

// State returns a copy of one player's streak state.
func (b *StreakRewardBook) State(playerID string) (StreakState, bool) {
	return StreakState{}, false
}

// PlayerCount returns the number of tracked players.
func (b *StreakRewardBook) PlayerCount() int {
	return 0
}

// Snapshot exports every player record.
func (b *StreakRewardBook) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole book state from a snapshot.
func (b *StreakRewardBook) Restore(data []byte) error {
	return errNotImplemented
}
