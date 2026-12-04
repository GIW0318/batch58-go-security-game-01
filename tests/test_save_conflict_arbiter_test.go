package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-other-01"
)

func newArbiter(t *testing.T) *impl.SaveConflictArbiter {
	t.Helper()
	arbiter, err := impl.NewSaveConflictArbiter(impl.SaveConfig{MaxSlots: 4, MaxVersionsPerSlot: 3})
	if err != nil {
		t.Fatalf("NewSaveConflictArbiter failed: %v", err)
	}
	if arbiter == nil {
		t.Fatal("NewSaveConflictArbiter returned nil arbiter")
	}
	return arbiter
}

func saveVersion(slot, device string, vector map[string]int, digest string) impl.SaveVersion {
	copied := make(impl.VersionVector, len(vector))
	for key, value := range vector {
		copied[key] = value
	}
	return impl.SaveVersion{
		SlotID:        slot,
		DeviceID:      device,
		Vector:        copied,
		ContentDigest: digest,
	}
}

func mustUpload(t *testing.T, a *impl.SaveConflictArbiter, version impl.SaveVersion) impl.UploadResult {
	t.Helper()
	result, err := a.Upload(version)
	if err != nil {
		t.Fatalf("Upload(%q) failed: %v", version.ContentDigest, err)
	}
	return result
}

func mustCurrent(t *testing.T, a *impl.SaveConflictArbiter, slot string) impl.SaveVersion {
	t.Helper()
	current, ok := a.Current(slot)
	if !ok {
		t.Fatalf("Current(%q) missing", slot)
	}
	return current
}

