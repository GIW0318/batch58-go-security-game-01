package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Sentinel errors reported by the magazine cycle guard.
var (
	ErrInvalidConfig   = errors.New("invalid magazine configuration")
	ErrInvalidAmmo     = errors.New("invalid ammo type")
	ErrInvalidShot     = errors.New("invalid shot count")
	ErrReloading       = errors.New("weapon is reloading")
	ErrMagazineFull    = errors.New("magazine already full")
	ErrNoReserve       = errors.New("no reserve rounds of that type")
	ErrNoAmmoType      = errors.New("no ammo type selected")
	ErrAmmoLocked      = errors.New("ammo type cannot change while rounds remain")
	ErrEmpty           = errors.New("weapon is empty")
	ErrFireBudget      = errors.New("shot budget for this tick exhausted")
	ErrReserveLimit    = errors.New("reserve limit reached")
	ErrTickNotAdvanced = errors.New("tick must advance")
	ErrBadSnapshot     = errors.New("malformed magazine snapshot")
)

// snapshotVersion is the only serialisation format understood by Restore.
const snapshotVersion = 1

// MagazineConfig carries the magazine and reserve limits.
type MagazineConfig struct {
	MagazineSize      int
	ReloadTicks       int
	MaxShotsPerTick   int
	MaxReservePerType int
	MaxReserveTotal   int
}

// WeaponState is the full feeding state at the current tick.
type WeaponState struct {
	Tick            int64
	Chambered       int
	Magazine        int
	AmmoType        string
	Reloading       bool
	ReloadRemaining int
	Reserve         map[string]int
	ShotsThisTick   int
}

// FireResult reports one fire attempt.
type FireResult struct {
	Fired     int
	Remaining int
	Empty     bool
	Tick      int64
}

// MagazineStats holds cumulative feeding counters.
type MagazineStats struct {
	Loaded   int
	Fired    int
	Reloads  int
	DryFires int
	Tick     int64
}

// snapshotData is the JSON envelope persisted by Snapshot and consumed by
// Restore. The wire format is internal; only round-trip fidelity and
// malformed-input rejection are part of the contract.
type snapshotData struct {
	Version         int            `json:"version"`
	Tick            int64          `json:"tick"`
	Chambered       int            `json:"chambered"`
	Magazine        int            `json:"magazine"`
	AmmoType        string         `json:"ammoType"`
	Reloading       bool           `json:"reloading"`
	ReloadRemaining int            `json:"reloadRemaining"`
	Reserve         map[string]int `json:"reserve"`
	ShotsThisTick   int            `json:"shotsThisTick"`
	Loaded          int            `json:"loaded"`
	Fired           int            `json:"fired"`
	Reloads         int            `json:"reloads"`
	DryFires        int            `json:"dryFires"`
}

// MagazineCycleGuard owns one weapon's chamber, magazine and reserve.
//
// Every state transition is settled under a single mutex so Load,
// SelectAmmo, Fire, BeginReload, Advance, Snapshot and Restore are mutually
// atomic. Logical ticks, never wall-clock time, drive reload progress and
// the per-tick shot budget.
type MagazineCycleGuard struct {
	cfg             MagazineConfig
	mu              sync.Mutex
	tick            int64
	chambered       int
	magazine        int
	ammoType        string
	reloading       bool
	reloadRemaining int
	reserve         map[string]int
	shotsThisTick   int
	stats           MagazineStats
}

// NewMagazineCycleGuard validates the limits and builds an empty weapon.
func NewMagazineCycleGuard(cfg MagazineConfig) (*MagazineCycleGuard, error) {
	if cfg.MagazineSize <= 0 || cfg.ReloadTicks <= 0 || cfg.MaxShotsPerTick <= 0 ||
		cfg.MaxReservePerType <= 0 || cfg.MaxReserveTotal <= 0 {
		return nil, ErrInvalidConfig
	}
	return &MagazineCycleGuard{
		cfg:     cfg,
		reserve: make(map[string]int),
	}, nil
}

// Config returns the limits the guard was built with.
func (g *MagazineCycleGuard) Config() MagazineConfig {
	return g.cfg
}

// Tick returns the current logical tick.
func (g *MagazineCycleGuard) Tick() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tick
}

