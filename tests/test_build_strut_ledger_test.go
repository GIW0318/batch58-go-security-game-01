package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-12"
)

func newStrutLedger() *impl.BuildStrutLedger {
	return impl.NewBuildStrutLedger(impl.StrutConfig{
		MaxSupportDistance:   2,
		MaxPlacementsPerTick: 10,
		MaxLevel:             2,
	})
}

func strutPiece(id, kind string, x, y, level int) impl.StrutPiece {
	return impl.StrutPiece{ID: id, Kind: kind, X: x, Y: y, Level: level}
}

func mustPlaceStrut(t *testing.T, l *impl.BuildStrutLedger, piece impl.StrutPiece) impl.StrutRecord {
	t.Helper()
	rec, err := l.Place(piece)
	if err != nil {
		t.Fatalf("Place(%q) failed: %v", piece.ID, err)
	}
	return rec
}

func TestPlaceRejectsInvalidAndDuplicateInput(t *testing.T) {
	l := newStrutLedger()
	cases := []impl.StrutPiece{
		strutPiece("", impl.KindFoundation, 0, 0, 0),
		strutPiece("bad-kind", "", 0, 0, 0),
		strutPiece("unknown-kind", "tower", 0, 0, 0),
		strutPiece("negative-x", impl.KindFoundation, -1, 0, 0),
		strutPiece("too-high", impl.KindFoundation, 0, 0, 3),
		strutPiece("raised-foundation", impl.KindFoundation, 0, 0, 1),
	}
	for _, piece := range cases {
		if _, err := l.Place(piece); !errors.Is(err, impl.ErrInvalidPiece) {
			t.Fatalf("Place(%q) error = %v, want ErrInvalidPiece", piece.ID, err)
		}
	}
	mustPlaceStrut(t, l, strutPiece("root", impl.KindFoundation, 0, 0, 0))
	if _, err := l.Place(strutPiece("root", impl.KindFoundation, 4, 4, 0)); !errors.Is(err, impl.ErrDuplicatePiece) {
		t.Fatalf("duplicate id error = %v, want ErrDuplicatePiece", err)
	}
	if _, err := l.Place(strutPiece("second", impl.KindFoundation, 0, 0, 0)); !errors.Is(err, impl.ErrDuplicateCell) {
		t.Fatalf("duplicate cell error = %v, want ErrDuplicateCell", err)
	}
}

func TestPlaceFoundationRecordsZeroDistance(t *testing.T) {
	l := newStrutLedger()
	rec := mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 3, 4, 0))
	if rec.Piece.ID != "f-root" || rec.Distance != 0 {
		t.Fatalf("foundation record = %+v, want id f-root distance 0", rec)
	}
	looked, ok := l.Lookup("f-root")
	if !ok || looked.Piece.Kind != impl.KindFoundation || looked.Distance != 0 {
		t.Fatalf("Lookup(f-root) = %+v, %v; want foundation record", looked, ok)
	}
	if got := l.SupportDistance("f-root"); got != 0 {
		t.Fatalf("SupportDistance(f-root) = %d, want 0", got)
	}
	stats := l.Stats()
	if stats.Pieces != 1 || stats.Foundations != 1 || stats.MaxDistance != 0 || stats.Tick != 0 || stats.UsedThisTick != 1 {
		t.Fatalf("stats = %+v, want 1 piece, 1 foundation, distance 0, tick 0, used 1", stats)
	}
}

func TestPlaceRequiresSupportWithinLimit(t *testing.T) {
	l := newStrutLedger()
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-two", impl.KindWall, 2, 0, 0))
	if _, err := l.Place(strutPiece("w-three", impl.KindWall, 3, 0, 0)); !errors.Is(err, impl.ErrUnsupported) {
		t.Fatalf("distance 3 error = %v, want ErrUnsupported", err)
	}
	if _, err := l.Place(strutPiece("floating", impl.KindWall, 9, 9, 0)); !errors.Is(err, impl.ErrUnsupported) {
		t.Fatalf("floating piece error = %v, want ErrUnsupported", err)
	}
	if got := l.Stats().Pieces; got != 3 {
		t.Fatalf("piece count = %d, want 3", got)
	}
}

