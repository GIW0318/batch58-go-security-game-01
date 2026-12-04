package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-10"
)

func frameAt(tick int, prev, digest string, inputs ...impl.PlayerInput) impl.ReplayFrame {
	return impl.ReplayFrame{Tick: tick, PrevDigest: prev, StateDigest: digest, Inputs: inputs}
}

func buildPrefix(t *testing.T, a *impl.ReplayDivergenceAuditor, n int) {
	t.Helper()
	prev := replayGenesis
	for tick := 1; tick <= n; tick++ {
		digest := "s" + string(rune('0'+tick))
		if err := a.Append(frameAt(tick, prev, digest)); err != nil {
			t.Fatalf("Append(%d): %v", tick, err)
		}
		prev = digest
	}
}

func TestSuppAllConfigFieldsValidated(t *testing.T) {
	good := impl.ReplayConfig{MaxTicks: 8, MaxInputsPerTick: 2, CheckpointEvery: 2, GenesisDigest: replayGenesis}
	cases := map[string]impl.ReplayConfig{
		"max_ticks":  {MaxTicks: 0, MaxInputsPerTick: 2, CheckpointEvery: 2, GenesisDigest: replayGenesis},
		"max_inputs": {MaxTicks: 8, MaxInputsPerTick: 0, CheckpointEvery: 2, GenesisDigest: replayGenesis},
		"checkpoint": {MaxTicks: 8, MaxInputsPerTick: 2, CheckpointEvery: -1, GenesisDigest: replayGenesis},
		"genesis":    {MaxTicks: 8, MaxInputsPerTick: 2, CheckpointEvery: 2, GenesisDigest: ""},
	}
	for name, bad := range cases {
		a := impl.NewReplayDivergenceAuditor(bad)
		if err := a.Append(frameAt(1, replayGenesis, "s1")); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: err = %v, want ErrInvalidConfig", name, err)
		}
	}
	if err := impl.NewReplayDivergenceAuditor(good).Append(frameAt(1, replayGenesis, "s1")); err != nil {
		t.Fatalf("valid config append: %v", err)
	}
}

func TestSuppDivergenceTickIsExpectedNotIncoming(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	buildPrefix(t, a, 4)
	err := a.Append(frameAt(99, "s4", "s99"))
	if !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("err = %v, want ErrTickOrder", err)
	}
	div, ok := a.Verify()
	if !ok || div.Tick != 5 || div.Kind != impl.DivergenceTickGap {
		t.Fatalf("div = %+v ok=%v, want tick 5 tick_gap", div, ok)
	}
	if a.AcceptedTicks() != 4 {
		t.Fatalf("accepted = %d, want 4", a.AcceptedTicks())
	}
	if err := a.Append(frameAt(5, "s4", "s5")); !errors.Is(err, impl.ErrDiverged) {
		t.Fatalf("frozen append err = %v, want ErrDiverged", err)
	}
}

func TestSuppInputValidationCases(t *testing.T) {
	cases := map[string]impl.ReplayFrame{
		"empty_player": frameAt(1, replayGenesis, "s1", impl.PlayerInput{PlayerID: "", Sequence: 0}),
		"neg_sequence": frameAt(1, replayGenesis, "s1", impl.PlayerInput{PlayerID: "p1", Sequence: -1}),
		"dup_player":   frameAt(1, replayGenesis, "s1", replayInput("p1", 1, "a"), replayInput("p1", 2, "b")),
		"unsorted":     frameAt(1, replayGenesis, "s1", replayInput("p2", 1, "a"), replayInput("p1", 1, "b")),
	}
	for name, f := range cases {
		a := newReplayAuditor(16, 4, 2)
		if err := a.Append(f); !errors.Is(err, impl.ErrInputOrder) {
			t.Fatalf("%s: err = %v, want ErrInputOrder", name, err)
		}
		div, ok := a.Verify()
		if !ok || div.Kind != impl.DivergenceInputOrder || div.Tick != 1 {
			t.Fatalf("%s: div = %+v %v", name, div, ok)
		}
	}
}

