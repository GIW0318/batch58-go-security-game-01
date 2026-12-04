package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

func companionConfig() StrutConfig {
	return StrutConfig{MaxSupportDistance: 5, MaxPlacementsPerTick: 8, MaxLevel: 2}
}

func companionPiece(id, kind string, x, y, level int) StrutPiece {
	return StrutPiece{ID: id, Kind: kind, X: x, Y: y, Level: level}
}

func companionMustPlace(t *testing.T, l *BuildStrutLedger, piece StrutPiece) StrutRecord {
	t.Helper()
	record, err := l.Place(piece)
	if err != nil {
		t.Fatalf("Place(%q) failed: %v", piece.ID, err)
	}
	return record
}

func companionAssertSequence(t *testing.T, got, want []string, label string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func TestCompanionFailedPlaceConsumesNoQuotaOrCell(t *testing.T) {
	l := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 5, MaxPlacementsPerTick: 4, MaxLevel: 2})
	companionMustPlace(t, l, companionPiece("f", KindFoundation, 0, 0, 0))

	if _, err := l.Place(companionPiece("ghost", KindWall, 9, 9, 0)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("ghost error = %v, want ErrUnsupported", err)
	}
	if _, err := l.Place(companionPiece("dup-cell", KindFoundation, 0, 0, 0)); !errors.Is(err, ErrDuplicateCell) {
		t.Fatalf("occupied cell error = %v, want ErrDuplicateCell", err)
	}
	if _, err := l.Place(companionPiece("f", KindFoundation, 7, 7, 0)); !errors.Is(err, ErrDuplicatePiece) {
		t.Fatalf("duplicate id error = %v, want ErrDuplicatePiece", err)
	}

	// The rejected duplicate-id attempt at (7,7) must not occupy that cell
	// and must not consume a quota slot.
	companionMustPlace(t, l, companionPiece("free-cell", KindFoundation, 7, 7, 0))
	companionMustPlace(t, l, companionPiece("w1", KindWall, 1, 0, 0))
	companionMustPlace(t, l, companionPiece("w2", KindWall, 2, 0, 0))

	if stats := l.Stats(); stats.Pieces != 4 || stats.UsedThisTick != 4 {
		t.Fatalf("stats = %+v, want 4 pieces / used 4 after failed attempts", stats)
	}
	if _, err := l.Place(companionPiece("w3", KindWall, 3, 0, 0)); !errors.Is(err, ErrPlaceBudget) {
		t.Fatalf("over quota error = %v, want ErrPlaceBudget", err)
	}
}

func TestCompanionRampPlacementUsesSupportFormula(t *testing.T) {
	l := NewBuildStrutLedger(companionConfig())
	companionMustPlace(t, l, companionPiece("f", KindFoundation, 0, 0, 0))
	record := companionMustPlace(t, l, companionPiece("ramp", KindRamp, 1, 0, 0))
	if record.Distance != 1 {
		t.Fatalf("ramp distance = %d, want 1", record.Distance)
	}
	if got := l.SupportDistance("ramp"); got != 1 {
		t.Fatalf("SupportDistance(ramp) = %d, want 1", got)
	}
}

func TestCompanionBatchMixedLevelsChain(t *testing.T) {
	l := NewBuildStrutLedger(companionConfig())
	batch := []StrutPiece{
		companionPiece("f", KindFoundation, 0, 0, 0),
		companionPiece("g", KindWall, 1, 0, 0),
		companionPiece("h", KindFloor, 1, 0, 1),
		companionPiece("i", KindRamp, 2, 0, 1),
	}
	records, err := l.BatchPlace(batch)
	if err != nil {
		t.Fatalf("BatchPlace mixed levels failed: %v", err)
	}
	wantDistances := []int{0, 1, 2, 3}
	for i, got := range records {
		if got.Distance != wantDistances[i] {
			t.Fatalf("records[%d].Distance = %d, want %d", i, got.Distance, wantDistances[i])
		}
	}
	stats := l.Stats()
	if stats.Pieces != 4 || stats.Foundations != 1 || stats.UsedThisTick != 4 || stats.MaxDistance != 3 {
		t.Fatalf("stats = %+v, want 4 pieces, 1 foundation, used 4, max distance 3", stats)
	}
	if got := l.SupportDistance("i"); got != 3 {
		t.Fatalf("SupportDistance(i) = %d, want 3", got)
	}
}

