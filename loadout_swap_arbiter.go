package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the loadout arbiter.
var (
	ErrInvalidItem       = errors.New("invalid item")
	ErrItemExists        = errors.New("item already registered")
	ErrUnknownItem       = errors.New("unknown item")
	ErrItemEquipped      = errors.New("item currently equipped")
	ErrItemNotInBackpack = errors.New("item not in backpack")
	ErrAlreadyEquipped   = errors.New("item already equipped")
	ErrInvalidSlot       = errors.New("invalid equipment slot")
	ErrBackpackFull      = errors.New("backpack is full")
	ErrOffHandConflict   = errors.New("off hand conflicts with two-handed main hand")
	ErrLoadLimit         = errors.New("equipped load limit exceeded")
	ErrSlotEmpty         = errors.New("equipment slot is empty")
	ErrBadSnapshot       = errors.New("malformed loadout snapshot")
)

// Equipment slots.
const (
	SlotMainHand = "main"
	SlotOffHand  = "off"
	SlotHead     = "head"
	SlotBody     = "body"
)

// LoadoutConfig carries the backpack and equipped-load limits.
type LoadoutConfig struct {
	BackpackSlots     int
	MaxEquippedWeight int
}

// Item is one equippable object known to the arbiter.
type Item struct {
	ItemID    string
	Slot      string
	TwoHanded bool
	Power     int
	Guard     int
	Weight    int
}

// SwapResult reports the item that entered a slot and the items sent back.
type SwapResult struct {
	Equipped       Item
	Displaced      []Item
	EquippedWeight int
}

// LoadoutStats is the derived total of all equipped items.
type LoadoutStats struct {
	Power  int
	Guard  int
	Weight int
}

// LoadoutSwapArbiter owns the backpack, equipment slots and item catalog.
type LoadoutSwapArbiter struct {
	cfg LoadoutConfig
	mu  sync.Mutex
}

// NewLoadoutSwapArbiter builds an empty loadout with the given limits.
func NewLoadoutSwapArbiter(cfg LoadoutConfig) *LoadoutSwapArbiter {
	if cfg.BackpackSlots < 0 {
		cfg.BackpackSlots = 0
	}
	if cfg.MaxEquippedWeight < 0 {
		cfg.MaxEquippedWeight = 0
	}
	return &LoadoutSwapArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *LoadoutSwapArbiter) Config() LoadoutConfig {
	return a.cfg
}

// RegisterItem adds one item definition to the catalog.
func (a *LoadoutSwapArbiter) RegisterItem(item Item) error {
	return errNotImplemented
}

// AddToBackpack places one unit of a registered item into the backpack.
func (a *LoadoutSwapArbiter) AddToBackpack(itemID string) error {
	return errNotImplemented
}

// BackpackCount returns how many items the backpack holds.
func (a *LoadoutSwapArbiter) BackpackCount() int {
	return 0
}

// Equip moves one backpack item into its slot as a single transaction.
func (a *LoadoutSwapArbiter) Equip(itemID string) (SwapResult, error) {
	return SwapResult{}, errNotImplemented
}

// Unequip moves one slot item back into the backpack.
func (a *LoadoutSwapArbiter) Unequip(slot string) (SwapResult, error) {
	return SwapResult{}, errNotImplemented
}

// Equipped returns the item in one slot.
func (a *LoadoutSwapArbiter) Equipped(slot string) (Item, bool) {
	return Item{}, false
}

// InBackpack reports whether one item currently sits in the backpack.
func (a *LoadoutSwapArbiter) InBackpack(itemID string) bool {
	return false
}

// EquippedWeight returns the total weight of the equipped items.
func (a *LoadoutSwapArbiter) EquippedWeight() int {
	return 0
}

// Stats returns the summed power and guard of the equipped items.
func (a *LoadoutSwapArbiter) Stats() LoadoutStats {
	return LoadoutStats{}
}

// Snapshot exports the catalog, backpack and equipment slots.
func (a *LoadoutSwapArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the catalog, backpack and slots from a snapshot.
func (a *LoadoutSwapArbiter) Restore(data []byte) error {
	return errNotImplemented
}
