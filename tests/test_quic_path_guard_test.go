package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-safety-net-07"
)

func pathConfig() impl.PathConfig {
	return impl.PathConfig{MaxPaths: 6, AmplificationFactor: 3, ValidationTTL: 10, MaxAttempts: 2}
}

func newPathGuard(t *testing.T, cfg impl.PathConfig) *impl.QuicPathGuard {
	t.Helper()
	g, err := impl.NewQuicPathGuard(cfg)
	if err != nil {
		t.Fatalf("NewQuicPathGuard(%+v) failed: %v", cfg, err)
	}
	return g
}

func peer(host string, port int) impl.PeerAddress {
	return impl.PeerAddress{Host: host, Port: port}
}

func mustOpen(t *testing.T, g *impl.QuicPathGuard, id, host string, port int) impl.PathInfo {
	t.Helper()
	info, err := g.Open(id, peer(host, port))
	if err != nil {
		t.Fatalf("Open(%q, %s:%d) failed: %v", id, host, port, err)
	}
	return info
}

func mustChallenge(t *testing.T, g *impl.QuicPathGuard, id, token string, now int64) impl.Challenge {
	t.Helper()
	challenge, err := g.Challenge(id, token, now)
	if err != nil {
		t.Fatalf("Challenge(%q, %q, %d) failed: %v", id, token, now, err)
	}
	return challenge
}

func mustReceive(t *testing.T, g *impl.QuicPathGuard, id, token string, now int64) impl.PathInfo {
	t.Helper()
	info, err := g.Receive(id, token, now)
	if err != nil {
		t.Fatalf("Receive(%q, %q, %d) failed: %v", id, token, now, err)
	}
	return info
}

func activatePath(t *testing.T, g *impl.QuicPathGuard, id, host string, port int, token string, now int64) impl.PathInfo {
	t.Helper()
	mustOpen(t, g, id, host, port)
	mustChallenge(t, g, id, token, now)
	mustReceive(t, g, id, token, now)
	info, err := g.Migrate(id)
	if err != nil {
		t.Fatalf("Migrate(%q) failed: %v", id, err)
	}
	return info
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.PathConfig{
		{MaxPaths: 0, AmplificationFactor: 3, ValidationTTL: 10, MaxAttempts: 2},
		{MaxPaths: 4, AmplificationFactor: 0, ValidationTTL: 10, MaxAttempts: 2},
		{MaxPaths: 4, AmplificationFactor: 3, ValidationTTL: 0, MaxAttempts: 2},
		{MaxPaths: 4, AmplificationFactor: 3, ValidationTTL: 10, MaxAttempts: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewQuicPathGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewQuicPathGuard(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestOpenRejectsBlankDuplicateAndBadAddress(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	if _, err := g.Open(" ", peer("a.example", 443)); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank id error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.Open("p1", peer(" ", 443)); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank host error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.Open("p1", peer("a.example", 0)); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("zero port error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.Open("p1", peer("a.example", 70000)); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("oversize port error = %v, want ErrInvalidPath", err)
	}
	mustOpen(t, g, "p1", "a.example", 443)
	if _, err := g.Open("p1", peer("b.example", 443)); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
}

func TestOpenRespectsPathLimit(t *testing.T) {
	g := newPathGuard(t, impl.PathConfig{MaxPaths: 2, AmplificationFactor: 3, ValidationTTL: 10, MaxAttempts: 2})
	mustOpen(t, g, "p1", "a.example", 443)
	mustOpen(t, g, "p2", "b.example", 443)
	if _, err := g.Open("p3", peer("c.example", 443)); !errors.Is(err, impl.ErrPathLimit) {
		t.Fatalf("path limit error = %v, want ErrPathLimit", err)
	}
	if got := g.Stats().Paths; got != 2 {
		t.Fatalf("paths = %d, want 2", got)
	}
}

func TestChallengeRequiresKnownPathAndToken(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	if _, err := g.Challenge("ghost", "token", 0); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("unknown challenge error = %v, want ErrUnknownPath", err)
	}
	mustOpen(t, g, "p1", "a.example", 443)
	if _, err := g.Challenge("p1", " ", 0); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank token error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.Challenge("p1", "token", -1); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("negative tick error = %v, want ErrInvalidPath", err)
	}
}

func TestChallengeSetsValidatingAndDeadline(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	challenge := mustChallenge(t, g, "p1", "token-a", 100)
	if challenge.PathID != "p1" || challenge.Token != "token-a" || challenge.Deadline != 110 {
		t.Fatalf("challenge = %+v, want p1/token-a/deadline 110", challenge)
	}
	info, ok := g.Path("p1")
	if !ok || info.State != impl.PathValidating || info.Deadline != 110 || info.Attempts != 0 {
		t.Fatalf("path after challenge = %+v, %v; want validating deadline 110", info, ok)
	}
	second := mustChallenge(t, g, "p1", "token-b", 105)
	if second.Deadline != 115 {
		t.Fatalf("second challenge deadline = %d, want 115", second.Deadline)
	}
}

func TestReceiveRejectsWrongTokenUntilFailure(t *testing.T) {
	g := newPathGuard(t, impl.PathConfig{MaxPaths: 4, AmplificationFactor: 3, ValidationTTL: 10, MaxAttempts: 2})
	mustOpen(t, g, "p1", "a.example", 443)
	mustChallenge(t, g, "p1", "right", 0)
	if _, err := g.Receive("p1", "wrong", 0); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("first wrong token error = %v, want ErrTokenMismatch", err)
	}
	info, _ := g.Path("p1")
	if info.State != impl.PathValidating || info.Attempts != 1 {
		t.Fatalf("path after first wrong token = %+v, want validating attempts 1", info)
	}
	if _, err := g.Receive("p1", "wrong", 0); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("second wrong token error = %v, want ErrTokenMismatch", err)
	}
	info, _ = g.Path("p1")
	if info.State != impl.PathFailed || info.Attempts != 2 {
		t.Fatalf("path after attempts budget = %+v, want failed attempts 2", info)
	}
	if _, err := g.Receive("p1", "right", 0); !errors.Is(err, impl.ErrPathState) {
		t.Fatalf("receive on failed path error = %v, want ErrPathState", err)
	}
}