func TestCompanionEmptyBatchIsNoop(t *testing.T) {
	l := NewBuildStrutLedger(companionConfig())
	for _, batch := range [][]StrutPiece{nil, {}} {
		records, err := l.BatchPlace(batch)
		if err != nil {
			t.Fatalf("empty batch error = %v", err)
		}
		if len(records) != 0 {
			t.Fatalf("empty batch records = %v, want none", records)
		}
	}
	if stats := l.Stats(); stats.Pieces != 0 || stats.UsedThisTick != 0 {
		t.Fatalf("stats = %+v, want empty ledger", stats)
	}
}

func TestCompanionBatchQuotaFailureIsAtomic(t *testing.T) {
	cfg := StrutConfig{MaxSupportDistance: 5, MaxPlacementsPerTick: 3, MaxLevel: 2}
	l := NewBuildStrutLedger(cfg)
	companionMustPlace(t, l, companionPiece("f0", KindFoundation, 0, 0, 0))

	tooBig := []StrutPiece{
		companionPiece("b1", KindWall, 1, 0, 0),
		companionPiece("b2", KindWall, 2, 0, 0),
		companionPiece("b3", KindFloor, 3, 0, 0),
	}
	if _, err := l.BatchPlace(tooBig); !errors.Is(err, ErrPlaceBudget) {
		t.Fatalf("oversize batch error = %v, want ErrPlaceBudget", err)
	}
	if stats := l.Stats(); stats.Pieces != 1 || stats.UsedThisTick != 1 {
		t.Fatalf("stats after rejected quota batch = %+v, want 1 piece / used 1", stats)
	}

	records, err := l.BatchPlace(tooBig[:2])
	if err != nil {
		t.Fatalf("fitting batch failed: %v", err)
	}
	if len(records) != 2 || records[1].Distance != 2 {
		t.Fatalf("records = %+v, want distances [1 2]", records)
	}
	if stats := l.Stats(); stats.Pieces != 3 || stats.UsedThisTick != 3 {
		t.Fatalf("stats = %+v, want 3 pieces / used 3", stats)
	}
	if _, err := l.Place(companionPiece("c", KindWall, 3, 0, 0)); !errors.Is(err, ErrPlaceBudget) {
		t.Fatalf("placement after full quota error = %v, want ErrPlaceBudget", err)
	}
}

func TestCompanionRemoveSoleFoundationCascadesWholeChainOrdered(t *testing.T) {
	l := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 10, MaxPlacementsPerTick: 20, MaxLevel: 2})
	companionMustPlace(t, l, companionPiece("f0", KindFoundation, 0, 0, 0))
	companionMustPlace(t, l, companionPiece("a", KindWall, 1, 0, 0))
	companionMustPlace(t, l, companionPiece("b", KindWall, 2, 0, 0))
	companionMustPlace(t, l, companionPiece("u", KindFloor, 1, 0, 1))
	companionMustPlace(t, l, companionPiece("v", KindWall, 2, 0, 1))
	companionMustPlace(t, l, companionPiece("top", KindRamp, 2, 0, 2))

	want := []string{"f0", "top", "u", "v", "a", "b"}
	preview, err := l.PreviewRemove("f0")
	if err != nil {
		t.Fatalf("PreviewRemove(f0) failed: %v", err)
	}
	companionAssertSequence(t, preview, want, "preview")

	removed, err := l.Remove("f0")
	if err != nil {
		t.Fatalf("Remove(f0) failed: %v", err)
	}
	companionAssertSequence(t, removed, want, "remove")
	if stats := l.Stats(); stats.Pieces != 0 || stats.Foundations != 0 {
		t.Fatalf("stats = %+v, want fully empty ledger", stats)
	}
	for _, id := range want {
		if _, ok := l.Lookup(id); ok {
			t.Fatalf("id %q still present after cascade", id)
		}
	}
	if _, err := l.Remove("f0"); !errors.Is(err, ErrPieceNotFound) {
		t.Fatalf("second Remove(f0) error = %v, want ErrPieceNotFound", err)
	}
}

