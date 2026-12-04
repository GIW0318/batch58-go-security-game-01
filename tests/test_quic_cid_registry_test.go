package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-08"
)

var cidNow = time.Date(2026, 6, 3, 11, 15, 0, 0, time.UTC)

func newRegistry() *impl.QuicCIDRegistry {
	r := impl.NewQuicCIDRegistry(impl.CIDConfig{
		PeerID:         "peer-1",
		MaxActiveLocal: 4,
		MaxActivePeer:  4,
		ChallengeTTL:   30 * time.Second,
		BindingTTL:     2 * time.Minute,
	})
	r.SetNow(cidNow)
	return r
}

func path(addr string) impl.PathInfo {
	return impl.PathInfo{PeerID: "peer-1", RemoteAddr: addr}
}

func mustIssueLocal(t *testing.T, r *impl.QuicCIDRegistry, seq uint64, cid string) impl.LocalCID {
	t.Helper()
	rec, err := r.IssueLocal(seq, cid)
	if err != nil {
		t.Fatalf("IssueLocal(%d, %q) failed: %v", seq, cid, err)
	}
	return rec
}

func mustRegisterPeer(t *testing.T, r *impl.QuicCIDRegistry, seq, retire uint64, cid string) impl.PeerCID {
	t.Helper()
	rec, err := r.RegisterPeer(seq, retire, cid)
	if err != nil {
		t.Fatalf("RegisterPeer(%d, %d, %q) failed: %v", seq, retire, cid, err)
	}
	return rec
}

func mustChallenge(t *testing.T, r *impl.QuicCIDRegistry, cid, addr string) impl.RouteDecision {
	t.Helper()
	dec, err := r.RouteInbound(cid, path(addr))
	if err != nil {
		t.Fatalf("RouteInbound(%q, %q) failed: %v", cid, addr, err)
	}
	if dec.Action != impl.RouteChallenge || dec.Token == "" {
		t.Fatalf("RouteInbound(%q, %q) = %+v, want challenge with token", cid, addr, dec)
	}
	return dec
}

func TestIssueLocalValidationLookupAndCounts(t *testing.T) {
	r := newRegistry()
	if _, err := r.IssueLocal(1, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank cid error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := r.LookupLocal("cid-missing"); ok {
		t.Fatal("LookupLocal(cid-missing) = found, want missing")
	}
	rec := mustIssueLocal(t, r, 1, "cid-1")
	if rec.Seq != 1 || rec.Retired || !rec.IssuedAt.Equal(cidNow) {
		t.Fatalf("issued record = %+v, want seq 1 active at %v", rec, cidNow)
	}
	if got := r.ActiveLocalCount(); got != 1 {
		t.Fatalf("active local count = %d, want 1", got)
	}
	if _, err := r.IssueLocal(2, "cid-1"); !errors.Is(err, impl.ErrCIDExists) {
		t.Fatalf("duplicate cid error = %v, want ErrCIDExists", err)
	}
	got, ok := r.LookupLocal("cid-1")
	if !ok || got.Seq != 1 {
		t.Fatalf("LookupLocal(cid-1) = %+v, %v; want seq 1", got, ok)
	}
}

func TestIssueLocalRequiresIncreasingSeq(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 2, "cid-2")
	if _, err := r.IssueLocal(2, "cid-2b"); !errors.Is(err, impl.ErrSeqNotIncreasing) {
		t.Fatalf("equal seq error = %v, want ErrSeqNotIncreasing", err)
	}
	if _, err := r.IssueLocal(1, "cid-1"); !errors.Is(err, impl.ErrSeqNotIncreasing) {
		t.Fatalf("lower seq error = %v, want ErrSeqNotIncreasing", err)
	}
	if _, err := r.IssueLocal(3, "cid-3"); err != nil {
		t.Fatalf("higher seq failed: %v", err)
	}
}

