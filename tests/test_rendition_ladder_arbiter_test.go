package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-av-03"
)

func abrConfig() impl.AbrConfig {
	return impl.AbrConfig{
		Renditions: []impl.Rendition{
			{Name: "r0", BitrateKbps: 300},
			{Name: "r1", BitrateKbps: 600},
			{Name: "r2", BitrateKbps: 1200},
			{Name: "r3", BitrateKbps: 2400},
		},
		SafetyPercent:        100,
		UpMarginKbps:         50,
		DownMarginKbps:       100,
		MinBufferSegments:    2,
		PanicBufferSegments:  0,
		MaxSwitchesPerWindow: 10,
		WindowSegments:       4,
		StartIndex:           0,
	}
}

func newAbr(cfg impl.AbrConfig) *impl.RenditionLadderArbiter {
	return impl.NewRenditionLadderArbiter(cfg)
}

func advanceTo(t *testing.T, a *impl.RenditionLadderArbiter, segment int64, index int) impl.SwitchDecision {
	t.Helper()
	var last impl.SwitchDecision
	for i := 0; i < index; i++ {
		d, err := a.Decide(segment+int64(i), 5000, 5)
		if err != nil {
			t.Fatalf("Decide(%d) failed: %v", segment+int64(i), err)
		}
		last = d
	}
	return last
}

