package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Sentinel errors reported by the playtime meter.
var (
	ErrInvalidConfig = errors.New("invalid playtime config")
	ErrInvalidPlayer = errors.New("invalid player id")
	ErrInvalidTicks  = errors.New("invalid tick amount")
	ErrInvalidDay    = errors.New("invalid logical day")
	ErrDayNotSet     = errors.New("logical day not set")
	ErrDayRegress    = errors.New("logical day moved backwards")
	ErrDayExhausted  = errors.New("daily playtime budget is exhausted")
	ErrPlayerLimit   = errors.New("player limit reached")
	ErrSessionActive = errors.New("session already in progress")
	ErrNoSession     = errors.New("no session for player")
	ErrSessionPaused = errors.New("session is paused")
	ErrBadSnapshot   = errors.New("malformed playtime snapshot")
)

// Session status values.
const (
	SessionActive = "active"
	SessionPaused = "paused"
	SessionEnded  = "ended"
)

// Session end reasons.
const (
	EndReasonSessionBudget = "session_budget"
	EndReasonDailyBudget   = "daily_budget"
	EndReasonPlayerEnd     = "player_end"
	EndReasonDayRollover   = "day_rollover"
)

// PlaytimeConfig carries the daily budget, the per-session budget, the warning
// thresholds and the player limit.
type PlaytimeConfig struct {
	DailyBudgetTicks   int64
	SessionBudgetTicks int64
	WarningAtTicks     []int64
	MaxPlayers         int
}

// PlaySession is the latest session of one player.
type PlaySession struct {
	PlayerID     string
	Day          int64
	ChargedTicks int64
	Status       string
	EndReason    string
}

// ChargeResult is the conclusion of one playtime charge.
type ChargeResult struct {
	RequestedTicks int64
	ChargedTicks   int64
	RemainingTicks int64
	Warnings       []int64
	SessionEnded   bool
	EndReason      string
}

type playerState struct {
	usage   int64
	warned  map[int64]struct{}
	session *PlaySession
}

const snapshotVersion = 1

type snapshotPlayer struct {
	Usage            int64        `json:"usage"`
	WarnedThresholds []int64      `json:"warned_thresholds"`
	Session          *PlaySession `json:"session"`
}

type snapshotPayload struct {
	Version int                       `json:"version"`
	Day     int64                     `json:"day"`
	DaySet  bool                      `json:"day_set"`
	Players map[string]snapshotPlayer `json:"players"`
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Data     json.RawMessage `json:"data"`
	Checksum string          `json:"checksum"`
}

// PlaytimeBudgetMeter accounts playtime against a daily budget and a
// per-session budget.
type PlaytimeBudgetMeter struct {
	mu      sync.Mutex
	cfg     PlaytimeConfig
	day     int64
	daySet  bool
	players map[string]*playerState
}

// NewPlaytimeBudgetMeter builds an empty meter.
func NewPlaytimeBudgetMeter(cfg PlaytimeConfig) *PlaytimeBudgetMeter {
	return &PlaytimeBudgetMeter{
		cfg:     cloneConfig(cfg),
		players: make(map[string]*playerState),
	}
}

// Config returns the meter configuration.
func (m *PlaytimeBudgetMeter) Config() PlaytimeConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneConfig(m.cfg)
}

