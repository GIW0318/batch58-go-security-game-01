package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-sys-12"
)

func newBpfGuard() *impl.BpfProgramAdmission {
	return impl.NewBpfProgramAdmission(impl.BpfConfig{
		TypeBudgets: map[string]int{
			"xdp":    32,
			"kprobe": 64,
		},
		AllowedHelpers: map[string][]string{
			"xdp":    {"bpf_map_lookup_elem", "bpf_redirect"},
			"kprobe": {"bpf_map_lookup_elem"},
		},
		MaxAttachPerHook: 4,
		MaxPrograms:      8,
	})
}

func programRequest(name, programType string, instructions int) impl.ProgramRequest {
	return impl.ProgramRequest{
		Name:         name,
		Type:         programType,
		Instructions: instructions,
	}
}

func mustLoad(t *testing.T, g *impl.BpfProgramAdmission, req impl.ProgramRequest) impl.ProgramInfo {
	t.Helper()
	info, err := g.Load(req)
	if err != nil {
		t.Fatalf("Load(%+v) failed: %v", req, err)
	}
	return info
}

func mustAttach(t *testing.T, g *impl.BpfProgramAdmission, name, hook string) impl.AttachResult {
	t.Helper()
	res, err := g.Attach(name, hook)
	if err != nil {
		t.Fatalf("Attach(%q, %q) failed: %v", name, hook, err)
	}
	return res
}

func TestRegisterMapValidatesSpecification(t *testing.T) {
	g := newBpfGuard()
	if err := g.RegisterMap(impl.MapSpec{Name: "", MapType: "hash", KeySize: 4, ValueSize: 8}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("blank map name error = %v, want ErrInvalidMap", err)
	}
	if err := g.RegisterMap(impl.MapSpec{Name: "events", MapType: "ringbuf", KeySize: 0, ValueSize: 8}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("zero key size error = %v, want ErrInvalidMap", err)
	}
	spec := impl.MapSpec{Name: "events", MapType: "ringbuf", KeySize: 4, ValueSize: 16}
	if err := g.RegisterMap(spec); err != nil {
		t.Fatalf("RegisterMap failed: %v", err)
	}
	if err := g.RegisterMap(spec); !errors.Is(err, impl.ErrMapExists) {
		t.Fatalf("duplicate map error = %v, want ErrMapExists", err)
	}
	if got := g.Stats().Maps; got != 1 {
		t.Fatalf("Stats().Maps = %d, want 1", got)
	}
}

func TestLoadRejectsUnknownProgramType(t *testing.T) {
	g := newBpfGuard()
	if _, err := g.Load(programRequest("p1", "tracepoint", 8)); !errors.Is(err, impl.ErrUnknownProgramType) {
		t.Fatalf("unknown type error = %v, want ErrUnknownProgramType", err)
	}
	if _, ok := g.Program("p1"); ok {
		t.Fatal("Program(p1) found after unknown type load")
	}
}

func TestLoadEnforcesInstructionBudget(t *testing.T) {
	g := newBpfGuard()
	if _, err := g.Load(programRequest("p1", "xdp", 33)); !errors.Is(err, impl.ErrInstructionBudget) {
		t.Fatalf("over budget error = %v, want ErrInstructionBudget", err)
	}
	if _, err := g.Load(programRequest("p1", "xdp", 0)); !errors.Is(err, impl.ErrInstructionBudget) {
		t.Fatalf("empty program error = %v, want ErrInstructionBudget", err)
	}
	info := mustLoad(t, g, programRequest("p2", "xdp", 32))
	if info.Type != "xdp" || info.Instructions != 32 || info.Attached {
		t.Fatalf("loaded info = %+v, want xdp with 32 instructions and not attached", info)
	}
}

func TestLoadRejectsHelperOutsideAllowList(t *testing.T) {
	g := newBpfGuard()
	req := programRequest("p1", "xdp", 8)
	req.Helpers = []string{"bpf_trace_printk"}
	if _, err := g.Load(req); !errors.Is(err, impl.ErrHelperNotAllowed) {
		t.Fatalf("disallowed helper error = %v, want ErrHelperNotAllowed", err)
	}
	req.Helpers = []string{"bpf_map_lookup_elem"}
	if _, err := g.Load(req); err != nil {
		t.Fatalf("allowed helper Load failed: %v", err)
	}
}