func TestSupportDistanceUsesNearestNeighbor(t *testing.T) {
	l := newStrutLedger()
	mustPlaceStrut(t, l, strutPiece("f-left", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("f-right", impl.KindFoundation, 2, 0, 0))
	rec := mustPlaceStrut(t, l, strutPiece("bridge", impl.KindFloor, 1, 0, 0))
	if rec.Distance != 1 {
		t.Fatalf("bridge distance = %d, want 1 from either foundation", rec.Distance)
	}
	above := mustPlaceStrut(t, l, strutPiece("stack", impl.KindWall, 2, 0, 1))
	if above.Distance != 1 {
		t.Fatalf("stack distance = %d, want 1 from piece below", above.Distance)
	}
	side := mustPlaceStrut(t, l, strutPiece("side", impl.KindFloor, 1, 0, 1))
	if side.Distance != 2 {
		t.Fatalf("side distance = %d, want 2 from bridge below", side.Distance)
	}
}

func TestBatchPlaceIsAtomicOnFailure(t *testing.T) {
	l := newStrutLedger()
	bad := []impl.StrutPiece{
		strutPiece("f-root", impl.KindFoundation, 0, 0, 0),
		strutPiece("w-one", impl.KindWall, 1, 0, 0),
		strutPiece("f-root", impl.KindWall, 2, 0, 0),
	}
	if _, err := l.BatchPlace(bad); !errors.Is(err, impl.ErrDuplicatePiece) {
		t.Fatalf("duplicate batch error = %v, want ErrDuplicatePiece", err)
	}
	if stats := l.Stats(); stats.Pieces != 0 || stats.UsedThisTick != 0 {
		t.Fatalf("stats after rejected batch = %+v, want empty ledger", stats)
	}
	unsupported := []impl.StrutPiece{
		strutPiece("f-root", impl.KindFoundation, 0, 0, 0),
		strutPiece("floating", impl.KindWall, 8, 8, 0),
	}
	if _, err := l.BatchPlace(unsupported); !errors.Is(err, impl.ErrUnsupported) {
		t.Fatalf("unsupported batch error = %v, want ErrUnsupported", err)
	}
	if got := l.Stats().Pieces; got != 0 {
		t.Fatalf("piece count after rejected batch = %d, want 0", got)
	}
	good := []impl.StrutPiece{
		strutPiece("f-root", impl.KindFoundation, 0, 0, 0),
		strutPiece("w-one", impl.KindWall, 1, 0, 0),
		strutPiece("fl-two", impl.KindFloor, 2, 0, 0),
	}
	records, err := l.BatchPlace(good)
	if err != nil {
		t.Fatalf("BatchPlace(good) failed: %v", err)
	}
	if len(records) != 3 || records[2].Distance != 2 {
		t.Fatalf("batch records = %+v, want 3 records ending at distance 2", records)
	}
	if got := l.Stats().Pieces; got != 3 {
		t.Fatalf("piece count after good batch = %d, want 3", got)
	}
}

func TestBatchPlaceHonoursSubmissionOrder(t *testing.T) {
	l := newStrutLedger()
	reversed := []impl.StrutPiece{
		strutPiece("fl-two", impl.KindFloor, 2, 0, 0),
		strutPiece("w-one", impl.KindWall, 1, 0, 0),
		strutPiece("f-root", impl.KindFoundation, 0, 0, 0),
	}
	if _, err := l.BatchPlace(reversed); !errors.Is(err, impl.ErrUnsupported) {
		t.Fatalf("reversed batch error = %v, want ErrUnsupported", err)
	}
	if got := l.Stats().Pieces; got != 0 {
		t.Fatalf("piece count after reversed batch = %d, want 0", got)
	}
}

func TestTickQuotaResetsOnlyOnAdvance(t *testing.T) {
	l := impl.NewBuildStrutLedger(impl.StrutConfig{
		MaxSupportDistance:   4,
		MaxPlacementsPerTick: 2,
		MaxLevel:             2,
	})
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	if _, err := l.Place(strutPiece("w-two", impl.KindWall, 2, 0, 0)); !errors.Is(err, impl.ErrPlaceBudget) {
		t.Fatalf("over-quota error = %v, want ErrPlaceBudget", err)
	}
	if err := l.SetTick(1); err != nil {
		t.Fatalf("SetTick(1) failed: %v", err)
	}
	if _, err := l.Place(strutPiece("w-two", impl.KindWall, 2, 0, 0)); err != nil {
		t.Fatalf("Place after tick advance failed: %v", err)
	}
	if err := l.SetTick(1); !errors.Is(err, impl.ErrTickNotAdvanced) {
		t.Fatalf("same tick error = %v, want ErrTickNotAdvanced", err)
	}
	if err := l.SetTick(0); !errors.Is(err, impl.ErrTickNotAdvanced) {
		t.Fatalf("backward tick error = %v, want ErrTickNotAdvanced", err)
	}
	stats := l.Stats()
	if stats.Tick != 1 || stats.UsedThisTick != 1 {
		t.Fatalf("stats after advance = %+v, want tick 1 used 1", stats)
	}
}

func TestRemoveCascadesUnsupportedPieces(t *testing.T) {
	l := newStrutLedger()
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-two", impl.KindWall, 2, 0, 0))
	mustPlaceStrut(t, l, strutPiece("fl-top", impl.KindFloor, 1, 0, 1))
	removed, err := l.Remove("w-one")
	if err != nil {
		t.Fatalf("Remove(w-one) failed: %v", err)
	}
	want := []string{"w-one", "fl-top", "w-two"}
	if len(removed) != len(want) {
		t.Fatalf("removed = %v, want %v", removed, want)
	}
	for i := range want {
		if removed[i] != want[i] {
			t.Fatalf("removed = %v, want %v", removed, want)
		}
	}
	if _, ok := l.Lookup("f-root"); !ok {
		t.Fatal("foundation was removed by cascade")
	}
	if got := l.Stats().Pieces; got != 1 {
		t.Fatalf("piece count after cascade = %d, want 1", got)
	}
}

func TestRemoveOrderIsLevelThenID(t *testing.T) {
	l := impl.NewBuildStrutLedger(impl.StrutConfig{
		MaxSupportDistance:   5,
		MaxPlacementsPerTick: 10,
		MaxLevel:             2,
	})
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("z-one", impl.KindWall, 1, 0, 0))
	mustPlaceStrut(t, l, strutPiece("m-two", impl.KindWall, 2, 0, 0))
	mustPlaceStrut(t, l, strutPiece("b-three", impl.KindWall, 3, 0, 0))
	removed, err := l.Remove("z-one")
	if err != nil {
		t.Fatalf("Remove(z-one) failed: %v", err)
	}
	want := []string{"z-one", "b-three", "m-two"}
	if len(removed) != len(want) {
		t.Fatalf("removed = %v, want %v", removed, want)
	}
	for i := range want {
		if removed[i] != want[i] {
			t.Fatalf("removed = %v, want %v", removed, want)
		}
	}
}

