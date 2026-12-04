package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-game-av-05"
)

func newRemapper(cfg impl.RemapConfig) *impl.ChannelBedRemapper {
	if cfg.MaxSources == 0 {
		cfg.MaxSources = 4
	}
	if cfg.PeakLimit == 0 {
		cfg.PeakLimit = 100000
	}
	return impl.NewChannelBedRemapper(cfg)
}

func mustLayout(t *testing.T, r *impl.ChannelBedRemapper, name string, channels []string) {
	t.Helper()
	if err := r.RegisterLayout(name, channels); err != nil {
		t.Fatalf("RegisterLayout(%q) failed: %v", name, err)
	}
}

func mustRule(t *testing.T, r *impl.ChannelBedRemapper, rule impl.DownmixRule) {
	t.Helper()
	if err := r.RegisterDownmix(rule); err != nil {
		t.Fatalf("RegisterDownmix(%q) failed: %v", rule.ID, err)
	}
}

func mustTarget(t *testing.T, r *impl.ChannelBedRemapper, name string, at uint64) {
	t.Helper()
	if err := r.SetTargetLayout(name, at); err != nil {
		t.Fatalf("SetTargetLayout(%q, %d) failed: %v", name, at, err)
	}
}

func mustSource(t *testing.T, r *impl.ChannelBedRemapper, spec impl.SourceSpec) {
	t.Helper()
	if err := r.AddSource(spec); err != nil {
		t.Fatalf("AddSource(%q) failed: %v", spec.ID, err)
	}
}

func mustPlan(t *testing.T, r *impl.ChannelBedRemapper, frame uint64) impl.FramePlan {
	t.Helper()
	plan, err := r.PlanFrame(frame)
	if err != nil {
		t.Fatalf("PlanFrame(%d) failed: %v", frame, err)
	}
	return plan
}

func TestRegisterLayoutValidation(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	if err := r.RegisterLayout("", []string{"L"}); !errors.Is(err, impl.ErrInvalidLayout) {
		t.Fatalf("blank layout name error = %v, want ErrInvalidLayout", err)
	}
	if err := r.RegisterLayout("stereo", nil); !errors.Is(err, impl.ErrInvalidLayout) {
		t.Fatalf("empty channel list error = %v, want ErrInvalidLayout", err)
	}
	if err := r.RegisterLayout("stereo", []string{"L", "L"}); !errors.Is(err, impl.ErrInvalidLayout) {
		t.Fatalf("duplicate channel error = %v, want ErrInvalidLayout", err)
	}
	if err := r.RegisterLayout("stereo", []string{"L", "   "}); !errors.Is(err, impl.ErrInvalidLayout) {
		t.Fatalf("blank channel error = %v, want ErrInvalidLayout", err)
	}
	if err := r.RegisterLayout("stereo", []string{"L", "R"}); err != nil {
		t.Fatalf("RegisterLayout(stereo) failed: %v", err)
	}
	if err := r.RegisterLayout("stereo", []string{"L", "R"}); !errors.Is(err, impl.ErrLayoutExists) {
		t.Fatalf("duplicate layout error = %v, want ErrLayoutExists", err)
	}
	got, ok := r.Layout("stereo")
	if !ok || len(got) != 2 || got[0] != "L" || got[1] != "R" {
		t.Fatalf("Layout(stereo) = %v/%v, want L,R/true", got, ok)
	}
	got[0] = "mutated"
	again, _ := r.Layout("stereo")
	if again[0] != "L" {
		t.Fatalf("Layout exposed internal slice: %v", again)
	}
	if _, ok := r.Layout("missing"); ok {
		t.Fatal("Layout(missing) reported true")
	}
}

