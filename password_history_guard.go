package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the password history guard.
var (
	ErrInvalidConfig = errors.New("invalid password history config")
	ErrInvalidUser   = errors.New("invalid user id")
	ErrInvalidDigest = errors.New("invalid password digest")
	ErrInvalidTick   = errors.New("invalid change tick")
	ErrUserExists    = errors.New("user already registered")
	ErrUserNotFound  = errors.New("user not found")
	ErrUserLimit     = errors.New("user limit reached")
	ErrTickOrder     = errors.New("change tick did not advance")
	ErrReuse         = errors.New("password digest was used recently")
	ErrTooSoon       = errors.New("minimum password age not reached")
	ErrBadSnapshot   = errors.New("malformed password snapshot")
)

// PasswordConfig carries the history depth, the minimum and maximum password
// age and the user limit.
type PasswordConfig struct {
	HistoryDepth int
	MinAgeTicks  int64
	MaxAgeTicks  int64
	MaxUsers     int
}

// PasswordRecord is the current password state of one user.
type PasswordRecord struct {
	UserID        string
	Generation    int
	CurrentDigest string
	History       []string
	ChangedTick   int64
	ForceResets   int
}

// PasswordHistoryGuard owns per-user password history and the minimum and
// maximum age rules.
type PasswordHistoryGuard struct {
	mu    sync.RWMutex
	cfg   PasswordConfig
	users map[string]PasswordRecord
}

// NewPasswordHistoryGuard builds an empty guard.
func NewPasswordHistoryGuard(cfg PasswordConfig) *PasswordHistoryGuard {
	return &PasswordHistoryGuard{
		cfg:   cfg,
		users: make(map[string]PasswordRecord),
	}
}

// Config returns the guard configuration.
func (g *PasswordHistoryGuard) Config() PasswordConfig {
	return g.cfg
}

