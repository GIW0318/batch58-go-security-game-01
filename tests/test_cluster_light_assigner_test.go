package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch58-go-game-render-09"
)

func testGrid() impl.GridConfig {
	return impl.GridConfig{
		MinX:                0,
		MinY:                0,
		MinZ:                0,
		CellSize:            10,
		DimX:                4,
		DimY:                4,
		DimZ:                4,
		MaxLights:           8,
		MaxLightsPerCluster: 4,
	}
}

func newAssigner() *impl.ClusterLightAssigner {
	return impl.NewClusterLightAssigner(testGrid())
}

func light(id string, x, y, z, radius float64, priority int) impl.LightSpec {
	return impl.LightSpec{ID: id, X: x, Y: y, Z: z, Radius: radius, Priority: priority, Enabled: true}
}

func TestBuildFrameRejectsInvalidConfig(t *testing.T) {
	a := impl.NewClusterLightAssigner(impl.GridConfig{})
	if _, err := a.BuildFrame(); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config err = %v, want ErrInvalidConfig", err)
	}
}

func TestConfigureGridStoresConfig(t *testing.T) {
	a := newAssigner()
	if err := a.ConfigureGrid(testGrid()); err != nil {
		t.Fatalf("configure grid: %v", err)
	}
	cfg := a.Config()
	if cfg.DimX != 4 || cfg.CellSize != 10 || cfg.MaxLightsPerCluster != 4 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if a.CurrentTick() != 0 {
		t.Fatalf("initial tick = %d, want 0", a.CurrentTick())
	}
}

func TestUpsertLightStoresLight(t *testing.T) {
	a := newAssigner()
	view, err := a.UpsertLight(light("L1", 5, 5, 5, 1, 3))
	if err != nil {
		t.Fatalf("upsert light: %v", err)
	}
	if view.ID != "L1" || view.Radius != 1 || !view.Enabled {
		t.Fatalf("unexpected light view: %+v", view)
	}
	if got := a.Stats().Lights; got != 1 {
		t.Fatalf("light count = %d, want 1", got)
	}
}

