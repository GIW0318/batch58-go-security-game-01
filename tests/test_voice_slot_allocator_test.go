package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-av-08"
)

func baseVoiceConfig() impl.VoiceConfig {
	return impl.VoiceConfig{MaxVoices: 4, MaxPerGroup: 4, MaxVirtual: 4, ReleaseFrames: 3}
}

func newAllocator(t *testing.T, cfg impl.VoiceConfig) *impl.VoiceSlotAllocator {
	t.Helper()
	allocator, err := impl.NewVoiceSlotAllocator(cfg)
	if err != nil {
		t.Fatalf("NewVoiceSlotAllocator(%+v) failed: %v", cfg, err)
	}
	if allocator == nil {
		t.Fatal("NewVoiceSlotAllocator returned nil allocator")
	}
	return allocator
}

func mustStart(t *testing.T, allocator *impl.VoiceSlotAllocator, voiceID, group string, priority int) impl.Voice {
	t.Helper()
	voice, err := allocator.StartVoice(impl.VoiceRequest{VoiceID: voiceID, Group: group, Priority: priority})
	if err != nil {
		t.Fatalf("StartVoice(%q, %q, %d) failed: %v", voiceID, group, priority, err)
	}
	return voice
}

func TestConfigValidation(t *testing.T) {
	allocator := newAllocator(t, baseVoiceConfig())
	if got := allocator.Config(); got != baseVoiceConfig() {
		t.Fatalf("config = %+v, want %+v", got, baseVoiceConfig())
	}
	invalid := []impl.VoiceConfig{
		{MaxVoices: 0, MaxPerGroup: 4, MaxVirtual: 4, ReleaseFrames: 3},
		{MaxVoices: 4, MaxPerGroup: 0, MaxVirtual: 4, ReleaseFrames: 3},
		{MaxVoices: 4, MaxPerGroup: 4, MaxVirtual: -1, ReleaseFrames: 3},
		{MaxVoices: 4, MaxPerGroup: 4, MaxVirtual: 4, ReleaseFrames: 0},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewVoiceSlotAllocator(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("invalid config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestStartVoiceValidationAndDuplicate(t *testing.T) {
	allocator := newAllocator(t, baseVoiceConfig())
	if _, err := allocator.StartVoice(impl.VoiceRequest{VoiceID: "", Group: "group", Priority: 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank voice id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := allocator.StartVoice(impl.VoiceRequest{VoiceID: "voice", Group: " ", Priority: 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	voice := mustStart(t, allocator, "voice-1", "group", 5)
	if voice.State != impl.VoicePlaying || voice.Slot != 0 {
		t.Fatalf("started voice = %+v, want playing in slot 0", voice)
	}
	if voice.StartFrame != 0 || voice.PlayedFrames != 0 || voice.ReleaseLeft != 0 || voice.Sequence != 1 {
		t.Fatalf("started voice counters = %+v, want frame 0 and sequence 1", voice)
	}
	if _, err := allocator.StartVoice(impl.VoiceRequest{VoiceID: "voice-1", Group: "group", Priority: 5}); !errors.Is(err, impl.ErrVoiceExists) {
		t.Fatalf("duplicate start error = %v, want ErrVoiceExists", err)
	}
	info, ok := allocator.VoiceInfo("voice-1")
	if !ok || info != voice {
		t.Fatalf("VoiceInfo = %+v/%v, want started voice", info, ok)
	}
}

func TestStartFillsLowestFreeSlots(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 3, MaxPerGroup: 3, MaxVirtual: 2, ReleaseFrames: 2})
	mustStart(t, allocator, "voice-1", "group", 5)
	mustStart(t, allocator, "voice-2", "group", 5)
	mustStart(t, allocator, "voice-3", "group", 5)
	voices := allocator.Voices()
	if len(voices) != 3 {
		t.Fatalf("voices length = %d, want 3", len(voices))
	}
	for i, voice := range voices {
		if voice.Slot != i {
			t.Fatalf("voice %d slot = %d, want %d", i, voice.Slot, i)
		}
	}
	if got := allocator.SlotCount(); got != 3 {
		t.Fatalf("slot count = %d, want 3", got)
	}
	stats := allocator.Stats()
	if stats.Playing != 3 || stats.OccupiedSlots != 3 || stats.Virtual != 0 {
		t.Fatalf("stats = %+v, want three playing voices", stats)
	}
	if got := allocator.Frame(); got != 0 {
		t.Fatalf("frame = %d, want 0", got)
	}
}

func TestGroupLimitQueuesThenRejects(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 4, MaxPerGroup: 2, MaxVirtual: 1, ReleaseFrames: 2})
	mustStart(t, allocator, "group-1-voice-1", "group-1", 5)
	mustStart(t, allocator, "group-1-voice-2", "group-1", 5)
	queued := mustStart(t, allocator, "group-1-voice-3", "group-1", 5)
	if queued.State != impl.VoiceVirtual || queued.Slot != -1 || queued.Sequence != 3 {
		t.Fatalf("queued voice = %+v, want virtual with slot -1 and sequence 3", queued)
	}
	if got := allocator.SlotCount(); got != 2 {
		t.Fatalf("slot count = %d, want 2", got)
	}
	stats := allocator.Stats()
	if stats.Playing != 2 || stats.Virtual != 1 || stats.OccupiedSlots != 2 {
		t.Fatalf("stats = %+v, want two playing and one virtual", stats)
	}
	if _, err := allocator.StartVoice(impl.VoiceRequest{VoiceID: "group-1-voice-4", Group: "group-1", Priority: 5}); !errors.Is(err, impl.ErrVoiceQueueFull) {
		t.Fatalf("full virtual queue error = %v, want ErrVoiceQueueFull", err)
	}
	virtual := allocator.VirtualVoices()
	if len(virtual) != 1 || virtual[0].VoiceID != "group-1-voice-3" {
		t.Fatalf("virtual voices = %+v, want only group-1-voice-3", virtual)
	}
}

func TestStealLowestPriorityAcrossGroups(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 2, MaxPerGroup: 2, MaxVirtual: 0, ReleaseFrames: 2})
	mustStart(t, allocator, "voice-p1", "group-a", 1)
	mustStart(t, allocator, "voice-p2", "group-b", 3)
	stolen := mustStart(t, allocator, "voice-p3", "group-c", 5)
	if stolen.State != impl.VoicePlaying || stolen.Slot != 0 {
		t.Fatalf("stolen voice = %+v, want playing in slot 0", stolen)
	}
	if _, ok := allocator.VoiceInfo("voice-p1"); ok {
		t.Fatal("lowest priority voice was not removed")
	}
	info, ok := allocator.VoiceInfo("voice-p2")
	if !ok || info.State != impl.VoicePlaying {
		t.Fatalf("higher priority voice = %+v/%v, want still playing", info, ok)
	}
	stats := allocator.Stats()
	if stats.TotalSteals != 1 || stats.Playing != 2 || stats.OccupiedSlots != 2 {
		t.Fatalf("stats after steal = %+v, want one steal and two playing", stats)
	}
}

func TestStealTieBreakByStartFrameAndIdentifier(t *testing.T) {
	lexical := newAllocator(t, impl.VoiceConfig{MaxVoices: 2, MaxPerGroup: 2, MaxVirtual: 0, ReleaseFrames: 2})
	mustStart(t, lexical, "voice-b", "group-a", 2)
	mustStart(t, lexical, "voice-a", "group-b", 2)
	mustStart(t, lexical, "voice-c", "group-c", 3)
	if _, ok := lexical.VoiceInfo("voice-a"); ok {
		t.Fatal("tie-break did not remove the lexicographically smaller identifier")
	}
	if _, ok := lexical.VoiceInfo("voice-b"); !ok {
		t.Fatal("tie-break removed the wrong voice")
	}

	oldest := newAllocator(t, impl.VoiceConfig{MaxVoices: 2, MaxPerGroup: 2, MaxVirtual: 0, ReleaseFrames: 2})
	mustStart(t, oldest, "voice-old", "group-a", 2)
	if _, err := oldest.Advance(10); err != nil {
		t.Fatalf("Advance(10) failed: %v", err)
	}
	mustStart(t, oldest, "voice-new", "group-b", 2)
	mustStart(t, oldest, "voice-high", "group-c", 3)
	if _, ok := oldest.VoiceInfo("voice-old"); ok {
		t.Fatal("tie-break did not remove the earlier start frame")
	}
	if _, ok := oldest.VoiceInfo("voice-new"); !ok {
		t.Fatal("tie-break removed the later voice")
	}
}

func TestEqualPriorityDoesNotSteal(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 1, MaxPerGroup: 1, MaxVirtual: 2, ReleaseFrames: 2})
	mustStart(t, allocator, "voice-low", "group", 3)
	equal := mustStart(t, allocator, "voice-equal", "group", 3)
	if equal.State != impl.VoiceVirtual {
		t.Fatalf("equal priority voice = %+v, want virtual", equal)
	}
	lower := mustStart(t, allocator, "voice-lower", "group", 1)
	if lower.State != impl.VoiceVirtual {
		t.Fatalf("lower priority voice = %+v, want virtual", lower)
	}
	info, ok := allocator.VoiceInfo("voice-low")
	if !ok || info.State != impl.VoicePlaying {
		t.Fatalf("playing voice = %+v/%v, want untouched", info, ok)
	}
	if stats := allocator.Stats(); stats.TotalSteals != 0 {
		t.Fatalf("steals = %d, want 0", stats.TotalSteals)
	}
}

