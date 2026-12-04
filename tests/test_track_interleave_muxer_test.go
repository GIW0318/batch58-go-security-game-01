package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-av-04"
)

func newMux(cfg impl.MuxConfig) *impl.TrackInterleaveMuxer {
	m := impl.NewTrackInterleaveMuxer(cfg)
	_ = m.RegisterTrack("video", 1, true)
	_ = m.RegisterTrack("audio", 2, false)
	return m
}

func mustSubmit(t *testing.T, m *impl.TrackInterleaveMuxer, p impl.Packet) impl.SubmitResult {
	t.Helper()
	result, err := m.Submit(p)
	if err != nil {
		t.Fatalf("Submit(%+v) failed: %v", p, err)
	}
	return result
}

func videoPacket(timestamp int64, keyframe bool) impl.Packet {
	return impl.Packet{TrackID: "video", Timestamp: timestamp, Keyframe: keyframe, PayloadSize: 100}
}

func audioPacket(timestamp int64) impl.Packet {
	return impl.Packet{TrackID: "audio", Timestamp: timestamp, PayloadSize: 20}
}

func TestRegisterTrackValidation(t *testing.T) {
	m := impl.NewTrackInterleaveMuxer(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 2, SegmentTicks: 10})
	if err := m.RegisterTrack("", 1, true); !errors.Is(err, impl.ErrInvalidTrack) {
		t.Fatalf("blank track error = %v, want ErrInvalidTrack", err)
	}
	if err := m.RegisterTrack("video", -1, true); !errors.Is(err, impl.ErrInvalidTrack) {
		t.Fatalf("negative priority error = %v, want ErrInvalidTrack", err)
	}
	if err := m.RegisterTrack("video", 1, true); err != nil {
		t.Fatalf("RegisterTrack(video) failed: %v", err)
	}
	if err := m.RegisterTrack("video", 2, true); !errors.Is(err, impl.ErrTrackExists) {
		t.Fatalf("duplicate track error = %v, want ErrTrackExists", err)
	}
}

func TestSubmitRequiresRegisteredTrack(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	if _, err := m.Submit(impl.Packet{TrackID: "missing", Timestamp: 1, PayloadSize: 10}); !errors.Is(err, impl.ErrUnknownTrack) {
		t.Fatalf("unknown track error = %v, want ErrUnknownTrack", err)
	}
	result := mustSubmit(t, m, audioPacket(1))
	if !result.Accepted {
		t.Fatal("valid packet not accepted")
	}
}

func TestSubmitRejectsInvalidPacket(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	if _, err := m.Submit(impl.Packet{TrackID: "video", Timestamp: -1, PayloadSize: 10}); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("negative timestamp error = %v, want ErrInvalidPacket", err)
	}
	if _, err := m.Submit(impl.Packet{TrackID: "video", Timestamp: 1, PayloadSize: -1}); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("negative payload error = %v, want ErrInvalidPacket", err)
	}
}

func TestSubmitRejectsTooLatePacket(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 3, SegmentTicks: 10})
	mustSubmit(t, m, videoPacket(10, false))
	if _, err := m.Submit(audioPacket(6)); !errors.Is(err, impl.ErrPacketTooLate) {
		t.Fatalf("late packet error = %v, want ErrPacketTooLate", err)
	}
	if got := m.PendingCount("video"); got != 1 {
		t.Fatalf("video pending = %d, want 1", got)
	}
}

func TestSubmitEnforcesPerTrackPendingLimit(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 2, MaxLateness: 0, SegmentTicks: 10})
	mustSubmit(t, m, videoPacket(10, false))
	mustSubmit(t, m, videoPacket(10, false))
	if _, err := m.Submit(videoPacket(10, false)); !errors.Is(err, impl.ErrTrackBufferFull) {
		t.Fatalf("full track buffer error = %v, want ErrTrackBufferFull", err)
	}
	if got := m.PendingCount("video"); got != 2 {
		t.Fatalf("video pending = %d, want 2", got)
	}
}

func TestReleaseHappensStrictlyBelowHighestSeen(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	first := mustSubmit(t, m, videoPacket(5, false))
	if len(first.Released) != 0 {
		t.Fatalf("first submit released %d packets, want 0", len(first.Released))
	}
	second := mustSubmit(t, m, audioPacket(6))
	if len(second.Released) != 1 || second.Released[0].Timestamp != 5 || second.Released[0].TrackID != "video" {
		t.Fatalf("second release = %+v, want the video packet at 5", second.Released)
	}
	if got := m.Watermark(); got != 5 {
		t.Fatalf("watermark = %d, want 5", got)
	}
}

func TestFinalizeOrdersByPriorityThenArrival(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	mustSubmit(t, m, audioPacket(5))
	mustSubmit(t, m, videoPacket(5, false))
	mustSubmit(t, m, audioPacket(5))
	released, err := m.Finalize()
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if len(released) != 3 {
		t.Fatalf("released = %d packets, want 3", len(released))
	}
	if released[0].TrackID != "video" {
		t.Fatalf("first released track = %q, want video due to priority", released[0].TrackID)
	}
	if released[1].Arrival >= released[2].Arrival {
		t.Fatalf("audio arrival order = %d then %d, want ascending", released[1].Arrival, released[2].Arrival)
	}
}