// Load adds reserve rounds of one ammo type within the reserve limits.
//
// The per-type and total caps are both checked against the smaller remaining
// room; an over-capacity request is rejected as a whole so no partial write
// is ever visible.
func (g *MagazineCycleGuard) Load(ammoType string, rounds int) error {
	if ammoType == "" || rounds <= 0 {
		return ErrInvalidAmmo
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	current := g.reserve[ammoType]
	total := 0
	for _, count := range g.reserve {
		total += count
	}

	typeRoom := g.cfg.MaxReservePerType - current
	totalRoom := g.cfg.MaxReserveTotal - total
	allowed := typeRoom
	if totalRoom < allowed {
		allowed = totalRoom
	}
	if rounds > allowed {
		return ErrReserveLimit
	}

	g.reserve[ammoType] = current + rounds
	g.stats.Loaded += rounds
	return nil
}

// SelectAmmo chooses the ammo type used by the next reload.
//
// Selection is only possible while the weapon is completely empty (no
// chambered or magazine rounds). A reload in progress always reports
// ErrReloading.
func (g *MagazineCycleGuard) SelectAmmo(ammoType string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.reloading {
		return ErrReloading
	}
	if g.chambered > 0 || g.magazine > 0 {
		return ErrAmmoLocked
	}
	if ammoType == "" || g.reserve[ammoType] <= 0 {
		return ErrNoReserve
	}

	g.ammoType = ammoType
	return nil
}

// Fire consumes up to the requested rounds within the tick budget.
//
// The chambered round is spent first, then the magazine. A request that
// exceeds the remaining per-tick budget is rejected in full before any round
// is consumed. When fewer rounds are available than requested, every
// remaining round is fired and the result is marked empty. Rejected or dry
// attempts never advance the shot counter or consume budget.
func (g *MagazineCycleGuard) Fire(shots int) (FireResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := FireResult{Tick: g.tick}

	if g.reloading {
		return result, ErrReloading
	}
	if shots <= 0 {
		return result, ErrInvalidShot
	}
	if g.chambered == 0 && g.magazine == 0 {
		g.stats.DryFires++
		result.Empty = true
		return result, ErrEmpty
	}

	budgetRemaining := g.cfg.MaxShotsPerTick - g.shotsThisTick
	if shots > budgetRemaining {
		return result, ErrFireBudget
	}

	fired := 0
	requested := shots

	// Spend the single chambered round first.
	if g.chambered > 0 {
		g.chambered = 0
		fired++
		requested--
	}

	// Spend the rest from the magazine.
	if requested > 0 && g.magazine > 0 {
		take := requested
		if take > g.magazine {
			take = g.magazine
		}
		g.magazine -= take
		fired += take
		requested -= take
	}

	// Cycling the action chambers the next round while any remain, leaving
	// the weapon ready with one chambered round. This only moves rounds
	// inside the weapon and never changes the total ammunition count.
	if g.chambered == 0 && g.magazine > 0 {
		g.chambered = 1
		g.magazine--
	}

	g.shotsThisTick += fired
	g.stats.Fired += fired

	remaining := g.chambered + g.magazine
	result.Fired = fired
	result.Remaining = remaining
	result.Empty = remaining == 0
	return result, nil
}

// BeginReload starts a timed reload when the magazine is not full.
//
// Starting a reload only registers the remaining logical ticks; reserve
// rounds are not moved until the reload completes.
func (g *MagazineCycleGuard) BeginReload() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.reloading {
		return ErrReloading
	}
	if g.magazine >= g.cfg.MagazineSize {
		return ErrMagazineFull
	}
	if g.ammoType == "" {
		return ErrNoAmmoType
	}
	if g.reserve[g.ammoType] <= 0 {
		return ErrNoReserve
	}

	g.reloading = true
	g.reloadRemaining = g.cfg.ReloadTicks
	return nil
}

// Advance moves the logical tick forward by ticks and settles at most one
// completed reload. Zero or negative steps are rejected without state change.
// Advancing clears the per-tick shot counter but leaves ammunition where it
// is; only a settling reload transfers reserve rounds into the magazine.
func (g *MagazineCycleGuard) Advance(ticks int) error {
	if ticks <= 0 {
		return ErrTickNotAdvanced
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.tick += int64(ticks)
	g.shotsThisTick = 0

	if g.reloading {
		if ticks >= g.reloadRemaining {
			g.completeReloadLocked()
		} else {
			g.reloadRemaining -= ticks
		}
	}
	return nil
}

// completeReloadLocked settles the active reload exactly once: it fills the
// magazine gap from the selected type's reserve, deducting precisely the
// transferred rounds. The caller must hold g.mu.
func (g *MagazineCycleGuard) completeReloadLocked() {
	gap := g.cfg.MagazineSize - g.magazine
	if gap < 0 {
		gap = 0
	}

	available := g.reserve[g.ammoType]
	take := gap
	if take > available {
		take = available
	}
	if take > 0 {
		g.magazine += take
		g.reserve[g.ammoType] = available - take
	}

	g.reloading = false
	g.reloadRemaining = 0
	g.stats.Reloads++
}

// State returns a copy of the current feeding state; the reserve map is a
// fresh copy so callers cannot mutate guard internals.
func (g *MagazineCycleGuard) State() WeaponState {
	g.mu.Lock()
	defer g.mu.Unlock()

	reserve := make(map[string]int, len(g.reserve))
	for ammoType, count := range g.reserve {
		reserve[ammoType] = count
	}

	return WeaponState{
		Tick:            g.tick,
		Chambered:       g.chambered,
		Magazine:        g.magazine,
		AmmoType:        g.ammoType,
		Reloading:       g.reloading,
		ReloadRemaining: g.reloadRemaining,
		Reserve:         reserve,
		ShotsThisTick:   g.shotsThisTick,
	}
}

// Stats returns a copy of the cumulative feeding counters.
func (g *MagazineCycleGuard) Stats() MagazineStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Tick = g.tick
	return stats
}

