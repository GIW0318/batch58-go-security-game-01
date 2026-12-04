package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-02"
)

var schedulerJitter = []impl.JitterOffset{
	{X: 0.25, Y: -0.25},
	{X: -0.50, Y: 0.50},
	{X: 0.75, Y: 0.00},
	{X: 0.00, Y: 0.75},
}

func newScheduler() *impl.TaaSampleScheduler {
	return impl.NewTaaSampleScheduler(impl.SchedulerConfig{
		MaxAccumulatedSamples: 4,
		MaxViews:              3,
		Jitter:                schedulerJitter,
	})
}

func registerView(t *testing.T, s *impl.TaaSampleScheduler, viewID string) {
	t.Helper()
	if err := s.RegisterView(viewID, 1280, 720); err != nil {
		t.Fatalf("RegisterView(%q) failed: %v", viewID, err)
	}
}

func requestSample(t *testing.T, s *impl.TaaSampleScheduler, viewID string, frame uint64) impl.SampleResult {
	t.Helper()
	sample, err := s.RequestSample(viewID, frame)
	if err != nil {
		t.Fatalf("RequestSample(%q, %d) failed: %v", viewID, frame, err)
	}
	return sample
}

func TestRegisterViewValidatesAndRejectsDuplicates(t *testing.T) {
	s := newScheduler()
	if err := s.RegisterView("", 100, 100); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("blank view error = %v, want ErrInvalidView", err)
	}
	if err := s.RegisterView("view-a", 0, 100); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("zero width error = %v, want ErrInvalidView", err)
	}
	registerView(t, s, "view-a")
	if err := s.RegisterView("view-a", 640, 480); !errors.Is(err, impl.ErrViewExists) {
		t.Fatalf("duplicate view error = %v, want ErrViewExists", err)
	}
	if got := s.ViewCount(); got != 1 {
		t.Fatalf("view count = %d, want 1", got)
	}
}

func TestRegisterEnforcesViewLimit(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-1")
	registerView(t, s, "view-2")
	registerView(t, s, "view-3")
	if err := s.RegisterView("view-4", 320, 240); !errors.Is(err, impl.ErrViewLimit) {
		t.Fatalf("over limit error = %v, want ErrViewLimit", err)
	}
	if !s.UnregisterView("view-2") {
		t.Fatal("UnregisterView(view-2) = false, want true")
	}
	if err := s.RegisterView("view-4", 320, 240); err != nil {
		t.Fatalf("register after freeing slot failed: %v", err)
	}
	if got := s.ViewCount(); got != 3 {
		t.Fatalf("view count = %d, want 3", got)
	}
}

func TestRequestSampleAdvancesSequence(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-seq")
	first := requestSample(t, s, "view-seq", 10)
	if first.SampleIndex != 0 || first.JitterX != 0.25 || first.JitterY != -0.25 {
		t.Fatalf("first sample = %+v, want index 0 and first jitter offset", first)
	}
	if first.Frame != 10 || first.Accumulated != 1 || first.Generation != 1 {
		t.Fatalf("first sample state = %+v, want frame 10 accumulated 1 generation 1", first)
	}
	second := requestSample(t, s, "view-seq", 11)
	if second.SampleIndex != 1 || second.JitterX != -0.50 || second.JitterY != 0.50 {
		t.Fatalf("second sample = %+v, want index 1 and second jitter offset", second)
	}
	if second.Accumulated != 2 || second.Generation != 1 {
		t.Fatalf("second sample state = %+v, want accumulated 2 generation 1", second)
	}
	if got := s.HistoryDepth("view-seq"); got != 2 {
		t.Fatalf("history depth = %d, want 2", got)
	}
}

func TestDuplicateFrameReturnsSameSample(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-dup")
	first := requestSample(t, s, "view-dup", 7)
	second := requestSample(t, s, "view-dup", 7)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("duplicate sample = %+v, want identical to %+v", second, first)
	}
	if got := s.HistoryDepth("view-dup"); got != 1 {
		t.Fatalf("history depth after duplicate = %d, want 1", got)
	}
	stats, ok := s.Stats("view-dup")
	if !ok {
		t.Fatal("Stats(view-dup) = missing, want present")
	}
	if stats.FramesRequested != 1 {
		t.Fatalf("frames requested = %d, want 1", stats.FramesRequested)
	}
}