func TestIssueLocalEnforcesActiveLimitAndFreesRetired(t *testing.T) {
	r := impl.NewQuicCIDRegistry(impl.CIDConfig{
		PeerID:         "peer-1",
		MaxActiveLocal: 2,
		MaxActivePeer:  4,
		ChallengeTTL:   30 * time.Second,
		BindingTTL:     2 * time.Minute,
	})
	r.SetNow(cidNow)
	mustIssueLocal(t, r, 1, "cid-1")
	mustIssueLocal(t, r, 2, "cid-2")
	if _, err := r.IssueLocal(3, "cid-3"); !errors.Is(err, impl.ErrLocalLimit) {
		t.Fatalf("over limit error = %v, want ErrLocalLimit", err)
	}
	if !r.RetireLocal("cid-1") {
		t.Fatal("RetireLocal(cid-1) = false, want true")
	}
	if got := r.ActiveLocalCount(); got != 1 {
		t.Fatalf("active count after retire = %d, want 1", got)
	}
	if _, err := r.IssueLocal(3, "cid-3"); err != nil {
		t.Fatalf("IssueLocal after retire failed: %v", err)
	}
	old, ok := r.LookupLocal("cid-1")
	if !ok || !old.Retired {
		t.Fatalf("retired record = %+v, %v; want retired", old, ok)
	}
}

func TestRegisterPeerRejectsBadRetirePriorTo(t *testing.T) {
	r := newRegistry()
	if _, err := r.RegisterPeer(2, 3, "peer-a"); !errors.Is(err, impl.ErrInvalidRetirePriorTo) {
		t.Fatalf("retire beyond seq error = %v, want ErrInvalidRetirePriorTo", err)
	}
	mustRegisterPeer(t, r, 2, 0, "peer-a")
	if _, err := r.AdvancePeerRetirePriorTo(2); err != nil {
		t.Fatalf("advance watermark failed: %v", err)
	}
	if _, err := r.RegisterPeer(3, 1, "peer-b"); !errors.Is(err, impl.ErrInvalidRetirePriorTo) {
		t.Fatalf("watermark decrease error = %v, want ErrInvalidRetirePriorTo", err)
	}
	if _, err := r.RegisterPeer(4, 0, "peer-c"); !errors.Is(err, impl.ErrInvalidRetirePriorTo) {
		t.Fatalf("register below watermark error = %v, want ErrInvalidRetirePriorTo", err)
	}
}

func TestRegisterPeerRetiresBelowWatermark(t *testing.T) {
	r := newRegistry()
	mustRegisterPeer(t, r, 1, 0, "peer-a")
	mustRegisterPeer(t, r, 2, 0, "peer-b")
	mustRegisterPeer(t, r, 3, 0, "peer-c")
	mustRegisterPeer(t, r, 4, 3, "peer-d")
	if got := r.ActivePeerCount(); got != 2 {
		t.Fatalf("active peer count = %d, want 2", got)
	}
	for _, cid := range []string{"peer-a", "peer-b"} {
		rec, ok := r.LookupPeer(cid)
		if !ok || !rec.Retired {
			t.Fatalf("peer %q = %+v, %v; want retired", cid, rec, ok)
		}
	}
	if _, err := r.RegisterPeer(5, 2, "peer-e"); !errors.Is(err, impl.ErrInvalidRetirePriorTo) {
		t.Fatalf("lower watermark error = %v, want ErrInvalidRetirePriorTo", err)
	}
	if _, err := r.RegisterPeer(2, 0, "peer-old"); !errors.Is(err, impl.ErrSeqNotIncreasing) {
		t.Fatalf("old seq error = %v, want ErrSeqNotIncreasing", err)
	}
}

func TestRegisterPeerEnforcesActiveLimitAtomically(t *testing.T) {
	r := impl.NewQuicCIDRegistry(impl.CIDConfig{
		PeerID:         "peer-1",
		MaxActiveLocal: 4,
		MaxActivePeer:  2,
		ChallengeTTL:   30 * time.Second,
		BindingTTL:     2 * time.Minute,
	})
	r.SetNow(cidNow)
	mustRegisterPeer(t, r, 1, 0, "peer-a")
	mustRegisterPeer(t, r, 2, 0, "peer-b")
	if _, err := r.RegisterPeer(3, 1, "peer-c"); !errors.Is(err, impl.ErrPeerLimit) {
		t.Fatalf("over limit error = %v, want ErrPeerLimit", err)
	}
	if got := r.ActivePeerCount(); got != 2 {
		t.Fatalf("active count after rejected register = %d, want 2", got)
	}
	if _, err := r.RegisterPeer(3, 3, "peer-c"); err != nil {
		t.Fatalf("retiring register failed: %v", err)
	}
	if got := r.ActivePeerCount(); got != 1 {
		t.Fatalf("active count after retiring register = %d, want 1", got)
	}
}