func TestRegisterDownmixValidation(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "stereo", []string{"L", "R"})
	mustLayout(t, r, "surround", []string{"FL", "FR", "C"})

	unknownFrom := impl.DownmixRule{ID: "bad-1", From: "missing", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: 1000}}}
	if err := r.RegisterDownmix(unknownFrom); !errors.Is(err, impl.ErrUnknownLayout) {
		t.Fatalf("unknown source layout error = %v, want ErrUnknownLayout", err)
	}
	unknownTo := impl.DownmixRule{ID: "bad-2", From: "surround", To: "missing", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: 1000}}}
	if err := r.RegisterDownmix(unknownTo); !errors.Is(err, impl.ErrUnknownLayout) {
		t.Fatalf("unknown target layout error = %v, want ErrUnknownLayout", err)
	}
	badRules := []impl.DownmixRule{
		{ID: "", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: 1000}}},
		{ID: "bad-3", From: "surround", To: "stereo"},
		{ID: "bad-4", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "XX", To: "L", Weight: 1000}}},
		{ID: "bad-5", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "XX", Weight: 1000}}},
		{ID: "bad-6", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: 1001}}},
		{ID: "bad-7", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: -1}}},
		{ID: "bad-8", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: 400}, {From: "FL", To: "R", Weight: 700}}},
		{ID: "bad-9", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "FL", To: "L", Weight: 100}, {From: "FL", To: "L", Weight: 200}}},
	}
	for _, rule := range badRules {
		if err := r.RegisterDownmix(rule); !errors.Is(err, impl.ErrInvalidRule) {
			t.Fatalf("RegisterDownmix(%q) error = %v, want ErrInvalidRule", rule.ID, err)
		}
	}

	good := impl.DownmixRule{
		ID:   "surround-to-stereo",
		From: "surround",
		To:   "stereo",
		Cells: []impl.DownmixCell{
			{From: "FL", To: "L", Weight: 1000},
			{From: "FR", To: "R", Weight: 1000},
			{From: "C", To: "L", Weight: 500},
			{From: "C", To: "R", Weight: 500},
		},
	}
	mustRule(t, r, good)
	if err := r.RegisterDownmix(good); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	got, ok := r.Downmix("surround-to-stereo")
	if !ok || len(got.Cells) != 4 {
		t.Fatalf("Downmix = %+v/%v, want 4 cells/true", got, ok)
	}
	got.Cells[0].Weight = 1
	again, _ := r.Downmix("surround-to-stereo")
	if again.Cells[0].Weight != 1000 {
		t.Fatalf("Downmix exposed internal cells: %+v", again.Cells[0])
	}
}

func TestAddSourceValidation(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "mono", []string{"M"})
	mustLayout(t, r, "other", []string{"X"})
	mustLayout(t, r, "stereo", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "mono-to-stereo", From: "mono", To: "stereo", Cells: []impl.DownmixCell{{From: "M", To: "L", Weight: 1000}}})

	bad := []impl.SourceSpec{
		{ID: "", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 10}, ActiveFrom: 1},
		{ID: "s1", Layout: "missing", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 10}, ActiveFrom: 1},
		{ID: "s1", Layout: "mono", Rule: "missing", Levels: map[string]int64{"M": 10}, ActiveFrom: 1},
		{ID: "s1", Layout: "other", Rule: "mono-to-stereo", Levels: map[string]int64{"X": 10}, ActiveFrom: 1},
		{ID: "s1", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 10}, ActiveFrom: 0},
		{ID: "s1", Layout: "mono", Rule: "mono-to-stereo", Levels: nil, ActiveFrom: 1},
		{ID: "s1", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"XX": 10}, ActiveFrom: 1},
		{ID: "s1", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": -1}, ActiveFrom: 1},
	}
	for i, spec := range bad {
		if err := r.AddSource(spec); !errors.Is(err, impl.ErrInvalidSource) {
			t.Fatalf("bad source %d error = %v, want ErrInvalidSource", i, err)
		}
	}
	good := impl.SourceSpec{ID: "s1", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 120}, ActiveFrom: 1}
	mustSource(t, r, good)
	if err := r.AddSource(good); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
}

