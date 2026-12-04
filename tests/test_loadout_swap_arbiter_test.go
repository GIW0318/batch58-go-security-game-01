package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-04"
)

func newArbiter(t *testing.T) *impl.LoadoutSwapArbiter {
	t.Helper()
	a := impl.NewLoadoutSwapArbiter(impl.LoadoutConfig{BackpackSlots: 3, MaxEquippedWeight: 20})
	items := []impl.Item{
		{ItemID: "sword", Slot: impl.SlotMainHand, Power: 10, Weight: 5},
		{ItemID: "axe", Slot: impl.SlotMainHand, Power: 15, Weight: 8},
		{ItemID: "shield", Slot: impl.SlotOffHand, Guard: 8, Weight: 4},
		{ItemID: "greatsword", Slot: impl.SlotMainHand, TwoHanded: true, Power: 20, Weight: 12},
		{ItemID: "helm", Slot: impl.SlotHead, Guard: 3, Weight: 3},
		{ItemID: "plate", Slot: impl.SlotBody, Guard: 12, Weight: 10},
		{ItemID: "heavy-plate", Slot: impl.SlotBody, Guard: 20, Weight: 18},
	}
	for _, item := range items {
		if err := a.RegisterItem(item); err != nil {
			t.Fatalf("RegisterItem(%q) failed: %v", item.ItemID, err)
		}
	}
	return a
}

func mustAdd(t *testing.T, a *impl.LoadoutSwapArbiter, itemID string) {
	t.Helper()
	if err := a.AddToBackpack(itemID); err != nil {
		t.Fatalf("AddToBackpack(%q) failed: %v", itemID, err)
	}
}

func mustEquip(t *testing.T, a *impl.LoadoutSwapArbiter, itemID string) impl.SwapResult {
	t.Helper()
	result, err := a.Equip(itemID)
	if err != nil {
		t.Fatalf("Equip(%q) failed: %v", itemID, err)
	}
	return result
}

func TestRegisterItemRejectsInvalidAndDuplicate(t *testing.T) {
	a := impl.NewLoadoutSwapArbiter(impl.LoadoutConfig{BackpackSlots: 3, MaxEquippedWeight: 20})
	if err := a.RegisterItem(impl.Item{ItemID: "", Slot: impl.SlotMainHand, Weight: 1}); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("blank item id error = %v, want ErrInvalidItem", err)
	}
	if err := a.RegisterItem(impl.Item{ItemID: "bad-slot", Slot: "tail", Weight: 1}); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("bad slot error = %v, want ErrInvalidItem", err)
	}
	if err := a.RegisterItem(impl.Item{ItemID: "off-two", Slot: impl.SlotOffHand, TwoHanded: true, Weight: 1}); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("two-handed off hand error = %v, want ErrInvalidItem", err)
	}
	valid := impl.Item{ItemID: "sword", Slot: impl.SlotMainHand, Power: 10, Weight: 5}
	if err := a.RegisterItem(valid); err != nil {
		t.Fatalf("RegisterItem(sword) failed: %v", err)
	}
	if err := a.RegisterItem(valid); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
}

func TestAddToBackpackRequiresKnownUniqueItem(t *testing.T) {
	a := newArbiter(t)
	if err := a.AddToBackpack("missing"); !errors.Is(err, impl.ErrUnknownItem) {
		t.Fatalf("unknown item error = %v, want ErrUnknownItem", err)
	}
	mustAdd(t, a, "sword")
	if err := a.AddToBackpack("sword"); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate backpack item error = %v, want ErrItemExists", err)
	}
	if got := a.BackpackCount(); got != 1 {
		t.Fatalf("backpack count = %d, want 1", got)
	}
}

func TestEquipMovesItemFromBackpack(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	result := mustEquip(t, a, "sword")
	if result.Equipped.ItemID != "sword" || result.EquippedWeight != 5 {
		t.Fatalf("equip result = %+v, want sword at weight 5", result)
	}
	if a.InBackpack("sword") {
		t.Fatal("sword still in backpack after equip")
	}
	item, ok := a.Equipped(impl.SlotMainHand)
	if !ok || item.ItemID != "sword" {
		t.Fatalf("main hand = %+v, %v; want sword", item, ok)
	}
	if got := a.BackpackCount(); got != 0 {
		t.Fatalf("backpack count = %d, want 0", got)
	}
	if _, err := a.Equip("sword"); !errors.Is(err, impl.ErrAlreadyEquipped) {
		t.Fatalf("second equip error = %v, want ErrAlreadyEquipped", err)
	}
}

