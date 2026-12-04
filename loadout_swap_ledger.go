package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

type playerState struct {
	bag      []string
	equipped map[string]string
	weight   int
}

// LoadoutSwapLedger owns item ownership, equipment slots and swap receipts.
type LoadoutSwapLedger struct {
	cfg LedgerConfig
	mu  sync.Mutex

	items    map[string]ItemDef
	sets     []SetRule
	players  map[string]*playerState
	receipts map[string][]SwapReceipt
}

// NewLoadoutSwapLedger builds an empty ledger with the given limits.
func NewLoadoutSwapLedger(cfg LedgerConfig) *LoadoutSwapLedger {
	return &LoadoutSwapLedger{
		cfg:      cfg,
		items:    make(map[string]ItemDef),
		players:  make(map[string]*playerState),
		receipts: make(map[string][]SwapReceipt),
	}
}

// Config returns the limits the ledger was built with.
func (l *LoadoutSwapLedger) Config() LedgerConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// RegisterItem adds one item definition.
func (l *LoadoutSwapLedger) RegisterItem(def ItemDef) error {
	if def.ItemID == "" || def.Owner == "" || def.Slot == "" || def.Weight < 0 {
		return ErrInvalidItem
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.items[def.ItemID]; ok {
		return ErrItemExists
	}
	if len(l.items) >= l.cfg.MaxItems {
		return ErrItemLimit
	}
	l.items[def.ItemID] = def
	return nil
}

// RegisterSet adds one set effect rule.
func (l *LoadoutSwapLedger) RegisterSet(rule SetRule) error {
	if rule.SetID == "" || rule.Effect == "" || rule.Pieces <= 0 {
		return ErrInvalidSetRule
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	for _, existing := range l.sets {
		if existing.SetID == rule.SetID && existing.Pieces == rule.Pieces {
			return ErrSetRuleExists
		}
	}
	if len(l.sets) >= l.cfg.MaxSetRules {
		return ErrSetRuleLimit
	}
	l.sets = append(l.sets, rule)
	return nil
}

// GrantItem moves one registered item into the player's backpack.
func (l *LoadoutSwapLedger) GrantItem(playerID, itemID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	def, ok := l.items[itemID]
	if !ok {
		return ErrItemNotFound
	}
	if def.Owner != playerID {
		return ErrOwnerMismatch
	}

	ps := l.players[playerID]
	if ps != nil {
		if kind, _ := locate(ps, itemID); kind != locNone {
			return ErrItemHeld
		}
		if len(ps.bag) >= l.cfg.BagSlots {
			return ErrBagFull
		}
		if def.Weight > l.cfg.WeightBudget-ps.weight {
			return ErrWeightBudget
		}
	} else if l.cfg.BagSlots <= 0 {
		return ErrBagFull
	} else if def.Weight > l.cfg.WeightBudget {
		return ErrWeightBudget
	}

	if ps == nil {
		ps = &playerState{equipped: make(map[string]string)}
		l.players[playerID] = ps
	}
	ps.bag = append(ps.bag, itemID)
	ps.weight += def.Weight
	return nil
}

// Equip moves one backpack item into its equipment slot.
func (l *LoadoutSwapLedger) Equip(playerID, itemID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	ps := l.players[playerID]
	if ps == nil {
		return ErrNotHeld
	}
	idx := bagIndex(ps, itemID)
	if idx < 0 {
		return ErrNotHeld
	}
	def, ok := l.items[itemID]
	if !ok {
		return ErrNotHeld
	}
	if _, occupied := ps.equipped[def.Slot]; occupied {
		return ErrSlotOccupied
	}

	ps.bag = append(ps.bag[:idx], ps.bag[idx+1:]...)
	ps.equipped[def.Slot] = itemID
	return nil
}

// Unequip moves one equipped item back into the backpack.
func (l *LoadoutSwapLedger) Unequip(playerID, slot string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	ps := l.players[playerID]
	if ps == nil {
		return ErrNotEquipped
	}
	itemID, ok := ps.equipped[slot]
	if !ok || itemID == "" {
		return ErrNotEquipped
	}
	if len(ps.bag) >= l.cfg.BagSlots {
		return ErrBagFull
	}

	delete(ps.equipped, slot)
	ps.bag = append(ps.bag, itemID)
	return nil
}

// Swap exchanges one backpack item with one equipped item atomically.
func (l *LoadoutSwapLedger) Swap(req SwapRequest) (SwapReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, previous := range l.receipts[req.PlayerID] {
		if previous.RequestID != req.RequestID {
			continue
		}
		if previous.First == req.First && previous.Second == req.Second {
			return previous, nil
		}
		return SwapReceipt{}, ErrRequestConflict
	}

	ps := l.players[req.PlayerID]
	if ps == nil {
		return SwapReceipt{}, ErrInvalidMove
	}
	firstKind, firstSlot := locate(ps, req.First)
	secondKind, secondSlot := locate(ps, req.Second)

	var bagItem, equippedItem, equippedSlot string
	switch {
	case firstKind == locBag && secondKind == locEquipped:
		bagItem, equippedItem, equippedSlot = req.First, req.Second, secondSlot
	case secondKind == locBag && firstKind == locEquipped:
		bagItem, equippedItem, equippedSlot = req.Second, req.First, firstSlot
	default:
		return SwapReceipt{}, ErrInvalidMove
	}

	bagDef, bagOK := l.items[bagItem]
	if !bagOK || bagDef.Slot != equippedSlot {
		return SwapReceipt{}, ErrSlotMismatch
	}
	if _, ok := ps.equipped[equippedSlot]; !ok {
		return SwapReceipt{}, ErrInvalidMove
	}
	idx := bagIndex(ps, bagItem)
	if idx < 0 {
		return SwapReceipt{}, ErrNotHeld
	}

	ps.bag[idx] = equippedItem
	ps.equipped[equippedSlot] = bagItem

	receipt := SwapReceipt{
		PlayerID:  req.PlayerID,
		RequestID: req.RequestID,
		First:     req.First,
		Second:    req.Second,
	}
	if l.cfg.MaxReceipts > 0 {
		history := l.receipts[req.PlayerID]
		if len(history) >= l.cfg.MaxReceipts {
			history = history[1:]
		}
		history = append(history, receipt)
		l.receipts[req.PlayerID] = history
	}
	return receipt, nil
}

// Loadout returns the current holdings and set effects of one player.
func (l *LoadoutSwapLedger) Loadout(playerID string) (LoadoutView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	view := LoadoutView{
		PlayerID:      playerID,
		Equipped:      make(map[string]string),
		BagSlots:      l.cfg.BagSlots,
		ActiveEffects: l.activeEffectsLocked(playerID),
	}
	ps := l.players[playerID]
	if ps == nil {
		view.Bag = []string{}
		return view, nil
	}
	view.Bag = append([]string{}, ps.bag...)
	sort.Strings(view.Bag)
	for slot, itemID := range ps.equipped {
		view.Equipped[slot] = itemID
	}
	view.Weight = ps.weight
	return view, nil
}

// Holding reports where one item is held.
func (l *LoadoutSwapLedger) Holding(playerID, itemID string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	ps := l.players[playerID]
	if ps == nil {
		return "", false
	}
	kind, slot := locate(ps, itemID)
	switch kind {
	case locBag:
		return "bag", true
	case locEquipped:
		return slot, true
	default:
		return "", false
	}
}

// ActiveEffects returns the set effects currently active for one player.
func (l *LoadoutSwapLedger) ActiveEffects(playerID string) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.activeEffectsLocked(playerID), nil
}

// ItemCount returns the number of registered item definitions.
func (l *LoadoutSwapLedger) ItemCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.items)
}

