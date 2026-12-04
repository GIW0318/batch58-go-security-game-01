package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-auth-04"
)

func passwordConfig() impl.PasswordConfig {
	return impl.PasswordConfig{
		HistoryDepth: 3,
		MinAgeTicks:  10,
		MaxAgeTicks:  50,
		MaxUsers:     2,
	}
}

func newPassGuard(cfg impl.PasswordConfig) *impl.PasswordHistoryGuard {
	return impl.NewPasswordHistoryGuard(cfg)
}

func TestConfigValidationAndRegisterErrors(t *testing.T) {
	cases := []impl.PasswordConfig{
		{HistoryDepth: 0, MinAgeTicks: 0, MaxAgeTicks: 0, MaxUsers: 1},
		{HistoryDepth: 2, MinAgeTicks: -1, MaxAgeTicks: 0, MaxUsers: 1},
		{HistoryDepth: 2, MinAgeTicks: 0, MaxAgeTicks: -1, MaxUsers: 1},
		{HistoryDepth: 2, MinAgeTicks: 0, MaxAgeTicks: 0, MaxUsers: 0},
		{HistoryDepth: 2, MinAgeTicks: 20, MaxAgeTicks: 20, MaxUsers: 1},
	}
	for i, cfg := range cases {
		g := newPassGuard(cfg)
		if _, err := g.Register("u1", "d1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: error = %v, want ErrInvalidConfig", i, err)
		}
	}
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("", "d1", 0); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	if _, err := g.Register("u1", " ", 0); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if _, err := g.Register("u1", "d1", -1); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTick", err)
	}
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register(u1) failed: %v", err)
	}
	if _, err := g.Register("u1", "d2", 110); !errors.Is(err, impl.ErrUserExists) {
		t.Fatalf("duplicate user error = %v, want ErrUserExists", err)
	}
}

func TestRegisterEnforcesUserLimit(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register(u1) failed: %v", err)
	}
	if _, err := g.Register("u2", "d2", 100); err != nil {
		t.Fatalf("Register(u2) failed: %v", err)
	}
	if _, err := g.Register("u3", "d3", 100); !errors.Is(err, impl.ErrUserLimit) {
		t.Fatalf("third user error = %v, want ErrUserLimit", err)
	}
}

func TestRegisterBuildsInitialRecord(t *testing.T) {
	g := newPassGuard(passwordConfig())
	record, err := g.Register("u1", "d1", 100)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if record.UserID != "u1" || record.Generation != 1 || record.CurrentDigest != "d1" {
		t.Fatalf("record = %+v, want u1 generation 1 digest d1", record)
	}
	if len(record.History) != 0 || record.ChangedTick != 100 || record.ForceResets != 0 {
		t.Fatalf("record = %+v, want empty history at tick 100", record)
	}
}

func TestChangeRejectsUnknownAndBadInput(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Change(" missing ", "d2", 110); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("unknown user error = %v, want ErrUserNotFound", err)
	}
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Change("", "d2", 110); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	if _, err := g.Change("u1", "", 110); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if _, err := g.Change("u1", "d2", -1); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("negative tick error = %v, want ErrInvalidTick", err)
	}
}

func TestChangeAdvancesGenerationAndHistory(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	record, err := g.Change("u1", "d2", 110)
	if err != nil {
		t.Fatalf("Change failed: %v", err)
	}
	if record.Generation != 2 || record.CurrentDigest != "d2" || record.ChangedTick != 110 {
		t.Fatalf("record = %+v, want generation 2 digest d2 at 110", record)
	}
	if !reflect.DeepEqual(record.History, []string{"d1"}) {
		t.Fatalf("history = %v, want [d1]", record.History)
	}
}

func TestChangeRejectsRecentReuse(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Change("u1", "d2", 110); err != nil {
		t.Fatalf("Change(d2) failed: %v", err)
	}
	if _, err := g.Change("u1", "d2", 120); !errors.Is(err, impl.ErrReuse) {
		t.Fatalf("current digest reuse error = %v, want ErrReuse", err)
	}
	if _, err := g.Change("u1", "d1", 130); !errors.Is(err, impl.ErrReuse) {
		t.Fatalf("history digest reuse error = %v, want ErrReuse", err)
	}
}

func TestReuseAllowedAfterDigestLeavesDepth(t *testing.T) {
	cfg := passwordConfig()
	cfg.HistoryDepth = 2
	cfg.MaxUsers = 1
	g := newPassGuard(cfg)
	if _, err := g.Register("u1", "a", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	for i, digest := range []string{"b", "c", "d"} {
		tick := int64(110 + i*10)
		if _, err := g.Change("u1", digest, tick); err != nil {
			t.Fatalf("Change(%s) failed: %v", digest, err)
		}
	}
	record, err := g.Change("u1", "a", 140)
	if err != nil {
		t.Fatalf("reuse after depth failed: %v", err)
	}
	if record.Generation != 5 || record.CurrentDigest != "a" {
		t.Fatalf("record = %+v, want generation 5 digest a", record)
	}
	if !reflect.DeepEqual(record.History, []string{"c", "d"}) {
		t.Fatalf("history = %v, want [c d]", record.History)
	}
}

func TestChangeEnforcesMinimumAge(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Change("u1", "d2", 105); !errors.Is(err, impl.ErrTooSoon) {
		t.Fatalf("early change error = %v, want ErrTooSoon", err)
	}
	if _, err := g.Change("u1", "d2", 111); err != nil {
		t.Fatalf("change after minimum age failed: %v", err)
	}
}

func TestChangeRequiresStrictTickOrder(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Change("u1", "d2", 100); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("same tick error = %v, want ErrTickOrder", err)
	}
	if _, err := g.Change("u1", "d2", 90); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("lower tick error = %v, want ErrTickOrder", err)
	}
	if _, err := g.Change("u1", "d2", 110); err != nil {
		t.Fatalf("valid change failed: %v", err)
	}
}