func TestStopReleaseAndResumeRollback(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 2, MaxPerGroup: 2, MaxVirtual: 1, ReleaseFrames: 5})
	mustStart(t, allocator, "voice-1", "group", 5)
	if _, err := allocator.Advance(3); err != nil {
		t.Fatalf("Advance(3) failed: %v", err)
	}
	releasing, err := allocator.StopVoice("voice-1")
	if err != nil {
		t.Fatalf("StopVoice failed: %v", err)
	}
	if releasing.State != impl.VoiceReleasing || releasing.ReleaseLeft != 5 || releasing.PlayedFrames != 3 || releasing.Slot != 0 {
		t.Fatalf("releasing voice = %+v, want five frame tail and three played", releasing)
	}
	if _, err := allocator.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	info, ok := allocator.VoiceInfo("voice-1")
	if !ok || info.ReleaseLeft != 3 || info.PlayedFrames != 5 || info.State != impl.VoiceReleasing {
		t.Fatalf("releasing voice after advance = %+v/%v, want tail 3 and five played", info, ok)
	}
	resumed, err := allocator.ResumeVoice("voice-1")
	if err != nil {
		t.Fatalf("ResumeVoice failed: %v", err)
	}
	if resumed.State != impl.VoicePlaying || resumed.ReleaseLeft != 0 || resumed.PlayedFrames != 5 {
		t.Fatalf("resumed voice = %+v, want playing with five played", resumed)
	}
	if _, err := allocator.Advance(1); err != nil {
		t.Fatalf("Advance(1) after resume failed: %v", err)
	}
	info, ok = allocator.VoiceInfo("voice-1")
	if !ok || info.PlayedFrames != 6 || info.State != impl.VoicePlaying {
		t.Fatalf("voice after resumed advance = %+v/%v, want six played", info, ok)
	}
	if _, err := allocator.StopVoice("voice-1"); err != nil {
		t.Fatalf("second StopVoice failed: %v", err)
	}
	result, err := allocator.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if len(result.Freed) != 1 || result.Freed[0] != "voice-1" {
		t.Fatalf("freed voices = %+v, want voice-1", result.Freed)
	}
	if _, ok := allocator.VoiceInfo("voice-1"); ok {
		t.Fatal("released voice still exists")
	}
	if got := allocator.SlotCount(); got != 0 {
		t.Fatalf("slot count after release = %d, want 0", got)
	}
}

