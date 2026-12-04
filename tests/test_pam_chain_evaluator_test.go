package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-sys-13"
)

func newPamChainEvaluator() *impl.PamChainEvaluator {
	return impl.NewPamChainEvaluator(impl.ChainConfig{
		MaxModulesPerPhase: 8,
		MaxSubstackDepth:   4,
		MaxSubstackCalls:   4,
	})
}

func installChains(t *testing.T, e *impl.PamChainEvaluator, stacks map[string][]impl.ChainModule) {
	t.Helper()
	if err := e.Install(stacks); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
}

func chainOutcome(success bool) impl.ChainOutcome {
	return impl.ChainOutcome{Success: success}
}

func chainOutcomeEnv(success bool, env map[string]string) impl.ChainOutcome {
	return impl.ChainOutcome{Success: success, Env: env}
}

func TestInstallRejectsUnknownControl(t *testing.T) {
	e := newPamChainEvaluator()
	bad := map[string][]impl.ChainModule{
		"auth": {{Name: "m1", Control: "preferred"}},
	}
	if err := e.Install(bad); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("unknown control error = %v, want ErrInvalidStack", err)
	}
	if got := e.Generation(); got != 0 {
		t.Fatalf("generation after bad install = %d, want 0", got)
	}
	if got := e.ModuleCount("auth"); got != 0 {
		t.Fatalf("module count after bad install = %d, want 0", got)
	}
}

func TestInstallRejectsMissingJumpAndOversizedStack(t *testing.T) {
	e := newPamChainEvaluator()
	if err := e.Install(map[string][]impl.ChainModule{
		"auth": {{Name: "jump", Control: impl.ControlRequired, Jump: "missing"}},
	}); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("missing jump error = %v, want ErrInvalidStack", err)
	}
	tooMany := make([]impl.ChainModule, 9)
	for i := range tooMany {
		tooMany[i] = impl.ChainModule{Name: string(rune('a' + i)), Control: impl.ControlRequired}
	}
	if err := e.Install(map[string][]impl.ChainModule{"auth": tooMany}); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("oversized stack error = %v, want ErrInvalidStack", err)
	}
	if err := e.Install(map[string][]impl.ChainModule{
		"auth": {{Name: " ", Control: impl.ControlRequired}},
	}); !errors.Is(err, impl.ErrInvalidStack) {
		t.Fatalf("blank module name error = %v, want ErrInvalidStack", err)
	}
	if _, err := e.Evaluate("auth", nil); !errors.Is(err, impl.ErrUnknownPhase) {
		t.Fatalf("evaluate after rejected installs error = %v, want ErrUnknownPhase", err)
	}
}

func TestRequiredFailureContinuesEvaluation(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "first", Control: impl.ControlRequired},
			{Name: "second", Control: impl.ControlRequired},
		},
	})
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
		"first":  chainOutcome(false),
		"second": chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Outcome != impl.OutcomeFailure {
		t.Fatalf("outcome = %q, want failure", result.Outcome)
	}
	if len(result.RanModules) != 2 || result.RanModules[0] != "first" || result.RanModules[1] != "second" {
		t.Fatalf("ran modules = %v, want [first second]", result.RanModules)
	}
	if len(result.FailedModules) != 1 || result.FailedModules[0] != "first" {
		t.Fatalf("failed modules = %v, want [first]", result.FailedModules)
	}
	if result.StoppedBy != "" {
		t.Fatalf("stopped by = %q, want empty", result.StoppedBy)
	}
}

func TestRequisiteFailureStopsImmediately(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "gate", Control: impl.ControlRequisite},
			{Name: "later", Control: impl.ControlRequired},
		},
	})
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
		"gate":  chainOutcome(false),
		"later": chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Outcome != impl.OutcomeFailure || result.StoppedBy != "gate" {
		t.Fatalf("result = %+v, want failure stopped by gate", result)
	}
	if len(result.RanModules) != 1 || result.RanModules[0] != "gate" {
		t.Fatalf("ran modules = %v, want only [gate]", result.RanModules)
	}
}

func TestSufficientSuccessStopsImmediately(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "fast", Control: impl.ControlSufficient},
			{Name: "later", Control: impl.ControlRequired},
		},
	})
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
		"fast":  chainOutcome(true),
		"later": chainOutcome(false),
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Outcome != impl.OutcomeSuccess || result.StoppedBy != "fast" {
		t.Fatalf("result = %+v, want success stopped by fast", result)
	}
	if len(result.RanModules) != 1 || result.RanModules[0] != "fast" {
		t.Fatalf("ran modules = %v, want only [fast]", result.RanModules)
	}
}

