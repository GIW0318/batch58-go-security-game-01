package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-sys-01"
)

var bpfNow = time.Date(2026, 9, 1, 10, 30, 0, 0, time.UTC)

func newProgramWarden() *impl.BpfProgramWarden {
	w := impl.NewBpfProgramWarden(impl.BpfConfig{
		MaxPrograms:              6,
		MaxAttachmentsPerProgram: 3,
		MaxAttachmentsPerTarget:  3,
	})
	w.SetNow(bpfNow)
	return w
}

func mustRegisterProgram(t *testing.T, w *impl.BpfProgramWarden, id, programType string) impl.BpfProgram {
	t.Helper()
	program, err := w.RegisterProgram(impl.BpfProgramRequest{
		ProgramID:    id,
		ProgramType:  programType,
		License:      "GPL",
		BytecodeHash: "sha256:" + id,
	})
	if err != nil {
		t.Fatalf("RegisterProgram(%q) failed: %v", id, err)
	}
	return program
}

func mustAttachProgram(t *testing.T, w *impl.BpfProgramWarden, id, target, hook string) impl.BpfAttachment {
	t.Helper()
	attachment, err := w.Attach(impl.BpfAttachRequest{ProgramID: id, TargetID: target, Hook: hook})
	if err != nil {
		t.Fatalf("Attach(%q,%q,%q) failed: %v", id, target, hook, err)
	}
	return attachment
}

func TestRegisterProgramAdmitsValid(t *testing.T) {
	w := newProgramWarden()
	program := mustRegisterProgram(t, w, "prog-1", "tracepoint")
	if program.State != impl.ProgramLoaded || program.ProgramType != "tracepoint" {
		t.Fatalf("program = %+v, want loaded tracepoint", program)
	}
	if program.License != "GPL" || program.BytecodeHash != "sha256:prog-1" {
		t.Fatalf("program identity = %+v, want license and hash preserved", program)
	}
	if !program.LoadedAt.Equal(bpfNow) {
		t.Fatalf("loaded at = %v, want %v", program.LoadedAt, bpfNow)
	}
	if got := w.ProgramCount(); got != 1 {
		t.Fatalf("program count = %d, want 1", got)
	}
	info, ok := w.LookupProgram("prog-1")
	if !ok || info.State != impl.ProgramLoaded {
		t.Fatalf("lookup = %+v/%v, want loaded program", info, ok)
	}
}

func TestRegisterProgramValidation(t *testing.T) {
	w := newProgramWarden()
	valid := impl.BpfProgramRequest{
		ProgramID: "prog-1", ProgramType: "xdp", License: "GPL", BytecodeHash: "sha256:a",
	}
	blankID := valid
	blankID.ProgramID = " "
	if _, err := w.RegisterProgram(blankID); !errors.Is(err, impl.ErrInvalidProgram) {
		t.Fatalf("blank id error = %v, want ErrInvalidProgram", err)
	}
	blankHash := valid
	blankHash.BytecodeHash = ""
	if _, err := w.RegisterProgram(blankHash); !errors.Is(err, impl.ErrInvalidProgram) {
		t.Fatalf("blank hash error = %v, want ErrInvalidProgram", err)
	}
	badType := valid
	badType.ProgramType = "kprobe"
	if _, err := w.RegisterProgram(badType); !errors.Is(err, impl.ErrUnsupportedType) {
		t.Fatalf("bad type error = %v, want ErrUnsupportedType", err)
	}
	badLicense := valid
	badLicense.License = "proprietary"
	if _, err := w.RegisterProgram(badLicense); !errors.Is(err, impl.ErrLicenseRejected) {
		t.Fatalf("bad license error = %v, want ErrLicenseRejected", err)
	}
	if got := w.ProgramCount(); got != 0 {
		t.Fatalf("program count after rejects = %d, want 0", got)
	}
}