func TestEquipReplacesAndDisplaces(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	mustAdd(t, a, "axe")
	mustEquip(t, a, "sword")
	result := mustEquip(t, a, "axe")
	if len(result.Displaced) != 1 || result.Displaced[0].ItemID != "sword" {
		t.Fatalf("displaced = %+v, want sword", result.Displaced)
	}
	item, ok := a.Equipped(impl.SlotMainHand)
	if !ok || item.ItemID != "axe" {
		t.Fatalf("main hand = %+v, %v; want axe", item, ok)
	}
	if !a.InBackpack("sword") || a.InBackpack("axe") {
		t.Fatalf("backpack after replace: sword=%v axe=%v, want sword only", a.InBackpack("sword"), a.InBackpack("axe"))
	}
	if got := a.EquippedWeight(); got != 8 {
		t.Fatalf("equipped weight = %d, want 8", got)
	}
}

func TestEquipTwoHandedDisplacesOffHand(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "shield")
	mustAdd(t, a, "greatsword")
	mustEquip(t, a, "shield")
	result := mustEquip(t, a, "greatsword")
	if len(result.Displaced) != 1 || result.Displaced[0].ItemID != "shield" {
		t.Fatalf("displaced = %+v, want shield", result.Displaced)
	}
	if _, ok := a.Equipped(impl.SlotOffHand); ok {
		t.Fatal("off hand still occupied after two-handed equip")
	}
	if !a.InBackpack("shield") {
		t.Fatal("shield not returned to backpack")
	}
	if got := a.EquippedWeight(); got != 12 {
		t.Fatalf("equipped weight = %d, want 12", got)
	}
}

func TestEquipOffHandRejectedWhileTwoHanded(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "greatsword")
	mustAdd(t, a, "shield")
	mustEquip(t, a, "greatsword")
	if _, err := a.Equip("shield"); !errors.Is(err, impl.ErrOffHandConflict) {
		t.Fatalf("off hand conflict error = %v, want ErrOffHandConflict", err)
	}
	if !a.InBackpack("shield") {
		t.Fatal("shield left backpack after rejected equip")
	}
	if _, ok := a.Equipped(impl.SlotOffHand); ok {
		t.Fatal("off hand occupied after rejected equip")
	}
}

func TestUnequipReturnsItemToBackpack(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	mustEquip(t, a, "sword")
	result, err := a.Unequip(impl.SlotMainHand)
	if err != nil {
		t.Fatalf("Unequip(main) failed: %v", err)
	}
	if result.Equipped.ItemID != "sword" || result.EquippedWeight != 0 {
		t.Fatalf("unequip result = %+v, want sword and zero load", result)
	}
	if !a.InBackpack("sword") {
		t.Fatal("sword not returned to backpack")
	}
	if _, ok := a.Equipped(impl.SlotMainHand); ok {
		t.Fatal("main hand still occupied after unequip")
	}
}

func TestUnequipRejectsEmptyAndInvalidSlot(t *testing.T) {
	a := newArbiter(t)
	if _, err := a.Unequip(impl.SlotMainHand); !errors.Is(err, impl.ErrSlotEmpty) {
		t.Fatalf("empty slot error = %v, want ErrSlotEmpty", err)
	}
	if _, err := a.Unequip("tail"); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("invalid slot error = %v, want ErrInvalidSlot", err)
	}
}

func TestBackpackFullOnUnequip(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	mustAdd(t, a, "helm")
	mustAdd(t, a, "plate")
	mustEquip(t, a, "sword")
	mustAdd(t, a, "axe")
	if _, err := a.Unequip(impl.SlotMainHand); !errors.Is(err, impl.ErrBackpackFull) {
		t.Fatalf("full backpack error = %v, want ErrBackpackFull", err)
	}
	if item, ok := a.Equipped(impl.SlotMainHand); !ok || item.ItemID != "sword" {
		t.Fatalf("main hand after rejected unequip = %+v, %v; want sword", item, ok)
	}
	if got := a.BackpackCount(); got != 3 {
		t.Fatalf("backpack count = %d, want 3", got)
	}
}