func TestForceResetBypassesMinimumAge(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	record, err := g.ForceReset("u1", "d2", 105)
	if err != nil {
		t.Fatalf("ForceReset failed: %v", err)
	}
	if record.Generation != 2 || record.CurrentDigest != "d2" || record.ForceResets != 1 {
		t.Fatalf("record = %+v, want generation 2 digest d2 with one force reset", record)
	}
}

func TestNeedsChangeAndExpiredUsers(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register(u1) failed: %v", err)
	}
	if _, err := g.Register("u2", "d2", 110); err != nil {
		t.Fatalf("Register(u2) failed: %v", err)
	}
	if needs, err := g.NeedsChange("u1", 149); err != nil || needs {
		t.Fatalf("NeedsChange(149) = %v/%v, want false", needs, err)
	}
	if needs, err := g.NeedsChange("u1", 150); err != nil || !needs {
		t.Fatalf("NeedsChange(150) = %v/%v, want true", needs, err)
	}
	if got := g.ExpiredUsers(150); !reflect.DeepEqual(got, []string{"u1"}) {
		t.Fatalf("ExpiredUsers(150) = %v, want [u1]", got)
	}
	if got := g.ExpiredUsers(160); !reflect.DeepEqual(got, []string{"u1", "u2"}) {
		t.Fatalf("ExpiredUsers(160) = %v, want [u1 u2]", got)
	}
	if _, err := g.NeedsChange("missing", 150); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("unknown needs change error = %v, want ErrUserNotFound", err)
	}
}

func TestHistoryReturnsBoundedOrderedRetiredDigests(t *testing.T) {
	cfg := passwordConfig()
	cfg.HistoryDepth = 3
	cfg.MaxUsers = 1
	g := newPassGuard(cfg)
	if _, err := g.Register("u1", "a", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	for i, digest := range []string{"b", "c", "d", "e"} {
		tick := int64(110 + i*10)
		if _, err := g.Change("u1", digest, tick); err != nil {
			t.Fatalf("Change(%s) failed: %v", digest, err)
		}
	}
	history, err := g.HistoryOf("u1")
	if err != nil {
		t.Fatalf("HistoryOf failed: %v", err)
	}
	if !reflect.DeepEqual(history, []string{"b", "c", "d"}) {
		t.Fatalf("history = %v, want [b c d]", history)
	}
	if _, err := g.HistoryOf("missing"); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("unknown history error = %v, want ErrUserNotFound", err)
	}
}

func TestConcurrentChangeKeepsSingleWinner(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d0", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := g.Change("u1", "d"+string(rune('A'+n)), 110)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrTickOrder):
		default:
			t.Fatalf("concurrent change error = %v, want ErrTickOrder", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted changes = %d, want exactly 1", accepted)
	}
	record, ok := g.RecordOf("u1")
	if !ok || record.Generation != 2 || len(record.History) != 1 {
		t.Fatalf("record = %+v/%v, want generation 2 with one history entry", record, ok)
	}
}

func TestSnapshotRestoreKeepsHistoryAndAge(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "a", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Change("u1", "b", 110); err != nil {
		t.Fatalf("Change(b) failed: %v", err)
	}
	if _, err := g.Change("u1", "c", 120); err != nil {
		t.Fatalf("Change(c) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPassGuard(passwordConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.RecordOf("u1")
	if !ok || record.Generation != 3 || record.CurrentDigest != "c" || record.ChangedTick != 120 {
		t.Fatalf("restored record = %+v/%v, want generation 3 digest c at 120", record, ok)
	}
	history, err := restored.HistoryOf("u1")
	if err != nil || !reflect.DeepEqual(history, []string{"a", "b"}) {
		t.Fatalf("restored history = %v/%v, want [a b]", history, err)
	}
	if needs, err := restored.NeedsChange("u1", 170); err != nil || !needs {
		t.Fatalf("restored NeedsChange = %v/%v, want true", needs, err)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	g := newPassGuard(passwordConfig())
	if _, err := g.Register("u1", "d1", 100); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if err := g.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	record, ok := g.RecordOf("u1")
	if !ok || record.Generation != 1 || record.CurrentDigest != "d1" {
		t.Fatalf("record after bad restore = %+v/%v, want unchanged", record, ok)
	}
	if count := g.UserCount(); count != 1 {
		t.Fatalf("user count = %d, want 1", count)
	}
	if !reflect.DeepEqual(g.Config(), passwordConfig()) {
		t.Fatalf("config = %+v, want %+v", g.Config(), passwordConfig())
	}
	if _, ok := g.RecordOf("missing"); ok {
		t.Fatal("RecordOf(missing) = found, want missing")
	}
}