func TestRegisterProgramDuplicateAndTombstone(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-1", "xdp")
	if _, err := w.RegisterProgram(impl.BpfProgramRequest{
		ProgramID: "prog-1", ProgramType: "xdp", License: "GPL", BytecodeHash: "sha256:other",
	}); !errors.Is(err, impl.ErrProgramExists) {
		t.Fatalf("duplicate error = %v, want ErrProgramExists", err)
	}
	if _, err := w.RevokeProgram("prog-1"); err != nil {
		t.Fatalf("RevokeProgram failed: %v", err)
	}
	info, ok := w.LookupProgram("prog-1")
	if !ok || info.State != impl.ProgramRevoked {
		t.Fatalf("tombstone = %+v/%v, want revoked", info, ok)
	}
	if _, err := w.RegisterProgram(impl.BpfProgramRequest{
		ProgramID: "prog-1", ProgramType: "xdp", License: "GPL", BytecodeHash: "sha256:new",
	}); !errors.Is(err, impl.ErrProgramRevoked) {
		t.Fatalf("tombstone re-register error = %v, want ErrProgramRevoked", err)
	}
}

func TestProgramBudgetReleasedByRevocation(t *testing.T) {
	w := impl.NewBpfProgramWarden(impl.BpfConfig{
		MaxPrograms:              1,
		MaxAttachmentsPerProgram: 2,
		MaxAttachmentsPerTarget:  2,
	})
	w.SetNow(bpfNow)
	mustRegisterProgram(t, w, "prog-1", "xdp")
	if _, err := w.RegisterProgram(impl.BpfProgramRequest{
		ProgramID: "prog-2", ProgramType: "xdp", License: "GPL", BytecodeHash: "sha256:prog-2",
	}); !errors.Is(err, impl.ErrProgramBudget) {
		t.Fatalf("over budget error = %v, want ErrProgramBudget", err)
	}
	if _, err := w.RevokeProgram("prog-1"); err != nil {
		t.Fatalf("RevokeProgram failed: %v", err)
	}
	mustRegisterProgram(t, w, "prog-2", "xdp")
	if got := w.ProgramCount(); got != 1 {
		t.Fatalf("active program count = %d, want 1", got)
	}
	if stats := w.Stats(); stats.RevokedPrograms != 1 || stats.ActivePrograms != 1 {
		t.Fatalf("stats = %+v, want one active and one tombstone", stats)
	}
}

func TestAttachCompatibleHook(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-1", "tracepoint")
	attachment := mustAttachProgram(t, w, "prog-1", "target-1", "tracepoint/syscalls/sys_enter_openat")
	if attachment.ProgramID != "prog-1" || attachment.TargetID != "target-1" {
		t.Fatalf("attachment = %+v, want program and target bound", attachment)
	}
	if attachment.Generation != 1 {
		t.Fatalf("generation = %d, want 1", attachment.Generation)
	}
	if !attachment.AttachedAt.Equal(bpfNow) {
		t.Fatalf("attached at = %v, want %v", attachment.AttachedAt, bpfNow)
	}
	info, ok := w.LookupProgram("prog-1")
	if !ok || info.State != impl.ProgramAttached {
		t.Fatalf("program state = %+v/%v, want attached", info, ok)
	}
	list := w.Attachments("target-1")
	if len(list) != 1 || list[0].Hook != attachment.Hook {
		t.Fatalf("attachments = %+v, want one on the hook", list)
	}
}

func TestAttachRejectsHookMismatch(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-xdp", "xdp")
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-xdp", TargetID: "target-1", Hook: "tracepoint/syscalls/sys_enter_openat",
	}); !errors.Is(err, impl.ErrHookMismatch) {
		t.Fatalf("xdp on tracepoint error = %v, want ErrHookMismatch", err)
	}
	mustRegisterProgram(t, w, "prog-cgroup", "cgroup_skb")
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-cgroup", TargetID: "target-1", Hook: "xdp",
	}); !errors.Is(err, impl.ErrHookMismatch) {
		t.Fatalf("cgroup on xdp error = %v, want ErrHookMismatch", err)
	}
	if got := len(w.Attachments("target-1")); got != 0 {
		t.Fatalf("attachments after mismatch = %d, want 0", got)
	}
}

func TestTargetBusyAllowsOtherHooks(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-xdp", "xdp")
	mustRegisterProgram(t, w, "prog-trace", "tracepoint")
	mustAttachProgram(t, w, "prog-xdp", "target-1", "xdp")
	mustAttachProgram(t, w, "prog-trace", "target-1", "tracepoint/syscalls/sys_enter_openat")
	mustRegisterProgram(t, w, "prog-xdp-2", "xdp")
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-xdp-2", TargetID: "target-1", Hook: "xdp",
	}); !errors.Is(err, impl.ErrTargetBusy) {
		t.Fatalf("busy hook error = %v, want ErrTargetBusy", err)
	}
	if got := len(w.Attachments("target-1")); got != 2 {
		t.Fatalf("target attachments = %d, want 2", got)
	}
}

