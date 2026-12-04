package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-10"
)

const replayGenesis = "genesis-0"

func newReplayAuditor(maxTicks, maxInputs, checkpointEvery int) *impl.ReplayDivergenceAuditor {
	return impl.NewReplayDivergenceAuditor(impl.ReplayConfig{
		MaxTicks:         maxTicks,
		MaxInputsPerTick: maxInputs,
		CheckpointEvery:  checkpointEvery,
		GenesisDigest:    replayGenesis,
	})
}

func replayInput(player string, seq int, command string) impl.PlayerInput {
	return impl.PlayerInput{PlayerID: player, Sequence: seq, Command: command}
}

func mustAppendFrame(t *testing.T, a *impl.ReplayDivergenceAuditor, frame impl.ReplayFrame) {
	t.Helper()
	if err := a.Append(frame); err != nil {
		t.Fatalf("Append(tick=%d) failed: %v", frame.Tick, err)
	}
}

func appendChainedFrame(t *testing.T, a *impl.ReplayDivergenceAuditor, tick int, digest string, inputs ...impl.PlayerInput) {
	t.Helper()
	prev := replayGenesis
	if tick > 1 {
		last, ok := a.Frame(tick - 1)
		if !ok {
			t.Fatalf("Frame(%d) missing while chaining tick %d", tick-1, tick)
		}
		prev = last.StateDigest
	}
	mustAppendFrame(t, a, impl.ReplayFrame{Tick: tick, PrevDigest: prev, StateDigest: digest, Inputs: inputs})
}

func TestAppendRejectsInvalidConfig(t *testing.T) {
	a := impl.NewReplayDivergenceAuditor(impl.ReplayConfig{
		MaxTicks:         0,
		MaxInputsPerTick: 4,
		CheckpointEvery:  2,
		GenesisDigest:    replayGenesis,
	})
	err := a.Append(impl.ReplayFrame{Tick: 1, PrevDigest: replayGenesis, StateDigest: "s1"})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
	if got := a.AcceptedTicks(); got != 0 {
		t.Fatalf("accepted ticks = %d, want 0", got)
	}
}

func TestAppendRequiresGenesisLink(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	err := a.Append(impl.ReplayFrame{Tick: 1, PrevDigest: "wrong-genesis", StateDigest: "s1"})
	if !errors.Is(err, impl.ErrDigestBreak) {
		t.Fatalf("wrong genesis link error = %v, want ErrDigestBreak", err)
	}
	div, ok := a.Verify()
	if !ok || div.Kind != impl.DivergenceDigestBreak {
		t.Fatalf("Verify = %+v, %v; want digest break", div, ok)
	}
	if got := a.AcceptedTicks(); got != 0 {
		t.Fatalf("accepted ticks after genesis break = %d, want 0", got)
	}
}

func TestAppendAcceptsSequentialFrames(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	appendChainedFrame(t, a, 1, "s1", replayInput("p1", 1, "move"))
	appendChainedFrame(t, a, 2, "s2", replayInput("p1", 2, "move"), replayInput("p2", 1, "cast"))
	appendChainedFrame(t, a, 3, "s3")
	if got := a.AcceptedTicks(); got != 3 {
		t.Fatalf("accepted ticks = %d, want 3", got)
	}
	if got := a.LastTick(); got != 3 {
		t.Fatalf("last tick = %d, want 3", got)
	}
	frame, ok := a.Frame(2)
	if !ok || frame.StateDigest != "s2" || len(frame.Inputs) != 2 {
		t.Fatalf("Frame(2) = %+v, %v; want s2 with two inputs", frame, ok)
	}
	if _, ok := a.Frame(4); ok {
		t.Fatal("Frame(4) = found, want missing")
	}
	if _, ok := a.Frame(0); ok {
		t.Fatal("Frame(0) = found, want missing")
	}
	stats := a.Stats()
	if stats.Accepted != 3 || stats.LastTick != 3 || stats.Diverged || stats.Checkpoints != 1 {
		t.Fatalf("stats = %+v, want accepted 3 last 3 checkpoint 1", stats)
	}
}

func TestAppendRejectsTickGap(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	appendChainedFrame(t, a, 1, "s1")
	err := a.Append(impl.ReplayFrame{Tick: 3, PrevDigest: "s1", StateDigest: "s3"})
	if !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("tick gap error = %v, want ErrTickOrder", err)
	}
	if !a.Diverged() {
		t.Fatal("Diverged() = false after tick gap, want true")
	}
	if got := a.AcceptedTicks(); got != 1 {
		t.Fatalf("accepted ticks after gap = %d, want 1", got)
	}
	if removed := a.Rewind(1); removed != 0 {
		t.Fatalf("Rewind(1) = %d, want 0", removed)
	}
	if a.Diverged() {
		t.Fatal("Diverged() = true after rewind, want false")
	}
	appendChainedFrame(t, a, 2, "s2")
	if got := a.LastTick(); got != 2 {
		t.Fatalf("last tick after recovery = %d, want 2", got)
	}
}