// SetDay moves the logical day forward and resets the daily counters.
func (m *PlaytimeBudgetMeter) SetDay(day int64) error {
	if err := validateConfig(m.cfg); err != nil {
		return err
	}
	if day < 0 {
		return ErrInvalidDay
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.daySet {
		m.day = day
		m.daySet = true
		return nil
	}
	if day == m.day {
		return nil
	}
	if day < m.day {
		return ErrDayRegress
	}

	for _, player := range m.players {
		if player.session != nil && player.session.Status != SessionEnded {
			player.session.Status = SessionEnded
			player.session.EndReason = EndReasonDayRollover
		}
		player.usage = 0
		player.warned = make(map[int64]struct{})
	}
	m.day = day
	return nil
}

func cloneConfig(cfg PlaytimeConfig) PlaytimeConfig {
	cloned := cfg
	if cfg.WarningAtTicks != nil {
		cloned.WarningAtTicks = append(make([]int64, 0, len(cfg.WarningAtTicks)), cfg.WarningAtTicks...)
	}
	return cloned
}

func validateConfig(cfg PlaytimeConfig) error {
	if cfg.DailyBudgetTicks <= 0 || cfg.SessionBudgetTicks <= 0 || cfg.MaxPlayers <= 0 {
		return ErrInvalidConfig
	}

	previous := int64(0)
	for index, threshold := range cfg.WarningAtTicks {
		if threshold <= 0 || threshold >= cfg.DailyBudgetTicks {
			return ErrInvalidConfig
		}
		if index > 0 && previous <= threshold {
			return ErrInvalidConfig
		}
		previous = threshold
	}
	return nil
}

// BeginSession opens a session for one player on the current logical day.
func (m *PlaytimeBudgetMeter) BeginSession(playerID string) (PlaySession, error) {
	if err := validateConfig(m.cfg); err != nil {
		return PlaySession{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.daySet {
		return PlaySession{}, ErrDayNotSet
	}
	if strings.TrimSpace(playerID) == "" {
		return PlaySession{}, ErrInvalidPlayer
	}

	player, exists := m.players[playerID]
	if exists && player.session != nil && player.session.Status != SessionEnded {
		return PlaySession{}, ErrSessionActive
	}
	if !exists && len(m.players) >= m.cfg.MaxPlayers {
		return PlaySession{}, ErrPlayerLimit
	}
	if exists && player.usage >= m.cfg.DailyBudgetTicks {
		return PlaySession{}, ErrDayExhausted
	}

	if !exists {
		player = &playerState{warned: make(map[int64]struct{})}
		m.players[playerID] = player
	}

	session := PlaySession{
		PlayerID:     playerID,
		Day:          m.day,
		ChargedTicks: 0,
		Status:       SessionActive,
	}
	player.session = &session
	return session, nil
}

// Charge consumes ticks from the active session of one player.
func (m *PlaytimeBudgetMeter) Charge(playerID string, ticks int64) (ChargeResult, error) {
	if err := validateConfig(m.cfg); err != nil {
		return ChargeResult{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists || player.session == nil || player.session.Status == SessionEnded {
		return ChargeResult{RequestedTicks: ticks}, ErrNoSession
	}
	if player.session.Status == SessionPaused {
		return ChargeResult{RequestedTicks: ticks}, ErrSessionPaused
	}
	if ticks <= 0 {
		return ChargeResult{RequestedTicks: ticks}, ErrInvalidTicks
	}

	dailyRemaining := m.cfg.DailyBudgetTicks - player.usage
	sessionRemaining := m.cfg.SessionBudgetTicks - player.session.ChargedTicks
	charged := minInt64(ticks, dailyRemaining, sessionRemaining)
	if charged < 0 {
		charged = 0
	}

	player.usage += charged
	player.session.ChargedTicks += charged
	remaining := m.cfg.DailyBudgetTicks - player.usage

	warnings := m.collectWarnings(player, remaining)
	result := ChargeResult{
		RequestedTicks: ticks,
		ChargedTicks:   charged,
		RemainingTicks: remaining,
		Warnings:       warnings,
	}

	if player.usage >= m.cfg.DailyBudgetTicks {
		player.session.Status = SessionEnded
		player.session.EndReason = EndReasonDailyBudget
		result.SessionEnded = true
		result.EndReason = EndReasonDailyBudget
	} else if player.session.ChargedTicks >= m.cfg.SessionBudgetTicks {
		player.session.Status = SessionEnded
		player.session.EndReason = EndReasonSessionBudget
		result.SessionEnded = true
		result.EndReason = EndReasonSessionBudget
	}

	return result, nil
}

func minInt64(values ...int64) int64 {
	minimum := values[0]
	for _, value := range values[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return minimum
}

func (m *PlaytimeBudgetMeter) collectWarnings(player *playerState, remaining int64) []int64 {
	warnings := make([]int64, 0)
	for _, threshold := range m.cfg.WarningAtTicks {
		if _, triggered := player.warned[threshold]; triggered {
			continue
		}
		if remaining <= threshold {
			player.warned[threshold] = struct{}{}
			warnings = append(warnings, threshold)
		}
	}
	return warnings
}

// PauseSession pauses the active session of one player.
func (m *PlaytimeBudgetMeter) PauseSession(playerID string) (PlaySession, error) {
	if err := validateConfig(m.cfg); err != nil {
		return PlaySession{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists || player.session == nil || player.session.Status == SessionEnded {
		return PlaySession{}, ErrNoSession
	}
	if player.session.Status == SessionPaused {
		return PlaySession{}, ErrSessionPaused
	}

	player.session.Status = SessionPaused
	return *player.session, nil
}

// ResumeSession resumes a paused session.
func (m *PlaytimeBudgetMeter) ResumeSession(playerID string) (PlaySession, error) {
	if err := validateConfig(m.cfg); err != nil {
		return PlaySession{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists || player.session == nil || player.session.Status == SessionEnded {
		return PlaySession{}, ErrNoSession
	}
	if player.session.Status == SessionActive {
		return PlaySession{}, ErrSessionActive
	}

	player.session.Status = SessionActive
	return *player.session, nil
}

// EndSession ends the current session on player request.
func (m *PlaytimeBudgetMeter) EndSession(playerID string) (PlaySession, error) {
	if err := validateConfig(m.cfg); err != nil {
		return PlaySession{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists || player.session == nil || player.session.Status == SessionEnded {
		return PlaySession{}, ErrNoSession
	}

	player.session.Status = SessionEnded
	player.session.EndReason = EndReasonPlayerEnd
	return *player.session, nil
}

// SessionOf returns the latest session of one player.
func (m *PlaytimeBudgetMeter) SessionOf(playerID string) (PlaySession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists || player.session == nil {
		return PlaySession{}, false
	}
	return *player.session, true
}

// UsageOf returns the ticks consumed on the current logical day.
func (m *PlaytimeBudgetMeter) UsageOf(playerID string) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists {
		return 0, false
	}
	return player.usage, true
}

// RemainingOf returns the daily budget left for one player.
func (m *PlaytimeBudgetMeter) RemainingOf(playerID string) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	player, exists := m.players[playerID]
	if !exists {
		return 0, false
	}
	return m.cfg.DailyBudgetTicks - player.usage, true
}

// PlayerCount returns how many players have a recorded budget.
func (m *PlaytimeBudgetMeter) PlayerCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.players)
}

// Snapshot exports the whole meter state.
func (m *PlaytimeBudgetMeter) Snapshot() ([]byte, error) {
	if err := validateConfig(m.cfg); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	payload := snapshotPayload{
		Version: snapshotVersion,
		Day:     m.day,
		DaySet:  m.daySet,
		Players: make(map[string]snapshotPlayer, len(m.players)),
	}

	for playerID, player := range m.players {
		warnings := make([]int64, 0, len(player.warned))
		for _, threshold := range m.cfg.WarningAtTicks {
			if _, triggered := player.warned[threshold]; triggered {
				warnings = append(warnings, threshold)
			}
		}

		var session *PlaySession
		if player.session != nil {
			sessionCopy := *player.session
			session = &sessionCopy
		}
		payload.Players[playerID] = snapshotPlayer{
			Usage:            player.usage,
			WarnedThresholds: warnings,
			Session:          session,
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(raw)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Data:     raw,
		Checksum: hex.EncodeToString(sum[:]),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole meter state from a snapshot.
func (m *PlaytimeBudgetMeter) Restore(data []byte) error {
	if err := validateConfig(m.cfg); err != nil {
		return err
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Data) == 0 {
		return ErrBadSnapshot
	}

	sum := sha256.Sum256(envelope.Data)
	if hex.EncodeToString(sum[:]) != envelope.Checksum {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload, m.cfg); err != nil {
		return ErrBadSnapshot
	}

	restoredPlayers := make(map[string]*playerState, len(payload.Players))
	for playerID, playerSnapshot := range payload.Players {
		warned := make(map[int64]struct{}, len(playerSnapshot.WarnedThresholds))
		for _, threshold := range playerSnapshot.WarnedThresholds {
			warned[threshold] = struct{}{}
		}
		session := *playerSnapshot.Session
		restoredPlayers[playerID] = &playerState{
			usage:   playerSnapshot.Usage,
			warned:  warned,
			session: &session,
		}
	}

	m.mu.Lock()
	m.day = payload.Day
	m.daySet = payload.DaySet
	m.players = restoredPlayers
	m.mu.Unlock()
	return nil
}

func validateSnapshot(payload snapshotPayload, cfg PlaytimeConfig) error {
	if payload.Version != snapshotVersion || payload.Day < 0 {
		return ErrBadSnapshot
	}
	if !payload.DaySet && (payload.Day != 0 || len(payload.Players) != 0) {
		return ErrBadSnapshot
	}
	if len(payload.Players) > cfg.MaxPlayers {
		return ErrBadSnapshot
	}

	warningIndex := make(map[int64]struct{}, len(cfg.WarningAtTicks))
	for _, threshold := range cfg.WarningAtTicks {
		warningIndex[threshold] = struct{}{}
	}

	for playerID, playerSnapshot := range payload.Players {
		if strings.TrimSpace(playerID) == "" {
			return ErrBadSnapshot
		}
		if playerSnapshot.Usage < 0 || playerSnapshot.Usage > cfg.DailyBudgetTicks {
			return ErrBadSnapshot
		}

		seenWarnings := make(map[int64]struct{}, len(playerSnapshot.WarnedThresholds))
		for _, threshold := range playerSnapshot.WarnedThresholds {
			if _, valid := warningIndex[threshold]; !valid {
				return ErrBadSnapshot
			}
			if _, duplicate := seenWarnings[threshold]; duplicate {
				return ErrBadSnapshot
			}
			seenWarnings[threshold] = struct{}{}
			if playerSnapshot.Usage < cfg.DailyBudgetTicks-threshold {
				return ErrBadSnapshot
			}
		}
		for _, threshold := range cfg.WarningAtTicks {
			if playerSnapshot.Usage >= cfg.DailyBudgetTicks-threshold {
				if _, triggered := seenWarnings[threshold]; !triggered {
					return ErrBadSnapshot
				}
			}
		}

		session := playerSnapshot.Session
		if session == nil || session.PlayerID != playerID {
			return ErrBadSnapshot
		}
		if session.Day < 0 || session.Day > payload.Day {
			return ErrBadSnapshot
		}
		if session.ChargedTicks < 0 || session.ChargedTicks > cfg.SessionBudgetTicks {
			return ErrBadSnapshot
		}

		switch session.Status {
		case SessionActive, SessionPaused:
			if session.EndReason != "" || session.Day != payload.Day ||
				session.ChargedTicks >= cfg.SessionBudgetTicks ||
				playerSnapshot.Usage >= cfg.DailyBudgetTicks ||
				playerSnapshot.Usage < session.ChargedTicks {
				return ErrBadSnapshot
			}
		case SessionEnded:
			switch session.EndReason {
			case EndReasonSessionBudget:
				if session.ChargedTicks != cfg.SessionBudgetTicks {
					return ErrBadSnapshot
				}
				if session.Day == payload.Day && playerSnapshot.Usage < session.ChargedTicks {
					return ErrBadSnapshot
				}
			case EndReasonDailyBudget:
				if playerSnapshot.Usage != cfg.DailyBudgetTicks {
					return ErrBadSnapshot
				}
				if session.Day == payload.Day && session.ChargedTicks > playerSnapshot.Usage {
					return ErrBadSnapshot
				}
			case EndReasonPlayerEnd:
				if session.Day == payload.Day && playerSnapshot.Usage < session.ChargedTicks {
					return ErrBadSnapshot
				}
			case EndReasonDayRollover:
				if session.Day >= payload.Day || playerSnapshot.Usage != 0 ||
					len(playerSnapshot.WarnedThresholds) != 0 {
					return ErrBadSnapshot
				}
			default:
				return ErrBadSnapshot
			}

			if session.Day < payload.Day && playerSnapshot.Usage != 0 {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}

	return nil
}
