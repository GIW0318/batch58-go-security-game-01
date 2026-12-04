package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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
	cfg      LoadoutConfig
	mu       sync.Mutex
	catalog  map[string]Item
	backpack map[string]Item
	slots    map[string]Item
}

// NewLoadoutSwapArbiter builds an empty loadout with the given limits.
func NewLoadoutSwapArbiter(cfg LoadoutConfig) *LoadoutSwapArbiter {
	if cfg.BackpackSlots < 0 {
		cfg.BackpackSlots = 0
	}
	if cfg.MaxEquippedWeight < 0 {
		cfg.MaxEquippedWeight = 0
	}
	return &LoadoutSwapArbiter{
		cfg:      cfg,
		catalog:  make(map[string]Item),
		backpack: make(map[string]Item),
		slots:    make(map[string]Item),
	}
}

// Config returns the limits the arbiter was built with.
func (a *LoadoutSwapArbiter) Config() LoadoutConfig {
	return a.cfg
}

// RegisterItem adds one item definition to the catalog.
func (a *LoadoutSwapArbiter) RegisterItem(item Item) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := validateItem(item); err != nil {
		return err
	}
	if _, ok := a.catalog[item.ItemID]; ok {
		return ErrItemExists
	}
	a.catalog[item.ItemID] = item
	return nil
}

// AddToBackpack places one unit of a registered item into the backpack.
func (a *LoadoutSwapArbiter) AddToBackpack(itemID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	item, ok := a.catalog[itemID]
	if !ok {
		return ErrUnknownItem
	}
	if a.equippedLocked(itemID) {
		return ErrItemEquipped
	}
	if _, ok := a.backpack[itemID]; ok {
		return ErrItemExists
	}
	if len(a.backpack) >= a.cfg.BackpackSlots {
		return ErrBackpackFull
	}
	a.backpack[itemID] = item
	return nil
}

// BackpackCount returns how many items the backpack holds.
func (a *LoadoutSwapArbiter) BackpackCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.backpack)
}

// Equip moves one backpack item into its slot as a single transaction.
func (a *LoadoutSwapArbiter) Equip(itemID string) (SwapResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.equippedLocked(itemID) {
		return SwapResult{}, ErrAlreadyEquipped
	}
	item, ok := a.backpack[itemID]
	if !ok {
		return SwapResult{}, ErrItemNotInBackpack
	}

	// Preflight: collect every item this swap displaces.
	var displaced []Item
	if item.Slot == SlotOffHand {
		if main, ok := a.slots[SlotMainHand]; ok && main.TwoHanded {
			return SwapResult{}, ErrOffHandConflict
		}
	}
	if old, ok := a.slots[item.Slot]; ok {
		displaced = append(displaced, old)
	}
	if item.TwoHanded {
		if off, ok := a.slots[SlotOffHand]; ok {
			displaced = append(displaced, off)
		}
	}

	// Preflight: the displaced items must fit once the equipped item leaves.
	freeSlots := a.cfg.BackpackSlots - (len(a.backpack) - 1)
	if len(displaced) > freeSlots {
		return SwapResult{}, ErrBackpackFull
	}

	// Preflight: the post-swap equipped load must stay within the limit.
	newWeight := a.equippedWeightLocked() + item.Weight
	for _, old := range displaced {
		newWeight -= old.Weight
	}
	if newWeight > a.cfg.MaxEquippedWeight {
		return SwapResult{}, ErrLoadLimit
	}

	// Commit: all checks passed, apply the swap in one shot.
	delete(a.backpack, itemID)
	for _, old := range displaced {
		delete(a.slots, old.Slot)
		a.backpack[old.ItemID] = old
	}
	a.slots[item.Slot] = item

	return SwapResult{Equipped: item, Displaced: displaced, EquippedWeight: newWeight}, nil
}

// Unequip moves one slot item back into the backpack.
func (a *LoadoutSwapArbiter) Unequip(slot string) (SwapResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validSlot(slot) {
		return SwapResult{}, ErrInvalidSlot
	}
	item, ok := a.slots[slot]
	if !ok {
		return SwapResult{}, ErrSlotEmpty
	}
	if len(a.backpack) >= a.cfg.BackpackSlots {
		return SwapResult{}, ErrBackpackFull
	}
	delete(a.slots, slot)
	a.backpack[item.ItemID] = item
	return SwapResult{Equipped: item, EquippedWeight: a.equippedWeightLocked()}, nil
}

// Equipped returns the item in one slot.
func (a *LoadoutSwapArbiter) Equipped(slot string) (Item, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	item, ok := a.slots[slot]
	return item, ok
}

