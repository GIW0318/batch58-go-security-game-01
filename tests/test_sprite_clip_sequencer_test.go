package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-render-01"
)

func newSequencer() *impl.SpriteClipSequencer {
	return impl.NewSpriteClipSequencer(impl.SpriteConfig{
		MaxEntities:        4,
		MaxClips:           4,
		MaxTicksPerAdvance: 20,
	})
}

func onceClip() impl.SpriteClip {
	return impl.SpriteClip{
		Name:       "once",
		Frames:     []int{10, 11, 12},
		FrameTicks: 2,
		LoopMode:   impl.LoopOnce,
		Events:     map[int]string{1: "mid", 2: "end"},
	}
}

func loopClip() impl.SpriteClip {
	return impl.SpriteClip{
		Name:       "loop",
		Frames:     []int{20, 21},
		FrameTicks: 1,
		LoopMode:   impl.LoopLoop,
	}
}

func pingpongClip() impl.SpriteClip {
	return impl.SpriteClip{
		Name:       "pingpong",
		Frames:     []int{30, 31, 32},
		FrameTicks: 1,
		LoopMode:   impl.LoopPingPong,
	}
}

func mustRegister(t *testing.T, s *impl.SpriteClipSequencer, def impl.SpriteClip) {
	t.Helper()
	if err := s.RegisterClip(def); err != nil {
		t.Fatalf("RegisterClip(%q) failed: %v", def.Name, err)
	}
}

func mustPlay(t *testing.T, s *impl.SpriteClipSequencer, entity, clip string) impl.PlaybackState {
	t.Helper()
	state, err := s.Play(entity, clip)
	if err != nil {
		t.Fatalf("Play(%q, %q) failed: %v", entity, clip, err)
	}
	return state
}

func mustAdvance(t *testing.T, s *impl.SpriteClipSequencer, entity string, ticks int) impl.AdvanceResult {
	t.Helper()
	result, err := s.Advance(entity, ticks)
	if err != nil {
		t.Fatalf("Advance(%q, %d) failed: %v", entity, ticks, err)
	}
	return result
}

func TestRegisterClipValidation(t *testing.T) {
	s := newSequencer()
	invalid := []impl.SpriteClip{
		{Name: "", Frames: []int{0}, FrameTicks: 1, LoopMode: impl.LoopOnce},
		{Name: "bad", Frames: nil, FrameTicks: 1, LoopMode: impl.LoopOnce},
		{Name: "bad", Frames: []int{0}, FrameTicks: 0, LoopMode: impl.LoopOnce},
		{Name: "bad", Frames: []int{0}, FrameTicks: 1, LoopMode: "bounce"},
	}
	for i, def := range invalid {
		if err := s.RegisterClip(def); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid clip %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	mustRegister(t, s, onceClip())
	if got := s.ClipCount(); got != 1 {
		t.Fatalf("clip count = %d, want 1", got)
	}
	if err := s.RegisterClip(onceClip()); !errors.Is(err, impl.ErrClipExists) {
		t.Fatalf("duplicate clip error = %v, want ErrClipExists", err)
	}
}

func TestRegisterClipLimit(t *testing.T) {
	s := impl.NewSpriteClipSequencer(impl.SpriteConfig{
		MaxEntities:        2,
		MaxClips:           1,
		MaxTicksPerAdvance: 20,
	})
	mustRegister(t, s, onceClip())
	if err := s.RegisterClip(loopClip()); !errors.Is(err, impl.ErrClipLimit) {
		t.Fatalf("second clip error = %v, want ErrClipLimit", err)
	}
	if got := s.ClipCount(); got != 1 {
		t.Fatalf("clip count = %d, want 1", got)
	}
}

func TestPlayStartsAndRestarts(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	if _, err := s.Play("e1", "missing"); !errors.Is(err, impl.ErrClipNotFound) {
		t.Fatalf("unknown clip error = %v, want ErrClipNotFound", err)
	}
	state := mustPlay(t, s, "e1", "once")
	if state.ClipName != "once" || state.FrameIndex != 0 || state.Frame != 10 {
		t.Fatalf("initial state = %+v, want once frame index 0 frame 10", state)
	}
	if state.TicksInFrame != 0 || state.TotalTicks != 0 || state.Finished {
		t.Fatalf("initial cursor = %+v, want zero ticks and not finished", state)
	}
	mustAdvance(t, s, "e1", 2)
	restarted := mustPlay(t, s, "e1", "once")
	if restarted.FrameIndex != 0 || restarted.TotalTicks != 0 || restarted.PendingClip != "" {
		t.Fatalf("restarted state = %+v, want reset cursor", restarted)
	}
}

func TestPlayEntityLimit(t *testing.T) {
	s := impl.NewSpriteClipSequencer(impl.SpriteConfig{
		MaxEntities:        1,
		MaxClips:           4,
		MaxTicksPerAdvance: 20,
	})
	mustRegister(t, s, onceClip())
	mustPlay(t, s, "e1", "once")
	if _, err := s.Play("e2", "once"); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("second entity error = %v, want ErrEntityLimit", err)
	}
	if got := s.EntityCount(); got != 1 {
		t.Fatalf("entity count = %d, want 1", got)
	}
	if got := s.ActiveCount(); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}
}