func TestStopAndResumeValidation(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 1, MaxPerGroup: 1, MaxVirtual: 2, ReleaseFrames: 2})
	mustStart(t, allocator, "voice-1", "group", 5)
	if _, err := allocator.ResumeVoice("voice-1"); !errors.Is(err, impl.ErrVoiceNotPlaying) {
		t.Fatalf("resume playing error = %v, want ErrVoiceNotPlaying", err)
	}
	queued := mustStart(t, allocator, "voice-2", "group", 5)
	if queued.State != impl.VoiceVirtual {
		t.Fatalf("second voice = %+v, want virtual", queued)
	}
	if _, err := allocator.ResumeVoice("voice-2"); !errors.Is(err, impl.ErrVoiceNotPlaying) {
		t.Fatalf("resume virtual error = %v, want ErrVoiceNotPlaying", err)
	}
	if _, err := allocator.StopVoice("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("stop unknown error = %v, want ErrVoiceNotFound", err)
	}
	if _, err := allocator.StopVoice("voice-1"); err != nil {
		t.Fatalf("StopVoice(voice-1) failed: %v", err)
	}
	if _, err := allocator.StopVoice("voice-1"); !errors.Is(err, impl.ErrVoiceNotPlaying) {
		t.Fatalf("second stop error = %v, want ErrVoiceNotPlaying", err)
	}
	canceled, err := allocator.StopVoice("voice-2")
	if err != nil {
		t.Fatalf("cancel virtual voice failed: %v", err)
	}
	if canceled.State != impl.VoiceStopped {
		t.Fatalf("canceled virtual voice = %+v, want stopped", canceled)
	}
	if _, ok := allocator.VoiceInfo("voice-2"); ok {
		t.Fatal("canceled virtual voice still reported present")
	}
	if got := len(allocator.VirtualVoices()); got != 0 {
		t.Fatalf("virtual voices after cancel = %d, want 0", got)
	}
	if _, err := allocator.ResumeVoice("missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("resume unknown error = %v, want ErrVoiceNotFound", err)
	}
}