func TestSuppEmptyStateDigestIsBreak(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	err := a.Append(impl.ReplayFrame{Tick: 1, PrevDigest: replayGenesis, StateDigest: ""})
	if !errors.Is(err, impl.ErrDigestBreak) {
		t.Fatalf("err = %v, want ErrDigestBreak", err)
	}
}

func TestSuppRewindZeroClearsCheckpointsAndDivergence(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	buildPrefix(t, a, 6)
	if n := a.Rewind(0); n != 6 {
		t.Fatalf("Rewind(0) = %d, want 6", n)
	}
	if a.LastTick() != 0 || a.AcceptedTicks() != 0 || a.Diverged() {
		t.Fatalf("state after rewind zero not clean")
	}
	if cp := a.CheckpointTicks(); len(cp) != 0 {
		t.Fatalf("checkpoints = %v, want empty", cp)
	}
	if _, ok := a.Frame(1); ok {
		t.Fatal("Frame(1) still present after full rewind")
	}
	buildPrefix(t, a, 2)
	if cp := a.CheckpointTicks(); len(cp) != 1 || cp[0] != 2 {
		t.Fatalf("rebuilt checkpoints = %v, want [2]", cp)
	}
}

func TestSuppRewindBeyondLengthNoop(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	buildPrefix(t, a, 3)
	if n := a.Rewind(99); n != 0 || a.AcceptedTicks() != 3 {
		t.Fatalf("Rewind(99): n=%d accepted=%d", n, a.AcceptedTicks())
	}
	if n := a.Rewind(-5); n != 3 || a.AcceptedTicks() != 0 {
		t.Fatalf("Rewind(-5): n=%d accepted=%d", n, a.AcceptedTicks())
	}
}

func TestSuppDivergenceSurvivesSnapshot(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	buildPrefix(t, a, 3)
	if err := a.Append(frameAt(5, "s3", "s5")); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("err = %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newReplayAuditor(16, 4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	div, ok := restored.Verify()
	if !ok || div.Tick != 4 || div.Kind != impl.DivergenceTickGap {
		t.Fatalf("restored div = %+v %v", div, ok)
	}
	if err := restored.Append(frameAt(4, "s3", "s4")); !errors.Is(err, impl.ErrDiverged) {
		t.Fatalf("restored append err = %v, want ErrDiverged", err)
	}
	if restored.Rewind(3) != 0 {
		t.Fatal("rewind after restore removed frames")
	}
	if err := restored.Append(frameAt(4, "s3", "s4")); err != nil {
		t.Fatalf("post-rewind resume failed: %v", err)
	}
}

func TestSuppTamperedSnapshotsRejected(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	buildPrefix(t, a, 4)
	data, _ := a.Snapshot()

	tamper := func(mut func(m map[string]interface{})) []byte {
		raw := map[string]interface{}{}
		if err := jsonUnmarshal(data, &raw); err != nil {
			t.Fatalf("decode: %v", err)
		}
		mut(raw)
		out, err := jsonMarshal(raw)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return out
	}

	bad := []struct {
		name string
		data []byte
	}{
		{"broken_json", []byte("{not json")},
		{"nil", nil},
		{"empty", []byte{}},
		{"bad_version", tamper(func(m map[string]interface{}) { m["version"] = 2 })},
		{"bad_config", tamper(func(m map[string]interface{}) { m["config"] = map[string]interface{}{} })},
		{"broken_chain", tamper(func(m map[string]interface{}) {
			m["frames"].([]interface{})[1].(map[string]interface{})["prevDigest"] = "tampered"
		})},
		{"gap_ticks", tamper(func(m map[string]interface{}) {
			m["frames"].([]interface{})[2].(map[string]interface{})["tick"] = 9
		})},
		{"bad_checkpoint", tamper(func(m map[string]interface{}) {
			m["checkpoints"] = []interface{}{3.0}
		})},
		{"unsorted_checkpoints", tamper(func(m map[string]interface{}) {
			m["checkpoints"] = []interface{}{4.0, 2.0}
		})},
		{"bad_divergence_kind", tamper(func(m map[string]interface{}) {
			m["divergence"] = map[string]interface{}{"tick": 5, "kind": "nope"}
		})},
	}
	for _, bc := range bad {
		target := newReplayAuditor(16, 4, 2)
		if err := target.Restore(bc.data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("%s: err = %v, want ErrBadSnapshot", bc.name, err)
		}
		if target.AcceptedTicks() != 0 {
			t.Fatalf("%s: state mutated on bad restore", bc.name)
		}
	}
}

func TestSuppDeterministicAcrossCallOrders(t *testing.T) {
	goodFrames := func(n int) []impl.ReplayFrame {
		out := make([]impl.ReplayFrame, n)
		prev := replayGenesis
		for tick := 1; tick <= n; tick++ {
			digest := "d" + string(rune('0'+tick))
			out[tick-1] = frameAt(tick, prev, digest)
			prev = digest
		}
		return out
	}
	run := func(order []int) (impl.Divergence, bool, int) {
		a := newReplayAuditor(16, 4, 2)
		var first impl.Divergence
		var has bool
		for _, idx := range order {
			err := a.Append(goodFrames(6)[idx])
			if err != nil && has == false {
				d, ok := a.Verify()
				first, has = d, ok
			}
		}
		return first, has, a.AcceptedTicks()
	}
	d1, ok1, n1 := run([]int{0, 1, 2, 3, 4, 5})
	d2, ok2, n2 := run([]int{0, 1, 2, 4, 3, 5})
	if ok1 || !ok2 || n1 != 6 || n2 != 3 {
		t.Fatalf("d1=%+v/%v n1=%d d2=%+v/%v n2=%d", d1, ok1, n1, d2, ok2, n2)
	}
	if d2.Tick != 4 || d2.Kind != impl.DivergenceTickGap {
		t.Fatalf("first divergence = %+v, want tick 4 tick_gap", d2)
	}
}

func TestSuppConcurrentMixedFrames(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	buildPrefix(t, a, 1)
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.Append(frameAt(2, "s1", "s2"))
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrTickOrder), errors.Is(err, impl.ErrDiverged):
		default:
			t.Fatalf("unexpected err %v", err)
		}
	}
	if success != 1 || a.AcceptedTicks() != 2 {
		t.Fatalf("success=%d accepted=%d", success, a.AcceptedTicks())
	}
}