func TestCompanionRemoveRepropagatesDistanceToSurvivors(t *testing.T) {
	l := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 10, MaxPlacementsPerTick: 20, MaxLevel: 2})
	companionMustPlace(t, l, companionPiece("F", KindFoundation, 0, 0, 0))
	companionMustPlace(t, l, companionPiece("p", KindWall, 1, 0, 0))
	companionMustPlace(t, l, companionPiece("u", KindWall, 0, 1, 0))
	companionMustPlace(t, l, companionPiece("v", KindWall, 1, 1, 0))
	companionMustPlace(t, l, companionPiece("s", KindWall, 2, 1, 0))
	q := companionMustPlace(t, l, companionPiece("q", KindWall, 2, 0, 0))
	if q.Distance != 2 {
		t.Fatalf("q initial distance = %d, want 2", q.Distance)
	}

	removed, err := l.Remove("p")
	if err != nil {
		t.Fatalf("Remove(p) failed: %v", err)
	}
	companionAssertSequence(t, removed, []string{"p"}, "remove p")

	// q still stands via the longer alternate route F-u-v-s-q, so its
	// distance must be re-propagated from 2 to 4 instead of going stale.
	if got := l.SupportDistance("q"); got != 4 {
		t.Fatalf("q distance after removal = %d, want 4", got)
	}
	if got := l.Stats().MaxDistance; got != 4 {
		t.Fatalf("MaxDistance = %d, want 4", got)
	}
	if _, ok := l.Lookup("p"); ok {
		t.Fatal("removed piece p still lookup-able")
	}
}

func TestCompanionRemoveCascadesPieceOverDistanceCap(t *testing.T) {
	l := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 3, MaxPlacementsPerTick: 20, MaxLevel: 2})
	companionMustPlace(t, l, companionPiece("F", KindFoundation, 0, 0, 0))
	companionMustPlace(t, l, companionPiece("p", KindWall, 1, 0, 0))
	companionMustPlace(t, l, companionPiece("u", KindWall, 0, 1, 0))
	companionMustPlace(t, l, companionPiece("v", KindWall, 1, 1, 0))
	companionMustPlace(t, l, companionPiece("s", KindWall, 2, 1, 0))
	companionMustPlace(t, l, companionPiece("q", KindWall, 2, 0, 0))

	removed, err := l.Remove("p")
	if err != nil {
		t.Fatalf("Remove(p) failed: %v", err)
	}
	// q's rerouted distance is 4 > cap 3, so the cascade must take q too.
	companionAssertSequence(t, removed, []string{"p", "q"}, "cascade over cap")
	if stats := l.Stats(); stats.Pieces != 4 {
		t.Fatalf("Pieces = %d, want 4 survivors F,u,v,s", stats.Pieces)
	}
	if _, ok := l.Lookup("q"); ok {
		t.Fatal("over-cap piece q survived cascade")
	}
	if got := l.SupportDistance("s"); got != 3 {
		t.Fatalf("s distance = %d, want 3", got)
	}
}