func TestUpsertLightRejectsInvalidSpecs(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("", 0, 0, 0, 1, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("empty id err = %v, want ErrInvalidLight", err)
	}
	if _, err := a.UpsertLight(light("L1", 0, 0, 0, 0, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("zero radius err = %v, want ErrInvalidLight", err)
	}
	if _, err := a.UpsertLight(light("L2", math.NaN(), 0, 0, 1, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("nan position err = %v, want ErrInvalidLight", err)
	}
}

func TestUpsertLightEnforcesLightLimit(t *testing.T) {
	cfg := testGrid()
	cfg.MaxLights = 1
	cfg.MaxLightsPerCluster = 1
	a := impl.NewClusterLightAssigner(cfg)
	if _, err := a.UpsertLight(light("A", 1, 1, 1, 1, 0)); err != nil {
		t.Fatalf("first light: %v", err)
	}
	if _, err := a.UpsertLight(light("B", 2, 2, 2, 1, 0)); !errors.Is(err, impl.ErrLightLimit) {
		t.Fatalf("light limit err = %v, want ErrLightLimit", err)
	}
}

func TestUpsertLightReplacesExisting(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("L1", 5, 5, 5, 1, 1)); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := a.UpsertLight(light("L1", 25, 5, 5, 1, 5)); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got := a.Stats().Lights; got != 1 {
		t.Fatalf("light count = %d, want 1", got)
	}
	if _, err := a.BuildFrame(); err != nil {
		t.Fatalf("build: %v", err)
	}
	old, err := a.ClusterLightsAt(impl.ClusterCoord{X: 0, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("old cluster: %v", err)
	}
	if len(old) != 0 {
		t.Fatalf("old cluster still has lights: %v", old)
	}
	moved, err := a.ClusterLightsAt(impl.ClusterCoord{X: 2, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("new cluster: %v", err)
	}
	if len(moved) != 1 || moved[0] != "L1" {
		t.Fatalf("new cluster lights = %v, want [L1]", moved)
	}
}

func TestBuildFrameAssignsSingleCluster(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("L1", 5, 5, 5, 1, 0)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	frame, err := a.BuildFrame()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if frame.Tick != 0 || frame.References != 1 || len(frame.Clusters) != 1 {
		t.Fatalf("unexpected frame: %+v", frame)
	}
	list, err := a.ClusterLightsAt(impl.ClusterCoord{})
	if err != nil {
		t.Fatalf("cluster lights: %v", err)
	}
	if len(list) != 1 || list[0] != "L1" {
		t.Fatalf("cluster lights = %v, want [L1]", list)
	}
	stats := a.Stats()
	if stats.Clusters != 1 || stats.References != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestBuildFrameSkipsLightOutsideGrid(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("L1", -50, -50, -50, 1, 0)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	frame, err := a.BuildFrame()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if frame.References != 0 || len(frame.Clusters) != 0 {
		t.Fatalf("outside light produced references: %+v", frame)
	}
	list, err := a.ClusterLightsAt(impl.ClusterCoord{X: 0, Y: 0, Z: 0})
	if err != nil {
		t.Fatalf("cluster lights: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("cluster should be empty, got %v", list)
	}
}

func TestClusterOrderIsPriorityDescending(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("low", 5, 5, 5, 1, 1)); err != nil {
		t.Fatalf("low: %v", err)
	}
	if _, err := a.UpsertLight(light("high", 6, 4, 5, 1, 9)); err != nil {
		t.Fatalf("high: %v", err)
	}
	if _, err := a.BuildFrame(); err != nil {
		t.Fatalf("build: %v", err)
	}
	list, err := a.ClusterLightsAt(impl.ClusterCoord{})
	if err != nil {
		t.Fatalf("cluster: %v", err)
	}
	want := []string{"high", "low"}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("cluster order = %v, want %v", list, want)
	}
}

func TestClusterOrderTiesBreakByIdentifier(t *testing.T) {
	a := newAssigner()
	for _, id := range []string{"zeta", "alpha", "mike"} {
		if _, err := a.UpsertLight(light(id, 5, 5, 5, 1, 4)); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	if _, err := a.BuildFrame(); err != nil {
		t.Fatalf("build: %v", err)
	}
	list, err := a.ClusterLightsAt(impl.ClusterCoord{})
	if err != nil {
		t.Fatalf("cluster: %v", err)
	}
	want := []string{"alpha", "mike", "zeta"}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("cluster order = %v, want %v", list, want)
	}
}

func TestPerClusterCapDropsLowestPriority(t *testing.T) {
	cfg := testGrid()
	cfg.MaxLightsPerCluster = 2
	a := impl.NewClusterLightAssigner(cfg)
	for id, pr := range map[string]int{"low": 5, "high": 9, "mid": 7} {
		if _, err := a.UpsertLight(light(id, 5, 5, 5, 1, pr)); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	frame, err := a.BuildFrame()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	list, err := a.ClusterLightsAt(impl.ClusterCoord{})
	if err != nil {
		t.Fatalf("cluster: %v", err)
	}
	want := []string{"high", "mid"}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("cluster = %v, want %v", list, want)
	}
	if frame.Dropped != 1 {
		t.Fatalf("frame dropped = %d, want 1", frame.Dropped)
	}
}

func TestRemoveLightDropsFromNextBuild(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("A", 5, 5, 5, 1, 1)); err != nil {
		t.Fatalf("A: %v", err)
	}
	if _, err := a.UpsertLight(light("B", 6, 5, 5, 1, 2)); err != nil {
		t.Fatalf("B: %v", err)
	}
	if _, err := a.BuildFrame(); err != nil {
		t.Fatalf("build: %v", err)
	}
	found, err := a.RemoveLight("A")
	if err != nil || !found {
		t.Fatalf("remove A = %v, %v", found, err)
	}
	if _, err := a.BuildFrame(); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	list, err := a.ClusterLightsAt(impl.ClusterCoord{})
	if err != nil {
		t.Fatalf("cluster: %v", err)
	}
	if !reflect.DeepEqual(list, []string{"B"}) {
		t.Fatalf("cluster = %v, want [B]", list)
	}
	if _, ok := a.LightClusters("A"); ok {
		t.Fatal("removed light still indexed")
	}
	found, err = a.RemoveLight("A")
	if err != nil || found {
		t.Fatalf("second remove = %v, %v", found, err)
	}
}

func TestTickOrderAndSameTickFrameIsStable(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("L1", 5, 5, 5, 1, 0)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	first, err := a.BuildFrame()
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	if err := a.SetTick(0); err != nil {
		t.Fatalf("same tick: %v", err)
	}
	second, err := a.BuildFrame()
	if err != nil {
		t.Fatalf("second build: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("same tick frames differ: %+v vs %+v", first, second)
	}
	if err := a.SetTick(1); err != nil {
		t.Fatalf("advance tick: %v", err)
	}
	third, err := a.BuildFrame()
	if err != nil {
		t.Fatalf("third build: %v", err)
	}
	if third.Tick != 1 {
		t.Fatalf("frame tick = %d, want 1", third.Tick)
	}
	if err := a.SetTick(0); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("backwards tick err = %v, want ErrTickOrder", err)
	}
}

func TestSmallerGridRejectsOldCoordinates(t *testing.T) {
	a := newAssigner()
	cfg := testGrid()
	cfg.DimX, cfg.DimY, cfg.DimZ = 2, 2, 2
	if err := a.ConfigureGrid(cfg); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if _, err := a.ClusterLightsAt(impl.ClusterCoord{X: 3, Y: 0, Z: 0}); !errors.Is(err, impl.ErrClusterRange) {
		t.Fatalf("range err = %v, want ErrClusterRange", err)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	a := newAssigner()
	if _, err := a.UpsertLight(light("L1", 5, 5, 5, 1, 3)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := a.SetTick(7); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if _, err := a.BuildFrame(); err != nil {
		t.Fatalf("build: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := impl.NewClusterLightAssigner(impl.GridConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.Config().DimX != 4 || restored.CurrentTick() != 7 {
		t.Fatalf("restored config/tick = %+v/%d", restored.Config(), restored.CurrentTick())
	}
	if got := restored.Stats().Lights; got != 1 {
		t.Fatalf("restored lights = %d, want 1", got)
	}
	if _, err := restored.BuildFrame(); err != nil {
		t.Fatalf("build after restore: %v", err)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot err = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Stats().Lights; got != 1 {
		t.Fatalf("lights changed after bad restore: %d", got)
	}
}