func TestSourceBudget(t *testing.T) {
	r := newRemapper(impl.RemapConfig{MaxSources: 2})
	mustLayout(t, r, "mono", []string{"M"})
	mustLayout(t, r, "stereo", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "mono-to-stereo", From: "mono", To: "stereo", Cells: []impl.DownmixCell{{From: "M", To: "L", Weight: 1000}}})
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 1}, ActiveFrom: 1})
	mustSource(t, r, impl.SourceSpec{ID: "s2", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 1}, ActiveFrom: 1})
	third := impl.SourceSpec{ID: "s3", Layout: "mono", Rule: "mono-to-stereo", Levels: map[string]int64{"M": 1}, ActiveFrom: 1}
	if err := r.AddSource(third); !errors.Is(err, impl.ErrSourceLimit) {
		t.Fatalf("third source error = %v, want ErrSourceLimit", err)
	}
	if got := r.Stats().Sources; got != 2 {
		t.Fatalf("source count = %d, want 2", got)
	}
}

func TestPlanRequiresTarget(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "stereo", []string{"L", "R"})
	if _, err := r.PlanFrame(1); !errors.Is(err, impl.ErrNoTarget) {
		t.Fatalf("PlanFrame without target error = %v, want ErrNoTarget", err)
	}
	if _, err := r.PlanFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("PlanFrame(0) error = %v, want ErrFrameOrder", err)
	}
	if _, err := r.TargetAt(1); !errors.Is(err, impl.ErrNoTarget) {
		t.Fatalf("TargetAt without target error = %v, want ErrNoTarget", err)
	}
	if err := r.SetTargetLayout("missing", 1); !errors.Is(err, impl.ErrUnknownLayout) {
		t.Fatalf("unknown target error = %v, want ErrUnknownLayout", err)
	}
	if err := r.SetTargetLayout("stereo", 0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame zero target error = %v, want ErrFrameOrder", err)
	}
	mustTarget(t, r, "stereo", 5)
	if _, err := r.PlanFrame(4); !errors.Is(err, impl.ErrNoTarget) {
		t.Fatalf("PlanFrame before first target error = %v, want ErrNoTarget", err)
	}
	plan := mustPlan(t, r, 5)
	if plan.Target != "stereo" || plan.Frame != 5 {
		t.Fatalf("plan = %+v, want stereo frame 5", plan)
	}
	if len(plan.Channels) != 2 {
		t.Fatalf("plan channels = %v, want L and R", plan.Channels)
	}
}

func TestTargetScheduleOrder(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "stereo", []string{"L", "R"})
	mustLayout(t, r, "surround", []string{"FL", "FR"})
	mustTarget(t, r, "stereo", 3)
	if got, err := r.TargetAt(3); err != nil || got != "stereo" {
		t.Fatalf("TargetAt(3) = %q/%v, want stereo/nil", got, err)
	}
	if err := r.SetTargetLayout("stereo", 3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("same frame schedule error = %v, want ErrFrameOrder", err)
	}
	if err := r.SetTargetLayout("surround", 2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("past frame schedule error = %v, want ErrFrameOrder", err)
	}
	mustTarget(t, r, "surround", 4)
	if got, err := r.TargetAt(4); err != nil || got != "surround" {
		t.Fatalf("TargetAt(4) = %q/%v, want surround/nil", got, err)
	}
}