func TestFrameOrderRejectsOlderFrame(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-order")
	requestSample(t, s, "view-order", 20)
	if _, err := s.RequestSample("view-order", 19); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if got := s.HistoryDepth("view-order"); got != 1 {
		t.Fatalf("history depth after rejection = %d, want 1", got)
	}
	stats, ok := s.Stats("view-order")
	if !ok || stats.LastFrame != 20 || stats.FramesRequested != 1 {
		t.Fatalf("stats after rejection = %+v, %v; want last frame 20 and one request", stats, ok)
	}
}

func TestRequestSampleRejectsUnknownView(t *testing.T) {
	s := newScheduler()
	if _, err := s.RequestSample("missing", 1); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("unknown view error = %v, want ErrViewNotFound", err)
	}
	if err := s.Invalidate("missing", impl.ResetCameraCut); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("invalidate unknown view error = %v, want ErrViewNotFound", err)
	}
	if _, ok := s.Stats("missing"); ok {
		t.Fatal("Stats(missing) = present, want missing")
	}
}

func TestCameraCutInvalidatesHistory(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-cut")
	requestSample(t, s, "view-cut", 1)
	requestSample(t, s, "view-cut", 2)
	requestSample(t, s, "view-cut", 3)
	if got := s.HistoryDepth("view-cut"); got != 3 {
		t.Fatalf("history depth before cut = %d, want 3", got)
	}
	if err := s.Invalidate("view-cut", impl.ResetCameraCut); err != nil {
		t.Fatalf("Invalidate(camera_cut) failed: %v", err)
	}
	if got := s.HistoryDepth("view-cut"); got != 0 {
		t.Fatalf("history depth after cut = %d, want 0", got)
	}
	if got := s.Generation("view-cut"); got != 2 {
		t.Fatalf("generation after cut = %d, want 2", got)
	}
	next := requestSample(t, s, "view-cut", 4)
	if next.SampleIndex != 0 || next.JitterX != 0.25 || next.Accumulated != 1 || next.Generation != 2 {
		t.Fatalf("sample after cut = %+v, want a fresh first sample in generation 2", next)
	}
}

func TestResizeViewResetsOnlyOnChange(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-resize")
	requestSample(t, s, "view-resize", 1)
	requestSample(t, s, "view-resize", 2)
	if err := s.ResizeView("view-resize", 1280, 720); err != nil {
		t.Fatalf("same size ResizeView failed: %v", err)
	}
	if got := s.HistoryDepth("view-resize"); got != 2 {
		t.Fatalf("history depth after same size = %d, want 2", got)
	}
	if got := s.Generation("view-resize"); got != 1 {
		t.Fatalf("generation after same size = %d, want 1", got)
	}
	if err := s.ResizeView("view-resize", 1920, 1080); err != nil {
		t.Fatalf("changed size ResizeView failed: %v", err)
	}
	if got := s.HistoryDepth("view-resize"); got != 0 {
		t.Fatalf("history depth after resize = %d, want 0", got)
	}
	if got := s.Generation("view-resize"); got != 2 {
		t.Fatalf("generation after resize = %d, want 2", got)
	}
	if err := s.ResizeView("view-resize", -1, 1080); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("invalid resize error = %v, want ErrInvalidView", err)
	}
	next := requestSample(t, s, "view-resize", 3)
	if next.SampleIndex != 0 || next.Generation != 2 {
		t.Fatalf("sample after resize = %+v, want fresh sample in generation 2", next)
	}
}

func TestInvalidateRejectsUnknownReason(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-reason")
	requestSample(t, s, "view-reason", 1)
	if err := s.Invalidate("view-reason", "scene_change"); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("unknown reason error = %v, want ErrInvalidReason", err)
	}
	if got := s.HistoryDepth("view-reason"); got != 1 {
		t.Fatalf("history depth after invalid reason = %d, want 1", got)
	}
	if got := s.Generation("view-reason"); got != 1 {
		t.Fatalf("generation after invalid reason = %d, want 1", got)
	}
}