// InBackpack reports whether one item currently sits in the backpack.
func (a *LoadoutSwapArbiter) InBackpack(itemID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.backpack[itemID]
	return ok
}

// EquippedWeight returns the total weight of the equipped items.
func (a *LoadoutSwapArbiter) EquippedWeight() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.equippedWeightLocked()
}

// Stats returns the summed power and guard of the equipped items.
func (a *LoadoutSwapArbiter) Stats() LoadoutStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := LoadoutStats{}
	for _, item := range a.slots {
		stats.Power += item.Power
		stats.Guard += item.Guard
		stats.Weight += item.Weight
	}
	return stats
}

// loadoutSnapshot is the serialized form of the whole loadout state.
type loadoutSnapshot struct {
	Catalog  []Item            `json:"catalog"`
	Backpack []string          `json:"backpack"`
	Slots    map[string]string `json:"slots"`
}

// Snapshot exports the catalog, backpack and equipment slots.
func (a *LoadoutSwapArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := loadoutSnapshot{
		Catalog:  make([]Item, 0, len(a.catalog)),
		Backpack: make([]string, 0, len(a.backpack)),
		Slots:    make(map[string]string, len(a.slots)),
	}
	for _, item := range a.catalog {
		snap.Catalog = append(snap.Catalog, item)
	}
	sort.Slice(snap.Catalog, func(i, j int) bool { return snap.Catalog[i].ItemID < snap.Catalog[j].ItemID })
	for itemID := range a.backpack {
		snap.Backpack = append(snap.Backpack, itemID)
	}
	sort.Strings(snap.Backpack)
	for slot, item := range a.slots {
		snap.Slots[slot] = item.ItemID
	}
	return json.Marshal(snap)
}

// Restore replaces the catalog, backpack and slots from a snapshot.
func (a *LoadoutSwapArbiter) Restore(data []byte) error {
	var snap loadoutSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	// Rebuild and validate everything before touching the live state.
	catalog := make(map[string]Item, len(snap.Catalog))
	for _, item := range snap.Catalog {
		if err := validateItem(item); err != nil {
			return ErrBadSnapshot
		}
		if _, ok := catalog[item.ItemID]; ok {
			return ErrBadSnapshot
		}
		catalog[item.ItemID] = item
	}

	backpack := make(map[string]Item, len(snap.Backpack))
	for _, itemID := range snap.Backpack {
		item, ok := catalog[itemID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, dup := backpack[itemID]; dup {
			return ErrBadSnapshot
		}
		backpack[itemID] = item
	}

	slots := make(map[string]Item, len(snap.Slots))
	for slot, itemID := range snap.Slots {
		if !validSlot(slot) {
			return ErrBadSnapshot
		}
		item, ok := catalog[itemID]
		if !ok || item.Slot != slot {
			return ErrBadSnapshot
		}
		if _, dup := backpack[itemID]; dup {
			return ErrBadSnapshot
		}
		if _, dup := slots[slot]; dup {
			return ErrBadSnapshot
		}
		slots[slot] = item
	}
	if main, ok := slots[SlotMainHand]; ok && main.TwoHanded {
		if _, conflict := slots[SlotOffHand]; conflict {
			return ErrBadSnapshot
		}
	}

	// Re-validate against this instance's limits.
	if len(backpack) > a.cfg.BackpackSlots {
		return ErrBadSnapshot
	}
	weight := 0
	for _, item := range slots {
		weight += item.Weight
	}
	if weight > a.cfg.MaxEquippedWeight {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.catalog = catalog
	a.backpack = backpack
	a.slots = slots
	return nil
}

// equippedLocked reports whether the item currently occupies a slot.
func (a *LoadoutSwapArbiter) equippedLocked(itemID string) bool {
	for _, item := range a.slots {
		if item.ItemID == itemID {
			return true
		}
	}
	return false
}

// equippedWeightLocked sums the weight of all equipped items.
func (a *LoadoutSwapArbiter) equippedWeightLocked() int {
	weight := 0
	for _, item := range a.slots {
		weight += item.Weight
	}
	return weight
}

// validSlot reports whether the slot is one of the four equipment slots.
func validSlot(slot string) bool {
	switch slot {
	case SlotMainHand, SlotOffHand, SlotHead, SlotBody:
		return true
	}
	return false
}

// validateItem enforces the catalog invariants for one item.
func validateItem(item Item) error {
	if item.ItemID == "" {
		return ErrInvalidItem
	}
	if !validSlot(item.Slot) {
		return ErrInvalidItem
	}
	if item.TwoHanded && item.Slot != SlotMainHand {
		return ErrInvalidItem
	}
	if item.Power < 0 || item.Guard < 0 || item.Weight < 0 {
		return ErrInvalidItem
	}
	return nil
}