// ReceiptCount returns the number of retained swap receipts.
func (l *LoadoutSwapLedger) ReceiptCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return receiptCount(l.receipts)
}

const (
	locNone = iota
	locBag
	locEquipped
)

func locate(ps *playerState, itemID string) (int, string) {
	if idx := bagIndex(ps, itemID); idx >= 0 {
		return locBag, "bag"
	}
	for slot, id := range ps.equipped {
		if id == itemID {
			return locEquipped, slot
		}
	}
	return locNone, ""
}

func bagIndex(ps *playerState, itemID string) int {
	for idx, id := range ps.bag {
		if id == itemID {
			return idx
		}
	}
	return -1
}

type activeRule struct {
	setID  string
	pieces int
	effect string
}

func (l *LoadoutSwapLedger) activeEffectsLocked(playerID string) []string {
	ps := l.players[playerID]
	if ps == nil {
		return []string{}
	}
	counts := make(map[string]int)
	for _, itemID := range ps.equipped {
		def, ok := l.items[itemID]
		if ok && def.SetID != "" {
			counts[def.SetID]++
		}
	}
	active := make([]activeRule, 0, len(l.sets))
	for _, rule := range l.sets {
		if counts[rule.SetID] >= rule.Pieces {
			active = append(active, activeRule{setID: rule.SetID, pieces: rule.Pieces, effect: rule.Effect})
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].setID != active[j].setID {
			return active[i].setID < active[j].setID
		}
		if active[i].pieces != active[j].pieces {
			return active[i].pieces < active[j].pieces
		}
		return active[i].effect < active[j].effect
	})
	effects := make([]string, 0, len(active))
	for _, rule := range active {
		effects = append(effects, rule.effect)
	}
	return effects
}

