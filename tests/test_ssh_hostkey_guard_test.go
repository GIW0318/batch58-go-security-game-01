package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-09"
)

var hostNow = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

func newHostGuard() *impl.SSHHostKeyGuard {
	g := impl.NewSSHHostKeyGuard(impl.HostKeyConfig{
		AllowedAlgorithms: []string{"ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256"},
		MaxHosts:          2,
		MaxKeysPerHost:    2,
		PendingTTL:        5 * time.Minute,
	})
	g.SetNow(hostNow)
	return g
}

func hostKey(host, algorithm, fingerprint string) impl.HostKey {
	return impl.HostKey{Host: host, Algorithm: algorithm, Fingerprint: fingerprint}
}

func mustObserve(t *testing.T, g *impl.SSHHostKeyGuard, key impl.HostKey, want impl.HostVerdict) {
	t.Helper()
	got, err := g.Observe(key)
	if err != nil {
		t.Fatalf("Observe(%+v) failed: %v", key, err)
	}
	if got != want {
		t.Fatalf("Observe(%+v) = %q, want %q", key, got, want)
	}
}

func TestObserveRejectsInvalidAndDisallowedKeys(t *testing.T) {
	g := newHostGuard()
	if _, err := g.Observe(hostKey("", "ssh-ed25519", "SHA256:aa")); !errors.Is(err, impl.ErrInvalidHostKey) {
		t.Fatalf("blank host error = %v, want ErrInvalidHostKey", err)
	}
	if _, err := g.Observe(hostKey("a.example", "", "SHA256:aa")); !errors.Is(err, impl.ErrInvalidHostKey) {
		t.Fatalf("blank algorithm error = %v, want ErrInvalidHostKey", err)
	}
	if _, err := g.Observe(hostKey("a.example", "ssh-ed25519", " ")); !errors.Is(err, impl.ErrInvalidHostKey) {
		t.Fatalf("blank fingerprint error = %v, want ErrInvalidHostKey", err)
	}
	verdict, err := g.Observe(hostKey("a.example", "ssh-dss", "SHA256:aa"))
	if err != nil {
		t.Fatalf("disallowed algorithm error = %v, want nil verdict", err)
	}
	if verdict != impl.VerdictAlgorithmRejected {
		t.Fatalf("disallowed algorithm verdict = %q, want %q", verdict, impl.VerdictAlgorithmRejected)
	}
	if got := g.HostCount(); got != 0 {
		t.Fatalf("host count = %d, want 0", got)
	}
}

func TestObserveFirstUsePinsKey(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	pin, ok := g.Lookup("a.example", "ssh-ed25519")
	if !ok || pin.Fingerprint != "SHA256:aa" {
		t.Fatalf("Lookup = %+v, %v; want fingerprint SHA256:aa", pin, ok)
	}
	if got := g.HostCount(); got != 1 {
		t.Fatalf("host count = %d, want 1", got)
	}
	stats := g.Stats()
	if stats.Pins != 1 || stats.Hosts != 1 {
		t.Fatalf("stats = %+v, want one host and one pin", stats)
	}
}

func TestObservePinnedKeyDoesNotDuplicate(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictPinned)
	if got := g.Stats().Pins; got != 1 {
		t.Fatalf("pin count = %d, want 1", got)
	}
	state, ok := g.HostState("a.example")
	if !ok || len(state.Pins) != 1 || len(state.Blocked) != 0 {
		t.Fatalf("host state = %+v, %v; want one pin and no blocked keys", state, ok)
	}
}

func TestObserveChangedKeyEntersPending(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictRotationPending)
	pin, ok := g.Lookup("a.example", "ssh-ed25519")
	if !ok || pin.Fingerprint != "SHA256:aa" {
		t.Fatalf("Lookup after change = %+v, %v; want the old pin", pin, ok)
	}
	state, ok := g.HostState("a.example")
	if !ok || state.Pending == nil || state.Pending.Fingerprint != "SHA256:bb" {
		t.Fatalf("host state = %+v, %v; want pending SHA256:bb", state, ok)
	}
	if got := g.Stats().Pending; got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestApproveRotationPromotesPendingKey(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictRotationPending)
	if _, err := g.ApproveRotation("a.example", "ssh-ed25519", "SHA256:cc"); !errors.Is(err, impl.ErrNoPendingRotation) {
		t.Fatalf("wrong approval error = %v, want ErrNoPendingRotation", err)
	}
	pin, err := g.ApproveRotation("a.example", "ssh-ed25519", "SHA256:bb")
	if err != nil {
		t.Fatalf("ApproveRotation failed: %v", err)
	}
	if pin.Fingerprint != "SHA256:bb" {
		t.Fatalf("approved pin = %+v, want SHA256:bb", pin)
	}
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictPinned)
	state, ok := g.HostState("a.example")
	if !ok || state.Pending != nil {
		t.Fatalf("host state after approval = %+v, %v; want no pending rotation", state, ok)
	}
}