func TestAdvanceFrames(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	mustPlay(t, s, "e1", "once")
	first := mustAdvance(t, s, "e1", 1)
	if first.State.FrameIndex != 0 || first.State.TicksInFrame != 1 || first.State.TotalTicks != 1 {
		t.Fatalf("after one tick = %+v, want frame 0 ticks 1 total 1", first.State)
	}
	second := mustAdvance(t, s, "e1", 1)
	if second.State.FrameIndex != 1 || second.State.TicksInFrame != 0 || second.State.Frame != 11 {
		t.Fatalf("after frame tick = %+v, want frame index 1 frame 11", second.State)
	}
	third := mustAdvance(t, s, "e1", 1)
	if third.State.FrameIndex != 1 || third.State.TicksInFrame != 1 || third.State.TotalTicks != 3 {
		t.Fatalf("mid frame = %+v, want frame index 1 ticks 1 total 3", third.State)
	}
}

func TestAdvanceFiresFrameEvents(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	mustPlay(t, s, "e1", "once")
	first := mustAdvance(t, s, "e1", 2)
	if len(first.Events) != 1 || first.Events[0] != "mid" {
		t.Fatalf("events at frame 1 = %v, want [mid]", first.Events)
	}
	quiet := mustAdvance(t, s, "e1", 1)
	if len(quiet.Events) != 0 || quiet.State.FrameIndex != 1 {
		t.Fatalf("events inside frame = %v, want none", quiet.Events)
	}
	last := mustAdvance(t, s, "e1", 1)
	if len(last.Events) != 1 || last.Events[0] != "end" {
		t.Fatalf("events at frame 2 = %v, want [end]", last.Events)
	}
}

func TestAdvanceOnceFinishes(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	mustPlay(t, s, "e1", "once")
	result := mustAdvance(t, s, "e1", 20)
	if !result.State.Finished || result.State.Status != impl.StatusFinished {
		t.Fatalf("finished state = %+v, want finished", result.State)
	}
	if result.State.FrameIndex != 2 || result.State.Frame != 12 {
		t.Fatalf("last frame = %+v, want index 2 frame 12", result.State)
	}
	if got := s.ActiveCount(); got != 0 {
		t.Fatalf("active count after finish = %d, want 0", got)
	}
	if got := s.EntityCount(); got != 1 {
		t.Fatalf("entity count after finish = %d, want 1", got)
	}
	before := result.State.TotalTicks
	again := mustAdvance(t, s, "e1", 1)
	if !again.State.Finished || again.State.TotalTicks != before || len(again.Events) != 0 {
		t.Fatalf("advance after finish = %+v events %v, want unchanged", again.State, again.Events)
	}
}

func TestAdvanceLoopWraps(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, loopClip())
	mustPlay(t, s, "e1", "loop")
	result := mustAdvance(t, s, "e1", 4)
	if result.State.FrameIndex != 0 || result.State.TotalTicks != 4 {
		t.Fatalf("loop state = %+v, want frame index 0 total 4", result.State)
	}
	if result.State.LoopCount != 2 || result.Wraps != 2 {
		t.Fatalf("loop counters = %d/%d, want 2/2", result.State.LoopCount, result.Wraps)
	}
	if result.State.Finished {
		t.Fatal("loop playback finished, want playing")
	}
}

func TestAdvanceTickBudget(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, loopClip())
	mustPlay(t, s, "e1", "loop")
	if _, err := s.Advance("e1", 21); !errors.Is(err, impl.ErrTickBudget) {
		t.Fatalf("over budget error = %v, want ErrTickBudget", err)
	}
	state, _ := s.State("e1")
	if state.TotalTicks != 0 || state.FrameIndex != 0 {
		t.Fatalf("state after rejected advance = %+v, want unchanged", state)
	}
	if _, err := s.Advance("e1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero tick error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Advance("e1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative tick error = %v, want ErrInvalidRequest", err)
	}
}

func TestAdvanceUnknownEntity(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, loopClip())
	if _, err := s.Advance("ghost", 1); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown advance error = %v, want ErrEntityNotFound", err)
	}
	if _, err := s.QueueClip("ghost", "loop"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown queue error = %v, want ErrEntityNotFound", err)
	}
	if s.CancelQueuedClip("ghost") {
		t.Fatal("CancelQueuedClip(ghost) = true, want false")
	}
	if _, ok := s.State("ghost"); ok {
		t.Fatal("State(ghost) = found, want missing")
	}
}

