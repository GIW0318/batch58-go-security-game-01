package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-19"
)

func newLoadoutLedger() *impl.LoadoutSwapLedger {
	return impl.NewLoadoutSwapLedger(impl.LedgerConfig{
		MaxItems:     32,
		BagSlots:     4,
		WeightBudget: 50,
		MaxReceipts:  8,
		MaxSetRules:  8,
	})
}

func loadoutItem(itemID, owner, slot string, weight int, setID string) impl.ItemDef {
	return impl.ItemDef{ItemID: itemID, Owner: owner, Slot: slot, SetID: setID, Weight: weight}
}

func mustRegisterLoadoutItem(t *testing.T, l *impl.LoadoutSwapLedger, def impl.ItemDef) {
	t.Helper()
	if err := l.RegisterItem(def); err != nil {
		t.Fatalf("RegisterItem(%+v) failed: %v", def, err)
	}
}

func mustGrantLoadoutItem(t *testing.T, l *impl.LoadoutSwapLedger, playerID, itemID string) {
	t.Helper()
	if err := l.GrantItem(playerID, itemID); err != nil {
		t.Fatalf("GrantItem(%q, %q) failed: %v", playerID, itemID, err)
	}
}

func mustEquipLoadoutItem(t *testing.T, l *impl.LoadoutSwapLedger, playerID, itemID string) {
	t.Helper()
	if err := l.Equip(playerID, itemID); err != nil {
		t.Fatalf("Equip(%q, %q) failed: %v", playerID, itemID, err)
	}
}

func mustLoadout(t *testing.T, l *impl.LoadoutSwapLedger, playerID string) impl.LoadoutView {
	t.Helper()
	view, err := l.Loadout(playerID)
	if err != nil {
		t.Fatalf("Loadout(%q) failed: %v", playerID, err)
	}
	return view
}

func TestRegisterItemRejectsInvalidAndDuplicate(t *testing.T) {
	l := newLoadoutLedger()
	bad := []impl.ItemDef{
		loadoutItem("", "p1", "weapon", 3, ""),
		loadoutItem("sword", "", "weapon", 3, ""),
		loadoutItem("sword", "p1", "", 3, ""),
		loadoutItem("sword", "p1", "weapon", -1, ""),
	}
	for _, def := range bad {
		if err := l.RegisterItem(def); !errors.Is(err, impl.ErrInvalidItem) {
			t.Fatalf("RegisterItem(%+v) error = %v, want ErrInvalidItem", def, err)
		}
	}
	valid := loadoutItem("sword", "p1", "weapon", 3, "")
	mustRegisterLoadoutItem(t, l, valid)
	if got := l.ItemCount(); got != 1 {
		t.Fatalf("ItemCount = %d, want 1", got)
	}
	if err := l.RegisterItem(valid); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}

	small := impl.NewLoadoutSwapLedger(impl.LedgerConfig{
		MaxItems:     1,
		BagSlots:     2,
		WeightBudget: 20,
		MaxReceipts:  2,
		MaxSetRules:  2,
	})
	mustRegisterLoadoutItem(t, small, loadoutItem("a", "p1", "weapon", 1, ""))
	if err := small.RegisterItem(loadoutItem("b", "p1", "weapon", 1, "")); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("over-limit item error = %v, want ErrItemLimit", err)
	}
}

func TestGrantItemEntersBackpack(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword", "p1", "weapon", 3, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword")
	if loc, ok := l.Holding("p1", "sword"); !ok || loc != "bag" {
		t.Fatalf("Holding(p1, sword) = %q, %v; want bag, true", loc, ok)
	}
	view := mustLoadout(t, l, "p1")
	if len(view.Bag) != 1 || view.Bag[0] != "sword" {
		t.Fatalf("bag = %v, want [sword]", view.Bag)
	}
	if view.Weight != 3 {
		t.Fatalf("weight = %d, want 3", view.Weight)
	}
	if err := l.GrantItem("p1", "sword"); !errors.Is(err, impl.ErrItemHeld) {
		t.Fatalf("second grant error = %v, want ErrItemHeld", err)
	}
}