func TestCompanionSnapshotRestoresQuotaAndCascadeSequence(t *testing.T) {
	cfg := StrutConfig{MaxSupportDistance: 5, MaxPlacementsPerTick: 4, MaxLevel: 2}
	l := NewBuildStrutLedger(cfg)
	if _, err := l.BatchPlace([]StrutPiece{
		companionPiece("f", KindFoundation, 0, 0, 0),
		companionPiece("a", KindWall, 1, 0, 0),
		companionPiece("b", KindWall, 2, 0, 0),
	}); err != nil {
		t.Fatalf("seed batch failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := NewBuildStrutLedger(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Tick != 0 || stats.UsedThisTick != 3 || stats.Pieces != 3 {
		t.Fatalf("restored stats = %+v, want tick 0 used 3 pieces 3", stats)
	}
	if got := restored.SupportDistance("b"); got != 2 {
		t.Fatalf("restored b distance = %d, want 2", got)
	}

	previewOriginal, err := l.PreviewRemove("a")
	if err != nil {
		t.Fatalf("original preview failed: %v", err)
	}
	previewRestored, err := restored.PreviewRemove("a")
	if err != nil {
		t.Fatalf("restored preview failed: %v", err)
	}
	companionAssertSequence(t, previewRestored, previewOriginal, "restored preview")

	removed, err := restored.Remove("a")
	if err != nil {
		t.Fatalf("restored Remove failed: %v", err)
	}
	companionAssertSequence(t, removed, previewOriginal, "restored remove sequence")
	if stats := restored.Stats(); stats.Pieces != 1 {
		t.Fatalf("restored pieces after remove = %d, want 1", stats.Pieces)
	}

	// A second restore proves the batch-consumed quota continues to apply.
	quotaLedger := NewBuildStrutLedger(cfg)
	if err := quotaLedger.Restore(data); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	companionMustPlace(t, quotaLedger, companionPiece("c", KindWall, 3, 0, 0))
	if stats := quotaLedger.Stats(); stats.UsedThisTick != 4 {
		t.Fatalf("UsedThisTick = %d, want 4", stats.UsedThisTick)
	}
	if _, err := quotaLedger.Place(companionPiece("d", KindWall, 4, 0, 0)); !errors.Is(err, ErrPlaceBudget) {
		t.Fatalf("placement beyond restored quota error = %v, want ErrPlaceBudget", err)
	}
}

func TestCompanionSnapshotPreservesAdvancedTick(t *testing.T) {
	cfg := StrutConfig{MaxSupportDistance: 5, MaxPlacementsPerTick: 2, MaxLevel: 2}
	l := NewBuildStrutLedger(cfg)
	companionMustPlace(t, l, companionPiece("f", KindFoundation, 0, 0, 0))
	if err := l.SetTick(7); err != nil {
		t.Fatalf("SetTick(7) failed: %v", err)
	}
	companionMustPlace(t, l, companionPiece("w", KindWall, 1, 0, 0))

	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	r := NewBuildStrutLedger(cfg)
	if err := r.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := r.Stats(); stats.Tick != 7 || stats.UsedThisTick != 1 {
		t.Fatalf("restored stats = %+v, want tick 7 used 1", stats)
	}
	if err := r.SetTick(7); !errors.Is(err, ErrTickNotAdvanced) {
		t.Fatalf("same tick after restore error = %v, want ErrTickNotAdvanced", err)
	}
	if err := r.SetTick(6); !errors.Is(err, ErrTickNotAdvanced) {
		t.Fatalf("backward tick after restore error = %v, want ErrTickNotAdvanced", err)
	}
	if err := r.SetTick(8); err != nil {
		t.Fatalf("SetTick(8) after restore failed: %v", err)
	}
	companionMustPlace(t, r, companionPiece("w2", KindWall, 2, 0, 0))
}

func TestCompanionRestoreRejectsMalformedSnapshotsAtomically(t *testing.T) {
	l := NewBuildStrutLedger(companionConfig())
	companionMustPlace(t, l, companionPiece("keep", KindFoundation, 0, 0, 0))

	badSnapshots := [][]byte{
		nil,
		{},
		[]byte("not-a-snapshot"),
		[]byte("{}"),
		[]byte(`[1,2,3]`),
		[]byte(`{"format":"wrong-format","version":1}`),
		[]byte(`{"format":"build-strut-ledger","version":99,"tick":0,"used":0,"pieces":[]}`),
		[]byte(`{"format":"build-strut-ledger","version":1,"tick":0,"used":-1,"pieces":[]}`),
		[]byte(`{"format":"build-strut-ledger","version":1,"tick":0,"used":0,"pieces":[{"id":"a","kind":"foundation","x":0,"y":0,"level":0},{"id":"a","kind":"wall","x":1,"y":0,"level":0}]}`),
		[]byte(`{"format":"build-strut-ledger","version":1,"tick":0,"used":0,"pieces":[{"id":"dup-cell","kind":"foundation","x":5,"y":5,"level":0},{"id":"dup-cell-2","kind":"foundation","x":5,"y":5,"level":0}]}`),
		[]byte(`{"format":"build-strut-ledger","version":1,"tick":0,"used":0,"pieces":[{"id":"ghost","kind":"wall","x":9,"y":9,"level":0}]}`),
		[]byte(`{"format":"build-strut-ledger","version":1,"tick":0,"used":0,"pieces":[{"id":"bad-level","kind":"foundation","x":0,"y":0,"level":3}]}`),
	}
	for index, data := range badSnapshots {
		if err := l.Restore(data); !errors.Is(err, ErrBadSnapshot) {
			t.Fatalf("bad snapshot case %d: Restore error = %v, want ErrBadSnapshot", index, err)
		}
	}
	if record, ok := l.Lookup("keep"); !ok || record.Distance != 0 {
		t.Fatalf("ledger changed after malformed restores: record=%+v ok=%v", record, ok)
	}
	if stats := l.Stats(); stats.Pieces != 1 || stats.Tick != 0 || stats.UsedThisTick != 1 {
		t.Fatalf("stats after malformed restores = %+v, want unchanged state", stats)
	}
}

func TestCompanionMissingIDsAndTickBoundaries(t *testing.T) {
	l := NewBuildStrutLedger(companionConfig())
	if _, err := l.Remove("missing"); !errors.Is(err, ErrPieceNotFound) {
		t.Fatalf("Remove missing error = %v, want ErrPieceNotFound", err)
	}
	if _, err := l.PreviewRemove("missing"); !errors.Is(err, ErrPieceNotFound) {
		t.Fatalf("PreviewRemove missing error = %v, want ErrPieceNotFound", err)
	}
	if _, ok := l.Lookup("missing"); ok {
		t.Fatal("Lookup(missing) = true")
	}
	if got := l.SupportDistance("missing"); got != 0 {
		t.Fatalf("SupportDistance(missing) = %d, want 0", got)
	}
	if err := l.SetTick(0); !errors.Is(err, ErrTickNotAdvanced) {
		t.Fatalf("fresh SetTick(0) error = %v, want ErrTickNotAdvanced", err)
	}
	if err := l.SetTick(-3); !errors.Is(err, ErrTickNotAdvanced) {
		t.Fatalf("SetTick(-3) error = %v, want ErrTickNotAdvanced", err)
	}
	if err := l.SetTick(1); err != nil {
		t.Fatalf("SetTick(1) failed: %v", err)
	}
}

func TestCompanionConcurrentDistinctFoundationsRemoveOnceEach(t *testing.T) {
	l := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 10, MaxPlacementsPerTick: 100000, MaxLevel: 2})
	const count = 64
	ids := make([]string, count)
	for i := 0; i < count; i++ {
		ids[i] = fmt.Sprintf("root-%02d", i)
		companionMustPlace(t, l, companionPiece(ids[i], KindFoundation, i*2, 0, 0))
	}

	var wg sync.WaitGroup
	errCh := make(chan error, count)
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			removed, err := l.Remove(ids[index])
			if err != nil {
				errCh <- fmt.Errorf("Remove(%s): %w", ids[index], err)
				return
			}
			if len(removed) != 1 || removed[0] != ids[index] {
				errCh <- fmt.Errorf("Remove(%s) = %v", ids[index], removed)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if stats := l.Stats(); stats.Pieces != 0 {
		t.Fatalf("Pieces = %d, want 0 after concurrent removes", stats.Pieces)
	}
}

func TestCompanionConcurrentReadersAndWritersStayConsistent(t *testing.T) {
	l := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 10, MaxPlacementsPerTick: 100000, MaxLevel: 2})

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				id := fmt.Sprintf("f-%d-%d", worker, i)
				if _, err := l.Place(companionPiece(id, KindFoundation, worker*100+i, 0, 0)); err != nil {
					t.Errorf("Place(%s): %v", id, err)
					return
				}
			}
		}(worker)
	}
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				_ = l.Config()
				_ = l.Stats()
				if _, err := l.Snapshot(); err != nil {
					t.Errorf("Snapshot during concurrency: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if stats := l.Stats(); stats.Pieces != 200 {
		t.Fatalf("Pieces = %d, want 200", stats.Pieces)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("final Snapshot failed: %v", err)
	}
	restored := NewBuildStrutLedger(StrutConfig{MaxSupportDistance: 10, MaxPlacementsPerTick: 100000, MaxLevel: 2})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore after concurrency failed: %v", err)
	}
	if stats := restored.Stats(); stats.Pieces != 200 {
		t.Fatalf("restored Pieces = %d, want 200", stats.Pieces)
	}
}
