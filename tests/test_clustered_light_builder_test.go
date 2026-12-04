package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-05"
)

func newLightBuilder() *impl.ClusteredLightBuilder {
	return impl.NewClusteredLightBuilder(impl.ClusterConfig{
		GridX:            4,
		GridY:            4,
		GridZ:            4,
		MaxLightsPerCell: 2,
		MaxAssignments:   64,
		OriginX:          0,
		OriginY:          0,
		OriginZ:          0,
		CellSize:         10,
	})
}

func lightAt(id string, x, y, z, radius float64, intensity float64, priority int) impl.Light {
	return impl.Light{ID: id, X: x, Y: y, Z: z, Radius: radius, Intensity: intensity, Priority: priority}
}

func TestBeginFrameRequiresMonotonic(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(10); err != nil {
		t.Fatalf("BeginFrame(10) failed: %v", err)
	}
	if err := b.BeginFrame(10); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("repeated frame error = %v, want ErrInvalidFrame", err)
	}
	if err := b.BeginFrame(9); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("backwards frame error = %v, want ErrInvalidFrame", err)
	}
	if err := b.BeginFrame(11); err != nil {
		t.Fatalf("BeginFrame(11) failed: %v", err)
	}
}

func TestAddLightValidation(t *testing.T) {
	b := newLightBuilder()
	if err := b.AddLight(lightAt("", 1, 1, 1, 1, 1, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("blank id error = %v, want ErrInvalidLight", err)
	}
	if err := b.AddLight(lightAt("lamp", 1, 1, 1, 0, 1, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("zero radius error = %v, want ErrInvalidLight", err)
	}
	if err := b.AddLight(lightAt("lamp", 1, 1, 1, -2, 1, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("negative radius error = %v, want ErrInvalidLight", err)
	}
	if err := b.AddLight(lightAt("lamp", 1, 1, 1, 2, -1, 0)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("negative intensity error = %v, want ErrInvalidLight", err)
	}
	if err := b.AddLight(lightAt("lamp", 1, 1, 1, 2, 1, -1)); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("negative priority error = %v, want ErrInvalidLight", err)
	}
}

func TestBuildBeforeBeginFails(t *testing.T) {
	b := newLightBuilder()
	if err := b.AddLight(lightAt("lamp", 5, 5, 5, 2, 1, 0)); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("AddLight before frame error = %v, want ErrNoFrame", err)
	}
	if _, err := b.Build(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Build before frame error = %v, want ErrNoFrame", err)
	}
}

func TestSingleLightAssignsOverlappingCells(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if err := b.AddLight(lightAt("lamp", 15, 15, 15, 6, 10, 1)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if stats.Assignments != 27 {
		t.Fatalf("assignments = %d, want 27 cells around the light", stats.Assignments)
	}
	for _, cell := range [][3]int{{0, 0, 0}, {2, 2, 2}} {
		lights := b.ClusterLights(cell[0], cell[1], cell[2])
		if len(lights) != 1 || lights[0] != "lamp" {
			t.Fatalf("ClusterLights(%v) = %#v, want lamp", cell, lights)
		}
	}
}

func TestLightOutsideGridIgnored(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if err := b.AddLight(lightAt("far", 1000, 1000, 1000, 1, 5, 0)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if stats.Assignments != 0 {
		t.Fatalf("assignments = %d, want 0 for light outside grid", stats.Assignments)
	}
	if got := len(b.ClusterLights(0, 0, 0)); got != 0 {
		t.Fatalf("cluster lights = %d, want 0", got)
	}
}

func TestPerCellCapKeepsPriority(t *testing.T) {
	b := impl.NewClusteredLightBuilder(impl.ClusterConfig{
		GridX: 1, GridY: 1, GridZ: 1,
		MaxLightsPerCell: 2,
		MaxAssignments:   8,
		CellSize:         10,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	lights := []impl.Light{
		lightAt("low", 5, 5, 5, 1, 100, 1),
		lightAt("high", 5, 5, 5, 1, 10, 5),
		lightAt("mid", 5, 5, 5, 1, 50, 3),
	}
	for _, light := range lights {
		if err := b.AddLight(light); err != nil {
			t.Fatalf("AddLight(%s) failed: %v", light.ID, err)
		}
	}
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if stats.OverflowCells != 1 {
		t.Fatalf("overflow cells = %d, want 1", stats.OverflowCells)
	}
	got := b.ClusterLights(0, 0, 0)
	if len(got) != 2 || got[0] != "high" || got[1] != "mid" {
		t.Fatalf("cluster lights = %#v, want high and mid by priority", got)
	}
}

func TestClusterLightsSortedByID(t *testing.T) {
	b := impl.NewClusteredLightBuilder(impl.ClusterConfig{
		GridX: 1, GridY: 1, GridZ: 1,
		MaxLightsPerCell: 4,
		MaxAssignments:   8,
		CellSize:         10,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	for _, id := range []string{"zulu", "alpha", "mike"} {
		if err := b.AddLight(lightAt(id, 5, 5, 5, 1, 1, 1)); err != nil {
			t.Fatalf("AddLight(%s) failed: %v", id, err)
		}
	}
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	got := b.ClusterLights(0, 0, 0)
	if len(got) != 3 || got[0] != "alpha" || got[1] != "mike" || got[2] != "zulu" {
		t.Fatalf("cluster lights = %#v, want lexicographic order", got)
	}
}

func TestAddOrderDoesNotChangeResult(t *testing.T) {
	build := func(order []int) []string {
		b := impl.NewClusteredLightBuilder(impl.ClusterConfig{
			GridX: 1, GridY: 1, GridZ: 1,
			MaxLightsPerCell: 2,
			MaxAssignments:   8,
			CellSize:         10,
		})
		if err := b.BeginFrame(1); err != nil {
			t.Fatalf("BeginFrame failed: %v", err)
		}
		lights := []impl.Light{
			lightAt("alpha", 5, 5, 5, 1, 10, 1),
			lightAt("bravo", 5, 5, 5, 1, 20, 1),
			lightAt("charlie", 5, 5, 5, 1, 30, 1),
		}
		for _, index := range order {
			if err := b.AddLight(lights[index]); err != nil {
				t.Fatalf("AddLight failed: %v", err)
			}
		}
		if _, err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		return b.ClusterLights(0, 0, 0)
	}
	forward := build([]int{0, 1, 2})
	backward := build([]int{2, 1, 0})
	if len(forward) != 2 || len(backward) != 2 || forward[0] != backward[0] || forward[1] != backward[1] {
		t.Fatalf("results differ by add order: %#v vs %#v", forward, backward)
	}
}

func TestAssignmentBudgetStopsNewAssignments(t *testing.T) {
	b := impl.NewClusteredLightBuilder(impl.ClusterConfig{
		GridX: 2, GridY: 1, GridZ: 1,
		MaxLightsPerCell: 2,
		MaxAssignments:   1,
		CellSize:         10,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	for _, light := range []impl.Light{
		lightAt("alpha", 5, 5, 5, 1, 1, 1),
		lightAt("bravo", 15, 5, 5, 1, 1, 1),
	} {
		if err := b.AddLight(light); err != nil {
			t.Fatalf("AddLight failed: %v", err)
		}
	}
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if !stats.BudgetExceeded {
		t.Fatal("budget exceeded = false, want true")
	}
	if stats.Assignments != 1 {
		t.Fatalf("assignments = %d, want budget of 1", stats.Assignments)
	}
	if got := len(b.ClusterLights(1, 0, 0)); got != 0 {
		t.Fatalf("second cluster lights = %d, want 0 after budget", got)
	}
}

func TestOverflowClustersCounted(t *testing.T) {
	b := impl.NewClusteredLightBuilder(impl.ClusterConfig{
		GridX: 1, GridY: 1, GridZ: 1,
		MaxLightsPerCell: 1,
		MaxAssignments:   8,
		CellSize:         10,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	for _, id := range []string{"one", "two", "three"} {
		if err := b.AddLight(lightAt(id, 5, 5, 5, 1, 1, 1)); err != nil {
			t.Fatalf("AddLight failed: %v", err)
		}
	}
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if stats.OverflowCells != 1 || stats.DroppedLights != 2 {
		t.Fatalf("stats = %+v, want one overflow cell and two dropped lights", stats)
	}
	if got := b.OverflowClusters(); got != 1 {
		t.Fatalf("OverflowClusters = %d, want 1", got)
	}
}

func TestBeginFrameClearsPrevious(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame(1) failed: %v", err)
	}
	if err := b.AddLight(lightAt("lamp", 5, 5, 5, 1, 1, 1)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if err := b.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) failed: %v", err)
	}
	if got := b.LightCount(); got != 0 {
		t.Fatalf("lights after new frame = %d, want 0", got)
	}
	if got := len(b.ClusterLights(0, 0, 0)); got != 0 {
		t.Fatalf("cluster lights after new frame = %d, want 0", got)
	}
	if _, err := b.Build(); err != nil {
		t.Fatalf("empty Build failed: %v", err)
	}
}

func TestStatsCounts(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(3); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if err := b.AddLight(lightAt("a", 5, 5, 5, 1, 1, 1)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	if err := b.AddLight(lightAt("b", 25, 25, 25, 1, 1, 1)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	stats := b.Stats()
	if stats.Frame != 3 || stats.Lights != 2 || stats.Assignments != 2 {
		t.Fatalf("stats = %+v, want frame 3, two lights, two assignments", stats)
	}
	if got := b.LightCount(); got != 2 {
		t.Fatalf("LightCount = %d, want 2", got)
	}
}

func TestConcurrentAddLightsDeterministic(t *testing.T) {
	b := impl.NewClusteredLightBuilder(impl.ClusterConfig{
		GridX: 1, GridY: 1, GridZ: 1,
		MaxLightsPerCell: 16,
		MaxAssignments:   32,
		CellSize:         10,
	})
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			errs <- b.AddLight(lightAt(fmt.Sprintf("lamp-%02d", index), 5, 5, 5, 1, 1, 1))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddLight error = %v", err)
		}
	}
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if stats.Lights != workers || stats.DroppedLights != 0 {
		t.Fatalf("stats = %+v, want %d lights and no drops", stats, workers)
	}
	got := b.ClusterLights(0, 0, 0)
	if len(got) != workers {
		t.Fatalf("cluster lights = %d, want %d", len(got), workers)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1] >= got[i] {
			t.Fatalf("cluster lights not sorted: %#v", got)
		}
	}
}

func TestSnapshotRestorePreservesClusters(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(4); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if err := b.AddLight(lightAt("lamp", 15, 15, 15, 3, 10, 1)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLightBuilder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	original := b.ClusterLights(1, 1, 1)
	copied := restored.ClusterLights(1, 1, 1)
	if len(copied) != len(original) || len(copied) != 1 || copied[0] != original[0] {
		t.Fatalf("restored cluster = %#v, want %#v", copied, original)
	}
	if got := restored.Stats().Frame; got != 4 {
		t.Fatalf("restored frame = %d, want 4", got)
	}
	if err := restored.BeginFrame(5); err != nil {
		t.Fatalf("BeginFrame after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	b := newLightBuilder()
	if err := b.BeginFrame(1); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if err := b.AddLight(lightAt("lamp", 5, 5, 5, 1, 1, 1)); err != nil {
		t.Fatalf("AddLight failed: %v", err)
	}
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := len(b.ClusterLights(0, 0, 0)); got != 1 {
		t.Fatalf("cluster lights after bad restore = %d, want 1", got)
	}
}