func TestConfigValidation(t *testing.T) {
	a := newArbiter(t)
	cfg := a.Config()
	if cfg.MaxSlots != 4 || cfg.MaxVersionsPerSlot != 3 {
		t.Fatalf("config = %+v, want 4/3", cfg)
	}
	invalid := []impl.SaveConfig{
		{MaxSlots: 0, MaxVersionsPerSlot: 3},
		{MaxSlots: 4, MaxVersionsPerSlot: 0},
		{MaxSlots: -1, MaxVersionsPerSlot: 3},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewSaveConflictArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("invalid config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestFirstUploadBecomesGenerationOne(t *testing.T) {
	a := newArbiter(t)
	result := mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-1"))
	if !result.Accepted || result.Generation != 1 || result.Conflict != nil {
		t.Fatalf("first upload = %+v, want accepted generation 1", result)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 1 || current.ContentDigest != "digest-1" || current.DeviceID != "device-a" {
		t.Fatalf("current = %+v, want digest-1 generation 1", current)
	}
	if got := a.SlotCount(); got != 1 {
		t.Fatalf("slot count = %d, want 1", got)
	}
	if _, ok := a.Pending("slot-a"); ok {
		t.Fatal("Pending = found after first upload, want none")
	}
}

func TestDominatingUploadFastForwards(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-1"))
	result := mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-2"))
	if !result.Accepted || result.Generation != 2 {
		t.Fatalf("fast forward = %+v, want accepted generation 2", result)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.ContentDigest != "digest-2" || current.Generation != 2 {
		t.Fatalf("current after fast forward = %+v, want digest-2 generation 2", current)
	}
	history, err := a.History("slot-a")
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if len(history) != 2 || history[0].Generation != 1 || history[1].Generation != 2 {
		t.Fatalf("history = %+v, want generations 1 and 2", history)
	}
}

func TestDominatedUploadIsStale(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-2"))
	if _, err := a.Upload(saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-1")); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("stale upload error = %v, want ErrStaleVersion", err)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 1 || current.ContentDigest != "digest-2" {
		t.Fatalf("current after stale = %+v, want unchanged digest-2", current)
	}
}

func TestEqualVectorSameDigestIsDuplicate(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-2"))
	if _, err := a.Upload(saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-2")); !errors.Is(err, impl.ErrDuplicateVersion) {
		t.Fatalf("duplicate upload error = %v, want ErrDuplicateVersion", err)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 1 {
		t.Fatalf("generation after duplicate = %d, want 1", current.Generation)
	}
}

func TestEqualVectorDifferentDigestConflicts(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	result := mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-b"))
	if result.Accepted || result.Conflict == nil {
		t.Fatalf("equal vector upload = %+v, want conflict", result)
	}
	if result.Conflict.ConflictID == "" || result.Conflict.Base.ContentDigest != "digest-a" || result.Conflict.Challenger.ContentDigest != "digest-b" {
		t.Fatalf("conflict = %+v, want base digest-a challenger digest-b", result.Conflict)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 1 || current.ContentDigest != "digest-a" {
		t.Fatalf("current after conflict = %+v, want unchanged digest-a", current)
	}
}

func TestDivergentVectorsConflict(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-a"))
	result := mustUpload(t, a, saveVersion("slot-a", "device-b", map[string]int{"device-b": 1}, "digest-b"))
	if result.Accepted || result.Conflict == nil {
		t.Fatalf("divergent upload = %+v, want conflict", result)
	}
	if result.Conflict.Challenger.Generation != 2 {
		t.Fatalf("challenger generation = %d, want 2", result.Conflict.Challenger.Generation)
	}
	pending, ok := a.Pending("slot-a")
	if !ok || pending.ConflictID != result.Conflict.ConflictID {
		t.Fatalf("Pending = %+v, %v; want same conflict", pending, ok)
	}
}

func TestUploadWhileConflictOpen(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	mustUpload(t, a, saveVersion("slot-a", "device-b", map[string]int{"device-b": 1}, "digest-b"))
	if _, err := a.Upload(saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-c")); !errors.Is(err, impl.ErrConflictOpen) {
		t.Fatalf("upload during conflict error = %v, want ErrConflictOpen", err)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.ContentDigest != "digest-a" || current.Generation != 1 {
		t.Fatalf("current during conflict = %+v, want unchanged", current)
	}
}

func TestResolveChallenger(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	conflict := mustUpload(t, a, saveVersion("slot-a", "device-b", map[string]int{"device-b": 1}, "digest-b")).Conflict
	if _, err := a.Resolve("slot-a", "bad-id", true); !errors.Is(err, impl.ErrConflictNotFound) {
		t.Fatalf("unknown conflict error = %v, want ErrConflictNotFound", err)
	}
	result, err := a.Resolve("slot-a", conflict.ConflictID, true)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if result.Generation != 2 || result.Chosen.ContentDigest != "digest-b" || result.Discarded.ContentDigest != "digest-a" {
		t.Fatalf("resolve result = %+v, want chosen digest-b discarded digest-a", result)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 2 || current.ContentDigest != "digest-b" {
		t.Fatalf("current after resolve = %+v, want digest-b generation 2", current)
	}
	if _, ok := a.Pending("slot-a"); ok {
		t.Fatal("Pending = found after resolve, want none")
	}
	history, err := a.History("slot-a")
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
}

func TestResolveBase(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	conflict := mustUpload(t, a, saveVersion("slot-a", "device-b", map[string]int{"device-b": 1}, "digest-b")).Conflict
	result, err := a.Resolve("slot-a", conflict.ConflictID, false)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if result.Chosen.ContentDigest != "digest-a" || result.Discarded.ContentDigest != "digest-b" {
		t.Fatalf("resolve result = %+v, want chosen digest-a discarded digest-b", result)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 2 || current.ContentDigest != "digest-a" {
		t.Fatalf("current after base resolve = %+v, want digest-a generation 2", current)
	}
}

func TestAbortKeepsCurrentVersion(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	conflict := mustUpload(t, a, saveVersion("slot-a", "device-b", map[string]int{"device-b": 1}, "digest-b")).Conflict
	if _, err := a.Abort("slot-a", "bad-id"); !errors.Is(err, impl.ErrConflictNotFound) {
		t.Fatalf("unknown abort error = %v, want ErrConflictNotFound", err)
	}
	current, err := a.Abort("slot-a", conflict.ConflictID)
	if err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if current.Generation != 1 || current.ContentDigest != "digest-a" {
		t.Fatalf("current after abort = %+v, want unchanged digest-a generation 1", current)
	}
	if _, ok := a.Pending("slot-a"); ok {
		t.Fatal("Pending = found after abort, want none")
	}
	result := mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-c"))
	if !result.Accepted || result.Generation != 2 {
		t.Fatalf("upload after abort = %+v, want accepted generation 2", result)
	}
}

func TestConcurrentUploadsSingleWinner(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Upload(saveVersion("slot-a", "device-a", map[string]int{"device-a": 2}, "digest-b"))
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
		case errors.Is(err, impl.ErrDuplicateVersion):
		default:
			t.Fatalf("concurrent upload error = %v, want nil or ErrDuplicateVersion", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted uploads = %d, want 1", accepted)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 2 || current.ContentDigest != "digest-b" {
		t.Fatalf("current after race = %+v, want digest-b generation 2", current)
	}
}

func TestHistoryRetentionLimit(t *testing.T) {
	a, err := impl.NewSaveConflictArbiter(impl.SaveConfig{MaxSlots: 4, MaxVersionsPerSlot: 3})
	if err != nil {
		t.Fatalf("NewSaveConflictArbiter failed: %v", err)
	}
	for generation := 1; generation <= 4; generation++ {
		mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": generation}, "digest-"+string(rune('0'+generation))))
	}
	history, err := a.History("slot-a")
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("history length = %d, want 3", len(history))
	}
	if history[len(history)-1].Generation != 4 {
		t.Fatalf("last history generation = %d, want 4", history[len(history)-1].Generation)
	}
	current := mustCurrent(t, a, "slot-a")
	if current.Generation != 4 {
		t.Fatalf("current generation = %d, want 4", current.Generation)
	}
}

func TestSlotLimitAndUploadValidation(t *testing.T) {
	limited, err := impl.NewSaveConflictArbiter(impl.SaveConfig{MaxSlots: 1, MaxVersionsPerSlot: 3})
	if err != nil {
		t.Fatalf("NewSaveConflictArbiter failed: %v", err)
	}
	mustUpload(t, limited, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	if _, err := limited.Upload(saveVersion("slot-b", "device-a", map[string]int{"device-a": 1}, "digest-b")); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("slot limit error = %v, want ErrSlotLimit", err)
	}
	a := newArbiter(t)
	invalid := []impl.SaveVersion{
		{SlotID: "", DeviceID: "device-a", Vector: map[string]int{"device-a": 1}, ContentDigest: "d"},
		{SlotID: "slot-a", DeviceID: "", Vector: map[string]int{"device-a": 1}, ContentDigest: "d"},
		{SlotID: "slot-a", DeviceID: "device-a", Vector: map[string]int{"device-a": 1}, ContentDigest: ""},
		{SlotID: "slot-a", DeviceID: "device-a", Vector: impl.VersionVector{}, ContentDigest: "d"},
		{SlotID: "slot-a", DeviceID: "device-a", Vector: map[string]int{"device-a": 0}, ContentDigest: "d"},
		{SlotID: "slot-a", DeviceID: "device-a", Vector: map[string]int{"": 1}, ContentDigest: "d"},
	}
	for i, version := range invalid {
		if _, err := a.Upload(version); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid upload %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if got := a.SlotCount(); got != 0 {
		t.Fatalf("slot count after invalid uploads = %d, want 0", got)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	a := newArbiter(t)
	mustUpload(t, a, saveVersion("slot-a", "device-a", map[string]int{"device-a": 1}, "digest-a"))
	conflict := mustUpload(t, a, saveVersion("slot-a", "device-b", map[string]int{"device-b": 1}, "digest-b")).Conflict
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current := mustCurrent(t, restored, "slot-a")
	if current.Generation != 1 || current.ContentDigest != "digest-a" {
		t.Fatalf("restored current = %+v, want unchanged", current)
	}
	pending, ok := restored.Pending("slot-a")
	if !ok || pending.ConflictID != conflict.ConflictID {
		t.Fatalf("restored pending = %+v, %v; want same conflict", pending, ok)
	}
	resolved, err := restored.Resolve("slot-a", pending.ConflictID, true)
	if err != nil {
		t.Fatalf("restored Resolve failed: %v", err)
	}
	if resolved.Generation != 2 || resolved.Chosen.ContentDigest != "digest-b" {
		t.Fatalf("restored resolve = %+v, want digest-b generation 2", resolved)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	kept := mustCurrent(t, restored, "slot-a")
	if kept.Generation != 2 || kept.ContentDigest != "digest-b" {
		t.Fatalf("current after bad restore = %+v, want unchanged", kept)
	}
}