func TestConfigValidationRejectsBadLadders(t *testing.T) {
	cases := []impl.AbrConfig{
		func() impl.AbrConfig { c := abrConfig(); c.Renditions = c.Renditions[:1]; return c }(),
		func() impl.AbrConfig { c := abrConfig(); c.Renditions[1].BitrateKbps = 300; return c }(),
		func() impl.AbrConfig { c := abrConfig(); c.Renditions[2].Name = "r1"; return c }(),
		func() impl.AbrConfig { c := abrConfig(); c.SafetyPercent = 0; return c }(),
		func() impl.AbrConfig { c := abrConfig(); c.PanicBufferSegments = c.MinBufferSegments + 1; return c }(),
		func() impl.AbrConfig { c := abrConfig(); c.WindowSegments = 0; return c }(),
		func() impl.AbrConfig { c := abrConfig(); c.StartIndex = len(c.Renditions); return c }(),
	}
	for i, cfg := range cases {
		a := newAbr(cfg)
		if _, err := a.Decide(0, 1000, 4); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestDecideRejectsBadInputAndSegmentOrder(t *testing.T) {
	a := newAbr(abrConfig())
	if _, err := a.Decide(-1, 1000, 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative segment error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Decide(0, 0, 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero estimate error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Decide(0, 1000, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative buffer error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Decide(5, 700, 4); err != nil {
		t.Fatalf("Decide(5) failed: %v", err)
	}
	if _, err := a.Decide(4, 700, 4); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("lower segment error = %v, want ErrSegmentOrder", err)
	}
}

func TestDecideAppliesSafetyFactorAndSelectsTarget(t *testing.T) {
	cfg := abrConfig()
	cfg.SafetyPercent = 90
	a := newAbr(cfg)
	d, err := a.Decide(1, 1000, 5)
	if err != nil {
		t.Fatalf("Decide(1) failed: %v", err)
	}
	if !d.Changed || d.FromIndex != 0 || d.ToIndex != 1 || d.Reason != impl.ReasonUp {
		t.Fatalf("decision = %+v, want up from 0 to 1", d)
	}
	d, err = a.Decide(2, 1400, 5)
	if err != nil {
		t.Fatalf("Decide(2) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 2 || d.Reason != impl.ReasonUp {
		t.Fatalf("decision = %+v, want up to 2", d)
	}
	d, err = a.Decide(3, 100, 5)
	if err != nil {
		t.Fatalf("Decide(3) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 0 || d.Reason != impl.ReasonDown {
		t.Fatalf("decision = %+v, want down to 0", d)
	}
}

func TestUpSwitchMovesOneStepPerSegment(t *testing.T) {
	cfg := abrConfig()
	cfg.MaxSwitchesPerWindow = 0
	a := newAbr(cfg)
	var want int
	for seg := int64(1); seg <= 4; seg++ {
		d, err := a.Decide(seg, 5000, 5)
		if err != nil {
			t.Fatalf("Decide(%d) failed: %v", seg, err)
		}
		if seg <= 3 {
			want = int(seg)
		} else {
			want = 3
		}
		if d.ToIndex != want {
			t.Fatalf("segment %d index = %d, want %d", seg, d.ToIndex, want)
		}
	}
	if got := a.Current().SwitchCount; got != 3 {
		t.Fatalf("switch count = %d, want 3", got)
	}
}

func TestUpSwitchRequiresBufferFloor(t *testing.T) {
	cfg := abrConfig()
	cfg.MinBufferSegments = 3
	a := newAbr(cfg)
	d, err := a.Decide(1, 700, 2)
	if err != nil {
		t.Fatalf("Decide(1) failed: %v", err)
	}
	if d.Changed || d.ToIndex != 0 {
		t.Fatalf("decision = %+v, want steady at 0", d)
	}
	d, err = a.Decide(2, 700, 3)
	if err != nil {
		t.Fatalf("Decide(2) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 1 || d.Reason != impl.ReasonUp {
		t.Fatalf("decision = %+v, want up to 1", d)
	}
}

func TestUpSwitchRequiresMargin(t *testing.T) {
	cfg := abrConfig()
	cfg.UpMarginKbps = 150
	a := newAbr(cfg)
	d, err := a.Decide(1, 700, 5)
	if err != nil {
		t.Fatalf("Decide(1) failed: %v", err)
	}
	if d.Changed || d.ToIndex != 0 {
		t.Fatalf("decision = %+v, want steady at 0", d)
	}
	d, err = a.Decide(2, 800, 5)
	if err != nil {
		t.Fatalf("Decide(2) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 1 {
		t.Fatalf("decision = %+v, want up to 1", d)
	}
}

func TestDownSwitchDropsDirectlyToTarget(t *testing.T) {
	cfg := abrConfig()
	cfg.MaxSwitchesPerWindow = 0
	a := newAbr(cfg)
	advanceTo(t, a, 1, 3)
	d, err := a.Decide(4, 400, 5)
	if err != nil {
		t.Fatalf("Decide(4) failed: %v", err)
	}
	if !d.Changed || d.FromIndex != 3 || d.ToIndex != 0 || d.Reason != impl.ReasonDown {
		t.Fatalf("decision = %+v, want down from 3 to 0", d)
	}
}

func TestDownSwitchHonorsDownMargin(t *testing.T) {
	a := newAbr(abrConfig())
	if _, err := a.Decide(1, 700, 5); err != nil {
		t.Fatalf("Decide(1) failed: %v", err)
	}
	d, err := a.Decide(2, 560, 5)
	if err != nil {
		t.Fatalf("Decide(2) failed: %v", err)
	}
	if d.Changed || d.ToIndex != 1 {
		t.Fatalf("decision = %+v, want steady at 1", d)
	}
	d, err = a.Decide(3, 450, 5)
	if err != nil {
		t.Fatalf("Decide(3) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 0 {
		t.Fatalf("decision = %+v, want down to 0", d)
	}
}

func TestPanicBufferForcesLowestRendition(t *testing.T) {
	cfg := abrConfig()
	cfg.MaxSwitchesPerWindow = 0
	a := newAbr(cfg)
	advanceTo(t, a, 1, 2)
	d, err := a.Decide(3, 5000, 0)
	if err != nil {
		t.Fatalf("Decide(3) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 0 || d.Reason != impl.ReasonPanic {
		t.Fatalf("decision = %+v, want panic to 0", d)
	}
	d, err = a.Decide(4, 5000, 0)
	if err != nil {
		t.Fatalf("Decide(4) failed: %v", err)
	}
	if d.Changed || d.ToIndex != 0 || d.Reason != impl.ReasonSteady {
		t.Fatalf("decision = %+v, want steady at 0", d)
	}
}

func TestSwitchBudgetWindowSuppressesExtraSwitch(t *testing.T) {
	cfg := abrConfig()
	cfg.MaxSwitchesPerWindow = 2
	cfg.WindowSegments = 3
	a := newAbr(cfg)
	if d, _ := a.Decide(1, 5000, 5); d.ToIndex != 1 {
		t.Fatalf("segment 1 index = %d, want 1", d.ToIndex)
	}
	if d, _ := a.Decide(2, 5000, 5); d.ToIndex != 2 {
		t.Fatalf("segment 2 index = %d, want 2", d.ToIndex)
	}
	d, err := a.Decide(3, 5000, 5)
	if err != nil {
		t.Fatalf("Decide(3) failed: %v", err)
	}
	if d.Changed || d.ToIndex != 2 || d.Reason != impl.ReasonBudget {
		t.Fatalf("segment 3 decision = %+v, want budget suppression at 2", d)
	}
	d, err = a.Decide(4, 5000, 5)
	if err != nil {
		t.Fatalf("Decide(4) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 3 {
		t.Fatalf("segment 4 decision = %+v, want up to 3", d)
	}
	if got := len(a.SwitchHistory()); got != 3 {
		t.Fatalf("history length = %d, want 3", got)
	}
}

func TestPinCapsAndForcesSelection(t *testing.T) {
	cfg := abrConfig()
	cfg.MaxSwitchesPerWindow = 0
	a := newAbr(cfg)
	advanceTo(t, a, 1, 2)
	if err := a.Pin(1); err != nil {
		t.Fatalf("Pin(1) failed: %v", err)
	}
	d, err := a.Decide(3, 5000, 5)
	if err != nil {
		t.Fatalf("Decide(3) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 1 || d.Reason != impl.ReasonDown {
		t.Fatalf("decision = %+v, want pin down to 1", d)
	}
	d, err = a.Decide(4, 5000, 5)
	if err != nil {
		t.Fatalf("Decide(4) failed: %v", err)
	}
	if d.Changed || d.ToIndex != 1 {
		t.Fatalf("decision = %+v, want steady at pinned 1", d)
	}
	if err := a.Unpin(); err != nil {
		t.Fatalf("Unpin failed: %v", err)
	}
	d, err = a.Decide(5, 5000, 5)
	if err != nil {
		t.Fatalf("Decide(5) failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 2 {
		t.Fatalf("decision = %+v, want up to 2", d)
	}
	if err := a.Pin(9); !errors.Is(err, impl.ErrPinRange) {
		t.Fatalf("Pin(9) error = %v, want ErrPinRange", err)
	}
	if err := a.Unpin(); !errors.Is(err, impl.ErrNotPinned) {
		t.Fatalf("second Unpin error = %v, want ErrNotPinned", err)
	}
}

func TestSameSegmentDecisionIsIdempotent(t *testing.T) {
	a := newAbr(abrConfig())
	first, err := a.Decide(1, 5000, 5)
	if err != nil {
		t.Fatalf("first Decide failed: %v", err)
	}
	second, err := a.Decide(1, 5000, 5)
	if err != nil {
		t.Fatalf("second Decide failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeat decision = %+v, want %+v", second, first)
	}
	if got := a.Current().SwitchCount; got != 1 {
		t.Fatalf("switch count = %d, want 1", got)
	}
	if got := len(a.SwitchHistory()); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
}

func TestConcurrentDecideRecordsSingleSwitch(t *testing.T) {
	a := newAbr(abrConfig())
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Decide(1, 5000, 5)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Decide error = %v", err)
		}
	}
	if got := a.Current().SwitchCount; got != 1 {
		t.Fatalf("switch count = %d, want 1", got)
	}
	if got := len(a.SwitchHistory()); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsLadderState(t *testing.T) {
	cfg := abrConfig()
	cfg.MaxSwitchesPerWindow = 0
	a := newAbr(cfg)
	if _, err := a.Decide(1, 700, 5); err != nil {
		t.Fatalf("Decide(1) failed: %v", err)
	}
	if _, err := a.Decide(2, 5000, 5); err != nil {
		t.Fatalf("Decide(2) failed: %v", err)
	}
	if err := a.Pin(1); err != nil {
		t.Fatalf("Pin(1) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAbr(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.Current()
	if state.CurrentIndex != 2 || state.SwitchCount != 2 || !state.HasDecision {
		t.Fatalf("restored state = %+v, want index 2 with 2 switches", state)
	}
	if pin, ok := restored.PinnedIndex(); !ok || pin != 1 {
		t.Fatalf("restored pin = %d/%v, want 1/true", pin, ok)
	}
	d, err := restored.Decide(3, 5000, 5)
	if err != nil {
		t.Fatalf("restored Decide failed: %v", err)
	}
	if !d.Changed || d.ToIndex != 1 || d.Reason != impl.ReasonDown {
		t.Fatalf("restored decision = %+v, want pin down to 1", d)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	a := newAbr(abrConfig())
	if _, err := a.Decide(1, 700, 5); err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := a.Current().SwitchCount; got != 1 {
		t.Fatalf("switch count after bad restore = %d, want 1", got)
	}
	if got := a.RenditionCount(); got != 4 {
		t.Fatalf("rendition count = %d, want 4", got)
	}
	if !reflect.DeepEqual(a.Config(), abrConfig()) {
		t.Fatalf("config changed after bad restore: %+v", a.Config())
	}
}