func TestPreviewRemoveLeavesLedgerUntouched(t *testing.T) {
	l := newStrutLedger()
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-two", impl.KindWall, 2, 0, 0))
	preview, err := l.PreviewRemove("w-one")
	if err != nil {
		t.Fatalf("PreviewRemove(w-one) failed: %v", err)
	}
	if len(preview) != 2 || preview[0] != "w-one" || preview[1] != "w-two" {
		t.Fatalf("preview = %v, want [w-one w-two]", preview)
	}
	if got := l.Stats().Pieces; got != 3 {
		t.Fatalf("piece count after preview = %d, want 3", got)
	}
	second, err := l.PreviewRemove("w-one")
	if err != nil || len(second) != 2 {
		t.Fatalf("second preview = %v, %v; want same list", second, err)
	}
	actual, err := l.Remove("w-one")
	if err != nil || len(actual) != len(preview) {
		t.Fatalf("Remove after preview = %v, %v; want %v", actual, err, preview)
	}
	if got := l.Stats().Pieces; got != 1 {
		t.Fatalf("piece count after remove = %d, want 1", got)
	}
}

func TestConcurrentPlaceSameCellHasSingleWinner(t *testing.T) {
	l := newStrutLedger()
	const workers = 24
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	cellErr := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := l.Place(strutPiece(fmt.Sprintf("f-%02d", i), impl.KindFoundation, 5, 5, 0))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrDuplicateCell):
				cellErr++
			default:
				t.Errorf("concurrent Place error = %v, want nil or ErrDuplicateCell", err)
			}
		}(i)
	}
	wg.Wait()
	if accepted != 1 {
		t.Fatalf("accepted placements = %d, want exactly 1", accepted)
	}
	if cellErr != workers-1 {
		t.Fatalf("duplicate-cell errors = %d, want %d", cellErr, workers-1)
	}
	if got := l.Stats().Pieces; got != 1 {
		t.Fatalf("piece count after race = %d, want 1", got)
	}
}