func TestReceiveValidatesWithoutActivating(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	mustChallenge(t, g, "p1", "token", 0)
	info := mustReceive(t, g, "p1", "token", 1)
	if info.State != impl.PathValidated || !info.Consumed {
		t.Fatalf("validated info = %+v, want validated with consumed challenge", info)
	}
	if _, ok := g.ActivePath(); ok {
		t.Fatal("ActivePath() = ok before Migrate, want none")
	}
	active, err := g.Migrate("p1")
	if err != nil || active.State != impl.PathActive {
		t.Fatalf("Migrate = %+v, %v; want active", active, err)
	}
	if got, ok := g.ActivePath(); !ok || got.ID != "p1" {
		t.Fatalf("ActivePath = %+v, %v; want p1", got, ok)
	}
}

func TestReceiveRejectsExpiredChallenge(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	mustChallenge(t, g, "p1", "token", 100)
	if _, err := g.Receive("p1", "token", 110); !errors.Is(err, impl.ErrPathExpired) {
		t.Fatalf("expired receive error = %v, want ErrPathExpired", err)
	}
	info, _ := g.Path("p1")
	if info.State != impl.PathFailed {
		t.Fatalf("path after expired receive = %+v, want failed", info)
	}
}

func TestMigrateRequiresValidatedPath(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	if _, err := g.Migrate("p1"); !errors.Is(err, impl.ErrPathNotValidated) {
		t.Fatalf("pending migrate error = %v, want ErrPathNotValidated", err)
	}
	mustChallenge(t, g, "p1", "token", 0)
	if _, err := g.Migrate("p1"); !errors.Is(err, impl.ErrPathNotValidated) {
		t.Fatalf("validating migrate error = %v, want ErrPathNotValidated", err)
	}
	mustReceive(t, g, "p1", "token", 0)
	info, err := g.Migrate("p1")
	if err != nil || info.State != impl.PathActive {
		t.Fatalf("validated migrate = %+v, %v; want active", info, err)
	}
	if got := g.Stats().Active; got != "p1" {
		t.Fatalf("stats active = %q, want p1", got)
	}
	if _, err := g.Migrate("ghost"); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("unknown migrate error = %v, want ErrUnknownPath", err)
	}
}

func TestMigrateRetiresPreviousActive(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	activatePath(t, g, "p1", "a.example", 443, "token-a", 0)
	activatePath(t, g, "p2", "b.example", 443, "token-b", 0)
	active, ok := g.ActivePath()
	if !ok || active.ID != "p2" {
		t.Fatalf("active path = %+v, %v; want p2", active, ok)
	}
	if got := g.Stats().Active; got != "p2" {
		t.Fatalf("stats active = %q, want p2", got)
	}
}