func TestUnregisterViewClearsState(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-drop")
	requestSample(t, s, "view-drop", 1)
	if !s.UnregisterView("view-drop") {
		t.Fatal("first UnregisterView = false, want true")
	}
	if _, err := s.RequestSample("view-drop", 2); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("request after unregister error = %v, want ErrViewNotFound", err)
	}
	if s.UnregisterView("view-drop") {
		t.Fatal("second UnregisterView = true, want false")
	}
	if got := s.ViewCount(); got != 0 {
		t.Fatalf("view count = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesTimeline(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-s1")
	registerView(t, s, "view-s2")
	requestSample(t, s, "view-s1", 1)
	requestSample(t, s, "view-s1", 2)
	requestSample(t, s, "view-s2", 5)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScheduler()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.HistoryDepth("view-s1"); got != 2 {
		t.Fatalf("restored s1 depth = %d, want 2", got)
	}
	if got := restored.HistoryDepth("view-s2"); got != 1 {
		t.Fatalf("restored s2 depth = %d, want 1", got)
	}
	replay := requestSample(t, restored, "view-s1", 2)
	if replay.SampleIndex != 1 || replay.Accumulated != 2 {
		t.Fatalf("replayed frame sample = %+v, want cached index 1 accumulated 2", replay)
	}
	next := requestSample(t, restored, "view-s1", 3)
	if next.SampleIndex != 2 || next.Accumulated != 3 || next.Generation != 1 {
		t.Fatalf("next sample after restore = %+v, want index 2 accumulated 3 generation 1", next)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-bad")
	requestSample(t, s, "view-bad", 1)
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := s.HistoryDepth("view-bad"); got != 1 {
		t.Fatalf("history depth after bad restore = %d, want 1", got)
	}
}

func TestStatsReportsPerView(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-stats")
	requestSample(t, s, "view-stats", 1)
	requestSample(t, s, "view-stats", 2)
	if err := s.Invalidate("view-stats", impl.ResetHistoryReason); err != nil {
		t.Fatalf("Invalidate(history_reset) failed: %v", err)
	}
	requestSample(t, s, "view-stats", 3)
	stats, ok := s.Stats("view-stats")
	if !ok {
		t.Fatal("Stats(view-stats) = missing, want present")
	}
	if stats.FramesRequested != 3 || stats.Resets != 1 || stats.LastFrame != 3 || stats.Accumulated != 1 || stats.Generation != 2 {
		t.Fatalf("stats = %+v, want 3 requests, 1 reset, frame 3, accumulated 1, generation 2", stats)
	}
}

func TestConcurrentDuplicateRequestsKeepOneSample(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-race")
	const workers = 24
	results := make([]impl.SampleResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = s.RequestSample("view-race", 42)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error = %v, want nil", i, errs[i])
		}
		if !reflect.DeepEqual(results[i], results[0]) {
			t.Fatalf("worker %d sample = %+v, want %+v", i, results[i], results[0])
		}
	}
	if got := s.HistoryDepth("view-race"); got != 1 {
		t.Fatalf("history depth after race = %d, want 1", got)
	}
	stats, ok := s.Stats("view-race")
	if !ok || stats.FramesRequested != 1 {
		t.Fatalf("stats after race = %+v, %v; want one request", stats, ok)
	}
}

func TestViewsAdvanceIndependently(t *testing.T) {
	s := newScheduler()
	registerView(t, s, "view-a")
	registerView(t, s, "view-b")
	requestSample(t, s, "view-a", 1)
	requestSample(t, s, "view-a", 2)
	requestSample(t, s, "view-b", 1)
	if got := s.HistoryDepth("view-a"); got != 2 {
		t.Fatalf("view-a depth = %d, want 2", got)
	}
	if got := s.HistoryDepth("view-b"); got != 1 {
		t.Fatalf("view-b depth = %d, want 1", got)
	}
	if err := s.Invalidate("view-a", impl.ResetCameraCut); err != nil {
		t.Fatalf("Invalidate(view-a) failed: %v", err)
	}
	if got := s.HistoryDepth("view-a"); got != 0 {
		t.Fatalf("view-a depth after cut = %d, want 0", got)
	}
	if got := s.HistoryDepth("view-b"); got != 1 {
		t.Fatalf("view-b depth after view-a cut = %d, want 1", got)
	}
	nextB := requestSample(t, s, "view-b", 2)
	if nextB.SampleIndex != 1 || nextB.Generation != 1 {
		t.Fatalf("view-b next sample = %+v, want index 1 generation 1", nextB)
	}
	nextA := requestSample(t, s, "view-a", 3)
	if nextA.SampleIndex != 0 || nextA.Generation != 2 {
		t.Fatalf("view-a next sample = %+v, want index 0 generation 2", nextA)
	}
}