func TestAdvanceFreesAndPromotesInOrder(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 1, MaxPerGroup: 1, MaxVirtual: 3, ReleaseFrames: 2})
	mustStart(t, allocator, "voice-bed", "group", 9)
	mustStart(t, allocator, "voice-high", "group", 5)
	mustStart(t, allocator, "voice-mid", "group", 3)
	virtual := allocator.VirtualVoices()
	if len(virtual) != 2 || virtual[0].VoiceID != "voice-high" || virtual[1].VoiceID != "voice-mid" {
		t.Fatalf("virtual order = %+v, want high then mid", virtual)
	}
	if _, err := allocator.StopVoice("voice-bed"); err != nil {
		t.Fatalf("StopVoice(voice-bed) failed: %v", err)
	}
	result, err := allocator.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if len(result.Freed) != 1 || result.Freed[0] != "voice-bed" {
		t.Fatalf("freed = %+v, want voice-bed", result.Freed)
	}
	if len(result.Promoted) != 1 || result.Promoted[0].VoiceID != "voice-high" {
		t.Fatalf("promoted = %+v, want voice-high", result.Promoted)
	}
	high, ok := allocator.VoiceInfo("voice-high")
	if !ok || high.State != impl.VoicePlaying || high.StartFrame != 2 || high.PlayedFrames != 0 {
		t.Fatalf("promoted high voice = %+v/%v, want playing at frame 2", high, ok)
	}
	if _, ok := allocator.VoiceInfo("voice-mid"); !ok {
		t.Fatal("voice-mid disappeared from the virtual queue")
	}
	if _, err := allocator.StopVoice("voice-high"); err != nil {
		t.Fatalf("StopVoice(voice-high) failed: %v", err)
	}
	result, err = allocator.Advance(2)
	if err != nil {
		t.Fatalf("second Advance(2) failed: %v", err)
	}
	if len(result.Promoted) != 1 || result.Promoted[0].VoiceID != "voice-mid" {
		t.Fatalf("second promoted = %+v, want voice-mid", result.Promoted)
	}
	mid, ok := allocator.VoiceInfo("voice-mid")
	if !ok || mid.State != impl.VoicePlaying || mid.StartFrame != 4 {
		t.Fatalf("promoted mid voice = %+v/%v, want playing at frame 4", mid, ok)
	}
	if stats := allocator.Stats(); stats.TotalPromoted != 2 {
		t.Fatalf("total promoted = %d, want 2", stats.TotalPromoted)
	}
}

