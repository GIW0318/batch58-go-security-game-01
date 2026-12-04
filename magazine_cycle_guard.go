package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MagazineCycleGuard owns one weapon's chamber, magazine and reserve.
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
	return nil, errNotImplemented
}

// Config returns the limits the guard was built with.
func (g *MagazineCycleGuard) Config() MagazineConfig {
	return g.cfg
}

// Tick returns the current logical tick.
func (g *MagazineCycleGuard) Tick() int64 {
	return 0
}

// Load adds reserve rounds of one ammo type within the reserve limits.
func (g *MagazineCycleGuard) Load(ammoType string, rounds int) error {
	return errNotImplemented
}

// SelectAmmo chooses the ammo type used by the next reload.
func (g *MagazineCycleGuard) SelectAmmo(ammoType string) error {
	return errNotImplemented
}

// Fire consumes up to the requested rounds within the tick budget.
func (g *MagazineCycleGuard) Fire(shots int) (FireResult, error) {
	return FireResult{}, errNotImplemented
}

// BeginReload starts a timed reload when the magazine is not full.
func (g *MagazineCycleGuard) BeginReload() error {
	return errNotImplemented
}

// Advance moves the logical tick and settles a completed reload.
func (g *MagazineCycleGuard) Advance(ticks int) error {
	return errNotImplemented
}

// State returns the current feeding state.
func (g *MagazineCycleGuard) State() WeaponState {
	return WeaponState{}
}

// Stats returns cumulative feeding counters.
func (g *MagazineCycleGuard) Stats() MagazineStats {
	return MagazineStats{}
}

// Snapshot serialises the feeding state and counters.
func (g *MagazineCycleGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the feeding state from a snapshot.
func (g *MagazineCycleGuard) Restore(data []byte) error {
	return errNotImplemented
}
