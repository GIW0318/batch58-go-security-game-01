package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-safety-sys-09"
)

func newEvaluator() *impl.PamPolicyEvaluator {
	return impl.NewPamPolicyEvaluator(impl.PamConfig{
		MaxIncludeDepth: 2,
		MaxStackLines:   8,
	})
}

func pamLine(kind, control, module string) impl.StackLine {
	return impl.StackLine{Type: kind, Control: control, Module: module}
}

func outcomes(pairs ...string) []impl.ModuleResult {
	result := make([]impl.ModuleResult, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		result = append(result, impl.ModuleResult{Module: pairs[i], Outcome: pairs[i+1]})
	}
	return result
}

func mustLoadService(t *testing.T, e *impl.PamPolicyEvaluator, service string, lines ...impl.StackLine) {
	t.Helper()
	if err := e.LoadService(service, lines); err != nil {
		t.Fatalf("LoadService(%q) failed: %v", service, err)
	}
}

func mustLoadSubstack(t *testing.T, e *impl.PamPolicyEvaluator, name string, lines ...impl.StackLine) {
	t.Helper()
	if err := e.LoadSubstack(name, lines); err != nil {
		t.Fatalf("LoadSubstack(%q) failed: %v", name, err)
	}
}

func TestLoadServiceRejectsInvalidLines(t *testing.T) {
	e := newEvaluator()
	if err := e.LoadService("svc", []impl.StackLine{pamLine("misc", "required", "pam_a")}); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("bad type error = %v, want ErrInvalidStack", err)
	}
	if err := e.LoadService("svc", []impl.StackLine{pamLine("auth", "mandatory", "pam_a")}); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("bad control error = %v, want ErrInvalidStack", err)
	}
	if err := e.LoadService("svc", []impl.StackLine{pamLine("auth", "required", " ")}); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("blank module error = %v, want ErrInvalidStack", err)
	}
	tooMany := make([]impl.StackLine, 0, 9)
	for i := 0; i < 9; i++ {
		tooMany = append(tooMany, pamLine("auth", "required", "pam_a"))
	}
	if err := e.LoadService("svc", tooMany); !errors.Is(err, impl.ErrStackTooLarge) {
		t.Fatalf("oversized stack error = %v, want ErrStackTooLarge", err)
	}
	if got := e.Services(); got != 0 {
		t.Fatalf("services after rejected loads = %d, want 0", got)
	}
}

func TestLoadReplaceAndRemoveService(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_a"))
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_b"))
	if got := e.Services(); got != 1 {
		t.Fatalf("services after replace = %d, want 1", got)
	}
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_b", "success"))
	if err != nil {
		t.Fatalf("Evaluate after replace failed: %v", err)
	}
	if !verdict.Allowed || verdict.DecidedBy != "pam_b" {
		t.Fatalf("verdict after replace = %+v, want allowed by pam_b", verdict)
	}
	if err := e.RemoveService("svc"); err != nil {
		t.Fatalf("RemoveService failed: %v", err)
	}
	if got := e.Services(); got != 0 {
		t.Fatalf("services after remove = %d, want 0", got)
	}
	if err := e.RemoveService("svc"); !errors.Is(err, impl.ErrServiceNotFound) {
		t.Fatalf("second RemoveService error = %v, want ErrServiceNotFound", err)
	}
}

func TestEvaluateRejectsUnknownServiceAndType(t *testing.T) {
	e := newEvaluator()
	if _, err := e.Evaluate("missing", "auth", nil); !errors.Is(err, impl.ErrServiceNotFound) {
		t.Fatalf("unknown service error = %v, want ErrServiceNotFound", err)
	}
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_a"))
	if _, err := e.Evaluate("svc", "misc", nil); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("unknown stack type error = %v, want ErrInvalidStack", err)
	}
}