func TestTargetAttachBudget(t *testing.T) {
	w := impl.NewBpfProgramWarden(impl.BpfConfig{
		MaxPrograms:              4,
		MaxAttachmentsPerProgram: 3,
		MaxAttachmentsPerTarget:  1,
	})
	w.SetNow(bpfNow)
	mustRegisterProgram(t, w, "prog-xdp", "xdp")
	mustRegisterProgram(t, w, "prog-trace", "tracepoint")
	mustAttachProgram(t, w, "prog-xdp", "target-1", "xdp")
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-trace", TargetID: "target-1", Hook: "tracepoint/syscalls/sys_enter_openat",
	}); !errors.Is(err, impl.ErrTargetAttachBudget) {
		t.Fatalf("target budget error = %v, want ErrTargetAttachBudget", err)
	}
	if got := len(w.Attachments("target-1")); got != 1 {
		t.Fatalf("target attachments = %d, want 1", got)
	}
}

func TestProgramAttachBudget(t *testing.T) {
	w := impl.NewBpfProgramWarden(impl.BpfConfig{
		MaxPrograms:              2,
		MaxAttachmentsPerProgram: 2,
		MaxAttachmentsPerTarget:  4,
	})
	w.SetNow(bpfNow)
	mustRegisterProgram(t, w, "prog-1", "xdp")
	mustAttachProgram(t, w, "prog-1", "target-1", "xdp")
	mustAttachProgram(t, w, "prog-1", "target-2", "xdp")
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-1", TargetID: "target-3", Hook: "xdp",
	}); !errors.Is(err, impl.ErrProgramAttachBudget) {
		t.Fatalf("program budget error = %v, want ErrProgramAttachBudget", err)
	}
	if got := len(w.Attachments("target-3")); got != 0 {
		t.Fatalf("target-3 attachments = %d, want 0", got)
	}
}

func TestDetachRestoresLoadedState(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-1", "xdp")
	mustAttachProgram(t, w, "prog-1", "target-1", "xdp")
	req := impl.BpfAttachRequest{ProgramID: "prog-1", TargetID: "target-1", Hook: "xdp"}
	if err := w.Detach(req); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	info, ok := w.LookupProgram("prog-1")
	if !ok || info.State != impl.ProgramLoaded {
		t.Fatalf("program after detach = %+v/%v, want loaded", info, ok)
	}
	if got := len(w.Attachments("target-1")); got != 0 {
		t.Fatalf("attachments after detach = %d, want 0", got)
	}
	if err := w.Detach(req); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("second detach error = %v, want ErrAttachmentNotFound", err)
	}
	if err := w.Detach(impl.BpfAttachRequest{
		ProgramID: "missing", TargetID: "target-1", Hook: "xdp",
	}); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("missing detach error = %v, want ErrAttachmentNotFound", err)
	}
}

func TestRevokeCascadesAttachments(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-1", "xdp")
	mustAttachProgram(t, w, "prog-1", "target-1", "xdp")
	mustAttachProgram(t, w, "prog-1", "target-2", "xdp")
	removed, err := w.RevokeProgram("prog-1")
	if err != nil {
		t.Fatalf("RevokeProgram failed: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed attachments = %d, want 2", removed)
	}
	info, ok := w.LookupProgram("prog-1")
	if !ok || info.State != impl.ProgramRevoked {
		t.Fatalf("program after revoke = %+v/%v, want revoked", info, ok)
	}
	if first, second := len(w.Attachments("target-1")), len(w.Attachments("target-2")); first != 0 || second != 0 {
		t.Fatalf("attachments after revoke = %d/%d, want 0/0", first, second)
	}
	if got := w.ProgramCount(); got != 0 {
		t.Fatalf("active program count = %d, want 0", got)
	}
	if stats := w.Stats(); stats.Detached != 2 || stats.RevokedPrograms != 1 {
		t.Fatalf("stats = %+v, want two detached and one tombstone", stats)
	}
}

