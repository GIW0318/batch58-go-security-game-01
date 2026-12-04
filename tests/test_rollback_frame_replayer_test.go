package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-07"
)

func newReplayer() *impl.RollbackFrameReplayer {
	return impl.NewRollbackFrameReplayer(impl.ReplayConfig{
		RollbackWindow:    4,
		HistoryLimit:      4,
		MaxPlayers:        4,
		MaxInputsPerFrame: 2,
		Seed:              7,
	})
}

func playerInput(frame int, player, action string, value int) impl.Input {
	return impl.Input{Frame: frame, Player: player, Action: action, Value: value}
}

func mustAdvance(t *testing.T, r *impl.RollbackFrameReplayer, frames int) {
	t.Helper()
	if err := r.Advance(frames); err != nil {
		t.Fatalf("Advance(%d) failed: %v", frames, err)
	}
}

func mustSubmit(t *testing.T, r *impl.RollbackFrameReplayer, in impl.Input) impl.RollbackResult {
	t.Helper()
	result, err := r.SubmitInput(in)
	if err != nil {
		t.Fatalf("SubmitInput(%+v) failed: %v", in, err)
	}
	return result
}

func TestInitialStateAndFirstInput(t *testing.T) {
	r := newReplayer()
	if got := r.CurrentFrame(); got != 0 {
		t.Fatalf("CurrentFrame() = %d, want 0", got)
	}
	if got := r.ConfirmedFrame(); got != -1 {
		t.Fatalf("ConfirmedFrame() = %d, want -1", got)
	}
	cfg := r.Config()
	if cfg.RollbackWindow != 4 || cfg.MaxPlayers != 4 || cfg.MaxInputsPerFrame != 2 {
		t.Fatalf("Config() = %+v, want the configured limits", cfg)
	}
	result := mustSubmit(t, r, playerInput(0, "p1", "move", 3))
	if result.Digest == "" {
		t.Fatal("result digest is empty after the first input")
	}
	if got := r.BufferedInputs(); got != 1 {
		t.Fatalf("BufferedInputs() = %d, want 1", got)
	}
}

func TestSubmitAtCurrentFrame(t *testing.T) {
	r := newReplayer()
	mustSubmit(t, r, playerInput(0, "p1", "move", 3))
	inputs, err := r.InputAt(0)
	if err != nil {
		t.Fatalf("InputAt(0) failed: %v", err)
	}
	if len(inputs) != 1 {
		t.Fatalf("InputAt(0) = %+v, want one input", inputs)
	}
	if inputs[0].Player != "p1" || inputs[0].Action != "move" || inputs[0].Value != 3 {
		t.Fatalf("stored input = %+v, want p1/move/3", inputs[0])
	}
	stats := r.Stats()
	if stats.Accepted != 1 || stats.Rollbacks != 0 {
		t.Fatalf("stats = %+v, want one accepted input and no rollback", stats)
	}
}

func TestFutureFrameRejected(t *testing.T) {
	r := newReplayer()
	if _, err := r.SubmitInput(playerInput(1, "p1", "move", 1)); !errors.Is(err, impl.ErrFutureFrame) {
		t.Fatalf("future frame error = %v, want ErrFutureFrame", err)
	}
	if got := r.BufferedInputs(); got != 0 {
		t.Fatalf("BufferedInputs() = %d, want 0", got)
	}
}

func TestPlayerBudget(t *testing.T) {
	r := impl.NewRollbackFrameReplayer(impl.ReplayConfig{
		RollbackWindow:    4,
		HistoryLimit:      4,
		MaxPlayers:        2,
		MaxInputsPerFrame: 4,
		Seed:              7,
	})
	mustSubmit(t, r, playerInput(0, "p1", "move", 1))
	mustSubmit(t, r, playerInput(0, "p2", "move", 2))
	if _, err := r.SubmitInput(playerInput(0, "p3", "move", 3)); !errors.Is(err, impl.ErrPlayerBudget) {
		t.Fatalf("player budget error = %v, want ErrPlayerBudget", err)
	}
}

func TestFrameInputBudget(t *testing.T) {
	r := newReplayer()
	mustSubmit(t, r, playerInput(0, "p1", "move", 1))
	mustSubmit(t, r, playerInput(0, "p2", "move", 2))
	if _, err := r.SubmitInput(playerInput(0, "p3", "move", 3)); !errors.Is(err, impl.ErrFrameFull) {
		t.Fatalf("frame budget error = %v, want ErrFrameFull", err)
	}
	if got := r.BufferedInputs(); got != 2 {
		t.Fatalf("BufferedInputs() = %d, want 2", got)
	}
}