func TestSuppDefensiveCopies(t *testing.T) {
	a := newReplayAuditor(16, 4, 2)
	inputs := []impl.PlayerInput{replayInput("p1", 1, "move")}
	if err := a.Append(frameAt(1, replayGenesis, "s1", inputs...)); err != nil {
		t.Fatal(err)
	}
	if err := a.Append(frameAt(2, "s1", "s2", replayInput("p1", 2, "move"))); err != nil {
		t.Fatal(err)
	}
	inputs[0].PlayerID = "mutated"
	got, ok := a.Frame(1)
	if !ok || got.Inputs[0].PlayerID != "p1" {
		t.Fatalf("internal state leaked via caller slice: %+v", got)
	}
	returned, _ := a.Frame(1)
	returned.Inputs[0].PlayerID = "tampered"
	again, _ := a.Frame(1)
	if again.Inputs[0].PlayerID != "p1" {
		t.Fatal("Frame result aliases internal storage")
	}
	cp := a.CheckpointTicks()
	if len(cp) != 1 {
		t.Fatalf("checkpoints = %v", cp)
	}
	cp[0] = 999
	if a.CheckpointTicks()[0] != 2 {
		t.Fatal("CheckpointTicks result aliases internal storage")
	}
}

func TestSuppMaxTicksBoundaryNoDivergence(t *testing.T) {
	a := newReplayAuditor(3, 4, 2)
	buildPrefix(t, a, 3)
	err := a.Append(frameAt(4, "s3", "s4"))
	if !errors.Is(err, impl.ErrTickBudget) || a.Diverged() {
		t.Fatalf("err=%v diverged=%v", err, a.Diverged())
	}
	cp := a.CheckpointTicks()
	if len(cp) != 1 || cp[0] != 2 {
		t.Fatalf("checkpoints = %v, want [2]", cp)
	}
}