func TestEquippedLoadLimitIsEnforced(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "greatsword")
	mustAdd(t, a, "heavy-plate")
	mustEquip(t, a, "greatsword")
	if _, err := a.Equip("heavy-plate"); !errors.Is(err, impl.ErrLoadLimit) {
		t.Fatalf("load limit error = %v, want ErrLoadLimit", err)
	}
	if !a.InBackpack("heavy-plate") {
		t.Fatal("heavy plate left backpack after rejected equip")
	}
	if got := a.EquippedWeight(); got != 12 {
		t.Fatalf("equipped weight = %d, want 12", got)
	}
}

func TestStatsSumEquippedItems(t *testing.T) {
	a := newArbiter(t)
	for _, itemID := range []string{"sword", "shield", "helm"} {
		mustAdd(t, a, itemID)
		mustEquip(t, a, itemID)
	}
	stats := a.Stats()
	if stats.Power != 10 || stats.Guard != 11 || stats.Weight != 12 {
		t.Fatalf("stats = %+v, want power 10 guard 11 weight 12", stats)
	}
}

func TestConcurrentEquipKeepsSingleWinner(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Equip("sword")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrItemNotInBackpack), errors.Is(err, impl.ErrAlreadyEquipped):
		default:
			t.Fatalf("concurrent equip error = %v, want nil or ErrItemNotInBackpack", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted equips = %d, want exactly 1", accepted)
	}
	item, ok := a.Equipped(impl.SlotMainHand)
	if !ok || item.ItemID != "sword" {
		t.Fatalf("main hand = %+v, %v; want sword", item, ok)
	}
	if a.InBackpack("sword") {
		t.Fatal("sword still in backpack after concurrent equip")
	}
}

func TestSnapshotRestorePreservesLoadout(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	mustAdd(t, a, "shield")
	mustEquip(t, a, "sword")
	mustEquip(t, a, "shield")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLoadoutSwapArbiter(impl.LoadoutConfig{BackpackSlots: 3, MaxEquippedWeight: 20})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if item, ok := restored.Equipped(impl.SlotMainHand); !ok || item.ItemID != "sword" {
		t.Fatalf("restored main hand = %+v, %v; want sword", item, ok)
	}
	if item, ok := restored.Equipped(impl.SlotOffHand); !ok || item.ItemID != "shield" {
		t.Fatalf("restored off hand = %+v, %v; want shield", item, ok)
	}
	if got := restored.EquippedWeight(); got != 9 {
		t.Fatalf("restored equipped weight = %d, want 9", got)
	}
	if got := restored.Stats(); got.Power != 10 || got.Guard != 8 {
		t.Fatalf("restored stats = %+v, want power 10 guard 8", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newArbiter(t)
	mustAdd(t, a, "sword")
	if err := a.Restore([]byte("not-a-loadout")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if !a.InBackpack("sword") {
		t.Fatal("backpack lost after rejected restore")
	}
}

func TestAddToBackpackRejectsWhenFull(t *testing.T) {
	a := impl.NewLoadoutSwapArbiter(impl.LoadoutConfig{BackpackSlots: 1, MaxEquippedWeight: 20})
	if err := a.RegisterItem(impl.Item{ItemID: "sword", Slot: impl.SlotMainHand, Weight: 5}); err != nil {
		t.Fatalf("RegisterItem(sword) failed: %v", err)
	}
	if err := a.RegisterItem(impl.Item{ItemID: "helm", Slot: impl.SlotHead, Weight: 3}); err != nil {
		t.Fatalf("RegisterItem(helm) failed: %v", err)
	}
	mustAdd(t, a, "sword")
	if err := a.AddToBackpack("helm"); !errors.Is(err, impl.ErrBackpackFull) {
		t.Fatalf("full backpack error = %v, want ErrBackpackFull", err)
	}
	if got := a.BackpackCount(); got != 1 {
		t.Fatalf("backpack count = %d, want 1", got)
	}
}