func TestDuplicateInputIsIdempotent(t *testing.T) {
	r := newReplayer()
	in := playerInput(0, "p1", "move", 5)
	first := mustSubmit(t, r, in)
	second := mustSubmit(t, r, in)
	if second.FromFrame != -1 || second.Replayed != 0 {
		t.Fatalf("duplicate result = %+v, want no rollback", second)
	}
	if second.Digest != first.Digest {
		t.Fatalf("digest changed on duplicate: %q then %q", first.Digest, second.Digest)
	}
	if got := r.BufferedInputs(); got != 1 {
		t.Fatalf("BufferedInputs() = %d, want 1", got)
	}
}

func TestConflictingInputRejected(t *testing.T) {
	r := newReplayer()
	mustSubmit(t, r, playerInput(0, "p1", "move", 5))
	before := r.Digest()
	if _, err := r.SubmitInput(playerInput(0, "p1", "move", 6)); !errors.Is(err, impl.ErrInputConflict) {
		t.Fatalf("conflict error = %v, want ErrInputConflict", err)
	}
	if r.Digest() != before {
		t.Fatalf("digest changed on conflicting input: %q then %q", before, r.Digest())
	}
}

func TestLateInputTriggersRollback(t *testing.T) {
	r := newReplayer()
	mustAdvance(t, r, 3)
	result := mustSubmit(t, r, playerInput(1, "p1", "jump", 2))
	if result.FromFrame != 1 {
		t.Fatalf("rollback start = %d, want 1", result.FromFrame)
	}
	if result.Replayed != 3 {
		t.Fatalf("replayed frames = %d, want 3", result.Replayed)
	}
	stats := r.Stats()
	if stats.Rollbacks != 1 || stats.ReplayedFrames < 3 {
		t.Fatalf("stats = %+v, want one rollback and at least three replayed frames", stats)
	}
}

func TestCanonicalOrderGivesSameDigest(t *testing.T) {
	cfg := impl.ReplayConfig{RollbackWindow: 4, HistoryLimit: 4, MaxPlayers: 4, MaxInputsPerFrame: 2, Seed: 11}
	first := impl.NewRollbackFrameReplayer(cfg)
	mustAdvance(t, first, 1)
	mustSubmit(t, first, playerInput(1, "p1", "fire", 1))
	mustSubmit(t, first, playerInput(0, "p2", "move", 2))

	second := impl.NewRollbackFrameReplayer(cfg)
	mustAdvance(t, second, 1)
	mustSubmit(t, second, playerInput(0, "p2", "move", 2))
	mustSubmit(t, second, playerInput(1, "p1", "fire", 1))

	if first.Digest() != second.Digest() {
		t.Fatalf("digests differ by submission order: %q vs %q", first.Digest(), second.Digest())
	}
	inputs, err := second.InputAt(0)
	if err != nil {
		t.Fatalf("InputAt(0) failed: %v", err)
	}
	if len(inputs) != 1 || inputs[0].Player != "p2" {
		t.Fatalf("frame 0 inputs = %+v, want only p2", inputs)
	}
}

func TestConfirmClosesFrames(t *testing.T) {
	r := newReplayer()
	mustAdvance(t, r, 2)
	if err := r.Confirm(0); err != nil {
		t.Fatalf("Confirm(0) failed: %v", err)
	}
	if got := r.ConfirmedFrame(); got != 0 {
		t.Fatalf("ConfirmedFrame() = %d, want 0", got)
	}
	if _, err := r.SubmitInput(playerInput(0, "p1", "move", 1)); !errors.Is(err, impl.ErrFrameConfirmed) {
		t.Fatalf("confirmed frame error = %v, want ErrFrameConfirmed", err)
	}
	if err := r.Confirm(0); !errors.Is(err, impl.ErrConfirmBackwards) {
		t.Fatalf("repeated confirm error = %v, want ErrConfirmBackwards", err)
	}
	if err := r.Confirm(4); !errors.Is(err, impl.ErrFutureFrame) {
		t.Fatalf("confirm beyond current error = %v, want ErrFutureFrame", err)
	}
	if err := r.Confirm(2); err != nil {
		t.Fatalf("Confirm(2) failed: %v", err)
	}
}

