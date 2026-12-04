package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the loadout ledger.
var (
	ErrInvalidItem     = errors.New("invalid item definition")
	ErrItemExists      = errors.New("item already registered")
	ErrItemLimit       = errors.New("item registration limit reached")
	ErrItemNotFound    = errors.New("item not found")
	ErrOwnerMismatch   = errors.New("item belongs to another player")
	ErrItemHeld        = errors.New("item already held by the player")
	ErrBagFull         = errors.New("backpack slots exhausted")
	ErrWeightBudget    = errors.New("carried weight budget exceeded")
	ErrSlotOccupied    = errors.New("equipment slot occupied")
	ErrSlotMismatch    = errors.New("equipment slot type mismatch")
	ErrNotEquipped     = errors.New("item is not equipped")
	ErrNotHeld         = errors.New("item is not in the backpack")
	ErrInvalidMove     = errors.New("invalid loadout move")
	ErrRequestConflict = errors.New("swap request id reused with different payload")
	ErrInvalidSetRule  = errors.New("invalid set rule")
	ErrSetRuleExists   = errors.New("set rule already registered")
	ErrSetRuleLimit    = errors.New("set rule limit reached")
	ErrBadSnapshot     = errors.New("malformed loadout snapshot")
)

// LedgerConfig carries the hard limits of the loadout ledger.
type LedgerConfig struct {
	MaxItems     int
	BagSlots     int
	WeightBudget int
	MaxReceipts  int
	MaxSetRules  int
}

// ItemDef describes one item owned by one player.
type ItemDef struct {
	ItemID string
	Owner  string
	Slot   string
	SetID  string
	Weight int
}

// SetRule activates an effect when enough pieces of a set are equipped.
type SetRule struct {
	SetID  string
	Pieces int
	Effect string
}

// LoadoutView is the read-only holding view of one player.
type LoadoutView struct {
	PlayerID      string
	Bag           []string
	Equipped      map[string]string
	Weight        int
	BagSlots      int
	ActiveEffects []string
}

// SwapRequest asks to exchange the holdings of two items.
type SwapRequest struct {
	PlayerID  string
	RequestID string
	First     string
	Second    string
}

// SwapReceipt records one completed swap for replay.
type SwapReceipt struct {
	PlayerID  string
	RequestID string
	First     string
	Second    string
}

// LoadoutSwapLedger owns item ownership, equipment slots and swap receipts.
type LoadoutSwapLedger struct {
	cfg LedgerConfig
	mu  sync.Mutex
}

// NewLoadoutSwapLedger builds an empty ledger with the given limits.
func NewLoadoutSwapLedger(cfg LedgerConfig) *LoadoutSwapLedger {
	return &LoadoutSwapLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *LoadoutSwapLedger) Config() LedgerConfig {
	return l.cfg
}

// RegisterItem adds one item definition.
func (l *LoadoutSwapLedger) RegisterItem(def ItemDef) error {
	return errNotImplemented
}

// RegisterSet adds one set effect rule.
func (l *LoadoutSwapLedger) RegisterSet(rule SetRule) error {
	return errNotImplemented
}

// GrantItem moves one registered item into the player's backpack.
func (l *LoadoutSwapLedger) GrantItem(playerID, itemID string) error {
	return errNotImplemented
}

// Equip moves one backpack item into its equipment slot.
func (l *LoadoutSwapLedger) Equip(playerID, itemID string) error {
	return errNotImplemented
}

// Unequip moves one equipped item back into the backpack.
func (l *LoadoutSwapLedger) Unequip(playerID, slot string) error {
	return errNotImplemented
}

// Swap exchanges one backpack item with one equipped item atomically.
func (l *LoadoutSwapLedger) Swap(req SwapRequest) (SwapReceipt, error) {
	return SwapReceipt{}, errNotImplemented
}

// Loadout returns the current holdings and set effects of one player.
func (l *LoadoutSwapLedger) Loadout(playerID string) (LoadoutView, error) {
	return LoadoutView{}, errNotImplemented
}

// Holding reports where one item is held.
func (l *LoadoutSwapLedger) Holding(playerID, itemID string) (string, bool) {
	return "", false
}

// ActiveEffects returns the set effects currently active for one player.
func (l *LoadoutSwapLedger) ActiveEffects(playerID string) ([]string, error) {
	return nil, errNotImplemented
}

// ItemCount returns the number of registered item definitions.
func (l *LoadoutSwapLedger) ItemCount() int {
	return 0
}

// ReceiptCount returns the number of retained swap receipts.
func (l *LoadoutSwapLedger) ReceiptCount() int {
	return 0
}

// Snapshot exports item definitions, holdings, set rules and receipts.
func (l *LoadoutSwapLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *LoadoutSwapLedger) Restore(data []byte) error {
	return errNotImplemented
}
