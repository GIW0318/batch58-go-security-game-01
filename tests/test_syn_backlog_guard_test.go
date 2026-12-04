package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-12"
)

var synNow = time.Date(2026, 6, 18, 9, 0, 0, 0, time.UTC)

func newSynGuard() *impl.SynBacklogGuard {
	g := impl.NewSynBacklogGuard(impl.SynGuardConfig{
		MaxHalfOpen:    4,
		MaxEstablished: 4,
		PerSourceLimit: 2,
		MaxChallenges:  3,
		HalfOpenTTL:    30 * time.Second,
	})
	g.SetNow(synNow)
	return g
}

func synRequest(addr, prefix string, port int) impl.SynRequest {
	return impl.SynRequest{
		SourceAddr:   addr,
		SourcePrefix: prefix,
		DestPort:     port,
		Sequence:     1000,
	}
}

func mustSyn(t *testing.T, g *impl.SynBacklogGuard, req impl.SynRequest) impl.SynDecision {
	t.Helper()
	dec, err := g.Syn(req)
	if err != nil {
		t.Fatalf("Syn(%+v) failed: %v", req, err)
	}
	return dec
}

func TestSynRejectsInvalidRequests(t *testing.T) {
	g := newSynGuard()
	if _, err := g.Syn(synRequest("", "10.0.0.0/24", 443)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Syn(synRequest("10.0.0.1", "", 443)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Syn(synRequest("10.0.0.1", "10.0.0.0/24", 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	dec := mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	if dec.Verdict != impl.VerdictHalfOpen || dec.EntryID == "" {
		t.Fatalf("fresh Syn = %+v, want half-open with entry", dec)
	}
}

func TestDuplicateSynKeepsOneEntry(t *testing.T) {
	g := newSynGuard()
	first := mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	second := mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	if first.Verdict != impl.VerdictHalfOpen || second.Verdict != impl.VerdictHalfOpen {
		t.Fatalf("verdicts = %q/%q, want half-open", first.Verdict, second.Verdict)
	}
	if first.EntryID != second.EntryID {
		t.Fatalf("entry ids = %q/%q, want same", first.EntryID, second.EntryID)
	}
	if got := g.HalfOpenCount(); got != 1 {
		t.Fatalf("HalfOpenCount() = %d, want 1", got)
	}
}

func TestPerSourceLimitChallengesThirdAttempt(t *testing.T) {
	g := newSynGuard()
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	mustSyn(t, g, synRequest("10.0.0.2", "10.0.0.0/24", 443))
	third := mustSyn(t, g, synRequest("10.0.0.3", "10.0.0.0/24", 443))
	if third.Verdict != impl.VerdictChallenge || third.Cookie == "" {
		t.Fatalf("third Syn = %+v, want challenge with cookie", third)
	}
	stats := g.SourceStats("10.0.0.0/24")
	if stats.HalfOpen != 2 || stats.Established != 0 {
		t.Fatalf("SourceStats = %+v, want two half-open", stats)
	}
}

func TestGlobalCapsChallengeThenDrop(t *testing.T) {
	g := impl.NewSynBacklogGuard(impl.SynGuardConfig{
		MaxHalfOpen:    2,
		MaxEstablished: 4,
		PerSourceLimit: 10,
		MaxChallenges:  1,
		HalfOpenTTL:    30 * time.Second,
	})
	g.SetNow(synNow)
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	mustSyn(t, g, synRequest("10.0.1.1", "10.0.1.0/24", 443))
	third := mustSyn(t, g, synRequest("10.0.2.1", "10.0.2.0/24", 443))
	if third.Verdict != impl.VerdictChallenge {
		t.Fatalf("third Syn = %+v, want challenge when half-open full", third)
	}
	fourth := mustSyn(t, g, synRequest("10.0.3.1", "10.0.3.0/24", 443))
	if fourth.Verdict != impl.VerdictDrop || fourth.Reason != "challenge" {
		t.Fatalf("fourth Syn = %+v, want drop for exhausted challenge budget", fourth)
	}
	if got := g.HalfOpenCount(); got != 2 {
		t.Fatalf("HalfOpenCount() = %d, want 2", got)
	}
	if got := g.Stats().Drops; got != 1 {
		t.Fatalf("Stats().Drops = %d, want 1", got)
	}
}

func TestChallengeCookieIsReusedForSameKey(t *testing.T) {
	g := impl.NewSynBacklogGuard(impl.SynGuardConfig{
		MaxHalfOpen:    4,
		MaxEstablished: 4,
		PerSourceLimit: 1,
		MaxChallenges:  3,
		HalfOpenTTL:    30 * time.Second,
	})
	g.SetNow(synNow)
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	first := mustSyn(t, g, synRequest("10.0.0.2", "10.0.0.0/24", 443))
	second := mustSyn(t, g, synRequest("10.0.0.2", "10.0.0.0/24", 443))
	if first.Verdict != impl.VerdictChallenge || second.Verdict != impl.VerdictChallenge {
		t.Fatalf("verdicts = %q/%q, want challenge", first.Verdict, second.Verdict)
	}
	if first.Cookie == "" || first.Cookie != second.Cookie {
		t.Fatalf("cookies = %q/%q, want same non-empty cookie", first.Cookie, second.Cookie)
	}
	if got := g.Stats().Challenges; got != 1 {
		t.Fatalf("Stats().Challenges = %d, want 1", got)
	}
}

func TestAckPromotesHalfOpenEntry(t *testing.T) {
	g := newSynGuard()
	dec := mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	res, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.1", DestPort: 443})
	if err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	if !res.Established || res.EntryID != dec.EntryID {
		t.Fatalf("Ack result = %+v, want established entry %q", res, dec.EntryID)
	}
	if got := g.HalfOpenCount(); got != 0 {
		t.Fatalf("HalfOpenCount() = %d, want 0", got)
	}
	if got := g.EstablishedCount(); got != 1 {
		t.Fatalf("EstablishedCount() = %d, want 1", got)
	}
}

func TestAckRejectsUnknownConnection(t *testing.T) {
	g := newSynGuard()
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.9", DestPort: 443}); !errors.Is(err, impl.ErrNoHalfOpen) {
		t.Fatalf("unknown Ack error = %v, want ErrNoHalfOpen", err)
	}
	if got := g.EstablishedCount(); got != 0 {
		t.Fatalf("EstablishedCount() = %d, want 0", got)
	}
}

func TestAckValidatesChallengeCookie(t *testing.T) {
	g := impl.NewSynBacklogGuard(impl.SynGuardConfig{
		MaxHalfOpen:    4,
		MaxEstablished: 4,
		PerSourceLimit: 1,
		MaxChallenges:  3,
		HalfOpenTTL:    30 * time.Second,
	})
	g.SetNow(synNow)
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	challenge := mustSyn(t, g, synRequest("10.0.0.2", "10.0.0.0/24", 443))
	if challenge.Cookie == "" {
		t.Fatal("challenge cookie is empty")
	}
	res, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.2", DestPort: 443, Cookie: challenge.Cookie})
	if err != nil {
		t.Fatalf("challenge Ack failed: %v", err)
	}
	if !res.Established {
		t.Fatalf("challenge Ack result = %+v, want established", res)
	}
	if got := g.EstablishedCount(); got != 1 {
		t.Fatalf("EstablishedCount() = %d, want 1", got)
	}
	if got := g.Stats().Challenges; got != 0 {
		t.Fatalf("Stats().Challenges = %d, want 0", got)
	}
}

func TestAckRejectsBadCookieAndKeepsChallenge(t *testing.T) {
	g := impl.NewSynBacklogGuard(impl.SynGuardConfig{
		MaxHalfOpen:    4,
		MaxEstablished: 4,
		PerSourceLimit: 1,
		MaxChallenges:  3,
		HalfOpenTTL:    30 * time.Second,
	})
	g.SetNow(synNow)
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	challenge := mustSyn(t, g, synRequest("10.0.0.2", "10.0.0.0/24", 443))
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.2", DestPort: 443, Cookie: "wrong"}); !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("bad cookie error = %v, want ErrCookieMismatch", err)
	}
	if got := g.EstablishedCount(); got != 0 {
		t.Fatalf("EstablishedCount() = %d, want 0", got)
	}
	if got := g.Stats().Challenges; got != 1 {
		t.Fatalf("Stats().Challenges = %d, want 1", got)
	}
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.2", DestPort: 443, Cookie: challenge.Cookie}); err != nil {
		t.Fatalf("valid cookie Ack after mismatch failed: %v", err)
	}
}

func TestEstablishedLimitRejectsPromotion(t *testing.T) {
	g := impl.NewSynBacklogGuard(impl.SynGuardConfig{
		MaxHalfOpen:    4,
		MaxEstablished: 1,
		PerSourceLimit: 2,
		MaxChallenges:  3,
		HalfOpenTTL:    30 * time.Second,
	})
	g.SetNow(synNow)
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.1", DestPort: 443}); err != nil {
		t.Fatalf("first Ack failed: %v", err)
	}
	mustSyn(t, g, synRequest("10.0.1.1", "10.0.1.0/24", 443))
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.0.1.1", DestPort: 443}); !errors.Is(err, impl.ErrEstablishedLimit) {
		t.Fatalf("second Ack error = %v, want ErrEstablishedLimit", err)
	}
	if got := g.EstablishedCount(); got != 1 {
		t.Fatalf("EstablishedCount() = %d, want 1", got)
	}
}