func TestLoadRejectsMissingMapReference(t *testing.T) {
	g := newBpfGuard()
	req := programRequest("p1", "kprobe", 8)
	req.Maps = []string{"missing"}
	if _, err := g.Load(req); !errors.Is(err, impl.ErrMissingMap) {
		t.Fatalf("missing map error = %v, want ErrMissingMap", err)
	}
	if err := g.RegisterMap(impl.MapSpec{Name: "missing", MapType: "hash", KeySize: 4, ValueSize: 8}); err != nil {
		t.Fatalf("RegisterMap failed: %v", err)
	}
	if _, err := g.Load(req); err != nil {
		t.Fatalf("Load with registered map failed: %v", err)
	}
}

func TestLoadEnforcesDuplicateAndProgramLimit(t *testing.T) {
	g := impl.NewBpfProgramAdmission(impl.BpfConfig{
		TypeBudgets:      map[string]int{"xdp": 32, "kprobe": 64},
		AllowedHelpers:   map[string][]string{"xdp": {"bpf_map_lookup_elem"}},
		MaxAttachPerHook: 4,
		MaxPrograms:      1,
	})
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	if _, err := g.Load(programRequest("p2", "xdp", 8)); !errors.Is(err, impl.ErrProgramLimit) {
		t.Fatalf("second program error = %v, want ErrProgramLimit", err)
	}
	if _, err := g.Load(programRequest("p1", "xdp", 8)); !errors.Is(err, impl.ErrProgramExists) {
		t.Fatalf("duplicate program error = %v, want ErrProgramExists", err)
	}
}

func TestAttachRejectsUnknownProgramAndBlankHook(t *testing.T) {
	g := newBpfGuard()
	if _, err := g.Attach("missing", "eth0"); !errors.Is(err, impl.ErrProgramNotFound) {
		t.Fatalf("unknown attach error = %v, want ErrProgramNotFound", err)
	}
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	if _, err := g.Attach("p1", " "); !errors.Is(err, impl.ErrInvalidAttach) {
		t.Fatalf("blank hook error = %v, want ErrInvalidAttach", err)
	}
}

func TestAttachKeepsOrderAndIsIdempotent(t *testing.T) {
	g := newBpfGuard()
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustLoad(t, g, programRequest("p2", "xdp", 8))
	first := mustAttach(t, g, "p1", "eth0")
	second := mustAttach(t, g, "p2", "eth0")
	if first.Order != 1 || second.Order != 2 {
		t.Fatalf("attach orders = %d/%d, want 1/2", first.Order, second.Order)
	}
	if got := g.HookPrograms("eth0"); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Fatalf("HookPrograms(eth0) = %v, want [p1 p2]", got)
	}
	repeat := mustAttach(t, g, "p2", "eth0")
	if repeat.Order != 2 || repeat.Replaced != "" {
		t.Fatalf("idempotent attach = %+v, want order 2 and no replacement", repeat)
	}
	if got := g.HookPrograms("eth0"); len(got) != 2 {
		t.Fatalf("HookPrograms(eth0) after repeat = %v, want two entries", got)
	}
}

func TestAttachRejectsSecondHookForSameProgram(t *testing.T) {
	g := newBpfGuard()
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustAttach(t, g, "p1", "eth0")
	if _, err := g.Attach("p1", "eth1"); !errors.Is(err, impl.ErrAlreadyAttached) {
		t.Fatalf("second hook error = %v, want ErrAlreadyAttached", err)
	}
	if got := g.HookPrograms("eth1"); len(got) != 0 {
		t.Fatalf("HookPrograms(eth1) = %v, want empty", got)
	}
}

func TestAttachEnforcesHookLimit(t *testing.T) {
	g := impl.NewBpfProgramAdmission(impl.BpfConfig{
		TypeBudgets:      map[string]int{"xdp": 32},
		AllowedHelpers:   map[string][]string{"xdp": {"bpf_map_lookup_elem"}},
		MaxAttachPerHook: 2,
		MaxPrograms:      4,
	})
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustLoad(t, g, programRequest("p2", "xdp", 8))
	mustLoad(t, g, programRequest("p3", "xdp", 8))
	mustAttach(t, g, "p1", "eth0")
	mustAttach(t, g, "p2", "eth0")
	if _, err := g.Attach("p3", "eth0"); !errors.Is(err, impl.ErrHookLimit) {
		t.Fatalf("third attach error = %v, want ErrHookLimit", err)
	}
	if got := g.HookPrograms("eth0"); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Fatalf("HookPrograms(eth0) = %v, want [p1 p2]", got)
	}
}