func TestEvaluateRejectsBadResults(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_a"), pamLine("auth", "required", "pam_b"))
	duplicate := []impl.ModuleResult{
		{Module: "pam_a", Outcome: "success"},
		{Module: "pam_a", Outcome: "failure"},
	}
	if _, err := e.Evaluate("svc", "auth", duplicate); !errors.Is(err, impl.ErrBadResult) {
		t.Fatalf("duplicate result error = %v, want ErrBadResult", err)
	}
	if _, err := e.Evaluate("svc", "auth", outcomes("pam_a", "maybe")); !errors.Is(err, impl.ErrBadResult) {
		t.Fatalf("unknown outcome error = %v, want ErrBadResult", err)
	}
	if _, err := e.Evaluate("svc", "auth", outcomes(" ", "success")); !errors.Is(err, impl.ErrBadResult) {
		t.Fatalf("blank result module error = %v, want ErrBadResult", err)
	}
}

func TestRequiredFailureDenies(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_a"))
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_a", "failure"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Allowed || verdict.DecidedBy != "pam_a" || verdict.Reason != "required-failed" {
		t.Fatalf("verdict = %+v, want denied by pam_a with required-failed", verdict)
	}
}

func TestRequisiteFailureShortCircuits(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc",
		pamLine("auth", "requisite", "pam_first"),
		pamLine("auth", "sufficient", "pam_second"),
	)
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_first", "failure", "pam_second", "success"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Allowed || verdict.DecidedBy != "pam_first" || verdict.Reason != "requisite-failed" {
		t.Fatalf("verdict = %+v, want denied by pam_first with requisite-failed", verdict)
	}
	if verdict.Steps != 1 {
		t.Fatalf("steps = %d, want 1 (short circuit)", verdict.Steps)
	}
}

func TestSufficientSuccessAllowsImmediately(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc",
		pamLine("auth", "sufficient", "pam_first"),
		pamLine("auth", "required", "pam_never"),
	)
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_first", "success"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !verdict.Allowed || verdict.DecidedBy != "pam_first" || verdict.Reason != "sufficient-success" {
		t.Fatalf("verdict = %+v, want allowed by pam_first", verdict)
	}
	if verdict.Steps != 1 {
		t.Fatalf("steps = %d, want 1 (short circuit)", verdict.Steps)
	}
}

func TestSufficientIgnoredAfterRequiredFailure(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc",
		pamLine("auth", "required", "pam_req"),
		pamLine("auth", "sufficient", "pam_suff"),
	)
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_req", "failure", "pam_suff", "success"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Allowed || verdict.DecidedBy != "pam_req" || verdict.Reason != "required-failed" {
		t.Fatalf("verdict = %+v, want denied by the earlier required failure", verdict)
	}
}

func TestOptionalFailureIsIgnored(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc",
		pamLine("auth", "optional", "pam_opt"),
		pamLine("auth", "required", "pam_req"),
	)
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_opt", "failure", "pam_req", "success"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !verdict.Allowed || verdict.DecidedBy != "pam_req" {
		t.Fatalf("verdict = %+v, want allowed by pam_req", verdict)
	}
	missing, err := e.Evaluate("svc", "auth", outcomes("pam_req", "success"))
	if err != nil {
		t.Fatalf("Evaluate with missing optional failed: %v", err)
	}
	if !missing.Allowed {
		t.Fatalf("verdict with missing optional = %+v, want allowed", missing)
	}
}

func TestIncludeDonePropagatesToParent(t *testing.T) {
	e := newEvaluator()
	mustLoadSubstack(t, e, "inner", pamLine("auth", "sufficient", "pam_inner"))
	mustLoadService(t, e, "svc",
		pamLine("auth", "include", "inner"),
		pamLine("auth", "requisite", "pam_late"),
	)
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_inner", "success", "pam_late", "failure"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !verdict.Allowed || verdict.DecidedBy != "pam_inner" {
		t.Fatalf("verdict = %+v, want allowed by the included stack", verdict)
	}
}