func TestRetireLocalAndPeerIdempotent(t *testing.T) {
	r := newRegistry()
	if r.RetireLocal("missing") || r.RetirePeer("missing") {
		t.Fatal("retiring unknown identifiers returned true")
	}
	mustIssueLocal(t, r, 1, "cid-1")
	mustRegisterPeer(t, r, 1, 0, "peer-a")
	if !r.RetireLocal("cid-1") {
		t.Fatal("first RetireLocal = false, want true")
	}
	if r.RetireLocal("cid-1") {
		t.Fatal("second RetireLocal = true, want false")
	}
	if !r.RetirePeer("peer-a") {
		t.Fatal("first RetirePeer = false, want true")
	}
	if r.RetirePeer("peer-a") {
		t.Fatal("second RetirePeer = true, want false")
	}
	if got := r.ActiveLocalCount(); got != 0 {
		t.Fatalf("active local count = %d, want 0", got)
	}
	if got := r.ActivePeerCount(); got != 0 {
		t.Fatalf("active peer count = %d, want 0", got)
	}
}

func TestRouteInboundRejectsUnknownRetiredAndMismatch(t *testing.T) {
	r := newRegistry()
	if _, err := r.RouteInbound("cid-missing", path("10.0.0.1:9000")); !errors.Is(err, impl.ErrUnknownCID) {
		t.Fatalf("unknown cid error = %v, want ErrUnknownCID", err)
	}
	mustIssueLocal(t, r, 1, "cid-1")
	if !r.RetireLocal("cid-1") {
		t.Fatal("retire failed")
	}
	if _, err := r.RouteInbound("cid-1", path("10.0.0.1:9000")); !errors.Is(err, impl.ErrCIDRetired) {
		t.Fatalf("retired cid error = %v, want ErrCIDRetired", err)
	}
	mustIssueLocal(t, r, 2, "cid-2")
	if _, err := r.RouteInbound("cid-2", impl.PathInfo{PeerID: "peer-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	other := impl.PathInfo{PeerID: "peer-2", RemoteAddr: "10.0.0.1:9000"}
	if _, err := r.RouteInbound("cid-2", other); !errors.Is(err, impl.ErrPeerMismatch) {
		t.Fatalf("peer mismatch error = %v, want ErrPeerMismatch", err)
	}
}

func TestRouteInboundChallengesFirstPath(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 1, "cid-1")
	dec := mustChallenge(t, r, "cid-1", "10.0.0.1:9000")
	if !dec.ExpiresAt.Equal(cidNow.Add(30 * time.Second)) {
		t.Fatalf("challenge expiry = %v, want %v", dec.ExpiresAt, cidNow.Add(30*time.Second))
	}
	if dec.CID != "cid-1" {
		t.Fatalf("challenge cid = %q, want cid-1", dec.CID)
	}
}

func TestConfirmPathBindsAndAllowsRouting(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 1, "cid-1")
	challenge := mustChallenge(t, r, "cid-1", "10.0.0.1:9000")
	confirmed, err := r.ConfirmPath(challenge.Token, path("10.0.0.1:9000"))
	if err != nil || !confirmed {
		t.Fatalf("ConfirmPath = %v, %v; want true, nil", confirmed, err)
	}
	dec, err := r.RouteInbound("cid-1", path("10.0.0.1:9000"))
	if err != nil {
		t.Fatalf("route after confirm failed: %v", err)
	}
	if dec.Action != impl.RouteAccept || dec.Token != "" {
		t.Fatalf("route after confirm = %+v, want accept", dec)
	}
	otherToken, err := r.ConfirmPath(challenge.Token, path("10.0.0.1:9000"))
	if err == nil || otherToken {
		t.Fatalf("reused token = %v, %v; want rejected", otherToken, err)
	}
}