func TestReplaceSwapsSingleProgramInPlace(t *testing.T) {
	g := newBpfGuard()
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustLoad(t, g, programRequest("p2", "xdp", 8))
	first := mustAttach(t, g, "p1", "eth0")
	res, err := g.Replace("eth0", "p2")
	if err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	if res.Replaced != "p1" || res.Program != "p2" || res.Order != first.Order {
		t.Fatalf("Replace result = %+v, want replaced p1 by p2 at order %d", res, first.Order)
	}
	if got := g.HookPrograms("eth0"); !reflect.DeepEqual(got, []string{"p2"}) {
		t.Fatalf("HookPrograms(eth0) = %v, want [p2]", got)
	}
	old, ok := g.Program("p1")
	if !ok || old.Attached || old.AttachedHook != "" {
		t.Fatalf("Program(p1) = %+v, %v; want detached", old, ok)
	}
	replacement, ok := g.Program("p2")
	if !ok || !replacement.Attached || replacement.AttachedHook != "eth0" {
		t.Fatalf("Program(p2) = %+v, %v; want attached to eth0", replacement, ok)
	}
}

func TestReplaceFailureLeavesOldProgramAttached(t *testing.T) {
	g := newBpfGuard()
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustAttach(t, g, "p1", "eth0")
	if _, err := g.Replace("eth0", "missing"); !errors.Is(err, impl.ErrProgramNotFound) {
		t.Fatalf("replace missing error = %v, want ErrProgramNotFound", err)
	}
	if got := g.HookPrograms("eth0"); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("HookPrograms(eth0) = %v, want [p1]", got)
	}
	info, ok := g.Program("p1")
	if !ok || !info.Attached || info.AttachedHook != "eth0" {
		t.Fatalf("Program(p1) = %+v, %v; want still attached", info, ok)
	}
}

func TestDetachAndUnloadRules(t *testing.T) {
	g := newBpfGuard()
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustAttach(t, g, "p1", "eth0")
	if err := g.Detach("p1"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if got := g.HookPrograms("eth0"); len(got) != 0 {
		t.Fatalf("HookPrograms(eth0) = %v, want empty", got)
	}
	if err := g.Detach("p1"); !errors.Is(err, impl.ErrNotAttached) {
		t.Fatalf("second Detach error = %v, want ErrNotAttached", err)
	}
	if err := g.Unload("p1"); err != nil {
		t.Fatalf("Unload failed: %v", err)
	}
	if _, ok := g.Program("p1"); ok {
		t.Fatal("Program(p1) found after unload")
	}
	if err := g.Unload("p1"); !errors.Is(err, impl.ErrProgramNotFound) {
		t.Fatalf("second Unload error = %v, want ErrProgramNotFound", err)
	}
	mustLoad(t, g, programRequest("p2", "xdp", 8))
	mustAttach(t, g, "p2", "eth0")
	if err := g.Unload("p2"); !errors.Is(err, impl.ErrAttached) {
		t.Fatalf("attached Unload error = %v, want ErrAttached", err)
	}
}

func TestConcurrentAttachKeepsSingleHook(t *testing.T) {
	g := newBpfGuard()
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	const workers = 20
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := g.Attach("p1", "hook-"+string(rune('a'+idx)))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	rejected := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrAlreadyAttached):
			rejected++
		default:
			t.Fatalf("concurrent Attach error = %v, want nil or ErrAlreadyAttached", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted = %d, rejected = %d; want 1 and %d", accepted, rejected, workers-1)
	}
	if got := g.Stats().Attached; got != 1 {
		t.Fatalf("Stats().Attached = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesAdmissionState(t *testing.T) {
	g := newBpfGuard()
	if err := g.RegisterMap(impl.MapSpec{Name: "events", MapType: "ringbuf", KeySize: 4, ValueSize: 16}); err != nil {
		t.Fatalf("RegisterMap failed: %v", err)
	}
	mustLoad(t, g, programRequest("p1", "xdp", 8))
	mustLoad(t, g, programRequest("p2", "xdp", 8))
	mustAttach(t, g, "p1", "eth0")
	mustAttach(t, g, "p2", "eth0")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBpfGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Loaded != 2 || stats.Attached != 2 || stats.Maps != 1 {
		t.Fatalf("restored Stats() = %+v, want 2 loaded, 2 attached, 1 map", stats)
	}
	if got := restored.HookPrograms("eth0"); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Fatalf("restored HookPrograms(eth0) = %v, want [p1 p2]", got)
	}
	if err := restored.Restore([]byte("not-an-admission")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Stats().Loaded; got != 2 {
		t.Fatalf("Stats().Loaded after bad restore = %d, want 2", got)
	}
}