func TestPlanBasicRoutingAndOrder(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "bed", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "identity", From: "bed", To: "bed", Cells: []impl.DownmixCell{
		{From: "L", To: "L", Weight: 1000},
		{From: "R", To: "R", Weight: 1000},
	}})
	mustTarget(t, r, "bed", 1)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "bed", Rule: "identity", Levels: map[string]int64{"L": 600, "R": 400}, ActiveFrom: 1})

	plan := mustPlan(t, r, 3)
	if plan.Target != "bed" || plan.Channels["L"] != 600 || plan.Channels["R"] != 400 {
		t.Fatalf("plan = %+v, want bed L=600 R=400", plan)
	}
	if len(plan.Sources) != 1 || plan.Sources[0] != "s1" {
		t.Fatalf("plan sources = %v, want [s1]", plan.Sources)
	}
	active, err := r.ActiveSources(3)
	if err != nil || len(active) != 1 || active[0] != "s1" {
		t.Fatalf("ActiveSources(3) = %v/%v, want [s1]/nil", active, err)
	}
	if r.Stats().Plans == 0 {
		t.Fatal("plan counter stayed zero")
	}
}

func TestPlanAppliesIntegerWeights(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "duo", []string{"A", "B"})
	mustRule(t, r, impl.DownmixRule{ID: "split", From: "duo", To: "duo", Cells: []impl.DownmixCell{
		{From: "A", To: "A", Weight: 500},
		{From: "A", To: "B", Weight: 250},
		{From: "B", To: "B", Weight: 1000},
	}})
	mustTarget(t, r, "duo", 1)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "duo", Rule: "split", Levels: map[string]int64{"A": 1001, "B": 3}, ActiveFrom: 1})

	plan := mustPlan(t, r, 1)
	if plan.Channels["A"] != 500 {
		t.Fatalf("channel A = %d, want 500 after floor(1001*500/1000)", plan.Channels["A"])
	}
	if plan.Channels["B"] != 253 {
		t.Fatalf("channel B = %d, want 253 after floor(1001*250/1000)+3", plan.Channels["B"])
	}
	if got, err := r.PeakFor(1, "A"); err != nil || got != 500 {
		t.Fatalf("PeakFor(A) = %d/%v, want 500/nil", got, err)
	}
	if _, err := r.PeakFor(1, "C"); !errors.Is(err, impl.ErrUnknownChannel) {
		t.Fatalf("PeakFor(C) error = %v, want ErrUnknownChannel", err)
	}
}

func TestPlanSumsMultipleSources(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "ch", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "full", From: "ch", To: "ch", Cells: []impl.DownmixCell{
		{From: "L", To: "L", Weight: 1000},
		{From: "R", To: "R", Weight: 1000},
	}})
	mustRule(t, r, impl.DownmixRule{ID: "half", From: "ch", To: "ch", Cells: []impl.DownmixCell{
		{From: "L", To: "L", Weight: 500},
		{From: "R", To: "R", Weight: 1000},
	}})
	mustTarget(t, r, "ch", 1)
	mustSource(t, r, impl.SourceSpec{ID: "zeta", Layout: "ch", Rule: "half", Levels: map[string]int64{"L": 10}, ActiveFrom: 1})
	mustSource(t, r, impl.SourceSpec{ID: "alpha", Layout: "ch", Rule: "full", Levels: map[string]int64{"L": 20, "R": 5}, ActiveFrom: 1})

	plan := mustPlan(t, r, 2)
	if len(plan.Sources) != 2 || plan.Sources[0] != "alpha" || plan.Sources[1] != "zeta" {
		t.Fatalf("plan sources = %v, want [alpha zeta]", plan.Sources)
	}
	if plan.Channels["L"] != 25 {
		t.Fatalf("channel L = %d, want 20+5", plan.Channels["L"])
	}
	if plan.Channels["R"] != 5 {
		t.Fatalf("channel R = %d, want 5", plan.Channels["R"])
	}
}