// Register records the first password of one user.
func (g *PasswordHistoryGuard) Register(userID, digest string, tick int64) (PasswordRecord, error) {
	if err := validateConfig(g.cfg); err != nil {
		return PasswordRecord{}, err
	}
	if err := validateIdentityInput(userID, digest, tick); err != nil {
		return PasswordRecord{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.users[userID]; exists {
		return PasswordRecord{}, ErrUserExists
	}
	if len(g.users) >= g.cfg.MaxUsers {
		return PasswordRecord{}, ErrUserLimit
	}

	record := PasswordRecord{
		UserID:        userID,
		Generation:    1,
		CurrentDigest: digest,
		History:       make([]string, 0),
		ChangedTick:   tick,
		ForceResets:   0,
	}
	g.users[userID] = record
	return cloneRecord(record), nil
}

// Change replaces the password after all age and reuse checks pass.
func (g *PasswordHistoryGuard) Change(userID, digest string, tick int64) (PasswordRecord, error) {
	if err := validateConfig(g.cfg); err != nil {
		return PasswordRecord{}, err
	}
	if err := validateIdentityInput(userID, digest, tick); err != nil {
		return PasswordRecord{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.users[userID]
	if !ok {
		return PasswordRecord{}, ErrUserNotFound
	}
	if tick <= record.ChangedTick {
		return PasswordRecord{}, ErrTickOrder
	}
	if digest == record.CurrentDigest || containsDigest(record.History, digest) {
		return PasswordRecord{}, ErrReuse
	}
	if tick-record.ChangedTick < g.cfg.MinAgeTicks {
		return PasswordRecord{}, ErrTooSoon
	}

	record = commitReplacement(record, digest, tick, g.cfg.HistoryDepth, false)
	g.users[userID] = record
	return cloneRecord(record), nil
}

// ForceReset replaces the password without the minimum age check.
func (g *PasswordHistoryGuard) ForceReset(userID, digest string, tick int64) (PasswordRecord, error) {
	if err := validateConfig(g.cfg); err != nil {
		return PasswordRecord{}, err
	}
	if err := validateIdentityInput(userID, digest, tick); err != nil {
		return PasswordRecord{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.users[userID]
	if !ok {
		return PasswordRecord{}, ErrUserNotFound
	}
	if tick <= record.ChangedTick {
		return PasswordRecord{}, ErrTickOrder
	}
	if digest == record.CurrentDigest || containsDigest(record.History, digest) {
		return PasswordRecord{}, ErrReuse
	}

	record = commitReplacement(record, digest, tick, g.cfg.HistoryDepth, true)
	g.users[userID] = record
	return cloneRecord(record), nil
}

// RecordOf returns a copy of the stored record.
func (g *PasswordHistoryGuard) RecordOf(userID string) (PasswordRecord, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	record, ok := g.users[userID]
	if !ok {
		return PasswordRecord{}, false
	}
	return cloneRecord(record), true
}

// HistoryOf returns the retired digests from oldest to newest.
func (g *PasswordHistoryGuard) HistoryOf(userID string) ([]string, error) {
	if err := validateConfig(g.cfg); err != nil {
		return nil, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	record, ok := g.users[userID]
	if !ok {
		return nil, ErrUserNotFound
	}
	return cloneStrings(record.History), nil
}

// NeedsChange reports whether the maximum password age has been reached.
func (g *PasswordHistoryGuard) NeedsChange(userID string, tick int64) (bool, error) {
	if err := validateConfig(g.cfg); err != nil {
		return false, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	record, ok := g.users[userID]
	if !ok {
		return false, ErrUserNotFound
	}
	return passwordExpired(record, g.cfg, tick), nil
}

// ExpiredUsers lists the users needing a change at the given tick.
func (g *PasswordHistoryGuard) ExpiredUsers(tick int64) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	users := make([]string, 0, len(g.users))
	for userID, record := range g.users {
		if passwordExpired(record, g.cfg, tick) {
			users = append(users, userID)
		}
	}
	sort.Strings(users)
	return users
}

// UserCount returns the number of registered users.
func (g *PasswordHistoryGuard) UserCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.users)
}

// Snapshot exports every user record.
func (g *PasswordHistoryGuard) Snapshot() ([]byte, error) {
	if err := validateConfig(g.cfg); err != nil {
		return nil, err
	}

	g.mu.RLock()
	records := make(map[string]PasswordRecord, len(g.users))
	for userID, record := range g.users {
		records[userID] = cloneRecord(record)
	}
	g.mu.RUnlock()

	data, err := json.Marshal(records)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces every user record from a snapshot.
func (g *PasswordHistoryGuard) Restore(data []byte) error {
	if err := validateConfig(g.cfg); err != nil {
		return err
	}

	var incoming map[string]PasswordRecord
	if err := json.Unmarshal(data, &incoming); err != nil || incoming == nil {
		return ErrBadSnapshot
	}

	next := make(map[string]PasswordRecord, len(incoming))
	for userID, record := range incoming {
		if err := validateSnapshotRecord(userID, record, g.cfg.HistoryDepth); err != nil {
			return ErrBadSnapshot
		}
		record.History = cloneStrings(record.History)
		next[userID] = record
	}

	g.mu.Lock()
	g.users = next
	g.mu.Unlock()
	return nil
}

func validateConfig(cfg PasswordConfig) error {
	if cfg.HistoryDepth < 1 ||
		cfg.MinAgeTicks < 0 ||
		cfg.MaxAgeTicks < 0 ||
		cfg.MaxUsers < 1 {
		return ErrInvalidConfig
	}
	if cfg.MaxAgeTicks > 0 && cfg.MaxAgeTicks <= cfg.MinAgeTicks {
		return ErrInvalidConfig
	}
	return nil
}

func validateIdentityInput(userID, digest string, tick int64) error {
	if strings.TrimSpace(userID) == "" {
		return ErrInvalidUser
	}
	if strings.TrimSpace(digest) == "" {
		return ErrInvalidDigest
	}
	if tick < 0 {
		return ErrInvalidTick
	}
	return nil
}

func validateSnapshotRecord(userID string, record PasswordRecord, historyDepth int) error {
	if strings.TrimSpace(userID) == "" || record.UserID != userID {
		return ErrBadSnapshot
	}
	if strings.TrimSpace(record.CurrentDigest) == "" {
		return ErrBadSnapshot
	}
	if record.Generation < 1 || record.ChangedTick < 0 || record.ForceResets < 0 {
		return ErrBadSnapshot
	}
	if record.ForceResets > record.Generation-1 {
		return ErrBadSnapshot
	}
	if len(record.History) > historyDepth || len(record.History) > record.Generation-1 {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(record.History))
	for _, digest := range record.History {
		if strings.TrimSpace(digest) == "" || digest == record.CurrentDigest {
			return ErrBadSnapshot
		}
		if _, duplicated := seen[digest]; duplicated {
			return ErrBadSnapshot
		}
		seen[digest] = struct{}{}
	}
	return nil
}

func commitReplacement(record PasswordRecord, digest string, tick int64, historyDepth int, forced bool) PasswordRecord {
	history := append(cloneStrings(record.History), record.CurrentDigest)
	if len(history) > historyDepth {
		history = cloneStrings(history[len(history)-historyDepth:])
	}

	record.History = history
	record.CurrentDigest = digest
	record.Generation++
	record.ChangedTick = tick
	if forced {
		record.ForceResets++
	}
	return record
}

func passwordExpired(record PasswordRecord, cfg PasswordConfig, tick int64) bool {
	if cfg.MaxAgeTicks <= 0 || tick < record.ChangedTick {
		return false
	}
	return tick-record.ChangedTick >= cfg.MaxAgeTicks
}

func containsDigest(history []string, digest string) bool {
	for _, oldDigest := range history {
		if oldDigest == digest {
			return true
		}
	}
	return false
}

func cloneRecord(record PasswordRecord) PasswordRecord {
	record.History = cloneStrings(record.History)
	return record
}

func cloneStrings(values []string) []string {
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}