func TestConcurrentStartSameVoiceSingleWinner(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 2, MaxPerGroup: 2, MaxVirtual: 0, ReleaseFrames: 2})
	const workers = 24
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := allocator.StartVoice(impl.VoiceRequest{VoiceID: "voice-race", Group: "group", Priority: 5})
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrVoiceExists):
		default:
			t.Fatalf("concurrent start error = %v, want nil or ErrVoiceExists", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted starts = %d, want exactly 1", accepted)
	}
	stats := allocator.Stats()
	if stats.Playing != 1 || stats.OccupiedSlots != 1 {
		t.Fatalf("stats after race = %+v, want one playing voice", stats)
	}
	if got := len(allocator.Voices()); got != 1 {
		t.Fatalf("voices after race = %d, want 1", got)
	}
}

func TestAdvanceValidationAndZeroFrames(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 1, MaxPerGroup: 1, MaxVirtual: 1, ReleaseFrames: 4})
	mustStart(t, allocator, "voice-1", "group", 5)
	if _, err := allocator.StopVoice("voice-1"); err != nil {
		t.Fatalf("StopVoice failed: %v", err)
	}
	if _, err := allocator.Advance(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative advance error = %v, want ErrInvalidRequest", err)
	}
	if got := allocator.Frame(); got != 0 {
		t.Fatalf("frame after negative advance = %d, want 0", got)
	}
	info, ok := allocator.VoiceInfo("voice-1")
	if !ok || info.ReleaseLeft != 4 {
		t.Fatalf("voice after negative advance = %+v/%v, want tail 4", info, ok)
	}
	result, err := allocator.Advance(0)
	if err != nil {
		t.Fatalf("zero advance failed: %v", err)
	}
	if result.Frame != 0 || len(result.Freed) != 0 || len(result.Promoted) != 0 {
		t.Fatalf("zero advance result = %+v, want no change", result)
	}
	result, err = allocator.Advance(4)
	if err != nil {
		t.Fatalf("Advance(4) failed: %v", err)
	}
	if len(result.Freed) != 1 || result.Freed[0] != "voice-1" {
		t.Fatalf("freed after tail = %+v, want voice-1", result.Freed)
	}
	if _, ok := allocator.VoiceInfo("voice-1"); ok {
		t.Fatal("released voice still reported present")
	}
	if _, err := allocator.Advance(0); err != nil {
		t.Fatalf("zero advance after release failed: %v", err)
	}
}