func TestSegmentCutsOnVideoKeyframe(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	mustSubmit(t, m, videoPacket(0, true))
	mustSubmit(t, m, audioPacket(3))
	mustSubmit(t, m, videoPacket(10, true))
	mustSubmit(t, m, videoPacket(11, false))
	if _, err := m.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	first, ok := m.Segment(0)
	if !ok || first.StartTimestamp != 0 || first.EndTimestamp != 3 || first.PacketCount != 2 || !first.Closed {
		t.Fatalf("segment 0 = %+v, %v; want 0..3 with 2 packets", first, ok)
	}
	second, ok := m.Segment(1)
	if !ok || second.StartTimestamp != 10 || second.EndTimestamp != 11 || second.PacketCount != 2 || !second.Closed {
		t.Fatalf("segment 1 = %+v, %v; want 10..11 with 2 packets", second, ok)
	}
}

func TestCurrentSegmentAndClosedLookup(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 100})
	mustSubmit(t, m, videoPacket(0, true))
	mustSubmit(t, m, videoPacket(1, false))
	current := m.CurrentSegment()
	if current.Index != 0 || current.StartTimestamp != 0 || current.PacketCount != 1 || current.Closed {
		t.Fatalf("current segment = %+v, want open segment 0 with 1 packet", current)
	}
	if _, ok := m.Segment(0); ok {
		t.Fatal("open segment reported as closed")
	}
	if _, err := m.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	closed, ok := m.Segment(0)
	if !ok || !closed.Closed || closed.PacketCount != 2 {
		t.Fatalf("closed segment = %+v, %v; want closed with 2 packets", closed, ok)
	}
	if _, ok := m.Segment(1); ok {
		t.Fatal("missing segment lookup succeeded")
	}
}

func TestFinalizeIsIdempotent(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	mustSubmit(t, m, videoPacket(0, true))
	mustSubmit(t, m, audioPacket(1))
	first, err := m.Finalize()
	if err != nil {
		t.Fatalf("first Finalize failed: %v", err)
	}
	if len(first) != 1 || first[0].Timestamp != 1 || first[0].TrackID != "audio" {
		t.Fatalf("first finalize = %+v, want the audio packet at 1", first)
	}
	second, err := m.Finalize()
	if err != nil {
		t.Fatalf("second Finalize failed: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("second finalize released %d packets, want 0", len(second))
	}
	if got := m.ReleasedCount(); got != 2 {
		t.Fatalf("released count = %d, want 2", got)
	}
	if _, err := m.Submit(audioPacket(2)); !errors.Is(err, impl.ErrFinalized) {
		t.Fatalf("submit after finalize error = %v, want ErrFinalized", err)
	}
}

func TestWatermarkTracksReleasedPackets(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	if got := m.Watermark(); got != -1 {
		t.Fatalf("initial watermark = %d, want -1", got)
	}
	mustSubmit(t, m, videoPacket(0, false))
	mustSubmit(t, m, videoPacket(1, false))
	if got := m.Watermark(); got != 0 {
		t.Fatalf("watermark = %d, want 0", got)
	}
	if _, err := m.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if got := m.Watermark(); got != 1 {
		t.Fatalf("final watermark = %d, want 1", got)
	}
}

func TestConcurrentSubmitKeepsEveryPacket(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 64, MaxLateness: 100, SegmentTicks: 10})
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := m.Submit(impl.Packet{
				TrackID:     "video",
				Timestamp:   int64(index + 1),
				PayloadSize: 10,
			})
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
	if _, err := m.Finalize(); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if got := m.ReleasedCount(); got != workers {
		t.Fatalf("released count = %d, want %d", got, workers)
	}
}

func TestSnapshotRestorePreservesPending(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	mustSubmit(t, m, videoPacket(0, true))
	mustSubmit(t, m, audioPacket(1))
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PendingCount("audio"); got != 1 {
		t.Fatalf("restored audio pending = %d, want 1", got)
	}
	if got := restored.Watermark(); got != 0 {
		t.Fatalf("restored watermark = %d, want 0", got)
	}
	released, err := restored.Finalize()
	if err != nil {
		t.Fatalf("restored Finalize failed: %v", err)
	}
	if len(released) != 1 || released[0].Timestamp != 1 || released[0].TrackID != "audio" {
		t.Fatalf("restored finalize = %+v, want the audio packet at 1", released)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	mustSubmit(t, m, videoPacket(0, true))
	mustSubmit(t, m, audioPacket(1))
	if err := m.Restore([]byte("not-a-mux")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := m.PendingCount("audio"); got != 1 {
		t.Fatalf("audio pending after bad restore = %d, want 1", got)
	}
}

func TestFinalizeEmptyMux(t *testing.T) {
	m := newMux(impl.MuxConfig{MaxPendingPerTrack: 8, MaxLateness: 0, SegmentTicks: 10})
	released, err := m.Finalize()
	if err != nil {
		t.Fatalf("Finalize on empty mux failed: %v", err)
	}
	if len(released) != 0 || m.ReleasedCount() != 0 {
		t.Fatalf("empty finalize = %d packets, released count %d; want zero", len(released), m.ReleasedCount())
	}
	if got := m.CurrentSegment(); got.Index != -1 {
		t.Fatalf("empty mux current segment = %+v, want index -1", got)
	}
	if _, err := m.Finalize(); err != nil {
		t.Fatalf("second empty Finalize failed: %v", err)
	}
}