func TestQueueClipAppliesAtFrameBoundary(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	mustRegister(t, s, loopClip())
	mustPlay(t, s, "e1", "once")
	mustAdvance(t, s, "e1", 1)
	queued, err := s.QueueClip("e1", "loop")
	if err != nil {
		t.Fatalf("QueueClip failed: %v", err)
	}
	if queued.PendingClip != "loop" || queued.ClipName != "once" {
		t.Fatalf("queued state = %+v, want pending loop on current once", queued)
	}
	result := mustAdvance(t, s, "e1", 1)
	if result.State.ClipName != "loop" || result.State.FrameIndex != 0 || result.State.TicksInFrame != 0 {
		t.Fatalf("state after boundary = %+v, want loop frame 0", result.State)
	}
	if result.State.PendingClip != "" {
		t.Fatalf("pending after boundary = %q, want empty", result.State.PendingClip)
	}
	if result.State.TotalTicks != 2 {
		t.Fatalf("total ticks after boundary = %d, want 2", result.State.TotalTicks)
	}
	if len(result.Events) != 0 {
		t.Fatalf("events on switch = %v, want none", result.Events)
	}
}

func TestQueueReplaceAndCancel(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	mustRegister(t, s, loopClip())
	mustPlay(t, s, "e1", "once")
	mustAdvance(t, s, "e1", 1)
	if _, err := s.QueueClip("e1", "loop"); err != nil {
		t.Fatalf("QueueClip(loop) failed: %v", err)
	}
	replaced, err := s.QueueClip("e1", "once")
	if err != nil {
		t.Fatalf("QueueClip(once) failed: %v", err)
	}
	if replaced.PendingClip != "once" {
		t.Fatalf("pending after replace = %q, want once", replaced.PendingClip)
	}
	if !s.CancelQueuedClip("e1") {
		t.Fatal("CancelQueuedClip = false, want true")
	}
	if s.CancelQueuedClip("e1") {
		t.Fatal("second CancelQueuedClip = true, want false")
	}
	state, _ := s.State("e1")
	if state.PendingClip != "" {
		t.Fatalf("pending after cancel = %q, want empty", state.PendingClip)
	}
	result := mustAdvance(t, s, "e1", 1)
	if result.State.ClipName != "once" || result.State.FrameIndex != 1 {
		t.Fatalf("state after cancel = %+v, want once frame index 1", result.State)
	}
	if len(result.Events) != 1 || result.Events[0] != "mid" {
		t.Fatalf("events after normal frame = %v, want [mid]", result.Events)
	}
}

func TestStopAndCounts(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, onceClip())
	mustPlay(t, s, "e1", "once")
	mustPlay(t, s, "e2", "once")
	if got := s.ActiveCount(); got != 2 {
		t.Fatalf("active count = %d, want 2", got)
	}
	if got := s.EntityCount(); got != 2 {
		t.Fatalf("entity count = %d, want 2", got)
	}
	if err := s.Stop("e1"); err != nil {
		t.Fatalf("Stop(e1) failed: %v", err)
	}
	if _, ok := s.State("e1"); ok {
		t.Fatal("State(e1) = found after stop, want missing")
	}
	if err := s.Stop("e1"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("second stop error = %v, want ErrEntityNotFound", err)
	}
	if got := s.ActiveCount(); got != 1 {
		t.Fatalf("active count after stop = %d, want 1", got)
	}
	if got := s.EntityCount(); got != 1 {
		t.Fatalf("entity count after stop = %d, want 1", got)
	}
	mustAdvance(t, s, "e2", 20)
	if got := s.ActiveCount(); got != 0 {
		t.Fatalf("active count after finish = %d, want 0", got)
	}
	if got := s.EntityCount(); got != 1 {
		t.Fatalf("entity count after finish = %d, want 1", got)
	}
}

func TestConcurrentAdvanceTotals(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, loopClip())
	mustPlay(t, s, "e1", "loop")
	const workers = 10
	const ticksEach = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Advance("e1", ticksEach)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent advance error = %v, want nil", err)
		}
	}
	state, _ := s.State("e1")
	if state.TotalTicks != workers*ticksEach {
		t.Fatalf("total ticks = %d, want %d", state.TotalTicks, workers*ticksEach)
	}
	if state.FrameIndex != 0 || state.LoopCount != 25 {
		t.Fatalf("frame/loops = %d/%d, want 0/25", state.FrameIndex, state.LoopCount)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	s := newSequencer()
	mustRegister(t, s, loopClip())
	mustRegister(t, s, onceClip())
	mustPlay(t, s, "e1", "loop")
	mustAdvance(t, s, "e1", 3)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSequencer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.State("e1")
	if !ok || state.ClipName != "loop" || state.FrameIndex != 1 || state.LoopCount != 1 || state.TotalTicks != 3 {
		t.Fatalf("restored state = %+v, %v; want loop index 1 loop 1 total 3", state, ok)
	}
	if got := restored.ClipCount(); got != 2 {
		t.Fatalf("restored clip count = %d, want 2", got)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	kept, ok := restored.State("e1")
	if !ok || kept.ClipName != "loop" || kept.FrameIndex != 1 {
		t.Fatalf("state after bad restore = %+v, %v; want unchanged", kept, ok)
	}
}