func TestAmplificationBudgetLimitsUnvalidatedSend(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	if _, err := g.AllowSend("p1", 1); !errors.Is(err, impl.ErrAmplificationBudget) {
		t.Fatalf("send without received bytes error = %v, want ErrAmplificationBudget", err)
	}
	if err := g.RecordReceived("p1", 100); err != nil {
		t.Fatalf("RecordReceived failed: %v", err)
	}
	allowed, err := g.AllowSend("p1", 300)
	if err != nil || !allowed {
		t.Fatalf("AllowSend(300) = %v, %v; want true, nil", allowed, err)
	}
	if _, err := g.AllowSend("p1", 1); !errors.Is(err, impl.ErrAmplificationBudget) {
		t.Fatalf("over budget send error = %v, want ErrAmplificationBudget", err)
	}
	if _, err := g.AllowSend("p1", 0); !errors.Is(err, impl.ErrInvalidBytes) {
		t.Fatalf("zero bytes error = %v, want ErrInvalidBytes", err)
	}
	if err := g.RecordReceived("p1", 0); !errors.Is(err, impl.ErrInvalidBytes) {
		t.Fatalf("zero received error = %v, want ErrInvalidBytes", err)
	}
}

func TestValidatedPathAllowsUnlimitedSend(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	mustChallenge(t, g, "p1", "token", 0)
	mustReceive(t, g, "p1", "token", 0)
	if err := g.RecordReceived("p1", 1); err != nil {
		t.Fatalf("RecordReceived failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		allowed, err := g.AllowSend("p1", 100000)
		if err != nil || !allowed {
			t.Fatalf("AllowSend on validated path = %v, %v; want true, nil", allowed, err)
		}
	}
}

func TestExpireFailsStaleValidatingPaths(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	mustOpen(t, g, "p2", "b.example", 443)
	mustChallenge(t, g, "p1", "token-a", 100)
	mustChallenge(t, g, "p2", "token-b", 105)
	if got := g.Expire(110); got != 1 {
		t.Fatalf("Expire(110) = %d, want 1", got)
	}
	one, _ := g.Path("p1")
	two, _ := g.Path("p2")
	if one.State != impl.PathFailed || two.State != impl.PathValidating {
		t.Fatalf("states after first expire = %q/%q, want failed/validating", one.State, two.State)
	}
	if got := g.Expire(115); got != 1 {
		t.Fatalf("Expire(115) = %d, want 1", got)
	}
	if two, _ = g.Path("p2"); two.State != impl.PathFailed {
		t.Fatalf("p2 state after second expire = %q, want failed", two.State)
	}
	if got := g.Expire(120); got != 0 {
		t.Fatalf("Expire(120) = %d, want 0", got)
	}
}

func TestSnapshotRestorePreservesStatesAndRejectsBad(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	activatePath(t, g, "p1", "a.example", 443, "token-a", 0)
	mustOpen(t, g, "p2", "b.example", 8443)
	mustChallenge(t, g, "p2", "token-b", 50)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPathGuard(t, impl.PathConfig{MaxPaths: 2, AmplificationFactor: 9, ValidationTTL: 99, MaxAttempts: 9})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	active, ok := restored.ActivePath()
	if !ok || active.ID != "p1" || active.State != impl.PathActive {
		t.Fatalf("restored active = %+v, %v; want p1", active, ok)
	}
	two, ok := restored.Path("p2")
	if !ok || two.State != impl.PathValidating || two.Deadline != 60 {
		t.Fatalf("restored p2 = %+v, %v; want validating deadline 60", two, ok)
	}
	if got := restored.Stats(); got.Paths != 2 || got.Active != "p1" {
		t.Fatalf("restored stats = %+v, want two paths with active p1", got)
	}
	for _, bad := range [][]byte{nil, []byte("not-json"), []byte("{}")} {
		if err := restored.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(bad), err)
		}
	}
	if active, ok := restored.ActivePath(); !ok || active.ID != "p1" {
		t.Fatalf("active after bad restores = %+v, %v; want p1", active, ok)
	}
	if _, err := restored.Challenge("p2", "token-c", 70); err != nil {
		t.Fatalf("Challenge after restore failed: %v", err)
	}
}

func TestConcurrentReceiveSingleWinner(t *testing.T) {
	g := newPathGuard(t, pathConfig())
	mustOpen(t, g, "p1", "a.example", 443)
	mustChallenge(t, g, "p1", "token", 0)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Receive("p1", "token", 1)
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
		case errors.Is(err, impl.ErrPathState):
		default:
			t.Fatalf("concurrent Receive error = %v, want nil or ErrPathState", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted receives = %d, want exactly 1", accepted)
	}
	info, _ := g.Path("p1")
	if info.State != impl.PathValidated || !info.Consumed {
		t.Fatalf("path after race = %+v, want validated and consumed", info)
	}
}