func TestSweepExpiredRemovesStaleHalfOpen(t *testing.T) {
	g := newSynGuard()
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	g.SetNow(synNow.Add(31 * time.Second))
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired() = %d, want 1", got)
	}
	if got := g.HalfOpenCount(); got != 0 {
		t.Fatalf("HalfOpenCount() after sweep = %d, want 0", got)
	}
}

func TestCloseReleasesEstablishedConnection(t *testing.T) {
	g := newSynGuard()
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.0.0.1", DestPort: 443}); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	if ok := g.Close("10.0.0.1", 443); !ok {
		t.Fatal("Close existing connection = false, want true")
	}
	if got := g.EstablishedCount(); got != 0 {
		t.Fatalf("EstablishedCount() = %d, want 0", got)
	}
	if ok := g.Close("10.0.0.1", 443); ok {
		t.Fatal("second Close = true, want false")
	}
}

func TestConcurrentSynKeepsSingleEntry(t *testing.T) {
	g := newSynGuard()
	const workers = 32
	var wg sync.WaitGroup
	decisions := make(chan impl.SynDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dec, err := g.Syn(synRequest("10.0.0.7", "10.0.0.0/24", 8443))
			decisions <- dec
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Syn error = %v", err)
		}
	}
	entryID := ""
	for dec := range decisions {
		if dec.Verdict != impl.VerdictHalfOpen || dec.EntryID == "" {
			t.Fatalf("concurrent Syn decision = %+v, want half-open", dec)
		}
		if entryID == "" {
			entryID = dec.EntryID
		} else if dec.EntryID != entryID {
			t.Fatalf("entry ids = %q/%q, want same", entryID, dec.EntryID)
		}
	}
	if got := g.HalfOpenCount(); got != 1 {
		t.Fatalf("HalfOpenCount() = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesTables(t *testing.T) {
	g := newSynGuard()
	mustSyn(t, g, synRequest("10.1.0.1", "10.1.0.0/24", 443))
	mustSyn(t, g, synRequest("10.2.0.1", "10.2.0.0/24", 443))
	if _, err := g.Ack(impl.AckProof{SourceAddr: "10.1.0.1", DestPort: 443}); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSynGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.HalfOpenCount(); got != 1 {
		t.Fatalf("restored HalfOpenCount() = %d, want 1", got)
	}
	if got := restored.EstablishedCount(); got != 1 {
		t.Fatalf("restored EstablishedCount() = %d, want 1", got)
	}
	stats := restored.SourceStats("10.2.0.0/24")
	if stats.HalfOpen != 1 || stats.Established != 0 {
		t.Fatalf("restored SourceStats = %+v, want one half-open", stats)
	}
	if _, err := restored.Ack(impl.AckProof{SourceAddr: "10.2.0.1", DestPort: 443}); err != nil {
		t.Fatalf("restored Ack failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newSynGuard()
	mustSyn(t, g, synRequest("10.0.0.1", "10.0.0.0/24", 443))
	if err := g.Restore([]byte("not-a-backlog")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.HalfOpenCount(); got != 1 {
		t.Fatalf("HalfOpenCount() after bad restore = %d, want 1", got)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
}