func TestRollbackWindowBoundary(t *testing.T) {
	r := impl.NewRollbackFrameReplayer(impl.ReplayConfig{
		RollbackWindow:    2,
		HistoryLimit:      4,
		MaxPlayers:        4,
		MaxInputsPerFrame: 2,
		Seed:              7,
	})
	mustAdvance(t, r, 3)
	if _, err := r.SubmitInput(playerInput(0, "p1", "move", 1)); !errors.Is(err, impl.ErrOutsideWindow) {
		t.Fatalf("outside window error = %v, want ErrOutsideWindow", err)
	}
	if _, err := r.SubmitInput(playerInput(1, "p1", "move", 2)); err != nil {
		t.Fatalf("input on the window edge failed: %v", err)
	}
}

func TestReplayBudgetRejected(t *testing.T) {
	r := impl.NewRollbackFrameReplayer(impl.ReplayConfig{
		RollbackWindow:    10,
		HistoryLimit:      2,
		MaxPlayers:        4,
		MaxInputsPerFrame: 2,
		Seed:              7,
	})
	mustAdvance(t, r, 3)
	before := r.Digest()
	if _, err := r.SubmitInput(playerInput(0, "p1", "move", 1)); !errors.Is(err, impl.ErrReplayBudget) {
		t.Fatalf("replay budget error = %v, want ErrReplayBudget", err)
	}
	if r.Digest() != before {
		t.Fatalf("digest changed on rejected replay: %q then %q", before, r.Digest())
	}
	if got := r.BufferedInputs(); got != 0 {
		t.Fatalf("BufferedInputs() = %d, want 0", got)
	}
}

func TestAdvanceMovesCurrentFrame(t *testing.T) {
	r := newReplayer()
	mustAdvance(t, r, 2)
	if got := r.CurrentFrame(); got != 2 {
		t.Fatalf("CurrentFrame() = %d, want 2", got)
	}
	if err := r.Advance(-1); !errors.Is(err, impl.ErrInvalidAdvance) {
		t.Fatalf("negative advance error = %v, want ErrInvalidAdvance", err)
	}
	if got := r.CurrentFrame(); got != 2 {
		t.Fatalf("CurrentFrame() after rejected advance = %d, want 2", got)
	}
}

func TestSnapshotRestorePreservesReplay(t *testing.T) {
	r := newReplayer()
	mustAdvance(t, r, 3)
	mustSubmit(t, r, playerInput(1, "p1", "dash", 4))
	mustSubmit(t, r, playerInput(3, "p2", "fire", 1))
	if err := r.Confirm(0); err != nil {
		t.Fatalf("Confirm(0) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReplayer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Digest() != r.Digest() {
		t.Fatalf("restored digest = %q, want %q", restored.Digest(), r.Digest())
	}
	if got := restored.CurrentFrame(); got != 3 {
		t.Fatalf("restored current frame = %d, want 3", got)
	}
	if got := restored.ConfirmedFrame(); got != 0 {
		t.Fatalf("restored confirmed frame = %d, want 0", got)
	}
	inputs, err := restored.InputAt(1)
	if err != nil {
		t.Fatalf("restored InputAt(1) failed: %v", err)
	}
	if len(inputs) != 1 || inputs[0].Action != "dash" {
		t.Fatalf("restored frame 1 inputs = %+v, want the dash input", inputs)
	}
	before := restored.Digest()
	if err := restored.Restore([]byte("not-a-replayer-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if restored.Digest() != before {
		t.Fatalf("digest after malformed restore = %q, want %q", restored.Digest(), before)
	}
}

func TestConcurrentInputsAreDeterministic(t *testing.T) {
	cfg := impl.ReplayConfig{RollbackWindow: 4, HistoryLimit: 4, MaxPlayers: 32, MaxInputsPerFrame: 32, Seed: 19}
	r := impl.NewRollbackFrameReplayer(cfg)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := r.SubmitInput(playerInput(0, fmt.Sprintf("p%02d", index), "move", index))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent submit failed: %v", err)
		}
	}
	if got := r.BufferedInputs(); got != workers {
		t.Fatalf("BufferedInputs() = %d, want %d", got, workers)
	}
	sequential := impl.NewRollbackFrameReplayer(cfg)
	for i := 0; i < workers; i++ {
		mustSubmit(t, sequential, playerInput(0, fmt.Sprintf("p%02d", i), "move", i))
	}
	if r.Digest() != sequential.Digest() {
		t.Fatalf("concurrent digest = %q, want %q", r.Digest(), sequential.Digest())
	}
}