func TestPeakBudgetBoundary(t *testing.T) {
	r := newRemapper(impl.RemapConfig{PeakLimit: 1000})
	mustLayout(t, r, "ch", []string{"L"})
	mustRule(t, r, impl.DownmixRule{ID: "identity", From: "ch", To: "ch", Cells: []impl.DownmixCell{{From: "L", To: "L", Weight: 1000}}})
	mustTarget(t, r, "ch", 1)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "ch", Rule: "identity", Levels: map[string]int64{"L": 1000}, ActiveFrom: 1})
	if plan := mustPlan(t, r, 2); plan.Channels["L"] != 1000 {
		t.Fatalf("channel L = %d, want 1000 at the boundary", plan.Channels["L"])
	}
	mustSource(t, r, impl.SourceSpec{ID: "s2", Layout: "ch", Rule: "identity", Levels: map[string]int64{"L": 1}, ActiveFrom: 1})
	if _, err := r.PlanFrame(2); !errors.Is(err, impl.ErrPeakExceeded) {
		t.Fatalf("over budget plan error = %v, want ErrPeakExceeded", err)
	}
	if _, err := r.PeakFor(2, "L"); !errors.Is(err, impl.ErrPeakExceeded) {
		t.Fatalf("over budget peak error = %v, want ErrPeakExceeded", err)
	}
	if err := r.RemoveSource("s2", 5); err != nil {
		t.Fatalf("RemoveSource(s2) failed: %v", err)
	}
	if plan := mustPlan(t, r, 5); plan.Channels["L"] != 1000 {
		t.Fatalf("channel L after removal = %d, want 1000", plan.Channels["L"])
	}
}

func TestTargetSwitchFiltersSources(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "surround", []string{"C"})
	mustLayout(t, r, "stereo", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "sur-to-ste", From: "surround", To: "stereo", Cells: []impl.DownmixCell{{From: "C", To: "L", Weight: 1000}}})
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "surround", Rule: "sur-to-ste", Levels: map[string]int64{"C": 300}, ActiveFrom: 1})
	mustTarget(t, r, "stereo", 1)

	plan := mustPlan(t, r, 2)
	if len(plan.Sources) != 1 || plan.Channels["L"] != 300 {
		t.Fatalf("plan at frame 2 = %+v, want s1 routed to L", plan)
	}
	mustTarget(t, r, "surround", 5)
	plan = mustPlan(t, r, 5)
	if plan.Target != "surround" {
		t.Fatalf("plan target = %q, want surround", plan.Target)
	}
	if len(plan.Sources) != 0 {
		t.Fatalf("plan sources = %v, want none for a mismatched rule target", plan.Sources)
	}
	if plan.Channels["C"] != 0 {
		t.Fatalf("channel C = %d, want 0", plan.Channels["C"])
	}
	active, err := r.ActiveSources(5)
	if err != nil || len(active) != 1 || active[0] != "s1" {
		t.Fatalf("ActiveSources(5) = %v/%v, want [s1]/nil", active, err)
	}
}

func TestRemoveSourceFromFrame(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "ch", []string{"L"})
	mustRule(t, r, impl.DownmixRule{ID: "identity", From: "ch", To: "ch", Cells: []impl.DownmixCell{{From: "L", To: "L", Weight: 1000}}})
	mustTarget(t, r, "ch", 1)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "ch", Rule: "identity", Levels: map[string]int64{"L": 7}, ActiveFrom: 1})
	if plan := mustPlan(t, r, 2); len(plan.Sources) != 1 {
		t.Fatalf("plan before removal = %v, want s1", plan.Sources)
	}
	if err := r.RemoveSource("s1", 5); err != nil {
		t.Fatalf("RemoveSource failed: %v", err)
	}
	plan := mustPlan(t, r, 5)
	if len(plan.Sources) != 0 || plan.Channels["L"] != 0 {
		t.Fatalf("plan at removal frame = %+v, want empty", plan)
	}
	if err := r.RemoveSource("s1", 6); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("second removal error = %v, want ErrUnknownSource", err)
	}
	if err := r.RemoveSource("missing", 6); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("unknown source removal error = %v, want ErrUnknownSource", err)
	}
	mustSource(t, r, impl.SourceSpec{ID: "s2", Layout: "ch", Rule: "identity", Levels: map[string]int64{"L": 1}, ActiveFrom: 7})
	if err := r.RemoveSource("s2", 7); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("removal at activation frame error = %v, want ErrFrameOrder", err)
	}
}

