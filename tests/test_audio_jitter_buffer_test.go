package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-av-06"
)

func jitterConfig() impl.JitterConfig {
	return impl.JitterConfig{TargetDepth: 1, MaxPending: 8, ConcealCap: 2, MaxFramesPerPacket: 4}
}

func newJitter(t *testing.T, cfg impl.JitterConfig) *impl.AudioJitterBuffer {
	t.Helper()
	b, err := impl.NewAudioJitterBuffer(cfg)
	if err != nil {
		t.Fatalf("NewAudioJitterBuffer(%+v) failed: %v", cfg, err)
	}
	return b
}

func mustPush(t *testing.T, b *impl.AudioJitterBuffer, seq uint16, frames int) impl.PushResult {
	t.Helper()
	result, err := b.Push(impl.AudioPacket{Seq: seq, Frames: frames})
	if err != nil {
		t.Fatalf("Push(seq=%d) failed: %v", seq, err)
	}
	return result
}

func mustPop(t *testing.T, b *impl.AudioJitterBuffer) impl.PlayoutChunk {
	t.Helper()
	chunk, ok := b.Pop()
	if !ok {
		t.Fatal("Pop() returned no chunk")
	}
	return chunk
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.JitterConfig{
		{TargetDepth: 0, MaxPending: 4, ConcealCap: 1, MaxFramesPerPacket: 2},
		{TargetDepth: 5, MaxPending: 4, ConcealCap: 1, MaxFramesPerPacket: 2},
		{TargetDepth: 1, MaxPending: 0, ConcealCap: 1, MaxFramesPerPacket: 2},
		{TargetDepth: 1, MaxPending: 4, ConcealCap: 0, MaxFramesPerPacket: 2},
		{TargetDepth: 1, MaxPending: 4, ConcealCap: 1, MaxFramesPerPacket: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewAudioJitterBuffer(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewAudioJitterBuffer(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestPushRejectsInvalidFrames(t *testing.T) {
	b := newJitter(t, jitterConfig())
	if _, err := b.Push(impl.AudioPacket{Seq: 1, Frames: 0}); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("zero frames error = %v, want ErrInvalidPacket", err)
	}
	if _, err := b.Push(impl.AudioPacket{Seq: 1, Frames: 5}); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("oversize frames error = %v, want ErrInvalidPacket", err)
	}
	if b.Pending() != 0 {
		t.Fatalf("pending after invalid packets = %d, want 0", b.Pending())
	}
	if stats := b.Stats(); stats.Received != 0 {
		t.Fatalf("received after invalid packets = %d, want 0", stats.Received)
	}
}

func TestPushRejectsDuplicateSeq(t *testing.T) {
	b := newJitter(t, jitterConfig())
	mustPush(t, b, 7, 2)
	if _, err := b.Push(impl.AudioPacket{Seq: 7, Frames: 2}); !errors.Is(err, impl.ErrDuplicateSeq) {
		t.Fatalf("duplicate error = %v, want ErrDuplicateSeq", err)
	}
	stats := b.Stats()
	if stats.Duplicates != 1 || stats.Received != 1 || stats.Pending != 1 {
		t.Fatalf("stats after duplicate = %+v, want one received and one duplicate", stats)
	}
}

func TestPrebufferWaitsForTargetDepth(t *testing.T) {
	b := newJitter(t, impl.JitterConfig{TargetDepth: 2, MaxPending: 4, ConcealCap: 2, MaxFramesPerPacket: 4})
	first := mustPush(t, b, 1, 1)
	if first.Started || b.Started() {
		t.Fatalf("started after one packet = %v/%v, want false", first.Started, b.Started())
	}
	if _, ok := b.Pop(); ok {
		t.Fatal("Pop before target depth returned a chunk")
	}
	second := mustPush(t, b, 2, 1)
	if !second.Started || !b.Started() {
		t.Fatalf("started after target depth = %v/%v, want true", second.Started, b.Started())
	}
	chunk := mustPop(t, b)
	if chunk.Seq != 1 || chunk.Concealed {
		t.Fatalf("first chunk = %+v, want seq 1", chunk)
	}
}

func TestPopPlaysInOrder(t *testing.T) {
	b := newJitter(t, jitterConfig())
	mustPush(t, b, 10, 2)
	mustPush(t, b, 11, 3)
	mustPush(t, b, 12, 1)
	for _, want := range []uint16{10, 11, 12} {
		chunk := mustPop(t, b)
		if chunk.Seq != want || chunk.Concealed {
			t.Fatalf("chunk = %+v, want seq %d", chunk, want)
		}
	}
	if _, ok := b.Pop(); ok {
		t.Fatal("Pop after drain returned a chunk")
	}
	if stats := b.Stats(); stats.Played != 3 || stats.Pending != 0 {
		t.Fatalf("stats after drain = %+v, want played 3 pending 0", stats)
	}
}

func TestPopConcealsMissingSeq(t *testing.T) {
	b := newJitter(t, jitterConfig())
	mustPush(t, b, 20, 2)
	mustPush(t, b, 22, 2)
	if got := mustPop(t, b); got.Seq != 20 || got.Concealed {
		t.Fatalf("first chunk = %+v, want seq 20", got)
	}
	gap := mustPop(t, b)
	if gap.Seq != 21 || !gap.Concealed || gap.Frames != 1 {
		t.Fatalf("gap chunk = %+v, want concealed seq 21", gap)
	}
	if got := mustPop(t, b); got.Seq != 22 || got.Concealed {
		t.Fatalf("third chunk = %+v, want seq 22", got)
	}
	if stats := b.Stats(); stats.Concealed != 1 || stats.Played != 2 {
		t.Fatalf("stats after gap = %+v, want one concealed and two played", stats)
	}
}

func TestLatePacketAfterConcealmentRejected(t *testing.T) {
	b := newJitter(t, jitterConfig())
	mustPush(t, b, 30, 1)
	mustPush(t, b, 32, 1)
	mustPop(t, b)
	gap := mustPop(t, b)
	if gap.Seq != 31 || !gap.Concealed {
		t.Fatalf("gap chunk = %+v, want concealed seq 31", gap)
	}
	if _, err := b.Push(impl.AudioPacket{Seq: 31, Frames: 1}); !errors.Is(err, impl.ErrLatePacket) {
		t.Fatalf("late packet error = %v, want ErrLatePacket", err)
	}
	if stats := b.Stats(); stats.Late != 1 {
		t.Fatalf("late count = %d, want 1", stats.Late)
	}
}

func TestBufferFullRejectsNewPacket(t *testing.T) {
	b := newJitter(t, impl.JitterConfig{TargetDepth: 2, MaxPending: 2, ConcealCap: 2, MaxFramesPerPacket: 3})
	mustPush(t, b, 1, 1)
	mustPush(t, b, 2, 1)
	if _, err := b.Push(impl.AudioPacket{Seq: 3, Frames: 1}); !errors.Is(err, impl.ErrBufferFull) {
		t.Fatalf("full buffer error = %v, want ErrBufferFull", err)
	}
	if b.Pending() != 2 {
		t.Fatalf("pending at capacity = %d, want 2", b.Pending())
	}
}

func TestStatsCountsReceivedPlayedConcealed(t *testing.T) {
	b := newJitter(t, jitterConfig())
	mustPush(t, b, 40, 1)
	mustPush(t, b, 42, 1)
	mustPop(t, b)
	mustPop(t, b)
	mustPop(t, b)
	stats := b.Stats()
	if stats.Received != 2 || stats.Played != 2 || stats.Concealed != 1 || stats.Pending != 0 || stats.Late != 0 {
		t.Fatalf("stats = %+v, want received 2 played 2 concealed 1", stats)
	}
	if stats.NextSeq != 43 || !stats.Started {
		t.Fatalf("stats seq/started = %d/%v, want 43/true", stats.NextSeq, stats.Started)
	}
}

func TestPendingAndNextSeq(t *testing.T) {
	b := newJitter(t, impl.JitterConfig{TargetDepth: 2, MaxPending: 5, ConcealCap: 2, MaxFramesPerPacket: 2})
	if _, ok := b.NextSeq(); ok {
		t.Fatal("NextSeq on empty buffer = ok, want none")
	}
	mustPush(t, b, 5, 1)
	mustPush(t, b, 6, 1)
	if b.Pending() != 2 {
		t.Fatalf("pending = %d, want 2", b.Pending())
	}
	if seq, ok := b.NextSeq(); !ok || seq != 5 {
		t.Fatalf("NextSeq = %d, %v; want 5", seq, ok)
	}
	chunk := mustPop(t, b)
	if chunk.Seq != 5 {
		t.Fatalf("chunk = %+v, want seq 5", chunk)
	}
	if seq, ok := b.NextSeq(); !ok || seq != 6 {
		t.Fatalf("NextSeq after pop = %d, %v; want 6", seq, ok)
	}
}

func TestResetClearsState(t *testing.T) {
	b := newJitter(t, jitterConfig())
	mustPush(t, b, 50, 1)
	mustPush(t, b, 51, 1)
	mustPop(t, b)
	b.Reset()
	stats := b.Stats()
	if stats.Pending != 0 || stats.Received != 0 || stats.Played != 0 || stats.Started {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if _, ok := b.NextSeq(); ok {
		t.Fatal("NextSeq after reset = ok, want none")
	}
	mustPush(t, b, 100, 1)
	if got := mustPop(t, b); got.Seq != 100 || got.Concealed {
		t.Fatalf("chunk after reset = %+v, want seq 100", got)
	}
}

func TestSetTargetDepthBeforeStart(t *testing.T) {
	b := newJitter(t, impl.JitterConfig{TargetDepth: 3, MaxPending: 6, ConcealCap: 2, MaxFramesPerPacket: 2})
	mustPush(t, b, 1, 1)
	mustPush(t, b, 2, 1)
	if b.Started() {
		t.Fatal("buffer started before target depth was reached")
	}
	if err := b.SetTargetDepth(0); !errors.Is(err, impl.ErrTargetDepth) {
		t.Fatalf("depth zero error = %v, want ErrTargetDepth", err)
	}
	if err := b.SetTargetDepth(7); !errors.Is(err, impl.ErrTargetDepth) {
		t.Fatalf("depth over capacity error = %v, want ErrTargetDepth", err)
	}
	if err := b.SetTargetDepth(2); err != nil {
		t.Fatalf("SetTargetDepth(2) failed: %v", err)
	}
	chunk := mustPop(t, b)
	if chunk.Seq != 1 || chunk.Concealed {
		t.Fatalf("chunk after depth change = %+v, want seq 1", chunk)
	}
}

func TestConcurrentPushDuplicateSingleWinner(t *testing.T) {
	b := newJitter(t, jitterConfig())
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Push(impl.AudioPacket{Seq: 42, Frames: 1})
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
		case errors.Is(err, impl.ErrDuplicateSeq):
		default:
			t.Fatalf("concurrent Push error = %v, want nil or ErrDuplicateSeq", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted pushes = %d, want exactly 1", accepted)
	}
	stats := b.Stats()
	if stats.Received != 1 || stats.Duplicates != 31 || stats.Pending != 1 {
		t.Fatalf("stats after race = %+v, want 1 received / 31 duplicates", stats)
	}
}

func TestSnapshotRestorePreservesPendingAndSeq(t *testing.T) {
	b := newJitter(t, impl.JitterConfig{TargetDepth: 1, MaxPending: 8, ConcealCap: 2, MaxFramesPerPacket: 4})
	mustPush(t, b, 5, 2)
	mustPush(t, b, 6, 3)
	if got := mustPop(t, b); got.Seq != 5 {
		t.Fatalf("first chunk = %+v, want seq 5", got)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJitter(t, impl.JitterConfig{TargetDepth: 2, MaxPending: 4, ConcealCap: 1, MaxFramesPerPacket: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Pending() != 1 || !restored.Started() {
		t.Fatalf("restored pending/started = %d/%v, want 1/true", restored.Pending(), restored.Started())
	}
	if seq, ok := restored.NextSeq(); !ok || seq != 6 {
		t.Fatalf("restored NextSeq = %d, %v; want 6", seq, ok)
	}
	if got := mustPop(t, restored); got.Seq != 6 || got.Frames != 3 {
		t.Fatalf("restored chunk = %+v, want seq 6 frames 3", got)
	}
	mustPush(t, restored, 7, 1)
	if got := mustPop(t, restored); got.Seq != 7 {
		t.Fatalf("post-restore chunk = %+v, want seq 7", got)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	b := newJitter(t, impl.JitterConfig{TargetDepth: 2, MaxPending: 5, ConcealCap: 2, MaxFramesPerPacket: 2})
	mustPush(t, b, 9, 1)
	mustPush(t, b, 10, 1)
	for _, bad := range [][]byte{nil, []byte("not-json"), []byte("{}")} {
		if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	if b.Pending() != 2 || !b.Started() {
		t.Fatalf("state after bad restores pending=%d started=%v, want 2/true", b.Pending(), b.Started())
	}
	if got := mustPop(t, b); got.Seq != 9 {
		t.Fatalf("chunk after bad restores = %+v, want seq 9", got)
	}
}