func TestConfirmPathRejectsExpiredAndReused(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 1, "cid-1")
	challenge := mustChallenge(t, r, "cid-1", "10.0.0.1:9000")
	r.SetNow(cidNow.Add(30 * time.Second))
	if _, err := r.ConfirmPath(challenge.Token, path("10.0.0.1:9000")); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("expired token error = %v, want ErrChallengeExpired", err)
	}
	r.SetNow(cidNow)
	challenge = mustChallenge(t, r, "cid-1", "10.0.0.1:9000")
	if _, err := r.ConfirmPath(challenge.Token, path("10.0.0.2:9000")); !errors.Is(err, impl.ErrChallengeInvalid) {
		t.Fatalf("address mismatch error = %v, want ErrChallengeInvalid", err)
	}
	if _, err := r.ConfirmPath(challenge.Token, path("10.0.0.1:9000")); err != nil {
		t.Fatalf("valid confirm failed: %v", err)
	}
	if _, err := r.ConfirmPath(challenge.Token, path("10.0.0.1:9000")); !errors.Is(err, impl.ErrChallengeInvalid) {
		t.Fatalf("second confirm error = %v, want ErrChallengeInvalid", err)
	}
}

func TestRouteInboundMigratesOnlyAfterConfirm(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 1, "cid-1")
	first := mustChallenge(t, r, "cid-1", "10.0.0.1:9000")
	if _, err := r.ConfirmPath(first.Token, path("10.0.0.1:9000")); err != nil {
		t.Fatalf("confirm first path failed: %v", err)
	}
	moved := mustChallenge(t, r, "cid-1", "10.0.0.9:9100")
	oldPath, err := r.RouteInbound("cid-1", path("10.0.0.1:9000"))
	if err != nil {
		t.Fatalf("old path while migration pending failed: %v", err)
	}
	if oldPath.Action != impl.RouteAccept {
		t.Fatalf("old path action = %q, want accept before migration", oldPath.Action)
	}
	if _, err := r.ConfirmPath(moved.Token, path("10.0.0.9:9100")); err != nil {
		t.Fatalf("confirm moved path failed: %v", err)
	}
	newPath, err := r.RouteInbound("cid-1", path("10.0.0.9:9100"))
	if err != nil || newPath.Action != impl.RouteAccept {
		t.Fatalf("new path = %+v, %v; want accept", newPath, err)
	}
	if dec, err := r.RouteInbound("cid-1", path("10.0.0.1:9000")); err != nil || dec.Action != impl.RouteChallenge {
		t.Fatalf("old path after migration = %+v, %v; want challenge", dec, err)
	}
}

func TestConcurrentIssueLocalSingleWinner(t *testing.T) {
	r := newRegistry()
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.IssueLocal(1, "cid-race")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrSeqNotIncreasing), errors.Is(err, impl.ErrCIDExists):
		default:
			t.Fatalf("concurrent issue error = %v", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted issues = %d, want 1", accepted)
	}
	if got := r.ActiveLocalCount(); got != 1 {
		t.Fatalf("active local count = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesWatermarkAndBinding(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 1, "cid-1")
	challenge := mustChallenge(t, r, "cid-1", "10.0.0.1:9000")
	if _, err := r.ConfirmPath(challenge.Token, path("10.0.0.1:9000")); err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	mustRegisterPeer(t, r, 1, 0, "peer-a")
	mustRegisterPeer(t, r, 2, 2, "peer-b")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRegistry()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.IssueLocal(1, "cid-new"); !errors.Is(err, impl.ErrSeqNotIncreasing) {
		t.Fatalf("restored local seq error = %v, want ErrSeqNotIncreasing", err)
	}
	dec, err := restored.RouteInbound("cid-1", path("10.0.0.1:9000"))
	if err != nil || dec.Action != impl.RouteAccept {
		t.Fatalf("restored bound path = %+v, %v; want accept", dec, err)
	}
	if _, err := restored.AdvancePeerRetirePriorTo(0); !errors.Is(err, impl.ErrInvalidRetirePriorTo) {
		t.Fatalf("restored watermark error = %v, want ErrInvalidRetirePriorTo", err)
	}
	if got := restored.ActivePeerCount(); got != 1 {
		t.Fatalf("restored active peer count = %d, want 1", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newRegistry()
	mustIssueLocal(t, r, 1, "cid-1")
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := r.ActiveLocalCount(); got != 1 {
		t.Fatalf("active count after bad restore = %d, want 1", got)
	}
	if rec, ok := r.LookupLocal("cid-1"); !ok || rec.Retired {
		t.Fatalf("local after bad restore = %+v, %v; want active", rec, ok)
	}
}