func TestLookupErrorsAndStats(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	if _, ok := r.Layout("none"); ok {
		t.Fatal("Layout(none) reported true")
	}
	if _, ok := r.Downmix("none"); ok {
		t.Fatal("Downmix(none) reported true")
	}
	mustLayout(t, r, "ch", []string{"L"})
	mustRule(t, r, impl.DownmixRule{ID: "identity", From: "ch", To: "ch", Cells: []impl.DownmixCell{{From: "L", To: "L", Weight: 1000}}})
	mustTarget(t, r, "ch", 1)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "ch", Rule: "identity", Levels: map[string]int64{"L": 1}, ActiveFrom: 1})
	stats := r.Stats()
	if stats.Layouts != 1 || stats.Rules != 1 || stats.Sources != 1 {
		t.Fatalf("stats = %+v, want 1/1/1", stats)
	}
	if _, err := r.PeakFor(1, "XX"); !errors.Is(err, impl.ErrUnknownChannel) {
		t.Fatalf("PeakFor(XX) error = %v, want ErrUnknownChannel", err)
	}
	if _, err := r.ActiveSources(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("ActiveSources(0) error = %v, want ErrFrameOrder", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "bed", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "identity", From: "bed", To: "bed", Cells: []impl.DownmixCell{
		{From: "L", To: "L", Weight: 1000},
		{From: "R", To: "R", Weight: 1000},
	}})
	mustTarget(t, r, "bed", 5)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "bed", Rule: "identity", Levels: map[string]int64{"L": 11, "R": 22}, ActiveFrom: 1})
	want := mustPlan(t, r, 10)

	snap, err := r.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	mustSource(t, r, impl.SourceSpec{ID: "s2", Layout: "bed", Rule: "identity", Levels: map[string]int64{"L": 99}, ActiveFrom: 20})
	if err := r.SetTargetLayout("bed", 12); err != nil {
		t.Fatalf("SetTargetLayout after snapshot failed: %v", err)
	}
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got := mustPlan(t, r, 10)
	if got.Target != want.Target || got.Channels["L"] != want.Channels["L"] || got.Channels["R"] != want.Channels["R"] {
		t.Fatalf("plan after restore = %+v, want %+v", got, want)
	}
	if len(got.Sources) != 1 || got.Sources[0] != "s1" {
		t.Fatalf("sources after restore = %v, want [s1]", got.Sources)
	}
	if stats := r.Stats(); stats.Layouts != 1 || stats.Rules != 1 || stats.Sources != 1 {
		t.Fatalf("stats after restore = %+v, want 1/1/1", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newRemapper(impl.RemapConfig{})
	mustLayout(t, r, "bed", []string{"L", "R"})
	mustRule(t, r, impl.DownmixRule{ID: "identity", From: "bed", To: "bed", Cells: []impl.DownmixCell{{From: "L", To: "L", Weight: 1000}}})
	mustTarget(t, r, "bed", 1)
	mustSource(t, r, impl.SourceSpec{ID: "s1", Layout: "bed", Rule: "identity", Levels: map[string]int64{"L": 5}, ActiveFrom: 1})
	want := mustPlan(t, r, 3)

	if err := r.Restore([]byte("{not json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	invalid := []byte(`{"layouts":[{"name":"dup","channels":["A","A"]}]}`)
	if err := r.Restore(invalid); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("invalid state restore error = %v, want ErrBadSnapshot", err)
	}
	got := mustPlan(t, r, 3)
	if got.Channels["L"] != want.Channels["L"] || len(got.Sources) != 1 {
		t.Fatalf("state changed after failed restore: %+v vs %+v", got, want)
	}
}