func TestConcurrentRemoveCascadesOnce(t *testing.T) {
	l := newStrutLedger()
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-two", impl.KindWall, 2, 0, 0))
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	totalRemoved := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			removed, err := l.Remove("w-one")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
				totalRemoved += len(removed)
			case errors.Is(err, impl.ErrPieceNotFound):
			default:
				t.Errorf("concurrent Remove error = %v, want nil or ErrPieceNotFound", err)
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful removals = %d, want exactly 1", successes)
	}
	if totalRemoved != 2 {
		t.Fatalf("total removed ids = %d, want 2", totalRemoved)
	}
	if got := l.Stats().Pieces; got != 1 {
		t.Fatalf("piece count after concurrent remove = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsSupportAndQuota(t *testing.T) {
	cfg := impl.StrutConfig{MaxSupportDistance: 5, MaxPlacementsPerTick: 3, MaxLevel: 2}
	l := impl.NewBuildStrutLedger(cfg)
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-two", impl.KindWall, 2, 0, 0))
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewBuildStrutLedger(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.SupportDistance("w-two"); got != 2 {
		t.Fatalf("restored support distance = %d, want 2", got)
	}
	if _, err := restored.Place(strutPiece("w-three", impl.KindWall, 3, 0, 0)); !errors.Is(err, impl.ErrPlaceBudget) {
		t.Fatalf("place after restore with full quota error = %v, want ErrPlaceBudget", err)
	}
	if err := restored.SetTick(4); err != nil {
		t.Fatalf("restored SetTick(4) failed: %v", err)
	}
	if _, err := restored.Place(strutPiece("w-three", impl.KindWall, 3, 0, 0)); err != nil {
		t.Fatalf("place after restored tick failed: %v", err)
	}
	if got := restored.Stats().Pieces; got != 4 {
		t.Fatalf("restored piece count = %d, want 4", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	l := newStrutLedger()
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if rec, ok := l.Lookup("f-root"); !ok || rec.Distance != 0 {
		t.Fatalf("record after bad restore = %+v, %v; want foundation kept", rec, ok)
	}
}

func TestConfigAndStatsReflectLedger(t *testing.T) {
	cfg := impl.StrutConfig{MaxSupportDistance: 4, MaxPlacementsPerTick: 2, MaxLevel: 3}
	l := impl.NewBuildStrutLedger(cfg)
	if got := l.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	mustPlaceStrut(t, l, strutPiece("f-root", impl.KindFoundation, 0, 0, 0))
	mustPlaceStrut(t, l, strutPiece("w-one", impl.KindWall, 1, 0, 0))
	stats := l.Stats()
	if stats.Pieces != 2 || stats.Foundations != 1 || stats.MaxDistance != 1 || stats.UsedThisTick != 2 {
		t.Fatalf("stats = %+v, want 2 pieces, 1 foundation, max distance 1, used 2", stats)
	}
}