func TestIncludeFailureUnderRequiredDenies(t *testing.T) {
	e := newEvaluator()
	mustLoadSubstack(t, e, "inner", pamLine("auth", "required", "pam_inner"))
	mustLoadService(t, e, "svc",
		pamLine("auth", "include", "inner"),
		pamLine("auth", "sufficient", "pam_after"),
	)
	verdict, err := e.Evaluate("svc", "auth", outcomes("pam_inner", "failure", "pam_after", "success"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Allowed || verdict.Reason != "required-failed" {
		t.Fatalf("verdict = %+v, want required-failed", verdict)
	}
}

func TestIncludeCycleAndDepth(t *testing.T) {
	e := newEvaluator()
	mustLoadSubstack(t, e, "cycle_a", pamLine("auth", "include", "cycle_b"))
	mustLoadSubstack(t, e, "cycle_b", pamLine("auth", "include", "cycle_a"))
	mustLoadService(t, e, "svc-cycle", pamLine("auth", "include", "cycle_a"))
	if _, err := e.Evaluate("svc-cycle", "auth", nil); !errors.Is(err, impl.ErrIncludeCycle) {
		t.Fatalf("cycle error = %v, want ErrIncludeCycle", err)
	}
	mustLoadSubstack(t, e, "depth_1", pamLine("auth", "include", "depth_2"))
	mustLoadSubstack(t, e, "depth_2", pamLine("auth", "include", "depth_3"))
	mustLoadSubstack(t, e, "depth_3", pamLine("auth", "required", "pam_deep"))
	mustLoadService(t, e, "svc-depth", pamLine("auth", "include", "depth_1"))
	if _, err := e.Evaluate("svc-depth", "auth", outcomes("pam_deep", "success")); !errors.Is(err, impl.ErrIncludeDepth) {
		t.Fatalf("depth error = %v, want ErrIncludeDepth", err)
	}
}

func TestStackTypeFiltering(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc",
		pamLine("auth", "required", "pam_a"),
		pamLine("session", "required", "pam_s"),
	)
	authVerdict, err := e.Evaluate("svc", "auth", outcomes("pam_a", "success"))
	if err != nil || !authVerdict.Allowed {
		t.Fatalf("auth evaluation = %+v, %v; want allowed", authVerdict, err)
	}
	sessionVerdict, err := e.Evaluate("svc", "session", outcomes("pam_s", "success"))
	if err != nil || !sessionVerdict.Allowed {
		t.Fatalf("session evaluation = %+v, %v; want allowed", sessionVerdict, err)
	}
	if _, err := e.Evaluate("svc", "account", nil); !errors.Is(err, impl.ErrEmptyStack) {
		t.Fatalf("empty stack error = %v, want ErrEmptyStack", err)
	}
}

func TestMissingModuleResultFailsClosed(t *testing.T) {
	e := newEvaluator()
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_absent"))
	verdict, err := e.Evaluate("svc", "auth", nil)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if verdict.Allowed || verdict.Reason != "required-failed" {
		t.Fatalf("verdict = %+v, want denied because the result is missing", verdict)
	}
}

func TestSnapshotRestoreServices(t *testing.T) {
	e := newEvaluator()
	mustLoadSubstack(t, e, "extra", pamLine("auth", "required", "pam_extra"))
	mustLoadService(t, e, "svc", pamLine("auth", "required", "pam_a"))
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPamPolicyEvaluator(impl.PamConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	verdict, err := restored.Evaluate("svc", "auth", outcomes("pam_a", "success"))
	if err != nil {
		t.Fatalf("restored Evaluate failed: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("restored verdict = %+v, want allowed", verdict)
	}
	if got := restored.Services(); got != 1 {
		t.Fatalf("restored services = %d, want 1", got)
	}
	if got := restored.Substacks(); got != 1 {
		t.Fatalf("restored substacks = %d, want 1", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	verdict, err = restored.Evaluate("svc", "auth", outcomes("pam_a", "success"))
	if err != nil || !verdict.Allowed {
		t.Fatalf("state after failed restore = %+v, %v; want allowed", verdict, err)
	}
}