func receiptCount(receipts map[string][]SwapReceipt) int {
	total := 0
	for _, history := range receipts {
		total += len(history)
	}
	return total
}

type snapshotEquip struct {
	Slot   string `json:"slot"`
	ItemID string `json:"item_id"`
}

type snapshotPlayer struct {
	PlayerID string          `json:"player_id"`
	Bag      []string        `json:"bag"`
	Equipped []snapshotEquip `json:"equipped"`
	Receipts []SwapReceipt   `json:"receipts"`
}

type ledgerSnapshot struct {
	Format  string           `json:"format"`
	Version int              `json:"version"`
	Config  LedgerConfig     `json:"config"`
	Items   []ItemDef        `json:"items"`
	Sets    []SetRule        `json:"sets"`
	Players []snapshotPlayer `json:"players"`
}

// Snapshot exports item definitions, holdings, set rules and receipts.
func (l *LoadoutSwapLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snap := ledgerSnapshot{
		Format:  "loadout-swap-ledger",
		Version: 1,
		Config:  l.cfg,
		Items:   make([]ItemDef, 0, len(l.items)),
		Sets:    append([]SetRule(nil), l.sets...),
		Players: make([]snapshotPlayer, 0, len(l.players)),
	}
	for _, def := range l.items {
		snap.Items = append(snap.Items, def)
	}
	sort.Slice(snap.Items, func(i, j int) bool { return snap.Items[i].ItemID < snap.Items[j].ItemID })
	sort.Slice(snap.Sets, func(i, j int) bool {
		if snap.Sets[i].SetID != snap.Sets[j].SetID {
			return snap.Sets[i].SetID < snap.Sets[j].SetID
		}
		if snap.Sets[i].Pieces != snap.Sets[j].Pieces {
			return snap.Sets[i].Pieces < snap.Sets[j].Pieces
		}
		return snap.Sets[i].Effect < snap.Sets[j].Effect
	})

	playerIDs := make([]string, 0, len(l.players))
	for playerID := range l.players {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)
	for _, playerID := range playerIDs {
		ps := l.players[playerID]
		entry := snapshotPlayer{
			PlayerID: playerID,
			Bag:      append([]string(nil), ps.bag...),
			Equipped: make([]snapshotEquip, 0, len(ps.equipped)),
			Receipts: append([]SwapReceipt(nil), l.receipts[playerID]...),
		}
		slots := make([]string, 0, len(ps.equipped))
		for slot := range ps.equipped {
			slots = append(slots, slot)
		}
		sort.Strings(slots)
		for _, slot := range slots {
			entry.Equipped = append(entry.Equipped, snapshotEquip{Slot: slot, ItemID: ps.equipped[slot]})
		}
		snap.Players = append(snap.Players, entry)
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (l *LoadoutSwapLedger) Restore(data []byte) error {
	snap, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	next, err := buildLedgerState(snap)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = next.cfg
	l.items = next.items
	l.sets = next.sets
	l.players = next.players
	l.receipts = next.receipts
	return nil
}

func decodeSnapshot(data []byte) (ledgerSnapshot, error) {
	var snap ledgerSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ledgerSnapshot{}, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ledgerSnapshot{}, ErrBadSnapshot
	}
	if snap.Version != 1 {
		return ledgerSnapshot{}, ErrBadSnapshot
	}
	if snap.Format != "loadout-swap-ledger" {
		return ledgerSnapshot{}, ErrBadSnapshot
	}
	return snap, nil
}

func buildLedgerState(snap ledgerSnapshot) (*LoadoutSwapLedger, error) {
	if snap.Config.MaxItems < 0 || snap.Config.BagSlots < 0 ||
		snap.Config.WeightBudget < 0 || snap.Config.MaxReceipts < 0 ||
		snap.Config.MaxSetRules < 0 {
		return nil, ErrBadSnapshot
	}

	next := NewLoadoutSwapLedger(snap.Config)

	for _, def := range snap.Items {
		if def.ItemID == "" || def.Owner == "" || def.Slot == "" || def.Weight < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := next.items[def.ItemID]; exists {
			return nil, ErrBadSnapshot
		}
		if len(next.items) >= next.cfg.MaxItems {
			return nil, ErrBadSnapshot
		}
		next.items[def.ItemID] = def
	}

	for _, rule := range snap.Sets {
		if rule.SetID == "" || rule.Effect == "" || rule.Pieces <= 0 {
			return nil, ErrBadSnapshot
		}
		for _, existing := range next.sets {
			if existing.SetID == rule.SetID && existing.Pieces == rule.Pieces {
				return nil, ErrBadSnapshot
			}
		}
		if len(next.sets) >= next.cfg.MaxSetRules {
			return nil, ErrBadSnapshot
		}
		next.sets = append(next.sets, rule)
	}

	seenItems := make(map[string]string)
	for _, entry := range snap.Players {
		if entry.PlayerID == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := next.players[entry.PlayerID]; exists {
			return nil, ErrBadSnapshot
		}
		ps := &playerState{
			bag:      append([]string(nil), entry.Bag...),
			equipped: make(map[string]string, len(entry.Equipped)),
		}
		if len(ps.bag) > next.cfg.BagSlots {
			return nil, ErrBadSnapshot
		}
		for _, itemID := range ps.bag {
			def, ok := next.items[itemID]
			if !ok || def.Owner != entry.PlayerID {
				return nil, ErrBadSnapshot
			}
			if _, held := seenItems[itemID]; held {
				return nil, ErrBadSnapshot
			}
			seenItems[itemID] = "bag"
			ps.weight += def.Weight
		}
		for _, equipped := range entry.Equipped {
			if equipped.Slot == "" {
				return nil, ErrBadSnapshot
			}
			if _, exists := ps.equipped[equipped.Slot]; exists {
				return nil, ErrBadSnapshot
			}
			def, ok := next.items[equipped.ItemID]
			if !ok || def.Owner != entry.PlayerID || def.Slot != equipped.Slot {
				return nil, ErrBadSnapshot
			}
			if _, held := seenItems[equipped.ItemID]; held {
				return nil, ErrBadSnapshot
			}
			seenItems[equipped.ItemID] = equipped.Slot
			ps.equipped[equipped.Slot] = equipped.ItemID
			ps.weight += def.Weight
		}
		if ps.weight > next.cfg.WeightBudget {
			return nil, ErrBadSnapshot
		}
		if len(entry.Receipts) > next.cfg.MaxReceipts {
			return nil, ErrBadSnapshot
		}
		requestIDs := make(map[string]struct{}, len(entry.Receipts))
		for _, receipt := range entry.Receipts {
			if receipt.PlayerID != entry.PlayerID || receipt.First == "" || receipt.Second == "" {
				return nil, ErrBadSnapshot
			}
			first, firstOK := next.items[receipt.First]
			second, secondOK := next.items[receipt.Second]
			if !firstOK || !secondOK || first.Owner != entry.PlayerID || second.Owner != entry.PlayerID {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := requestIDs[receipt.RequestID]; duplicate {
				return nil, ErrBadSnapshot
			}
			requestIDs[receipt.RequestID] = struct{}{}
		}
		if len(entry.Receipts) > 0 {
			next.receipts[entry.PlayerID] = append([]SwapReceipt(nil), entry.Receipts...)
		}
		next.players[entry.PlayerID] = ps
	}

	return next, nil
}