func TestRevokedProgramCannotAttach(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-1", "xdp")
	if _, err := w.RevokeProgram("prog-1"); err != nil {
		t.Fatalf("RevokeProgram failed: %v", err)
	}
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-1", TargetID: "target-1", Hook: "xdp",
	}); !errors.Is(err, impl.ErrProgramRevoked) {
		t.Fatalf("attach revoked error = %v, want ErrProgramRevoked", err)
	}
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "missing", TargetID: "target-1", Hook: "xdp",
	}); !errors.Is(err, impl.ErrProgramNotFound) {
		t.Fatalf("attach missing error = %v, want ErrProgramNotFound", err)
	}
	if _, err := w.RevokeProgram("missing"); !errors.Is(err, impl.ErrProgramNotFound) {
		t.Fatalf("revoke missing error = %v, want ErrProgramNotFound", err)
	}
}

func TestConcurrentAttachSingleWinner(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-1", "xdp")
	mustRegisterProgram(t, w, "prog-2", "xdp")
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		id := "prog-1"
		if i%2 == 1 {
			id = "prog-2"
		}
		wg.Add(1)
		go func(programID string) {
			defer wg.Done()
			_, err := w.Attach(impl.BpfAttachRequest{ProgramID: programID, TargetID: "target-1", Hook: "xdp"})
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrTargetBusy):
		default:
			t.Fatalf("concurrent attach error = %v, want nil or ErrTargetBusy", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted attachments = %d, want exactly 1", accepted)
	}
	if got := len(w.Attachments("target-1")); got != 1 {
		t.Fatalf("target attachments = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesProgramsAndTombstones(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-active", "xdp")
	mustRegisterProgram(t, w, "prog-retired", "xdp")
	mustAttachProgram(t, w, "prog-active", "target-1", "xdp")
	if _, err := w.RevokeProgram("prog-retired"); err != nil {
		t.Fatalf("RevokeProgram failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProgramWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	active, ok := restored.LookupProgram("prog-active")
	if !ok || active.State != impl.ProgramAttached {
		t.Fatalf("restored active = %+v/%v, want attached", active, ok)
	}
	if got := len(restored.Attachments("target-1")); got != 1 {
		t.Fatalf("restored attachments = %d, want 1", got)
	}
	retired, ok := restored.LookupProgram("prog-retired")
	if !ok || retired.State != impl.ProgramRevoked {
		t.Fatalf("restored tombstone = %+v/%v, want revoked", retired, ok)
	}
	if _, err := restored.RegisterProgram(impl.BpfProgramRequest{
		ProgramID: "prog-retired", ProgramType: "xdp", License: "GPL", BytecodeHash: "sha256:new",
	}); !errors.Is(err, impl.ErrProgramRevoked) {
		t.Fatalf("restored tombstone re-register error = %v, want ErrProgramRevoked", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if info, ok := restored.LookupProgram("prog-active"); !ok || info.State != impl.ProgramAttached {
		t.Fatalf("active after bad restore = %+v/%v, want attached", info, ok)
	}
}

func TestStatsAndAttachmentOrdering(t *testing.T) {
	w := newProgramWarden()
	mustRegisterProgram(t, w, "prog-xdp", "xdp")
	mustRegisterProgram(t, w, "prog-trace", "tracepoint")
	mustAttachProgram(t, w, "prog-xdp", "target-1", "xdp")
	mustAttachProgram(t, w, "prog-trace", "target-1", "tracepoint/syscalls/sys_enter_openat")
	list := w.Attachments("target-1")
	if len(list) != 2 {
		t.Fatalf("attachments = %+v, want two", list)
	}
	if list[0].Hook != "tracepoint/syscalls/sys_enter_openat" || list[1].Hook != "xdp" {
		t.Fatalf("attachment order = %q then %q, want tracepoint before xdp", list[0].Hook, list[1].Hook)
	}
	stats := w.Stats()
	if stats.ActivePrograms != 2 || stats.Attachments != 2 || stats.Registered != 2 || stats.Attached != 2 {
		t.Fatalf("stats = %+v, want two active programs and two attachments", stats)
	}
	mustRegisterProgram(t, w, "prog-xdp-2", "xdp")
	if _, err := w.Attach(impl.BpfAttachRequest{
		ProgramID: "prog-xdp-2", TargetID: "target-1", Hook: "xdp",
	}); !errors.Is(err, impl.ErrTargetBusy) {
		t.Fatalf("busy attach error = %v, want ErrTargetBusy", err)
	}
	if stats := w.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}