func TestAppendRejectsDuplicateTick(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	appendChainedFrame(t, a, 1, "s1")
	err := a.Append(impl.ReplayFrame{Tick: 1, PrevDigest: "s1", StateDigest: "s1-again"})
	if !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("duplicate tick error = %v, want ErrTickOrder", err)
	}
	if got := a.AcceptedTicks(); got != 1 {
		t.Fatalf("accepted ticks after duplicate = %d, want 1", got)
	}
	div, ok := a.Verify()
	if !ok || div.Kind != impl.DivergenceTickGap {
		t.Fatalf("Verify = %+v, %v; want tick gap", div, ok)
	}
}

func TestAppendRejectsUnsortedInputs(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	err := a.Append(impl.ReplayFrame{
		Tick: 1, PrevDigest: replayGenesis, StateDigest: "s1",
		Inputs: []impl.PlayerInput{replayInput("p2", 1, "cast"), replayInput("p1", 1, "move")},
	})
	if !errors.Is(err, impl.ErrInputOrder) {
		t.Fatalf("unsorted input error = %v, want ErrInputOrder", err)
	}
	div, ok := a.Verify()
	if !ok || div.Kind != impl.DivergenceInputOrder {
		t.Fatalf("Verify = %+v, %v; want input order", div, ok)
	}
	if got := a.AcceptedTicks(); got != 0 {
		t.Fatalf("accepted ticks after unsorted input = %d, want 0", got)
	}
}

func TestAppendRejectsDuplicatePlayers(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	err := a.Append(impl.ReplayFrame{
		Tick: 1, PrevDigest: replayGenesis, StateDigest: "s1",
		Inputs: []impl.PlayerInput{replayInput("p1", 1, "move"), replayInput("p1", 2, "cast")},
	})
	if !errors.Is(err, impl.ErrInputOrder) {
		t.Fatalf("duplicate player error = %v, want ErrInputOrder", err)
	}
	if !a.Diverged() {
		t.Fatal("Diverged() = false after duplicate player, want true")
	}
}

func TestAppendRejectsInputOverrun(t *testing.T) {
	a := newReplayAuditor(16, 2, 2)
	err := a.Append(impl.ReplayFrame{
		Tick: 1, PrevDigest: replayGenesis, StateDigest: "s1",
		Inputs: []impl.PlayerInput{
			replayInput("p1", 1, "move"),
			replayInput("p2", 1, "cast"),
			replayInput("p3", 1, "move"),
		},
	})
	if !errors.Is(err, impl.ErrInputBudget) {
		t.Fatalf("input overrun error = %v, want ErrInputBudget", err)
	}
	div, ok := a.Verify()
	if !ok || div.Kind != impl.DivergenceInputBudget {
		t.Fatalf("Verify = %+v, %v; want input budget", div, ok)
	}
}

func TestAppendRejectsDigestBreak(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	appendChainedFrame(t, a, 1, "s1")
	err := a.Append(impl.ReplayFrame{Tick: 2, PrevDigest: "s1-tampered", StateDigest: "s2"})
	if !errors.Is(err, impl.ErrDigestBreak) {
		t.Fatalf("digest break error = %v, want ErrDigestBreak", err)
	}
	if got := a.AcceptedTicks(); got != 1 {
		t.Fatalf("accepted ticks after digest break = %d, want 1", got)
	}
	div, ok := a.Verify()
	if !ok || div.Kind != impl.DivergenceDigestBreak {
		t.Fatalf("Verify = %+v, %v; want digest break", div, ok)
	}
}

func TestDivergedFreezesUntilRewind(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	appendChainedFrame(t, a, 1, "s1")
	if err := a.Append(impl.ReplayFrame{Tick: 3, PrevDigest: "s1", StateDigest: "s3"}); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("gap error = %v, want ErrTickOrder", err)
	}
	if err := a.Append(impl.ReplayFrame{Tick: 2, PrevDigest: "s1", StateDigest: "s2"}); !errors.Is(err, impl.ErrDiverged) {
		t.Fatalf("append while diverged error = %v, want ErrDiverged", err)
	}
	if removed := a.Rewind(1); removed != 0 {
		t.Fatalf("Rewind(1) = %d, want 0", removed)
	}
	appendChainedFrame(t, a, 2, "s2")
	if got := a.AcceptedTicks(); got != 2 {
		t.Fatalf("accepted ticks after recovery = %d, want 2", got)
	}
}