func TestSufficientCannotOverrideEarlierFailure(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "first", Control: impl.ControlRequired},
			{Name: "second", Control: impl.ControlSufficient},
			{Name: "third", Control: impl.ControlRequired},
		},
	})
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
		"first":  chainOutcome(false),
		"second": chainOutcome(true),
		"third":  chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Outcome != impl.OutcomeFailure {
		t.Fatalf("outcome = %q, want failure because first required module failed", result.Outcome)
	}
	if len(result.RanModules) != 3 || result.RanModules[2] != "third" {
		t.Fatalf("ran modules = %v, want all three modules", result.RanModules)
	}
	if result.StoppedBy != "" {
		t.Fatalf("stopped by = %q, want empty", result.StoppedBy)
	}
}

func TestOptionalModulesNeverDecide(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"optional-only": {
			{Name: "soft-fail", Control: impl.ControlOptional},
			{Name: "soft-ok", Control: impl.ControlOptional},
		},
		"optional-then-required": {
			{Name: "soft-ok", Control: impl.ControlOptional},
			{Name: "hard-fail", Control: impl.ControlRequired},
		},
	})
	only, err := e.Evaluate("optional-only", map[string]impl.ChainOutcome{
		"soft-fail": chainOutcome(false),
		"soft-ok":   chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("optional-only Evaluate failed: %v", err)
	}
	if only.Outcome != impl.OutcomeSuccess {
		t.Fatalf("optional-only outcome = %q, want success", only.Outcome)
	}
	if len(only.FailedModules) != 1 || only.FailedModules[0] != "soft-fail" {
		t.Fatalf("optional failed modules = %v, want [soft-fail]", only.FailedModules)
	}
	hard, err := e.Evaluate("optional-then-required", map[string]impl.ChainOutcome{
		"soft-ok":   chainOutcome(true),
		"hard-fail": chainOutcome(false),
	})
	if err != nil {
		t.Fatalf("optional-then-required Evaluate failed: %v", err)
	}
	if hard.Outcome != impl.OutcomeFailure {
		t.Fatalf("optional-then-required outcome = %q, want failure", hard.Outcome)
	}
}

func TestJumpUsesNestedChainOutcome(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "leaf-a", Control: impl.ControlRequired},
			{Name: "nested-label", Control: impl.ControlRequired, Jump: "nested"},
			{Name: "leaf-c", Control: impl.ControlRequired},
		},
		"nested": {
			{Name: "leaf-b", Control: impl.ControlRequired},
		},
	})
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
		"leaf-a": chainOutcome(true),
		"leaf-b": chainOutcome(false),
		"leaf-c": chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Outcome != impl.OutcomeFailure {
		t.Fatalf("outcome = %q, want failure from nested chain", result.Outcome)
	}
	if result.Jumps != 1 {
		t.Fatalf("jumps = %d, want 1", result.Jumps)
	}
	if len(result.FailedModules) != 1 || result.FailedModules[0] != "leaf-b" {
		t.Fatalf("failed modules = %v, want [leaf-b]", result.FailedModules)
	}
}

func TestSubstackCycleHitsDepthLimit(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"alpha": {{Name: "to-beta", Control: impl.ControlRequired, Jump: "beta"}},
		"beta":  {{Name: "to-alpha", Control: impl.ControlRequired, Jump: "alpha"}},
	})
	if _, err := e.Evaluate("alpha", nil); !errors.Is(err, impl.ErrSubstackLimit) {
		t.Fatalf("cycle error = %v, want ErrSubstackLimit", err)
	}
}

func TestSubstackCallBudget(t *testing.T) {
	e := impl.NewPamChainEvaluator(impl.ChainConfig{
		MaxModulesPerPhase: 8,
		MaxSubstackDepth:   8,
		MaxSubstackCalls:   1,
	})
	installChains(t, e, map[string][]impl.ChainModule{
		"root": {
			{Name: "first-jump", Control: impl.ControlRequired, Jump: "leaf"},
			{Name: "second-jump", Control: impl.ControlRequired, Jump: "leaf"},
		},
		"leaf": {{Name: "leaf-module", Control: impl.ControlRequired}},
	})
	if _, err := e.Evaluate("root", map[string]impl.ChainOutcome{
		"leaf-module": chainOutcome(true),
	}); !errors.Is(err, impl.ErrSubstackLimit) {
		t.Fatalf("jump budget error = %v, want ErrSubstackLimit", err)
	}
}

func TestEvaluateRequiresLeafOutcome(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {{Name: "needed", Control: impl.ControlRequired}},
	})
	if _, err := e.Evaluate("auth", map[string]impl.ChainOutcome{}); !errors.Is(err, impl.ErrMissingOutcome) {
		t.Fatalf("missing outcome error = %v, want ErrMissingOutcome", err)
	}
	if _, err := e.Evaluate("missing-phase", nil); !errors.Is(err, impl.ErrUnknownPhase) {
		t.Fatalf("unknown phase error = %v, want ErrUnknownPhase", err)
	}
}