func TestRejectRotationBlocksTheChangedKey(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictRotationPending)
	if err := g.RejectRotation("a.example", "ssh-ed25519", "SHA256:cc"); !errors.Is(err, impl.ErrNoPendingRotation) {
		t.Fatalf("wrong rejection error = %v, want ErrNoPendingRotation", err)
	}
	if err := g.RejectRotation("a.example", "ssh-ed25519", "SHA256:bb"); err != nil {
		t.Fatalf("RejectRotation failed: %v", err)
	}
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictBlocked)
	if err := g.RejectRotation("a.example", "ssh-ed25519", "SHA256:bb"); err != nil {
		t.Fatalf("idempotent RejectRotation failed: %v", err)
	}
	pin, ok := g.Lookup("a.example", "ssh-ed25519")
	if !ok || pin.Fingerprint != "SHA256:aa" {
		t.Fatalf("pin after rejection = %+v, %v; want the old pin", pin, ok)
	}
	if got := g.Stats().Blocked; got != 1 {
		t.Fatalf("blocked count = %d, want 1", got)
	}
}

func TestRevokeKeyTombstonesFingerprint(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	if err := g.RevokeKey("a.example", "SHA256:aa"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if pin, ok := g.Lookup("a.example", "ssh-ed25519"); ok {
		t.Fatalf("Lookup after revoke = %+v, want missing pin", pin)
	}
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictRevoked)
	if err := g.RevokeKey("a.example", "SHA256:aa"); err != nil {
		t.Fatalf("second RevokeKey failed: %v", err)
	}
	if got := g.Stats().Revoked; got != 1 {
		t.Fatalf("revoked count = %d, want 1", got)
	}
}

func TestObservePinsAlgorithmsIndependently(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-rsa", "SHA256:bb"), impl.VerdictFirstUse)
	if pin, ok := g.Lookup("a.example", "ssh-ed25519"); !ok || pin.Fingerprint != "SHA256:aa" {
		t.Fatalf("ed25519 pin = %+v, %v", pin, ok)
	}
	if pin, ok := g.Lookup("a.example", "ssh-rsa"); !ok || pin.Fingerprint != "SHA256:bb" {
		t.Fatalf("rsa pin = %+v, %v", pin, ok)
	}
	if got := g.HostCount(); got != 1 {
		t.Fatalf("host count = %d, want 1", got)
	}
	if got := g.Stats().Pins; got != 2 {
		t.Fatalf("pin count = %d, want 2", got)
	}
}

func TestKeyBudgetPerHost(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-rsa", "SHA256:bb"), impl.VerdictFirstUse)
	if _, err := g.Observe(hostKey("a.example", "ecdsa-sha2-nistp256", "SHA256:cc")); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("third algorithm error = %v, want ErrKeyBudget", err)
	}
}