func TestVoiceOrderAndCopies(t *testing.T) {
	allocator := newAllocator(t, impl.VoiceConfig{MaxVoices: 3, MaxPerGroup: 3, MaxVirtual: 3, ReleaseFrames: 2})
	mustStart(t, allocator, "voice-1", "group", 9)
	mustStart(t, allocator, "voice-2", "group", 9)
	mustStart(t, allocator, "voice-3", "group", 9)
	mustStart(t, allocator, "voice-4", "group", 5)
	mustStart(t, allocator, "voice-5", "group", 3)
	voices := allocator.Voices()
	if len(voices) != 3 {
		t.Fatalf("voices length = %d, want 3", len(voices))
	}
	for i, voice := range voices {
		if voice.Slot != i || voice.State != impl.VoicePlaying {
			t.Fatalf("voice %d = %+v, want playing in slot %d", i, voice, i)
		}
	}
	virtual := allocator.VirtualVoices()
	if len(virtual) != 2 || virtual[0].VoiceID != "voice-4" || virtual[1].VoiceID != "voice-5" {
		t.Fatalf("virtual order = %+v, want voice-4 then voice-5", virtual)
	}
	virtual[0].Priority = 999
	info, ok := allocator.VoiceInfo("voice-4")
	if !ok || info.Priority != 5 || info.State != impl.VoiceVirtual {
		t.Fatalf("virtual copy mutation leaked: %+v/%v", info, ok)
	}
	voices[1].Priority = 999
	info, ok = allocator.VoiceInfo("voice-2")
	if !ok || info.Priority != 9 {
		t.Fatalf("voice copy mutation leaked: %+v/%v", info, ok)
	}
	if _, ok := allocator.VoiceInfo("missing"); ok {
		t.Fatal("unknown voice reported present")
	}
}

func TestSnapshotRestoreKeepsReleaseCountdown(t *testing.T) {
	cfg := impl.VoiceConfig{MaxVoices: 2, MaxPerGroup: 2, MaxVirtual: 1, ReleaseFrames: 5}
	allocator := newAllocator(t, cfg)
	mustStart(t, allocator, "voice-1", "group", 5)
	if _, err := allocator.Advance(4); err != nil {
		t.Fatalf("Advance(4) failed: %v", err)
	}
	if _, err := allocator.StopVoice("voice-1"); err != nil {
		t.Fatalf("StopVoice failed: %v", err)
	}
	if _, err := allocator.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	data, err := allocator.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAllocator(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != allocator.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), allocator.Config())
	}
	if got := restored.Frame(); got != 6 {
		t.Fatalf("restored frame = %d, want 6", got)
	}
	info, ok := restored.VoiceInfo("voice-1")
	if !ok || info.State != impl.VoiceReleasing || info.ReleaseLeft != 3 || info.PlayedFrames != 6 || info.Slot != 0 {
		t.Fatalf("restored voice = %+v/%v, want releasing with tail 3 and six played", info, ok)
	}
	result, err := restored.Advance(3)
	if err != nil {
		t.Fatalf("restored Advance(3) failed: %v", err)
	}
	if len(result.Freed) != 1 || result.Freed[0] != "voice-1" {
		t.Fatalf("restored freed = %+v, want voice-1", result.Freed)
	}
	reused := mustStart(t, restored, "voice-2", "group", 5)
	if reused.Slot != 0 || reused.StartFrame != 9 {
		t.Fatalf("reused slot voice = %+v, want slot 0 at frame 9", reused)
	}
}

func TestRestoreMalformedKeepsState(t *testing.T) {
	allocator := newAllocator(t, baseVoiceConfig())
	mustStart(t, allocator, "voice-1", "group", 5)
	before := allocator.Stats()
	if err := allocator.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := allocator.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := allocator.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	info, ok := allocator.VoiceInfo("voice-1")
	if !ok || info.State != impl.VoicePlaying || info.Slot != 0 {
		t.Fatalf("voice after bad restore = %+v/%v, want playing in slot 0", info, ok)
	}
	if got := allocator.SlotCount(); got != 1 {
		t.Fatalf("slot count after bad restore = %d, want 1", got)
	}
	if got := allocator.Frame(); got != 0 {
		t.Fatalf("frame after bad restore = %d, want 0", got)
	}
}