func TestSuccessfulModuleEnvironmentMergesInOrder(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "first", Control: impl.ControlRequired},
			{Name: "second", Control: impl.ControlRequired},
		},
	})
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
		"first":  chainOutcomeEnv(true, map[string]string{"shared": "first", "only": "one"}),
		"second": chainOutcomeEnv(true, map[string]string{"shared": "second"}),
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Outcome != impl.OutcomeSuccess {
		t.Fatalf("outcome = %q, want success", result.Outcome)
	}
	if got := result.Env["shared"]; got != "second" {
		t.Fatalf("merged shared env = %q, want second", got)
	}
	if got := result.Env["only"]; got != "one" {
		t.Fatalf("merged only env = %q, want one", got)
	}
}

func TestConcurrentEvaluatePinsInstallGeneration(t *testing.T) {
	e := newPamChainEvaluator()
	v1 := map[string][]impl.ChainModule{
		"auth": {{Name: "old-leaf", Control: impl.ControlRequired}},
	}
	installChains(t, e, v1)
	if got := e.Generation(); got != 1 {
		t.Fatalf("initial generation = %d, want 1", got)
	}
	const evalWorkers = 4
	const evalRounds = 30
	type sample struct {
		generation int
		outcome    string
		err        error
	}
	results := make(chan sample, evalWorkers*evalRounds)
	var wg sync.WaitGroup
	for i := 0; i < evalWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < evalRounds; j++ {
				result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{
					"old-leaf": chainOutcome(true),
					"new-leaf": chainOutcome(false),
				})
				results <- sample{generation: result.Generation, outcome: result.Outcome, err: err}
			}
		}()
	}
	var installer sync.WaitGroup
	installer.Add(1)
	go func() {
		defer installer.Done()
		for j := 0; j < 5; j++ {
			v2 := map[string][]impl.ChainModule{
				"auth": {{Name: "new-leaf", Control: impl.ControlRequired}},
			}
			if err := e.Install(v2); err != nil {
				t.Errorf("Install v2 failed: %v", err)
			}
		}
	}()
	wg.Wait()
	installer.Wait()
	close(results)
	seenNew := false
	for result := range results {
		if result.err != nil {
			t.Fatalf("Evaluate failed: %v", result.err)
		}
		if result.generation == 1 {
			if result.outcome != impl.OutcomeSuccess {
				t.Fatalf("generation 1 outcome = %q, want success", result.outcome)
			}
		} else {
			seenNew = true
			if result.outcome != impl.OutcomeFailure {
				t.Fatalf("generation %d outcome = %q, want failure", result.generation, result.outcome)
			}
		}
	}
	if !seenNew {
		t.Fatal("no evaluation observed a generation after install")
	}
	if got := e.Stats().Generation; got < 2 {
		t.Fatalf("stats generation = %d, want at least 2", got)
	}
}

func TestSnapshotRestoreKeepsChainsAndSession(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {
			{Name: "alpha", Control: impl.ControlRequired},
			{Name: "beta", Control: impl.ControlRequired},
		},
		"session": {
			{Name: "alpha", Control: impl.ControlRequired},
			{Name: "beta", Control: impl.ControlRequired},
		},
	})
	session, err := e.Evaluate("session", map[string]impl.ChainOutcome{
		"alpha": chainOutcome(true),
		"beta":  chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("session Evaluate failed: %v", err)
	}
	if len(session.RanModules) != 2 {
		t.Fatalf("session ran modules = %v, want two modules", session.RanModules)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPamChainEvaluator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Generation(); got != 1 {
		t.Fatalf("restored generation = %d, want 1", got)
	}
	if got := restored.ModuleCount("auth"); got != 2 {
		t.Fatalf("restored module count = %d, want 2", got)
	}
	closed := restored.CloseSession()
	if len(closed) != 2 || closed[0] != "beta" || closed[1] != "alpha" {
		t.Fatalf("CloseSession = %v, want [beta alpha]", closed)
	}
	if again := restored.CloseSession(); len(again) != 0 {
		t.Fatalf("second CloseSession = %v, want empty", again)
	}
	regular, err := restored.Evaluate("auth", map[string]impl.ChainOutcome{
		"alpha": chainOutcome(true),
		"beta":  chainOutcome(true),
	})
	if err != nil {
		t.Fatalf("restored Evaluate failed: %v", err)
	}
	if regular.Generation != 1 || regular.Outcome != impl.OutcomeSuccess {
		t.Fatalf("restored evaluation = %+v, want generation 1 success", regular)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	e := newPamChainEvaluator()
	installChains(t, e, map[string][]impl.ChainModule{
		"auth": {{Name: "leaf", Control: impl.ControlRequired}},
	})
	if err := e.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := e.ModuleCount("auth"); got != 1 {
		t.Fatalf("module count after bad restore = %d, want 1", got)
	}
	result, err := e.Evaluate("auth", map[string]impl.ChainOutcome{"leaf": chainOutcome(true)})
	if err != nil {
		t.Fatalf("Evaluate after bad restore failed: %v", err)
	}
	if result.Generation != 1 || result.Outcome != impl.OutcomeSuccess {
		t.Fatalf("evaluation after bad restore = %+v, want generation 1 success", result)
	}
}