func TestHostBudget(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("b.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictFirstUse)
	if _, err := g.Observe(hostKey("c.example", "ssh-ed25519", "SHA256:cc")); !errors.Is(err, impl.ErrHostBudget) {
		t.Fatalf("third host error = %v, want ErrHostBudget", err)
	}
	if got := g.HostCount(); got != 2 {
		t.Fatalf("host count = %d, want 2", got)
	}
}

func TestExplicitPinConflictsWithExistingKey(t *testing.T) {
	g := newHostGuard()
	if _, err := g.Pin(hostKey("a.example", "ssh-ed25519", "SHA256:aa")); err != nil {
		t.Fatalf("Pin failed: %v", err)
	}
	if _, err := g.Pin(hostKey("a.example", "ssh-ed25519", "SHA256:aa")); err != nil {
		t.Fatalf("idempotent Pin failed: %v", err)
	}
	if _, err := g.Pin(hostKey("a.example", "ssh-ed25519", "SHA256:bb")); !errors.Is(err, impl.ErrPinExists) {
		t.Fatalf("conflicting Pin error = %v, want ErrPinExists", err)
	}
	if _, err := g.Pin(hostKey("b.example", "ssh-rsa", "SHA256:cc")); err != nil {
		t.Fatalf("Pin on a new host failed: %v", err)
	}
}

func TestHostStateReportsAllLists(t *testing.T) {
	g := newHostGuard()
	if _, ok := g.HostState("missing.example"); ok {
		t.Fatal("HostState(missing.example) = found, want missing")
	}
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictRotationPending)
	if err := g.RejectRotation("a.example", "ssh-ed25519", "SHA256:bb"); err != nil {
		t.Fatalf("RejectRotation failed: %v", err)
	}
	if err := g.RevokeKey("a.example", "SHA256:aa"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	state, ok := g.HostState("a.example")
	if !ok {
		t.Fatal("HostState(a.example) not found")
	}
	if len(state.Pins) != 0 || state.Pending != nil {
		t.Fatalf("state = %+v, want no pins and no pending", state)
	}
	if len(state.Blocked) != 1 || state.Blocked[0] != "SHA256:bb" {
		t.Fatalf("blocked = %v, want [SHA256:bb]", state.Blocked)
	}
	if len(state.Revoked) != 1 || state.Revoked[0] != "SHA256:aa" {
		t.Fatalf("revoked = %v, want [SHA256:aa]", state.Revoked)
	}
}

func TestSnapshotRestorePinsAndPending(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("b.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("b.example", "ssh-ed25519", "SHA256:cc"), impl.VerdictRotationPending)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSSHHostKeyGuard(impl.HostKeyConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if pin, ok := restored.Lookup("a.example", "ssh-ed25519"); !ok || pin.Fingerprint != "SHA256:aa" {
		t.Fatalf("restored pin = %+v, %v; want SHA256:aa", pin, ok)
	}
	state, ok := restored.HostState("b.example")
	if !ok || state.Pending == nil || state.Pending.Fingerprint != "SHA256:cc" {
		t.Fatalf("restored pending = %+v, %v; want SHA256:cc", state, ok)
	}
	if got := restored.HostCount(); got != 2 {
		t.Fatalf("restored host count = %d, want 2", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if pin, ok := restored.Lookup("a.example", "ssh-ed25519"); !ok || pin.Fingerprint != "SHA256:aa" {
		t.Fatalf("failed restore cleared the pin: %+v, %v", pin, ok)
	}
}

func TestConcurrentFirstUsePinsOnce(t *testing.T) {
	g := newHostGuard()
	const workers = 20
	var wg sync.WaitGroup
	verdicts := make(chan impl.HostVerdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := g.Observe(hostKey("a.example", "ssh-ed25519", "SHA256:aa"))
			verdicts <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Observe failed: %v", err)
		}
	}
	firstUse := 0
	pinned := 0
	for verdict := range verdicts {
		switch verdict {
		case impl.VerdictFirstUse:
			firstUse++
		case impl.VerdictPinned:
			pinned++
		default:
			t.Fatalf("concurrent verdict = %q, want first-use or pinned", verdict)
		}
	}
	if firstUse != 1 || pinned != workers-1 {
		t.Fatalf("verdicts first-use=%d pinned=%d, want 1 and %d", firstUse, pinned, workers-1)
	}
	if got := g.Stats().Pins; got != 1 {
		t.Fatalf("pin count = %d, want 1", got)
	}
}

func TestRotationConflictKeepsFirstPending(t *testing.T) {
	g := newHostGuard()
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:aa"), impl.VerdictFirstUse)
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictRotationPending)
	if _, err := g.Observe(hostKey("a.example", "ssh-ed25519", "SHA256:cc")); !errors.Is(err, impl.ErrRotationConflict) {
		t.Fatalf("second pending error = %v, want ErrRotationConflict", err)
	}
	state, ok := g.HostState("a.example")
	if !ok || state.Pending == nil || state.Pending.Fingerprint != "SHA256:bb" {
		t.Fatalf("pending after conflict = %+v, %v; want SHA256:bb", state, ok)
	}
	mustObserve(t, g, hostKey("a.example", "ssh-ed25519", "SHA256:bb"), impl.VerdictRotationPending)
}