func TestGrantItemRejectsUnknownAndForeignItem(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword", "p1", "weapon", 3, ""))
	if err := l.GrantItem("p1", "spear"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
	if err := l.GrantItem("p2", "sword"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("foreign owner error = %v, want ErrOwnerMismatch", err)
	}
	if _, ok := l.Holding("p2", "sword"); ok {
		t.Fatal("foreign grant put item into p2 holdings")
	}
}

func TestGrantItemEnforcesWeightBudget(t *testing.T) {
	l := impl.NewLoadoutSwapLedger(impl.LedgerConfig{
		MaxItems:     8,
		BagSlots:     4,
		WeightBudget: 10,
		MaxReceipts:  4,
		MaxSetRules:  4,
	})
	mustRegisterLoadoutItem(t, l, loadoutItem("anvil", "p1", "weapon", 7, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("shield", "p1", "offhand", 4, ""))
	mustGrantLoadoutItem(t, l, "p1", "anvil")
	if err := l.GrantItem("p1", "shield"); !errors.Is(err, impl.ErrWeightBudget) {
		t.Fatalf("over-weight grant error = %v, want ErrWeightBudget", err)
	}
	if view := mustLoadout(t, l, "p1"); view.Weight != 7 {
		t.Fatalf("weight after rejected grant = %d, want 7", view.Weight)
	}
}

func TestGrantItemEnforcesBagSlots(t *testing.T) {
	l := impl.NewLoadoutSwapLedger(impl.LedgerConfig{
		MaxItems:     8,
		BagSlots:     2,
		WeightBudget: 50,
		MaxReceipts:  4,
		MaxSetRules:  4,
	})
	mustRegisterLoadoutItem(t, l, loadoutItem("a", "p1", "head", 0, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("b", "p1", "chest", 0, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("c", "p1", "legs", 0, ""))
	mustGrantLoadoutItem(t, l, "p1", "a")
	mustGrantLoadoutItem(t, l, "p1", "b")
	if err := l.GrantItem("p1", "c"); !errors.Is(err, impl.ErrBagFull) {
		t.Fatalf("over-slot grant error = %v, want ErrBagFull", err)
	}
	if view := mustLoadout(t, l, "p1"); len(view.Bag) != 2 {
		t.Fatalf("bag size = %d, want 2", len(view.Bag))
	}
}

func TestEquipMovesItemToSlot(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword", "p1", "weapon", 3, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword")
	mustEquipLoadoutItem(t, l, "p1", "sword")
	if loc, ok := l.Holding("p1", "sword"); !ok || loc != "weapon" {
		t.Fatalf("Holding(p1, sword) = %q, %v; want weapon, true", loc, ok)
	}
	view := mustLoadout(t, l, "p1")
	if len(view.Bag) != 0 {
		t.Fatalf("bag = %v, want empty", view.Bag)
	}
	if view.Equipped["weapon"] != "sword" {
		t.Fatalf("equipped = %v, want weapon -> sword", view.Equipped)
	}
	if view.Weight != 3 {
		t.Fatalf("weight after equip = %d, want 3", view.Weight)
	}
}

func TestEquipRejectsOccupiedSlot(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-a", "p1", "weapon", 3, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-b", "p1", "weapon", 4, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword-a")
	mustGrantLoadoutItem(t, l, "p1", "sword-b")
	mustEquipLoadoutItem(t, l, "p1", "sword-a")
	if err := l.Equip("p1", "sword-b"); !errors.Is(err, impl.ErrSlotOccupied) {
		t.Fatalf("occupied slot error = %v, want ErrSlotOccupied", err)
	}
	if loc, ok := l.Holding("p1", "sword-b"); !ok || loc != "bag" {
		t.Fatalf("second sword holding = %q, %v; want bag, true", loc, ok)
	}
}

func TestUnequipRejectsFullBackpack(t *testing.T) {
	l := impl.NewLoadoutSwapLedger(impl.LedgerConfig{
		MaxItems:     8,
		BagSlots:     1,
		WeightBudget: 50,
		MaxReceipts:  4,
		MaxSetRules:  4,
	})
	mustRegisterLoadoutItem(t, l, loadoutItem("sword", "p1", "weapon", 3, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("shield", "p1", "offhand", 2, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword")
	mustEquipLoadoutItem(t, l, "p1", "sword")
	mustGrantLoadoutItem(t, l, "p1", "shield")
	if err := l.Unequip("p1", "weapon"); !errors.Is(err, impl.ErrBagFull) {
		t.Fatalf("unequip into full bag error = %v, want ErrBagFull", err)
	}
	if loc, _ := l.Holding("p1", "sword"); loc != "weapon" {
		t.Fatalf("sword location after rejected unequip = %q, want weapon", loc)
	}
	mustEquipLoadoutItem(t, l, "p1", "shield")
	if err := l.Unequip("p1", "weapon"); err != nil {
		t.Fatalf("unequip after freeing slot failed: %v", err)
	}
	if loc, _ := l.Holding("p1", "sword"); loc != "bag" {
		t.Fatalf("sword location after unequip = %q, want bag", loc)
	}
}

func TestSwapBackpackAndEquippedItem(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-a", "p1", "weapon", 3, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-b", "p1", "weapon", 4, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword-a")
	mustGrantLoadoutItem(t, l, "p1", "sword-b")
	mustEquipLoadoutItem(t, l, "p1", "sword-a")
	receipt, err := l.Swap(impl.SwapRequest{PlayerID: "p1", RequestID: "req-1", First: "sword-b", Second: "sword-a"})
	if err != nil {
		t.Fatalf("Swap failed: %v", err)
	}
	if receipt.RequestID != "req-1" || receipt.First != "sword-b" || receipt.Second != "sword-a" {
		t.Fatalf("receipt = %+v, want req-1 with sword-b/sword-a", receipt)
	}
	if loc, _ := l.Holding("p1", "sword-b"); loc != "weapon" {
		t.Fatalf("sword-b location = %q, want weapon", loc)
	}
	if loc, _ := l.Holding("p1", "sword-a"); loc != "bag" {
		t.Fatalf("sword-a location = %q, want bag", loc)
	}
	view := mustLoadout(t, l, "p1")
	if len(view.Bag) != 1 || view.Bag[0] != "sword-a" || view.Equipped["weapon"] != "sword-b" {
		t.Fatalf("view after swap = %+v, want bag [sword-a] and weapon sword-b", view)
	}
	if view.Weight != 7 {
		t.Fatalf("weight after swap = %d, want 7", view.Weight)
	}
	if got := l.ReceiptCount(); got != 1 {
		t.Fatalf("receipt count = %d, want 1", got)
	}
}

func TestSwapRejectsSlotTypeMismatch(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword", "p1", "weapon", 3, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("plate", "p1", "armor", 6, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword")
	mustGrantLoadoutItem(t, l, "p1", "plate")
	mustEquipLoadoutItem(t, l, "p1", "sword")
	if _, err := l.Swap(impl.SwapRequest{PlayerID: "p1", RequestID: "req-bad", First: "plate", Second: "sword"}); !errors.Is(err, impl.ErrSlotMismatch) {
		t.Fatalf("slot mismatch error = %v, want ErrSlotMismatch", err)
	}
	if loc, _ := l.Holding("p1", "plate"); loc != "bag" {
		t.Fatalf("plate location after rejected swap = %q, want bag", loc)
	}
	if loc, _ := l.Holding("p1", "sword"); loc != "weapon" {
		t.Fatalf("sword location after rejected swap = %q, want weapon", loc)
	}
	if got := l.ReceiptCount(); got != 0 {
		t.Fatalf("receipt count after rejected swap = %d, want 0", got)
	}
}

func TestSwapRejectsTwoBagOrTwoEquippedItems(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-a", "p1", "weapon", 3, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-b", "p1", "weapon", 4, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("plate", "p1", "armor", 6, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword-a")
	mustGrantLoadoutItem(t, l, "p1", "sword-b")
	mustGrantLoadoutItem(t, l, "p1", "plate")
	if _, err := l.Swap(impl.SwapRequest{PlayerID: "p1", RequestID: "req-bag", First: "sword-a", Second: "sword-b"}); !errors.Is(err, impl.ErrInvalidMove) {
		t.Fatalf("two-bag swap error = %v, want ErrInvalidMove", err)
	}
	mustEquipLoadoutItem(t, l, "p1", "sword-a")
	mustEquipLoadoutItem(t, l, "p1", "plate")
	if _, err := l.Swap(impl.SwapRequest{PlayerID: "p1", RequestID: "req-worn", First: "sword-a", Second: "plate"}); !errors.Is(err, impl.ErrInvalidMove) {
		t.Fatalf("two-equipped swap error = %v, want ErrInvalidMove", err)
	}
}

func TestSwapReplayIsIdempotentAndConflicts(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-a", "p1", "weapon", 3, ""))
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-b", "p1", "weapon", 4, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword-a")
	mustGrantLoadoutItem(t, l, "p1", "sword-b")
	mustEquipLoadoutItem(t, l, "p1", "sword-a")
	req := impl.SwapRequest{PlayerID: "p1", RequestID: "req-1", First: "sword-b", Second: "sword-a"}
	first, err := l.Swap(req)
	if err != nil {
		t.Fatalf("first Swap failed: %v", err)
	}
	replay, err := l.Swap(req)
	if err != nil {
		t.Fatalf("replayed Swap failed: %v", err)
	}
	if replay != first {
		t.Fatalf("replay receipt = %+v, want %+v", replay, first)
	}
	if got := l.ReceiptCount(); got != 1 {
		t.Fatalf("receipt count after replay = %d, want 1", got)
	}
	if loc, _ := l.Holding("p1", "sword-b"); loc != "weapon" {
		t.Fatalf("sword-b location after replay = %q, want weapon", loc)
	}
	conflict := req
	conflict.First = "sword-a"
	conflict.Second = "sword-b"
	if _, err := l.Swap(conflict); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	if loc, _ := l.Holding("p1", "sword-b"); loc != "weapon" {
		t.Fatalf("sword-b location after conflict = %q, want weapon", loc)
	}
}

func TestConcurrentEquipHasSingleWinner(t *testing.T) {
	l := newLoadoutLedger()
	mustRegisterLoadoutItem(t, l, loadoutItem("sword", "p1", "weapon", 3, ""))
	mustGrantLoadoutItem(t, l, "p1", "sword")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- l.Equip("p1", "sword")
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrNotHeld), errors.Is(err, impl.ErrSlotOccupied):
		default:
			t.Fatalf("concurrent Equip error = %v, want not-held or occupied", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted equips = %d, want exactly 1", accepted)
	}
	if loc, ok := l.Holding("p1", "sword"); !ok || loc != "weapon" {
		t.Fatalf("holding after race = %q, %v; want weapon, true", loc, ok)
	}
}

func TestSetEffectsFollowEquippedPieces(t *testing.T) {
	l := newLoadoutLedger()
	if err := l.RegisterSet(impl.SetRule{SetID: "ember", Pieces: 2, Effect: "ember-2"}); err != nil {
		t.Fatalf("RegisterSet failed: %v", err)
	}
	mustRegisterLoadoutItem(t, l, loadoutItem("ember-helm", "p1", "head", 2, "ember"))
	mustRegisterLoadoutItem(t, l, loadoutItem("ember-chest", "p1", "chest", 4, "ember"))
	mustGrantLoadoutItem(t, l, "p1", "ember-helm")
	mustGrantLoadoutItem(t, l, "p1", "ember-chest")
	mustEquipLoadoutItem(t, l, "p1", "ember-helm")
	if effects, err := l.ActiveEffects("p1"); err != nil || len(effects) != 0 {
		t.Fatalf("effects with one piece = %v, %v; want none", effects, err)
	}
	mustEquipLoadoutItem(t, l, "p1", "ember-chest")
	effects, err := l.ActiveEffects("p1")
	if err != nil {
		t.Fatalf("ActiveEffects failed: %v", err)
	}
	if len(effects) != 1 || effects[0] != "ember-2" {
		t.Fatalf("effects with two pieces = %v, want [ember-2]", effects)
	}
	if view := mustLoadout(t, l, "p1"); len(view.ActiveEffects) != 1 || view.ActiveEffects[0] != "ember-2" {
		t.Fatalf("view effects = %v, want [ember-2]", view.ActiveEffects)
	}
	if err := l.Unequip("p1", "chest"); err != nil {
		t.Fatalf("Unequip failed: %v", err)
	}
	if effects, err := l.ActiveEffects("p1"); err != nil || len(effects) != 0 {
		t.Fatalf("effects after removing piece = %v, %v; want none", effects, err)
	}
}

func TestSnapshotRestorePreservesLoadoutAndReceipts(t *testing.T) {
	l := newLoadoutLedger()
	if err := l.RegisterSet(impl.SetRule{SetID: "ember", Pieces: 2, Effect: "ember-2"}); err != nil {
		t.Fatalf("RegisterSet failed: %v", err)
	}
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-a", "p1", "weapon", 3, "ember"))
	mustRegisterLoadoutItem(t, l, loadoutItem("sword-b", "p1", "weapon", 4, "ember"))
	mustGrantLoadoutItem(t, l, "p1", "sword-a")
	mustGrantLoadoutItem(t, l, "p1", "sword-b")
	mustEquipLoadoutItem(t, l, "p1", "sword-a")
	req := impl.SwapRequest{PlayerID: "p1", RequestID: "req-1", First: "sword-b", Second: "sword-a"}
	if _, err := l.Swap(req); err != nil {
		t.Fatalf("Swap before snapshot failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLoadoutLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view := mustLoadout(t, restored, "p1")
	if len(view.Bag) != 1 || view.Bag[0] != "sword-a" || view.Equipped["weapon"] != "sword-b" {
		t.Fatalf("restored view = %+v, want bag [sword-a] and weapon sword-b", view)
	}
	if got := restored.ReceiptCount(); got != 1 {
		t.Fatalf("restored receipt count = %d, want 1", got)
	}
	replay, err := restored.Swap(req)
	if err != nil {
		t.Fatalf("replayed Swap after restore failed: %v", err)
	}
	if replay.RequestID != "req-1" {
		t.Fatalf("replayed receipt = %+v, want req-1", replay)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if loc, _ := restored.Holding("p1", "sword-b"); loc != "weapon" {
		t.Fatalf("sword-b location after bad restore = %q, want weapon", loc)
	}
}