func TestRewindDiscardsSuffixAndCheckpoints(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	for tick := 1; tick <= 6; tick++ {
		appendChainedFrame(t, a, tick, "s"+string(rune('0'+tick)))
	}
	checkpoints := a.CheckpointTicks()
	if len(checkpoints) != 3 || checkpoints[0] != 2 || checkpoints[1] != 4 || checkpoints[2] != 6 {
		t.Fatalf("checkpoints = %v, want [2 4 6]", checkpoints)
	}
	removed := a.Rewind(3)
	if removed != 3 {
		t.Fatalf("Rewind(3) = %d, want 3", removed)
	}
	if got := a.LastTick(); got != 3 {
		t.Fatalf("last tick after rewind = %d, want 3", got)
	}
	checkpoints = a.CheckpointTicks()
	if len(checkpoints) != 1 || checkpoints[0] != 2 {
		t.Fatalf("checkpoints after rewind = %v, want [2]", checkpoints)
	}
	if _, ok := a.Frame(4); ok {
		t.Fatal("Frame(4) = found after rewind, want discarded")
	}
	appendChainedFrame(t, a, 4, "s4-again")
	if got := a.AcceptedTicks(); got != 4 {
		t.Fatalf("accepted ticks after re-append = %d, want 4", got)
	}
}

func TestTickBudgetRejectsWithoutDivergence(t *testing.T) {
	a := newReplayAuditor(2, 4, 2)
	appendChainedFrame(t, a, 1, "s1")
	appendChainedFrame(t, a, 2, "s2")
	err := a.Append(impl.ReplayFrame{Tick: 3, PrevDigest: "s2", StateDigest: "s3"})
	if !errors.Is(err, impl.ErrTickBudget) {
		t.Fatalf("tick budget error = %v, want ErrTickBudget", err)
	}
	if a.Diverged() {
		t.Fatal("Diverged() = true after budget rejection, want false")
	}
	if got := a.AcceptedTicks(); got != 2 {
		t.Fatalf("accepted ticks at budget = %d, want 2", got)
	}
	if removed := a.Rewind(0); removed != 2 {
		t.Fatalf("Rewind(0) = %d, want 2", removed)
	}
}

func TestCheckpointTicksDeterministic(t *testing.T) {
	a := newReplayAuditor(16, 4, 3)
	for tick := 1; tick <= 9; tick++ {
		appendChainedFrame(t, a, tick, "s"+string(rune('0'+tick%10)))
	}
	checkpoints := a.CheckpointTicks()
	if len(checkpoints) != 3 || checkpoints[0] != 3 || checkpoints[1] != 6 || checkpoints[2] != 9 {
		t.Fatalf("checkpoints = %v, want [3 6 9]", checkpoints)
	}
	if stats := a.Stats(); stats.Checkpoints != 3 || stats.Accepted != 9 {
		t.Fatalf("stats = %+v, want 9 accepted and 3 checkpoints", stats)
	}
}

func TestSnapshotRestoreKeepsPrefix(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	for tick := 1; tick <= 4; tick++ {
		appendChainedFrame(t, a, tick, "s"+string(rune('0'+tick)))
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReplayAuditor(16, 4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.LastTick(); got != 4 {
		t.Fatalf("restored last tick = %d, want 4", got)
	}
	frame, ok := restored.Frame(3)
	if !ok || frame.StateDigest != "s3" {
		t.Fatalf("restored Frame(3) = %+v, %v; want s3", frame, ok)
	}
	if err := restored.Append(impl.ReplayFrame{Tick: 5, PrevDigest: "s4", StateDigest: "s5"}); err != nil {
		t.Fatalf("append after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.LastTick(); got != 5 {
		t.Fatalf("last tick after bad restore = %d, want 5", got)
	}
}

func TestConcurrentAppendSingleWinner(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	appendChainedFrame(t, a, 1, "s1")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.Append(impl.ReplayFrame{Tick: 2, PrevDigest: "s1", StateDigest: "s2"})
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrTickOrder), errors.Is(err, impl.ErrDiverged):
		default:
			t.Fatalf("concurrent Append error = %v, want nil, ErrTickOrder or ErrDiverged", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted frames = %d, want exactly 1", accepted)
	}
	if got := a.LastTick(); got != 2 {
		t.Fatalf("last tick after race = %d, want 2", got)
	}
}