// Snapshot serialises the feeding state and cumulative counters.
func (g *MagazineCycleGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := snapshotData{
		Version:         snapshotVersion,
		Tick:            g.tick,
		Chambered:       g.chambered,
		Magazine:        g.magazine,
		AmmoType:        g.ammoType,
		Reloading:       g.reloading,
		ReloadRemaining: g.reloadRemaining,
		Reserve:         make(map[string]int, len(g.reserve)),
		ShotsThisTick:   g.shotsThisTick,
		Loaded:          g.stats.Loaded,
		Fired:           g.stats.Fired,
		Reloads:         g.stats.Reloads,
		DryFires:        g.stats.DryFires,
	}
	for ammoType, count := range g.reserve {
		snapshot.Reserve[ammoType] = count
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the feeding state from a snapshot. Any malformed or
// inconsistent payload is rejected with ErrBadSnapshot before the live state
// is touched, so a failed restore leaves the guard unchanged.
func (g *MagazineCycleGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot, g.cfg); err != nil {
		return ErrBadSnapshot
	}

	reserve := make(map[string]int, len(snapshot.Reserve))
	for ammoType, count := range snapshot.Reserve {
		reserve[ammoType] = count
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.tick = snapshot.Tick
	g.chambered = snapshot.Chambered
	g.magazine = snapshot.Magazine
	g.ammoType = snapshot.AmmoType
	g.reloading = snapshot.Reloading
	g.reloadRemaining = snapshot.ReloadRemaining
	g.reserve = reserve
	g.shotsThisTick = snapshot.ShotsThisTick
	g.stats = MagazineStats{
		Loaded:   snapshot.Loaded,
		Fired:    snapshot.Fired,
		Reloads:  snapshot.Reloads,
		DryFires: snapshot.DryFires,
		Tick:     snapshot.Tick,
	}
	return nil
}

// validateSnapshot checks that a decoded snapshot is structurally complete
// and consistent with the guard configuration. It runs without the guard
// lock because cfg is immutable after construction.
func validateSnapshot(snapshot *snapshotData, cfg MagazineConfig) error {
	if snapshot.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if snapshot.Tick < 0 {
		return errors.New("negative tick")
	}
	if snapshot.Chambered != 0 && snapshot.Chambered != 1 {
		return errors.New("invalid chambered count")
	}
	if snapshot.Magazine < 0 || snapshot.Magazine > cfg.MagazineSize {
		return errors.New("invalid magazine count")
	}
	if snapshot.ShotsThisTick < 0 || snapshot.ShotsThisTick > cfg.MaxShotsPerTick {
		return errors.New("invalid shots this tick")
	}
	if snapshot.ReloadRemaining < 0 || snapshot.ReloadRemaining > cfg.ReloadTicks {
		return errors.New("invalid reload remaining")
	}
	if snapshot.Reloading != (snapshot.ReloadRemaining > 0) {
		return errors.New("reload flag and remaining ticks disagree")
	}
	if snapshot.Loaded < 0 || snapshot.Fired < 0 || snapshot.Reloads < 0 || snapshot.DryFires < 0 {
		return errors.New("invalid cumulative counters")
	}

	totalReserve := 0
	for ammoType, count := range snapshot.Reserve {
		if ammoType == "" {
			return errors.New("empty reserve ammo type")
		}
		if count < 0 || count > cfg.MaxReservePerType {
			return errors.New("invalid reserve count")
		}
		totalReserve += count
	}
	if totalReserve > cfg.MaxReserveTotal {
		return errors.New("reserve total exceeds limit")
	}

	if snapshot.Reloading && (snapshot.AmmoType == "" || snapshot.Reserve[snapshot.AmmoType] <= 0) {
		return errors.New("reloading without a selected type and reserve")
	}
	return nil
}
