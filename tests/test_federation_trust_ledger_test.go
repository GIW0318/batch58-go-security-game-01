package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-15"
)

var trustNow = time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)

func newFederationLedger() *impl.FederationTrustLedger {
	l := impl.NewFederationTrustLedger(impl.FederationConfig{
		MaxChainDepth: 5,
		MaxStatements: 20,
		MaxMarks:      20,
	})
	l.SetNow(trustNow)
	return l
}

func addAnchor(t *testing.T, l *impl.FederationTrustLedger, id string, priority int, ttl time.Duration) {
	t.Helper()
	if err := l.AddAnchor(impl.AnchorSpec{EntityID: id, Priority: priority, ExpiresAt: trustNow.Add(ttl)}); err != nil {
		t.Fatalf("AddAnchor(%q) failed: %v", id, err)
	}
}

func addStatement(t *testing.T, l *impl.FederationTrustLedger, issuer, subject string, generation int64, ttl time.Duration) {
	t.Helper()
	if err := l.AddStatement(impl.StatementSpec{Issuer: issuer, Subject: subject, Generation: generation, ExpiresAt: trustNow.Add(ttl)}); err != nil {
		t.Fatalf("AddStatement(%q -> %q) failed: %v", issuer, subject, err)
	}
}

func addTrustMark(t *testing.T, l *impl.FederationTrustLedger, issuer, subject, mark string, ttl time.Duration) {
	t.Helper()
	if err := l.AddTrustMark(impl.TrustMarkSpec{Issuer: issuer, Subject: subject, Mark: mark, ExpiresAt: trustNow.Add(ttl)}); err != nil {
		t.Fatalf("AddTrustMark(%q -> %q/%q) failed: %v", issuer, subject, mark, err)
	}
}

func mustResolve(t *testing.T, l *impl.FederationTrustLedger, subject, mark string) impl.TrustChain {
	t.Helper()
	chain, err := l.Resolve(subject, mark)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", subject, mark, err)
	}
	return chain
}

func TestAddAnchorRejectsInvalidAndDuplicate(t *testing.T) {
	l := newFederationLedger()
	if err := l.AddAnchor(impl.AnchorSpec{EntityID: "", Priority: 0, ExpiresAt: trustNow.Add(time.Hour)}); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("blank anchor error = %v, want ErrInvalidEntity", err)
	}
	if err := l.AddAnchor(impl.AnchorSpec{EntityID: "anchor-a", Priority: -1, ExpiresAt: trustNow.Add(time.Hour)}); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("negative priority error = %v, want ErrInvalidEntity", err)
	}
	if err := l.AddAnchor(impl.AnchorSpec{EntityID: "anchor-a", Priority: 0, ExpiresAt: trustNow}); !errors.Is(err, impl.ErrInvalidEntity) {
		t.Fatalf("expired anchor error = %v, want ErrInvalidEntity", err)
	}
	addAnchor(t, l, "anchor-a", 1, time.Hour)
	if err := l.AddAnchor(impl.AnchorSpec{EntityID: "anchor-a", Priority: 0, ExpiresAt: trustNow.Add(2 * time.Hour)}); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("duplicate anchor error = %v, want ErrAnchorExists", err)
	}
}

func TestAddStatementRejectsInvalid(t *testing.T) {
	l := newFederationLedger()
	invalid := []impl.StatementSpec{
		{Issuer: "", Subject: "leaf", Generation: 1, ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "anchor", Subject: "", Generation: 1, ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "same", Subject: "same", Generation: 1, ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "anchor", Subject: "leaf", Generation: 0, ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "anchor", Subject: "leaf", Generation: 1, ExpiresAt: trustNow},
	}
	for i, spec := range invalid {
		if err := l.AddStatement(spec); !errors.Is(err, impl.ErrInvalidStatement) {
			t.Fatalf("invalid statement %d error = %v, want ErrInvalidStatement", i, err)
		}
	}
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf", 1, time.Hour)
	if got := l.StatementCount(); got != 1 {
		t.Fatalf("statement count = %d, want 1", got)
	}
}

func TestStatementGenerationMonotonic(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf", 2, time.Hour)
	if err := l.AddStatement(impl.StatementSpec{Issuer: "anchor", Subject: "leaf", Generation: 1, ExpiresAt: trustNow.Add(time.Hour)}); !errors.Is(err, impl.ErrStaleStatement) {
		t.Fatalf("older generation error = %v, want ErrStaleStatement", err)
	}
	if err := l.AddStatement(impl.StatementSpec{Issuer: "anchor", Subject: "leaf", Generation: 2, ExpiresAt: trustNow.Add(2 * time.Hour)}); !errors.Is(err, impl.ErrStaleStatement) {
		t.Fatalf("equal generation error = %v, want ErrStaleStatement", err)
	}
	addStatement(t, l, "anchor", "leaf", 3, 2*time.Hour)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- l.AddStatement(impl.StatementSpec{Issuer: "anchor", Subject: "leaf", Generation: 4, ExpiresAt: trustNow.Add(3 * time.Hour)})
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	stale := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrStaleStatement):
			stale++
		default:
			t.Fatalf("concurrent statement error = %v, want nil or ErrStaleStatement", err)
		}
	}
	if success != 1 || stale != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d stale, want 1 / %d", success, stale, workers-1)
	}
	if got := l.StatementCount(); got != 1 {
		t.Fatalf("statement count after concurrent add = %d, want 1", got)
	}
}

func TestStatementBudget(t *testing.T) {
	l := impl.NewFederationTrustLedger(impl.FederationConfig{
		MaxChainDepth: 5,
		MaxStatements: 2,
		MaxMarks:      5,
	})
	l.SetNow(trustNow)
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf-a", 1, time.Hour)
	addStatement(t, l, "anchor", "leaf-b", 1, time.Hour)
	if err := l.AddStatement(impl.StatementSpec{Issuer: "anchor", Subject: "leaf-c", Generation: 1, ExpiresAt: trustNow.Add(time.Hour)}); !errors.Is(err, impl.ErrStatementBudget) {
		t.Fatalf("statement budget error = %v, want ErrStatementBudget", err)
	}
	addStatement(t, l, "anchor", "leaf-a", 2, time.Hour)
	if got := l.StatementCount(); got != 2 {
		t.Fatalf("statement count at budget = %d, want 2", got)
	}
}

func TestTrustMarkValidationAndBudget(t *testing.T) {
	l := impl.NewFederationTrustLedger(impl.FederationConfig{
		MaxChainDepth: 5,
		MaxStatements: 10,
		MaxMarks:      2,
	})
	l.SetNow(trustNow)
	invalid := []impl.TrustMarkSpec{
		{Issuer: "", Subject: "leaf", Mark: "m", ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "anchor", Subject: "", Mark: "m", ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "anchor", Subject: "leaf", Mark: "", ExpiresAt: trustNow.Add(time.Hour)},
		{Issuer: "anchor", Subject: "leaf", Mark: "m", ExpiresAt: trustNow},
	}
	for i, spec := range invalid {
		if err := l.AddTrustMark(spec); !errors.Is(err, impl.ErrInvalidMark) {
			t.Fatalf("invalid mark %d error = %v, want ErrInvalidMark", i, err)
		}
	}
	addTrustMark(t, l, "anchor", "leaf", "m1", time.Hour)
	if err := l.AddTrustMark(impl.TrustMarkSpec{Issuer: "anchor", Subject: "leaf", Mark: "m1", ExpiresAt: trustNow.Add(2 * time.Hour)}); !errors.Is(err, impl.ErrMarkExists) {
		t.Fatalf("duplicate mark error = %v, want ErrMarkExists", err)
	}
	addTrustMark(t, l, "anchor", "leaf-b", "m1", time.Hour)
	if err := l.AddTrustMark(impl.TrustMarkSpec{Issuer: "anchor", Subject: "leaf-c", Mark: "m2", ExpiresAt: trustNow.Add(time.Hour)}); !errors.Is(err, impl.ErrMarkBudget) {
		t.Fatalf("mark budget error = %v, want ErrMarkBudget", err)
	}
}

func TestResolveDirectAnchor(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	chain := mustResolve(t, l, "anchor", "")
	if chain.Leaf != "anchor" || chain.Anchor != "anchor" || chain.Depth != 0 || len(chain.Links) != 0 {
		t.Fatalf("direct anchor chain = %+v, want leaf/anchor with zero links", chain)
	}
}

func TestResolveSingleLink(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf", 3, time.Hour)
	chain := mustResolve(t, l, "leaf", "")
	if chain.Leaf != "leaf" || chain.Anchor != "anchor" || chain.Depth != 1 || len(chain.Links) != 1 {
		t.Fatalf("single link chain = %+v, want one link to anchor", chain)
	}
	link := chain.Links[0]
	if link.Issuer != "anchor" || link.Subject != "leaf" || link.Generation != 3 {
		t.Fatalf("link = %+v, want anchor -> leaf generation 3", link)
	}
}

func TestResolveUnknownEntity(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	if _, err := l.Resolve("ghost", ""); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("unknown entity error = %v, want ErrNoTrustPath", err)
	}
}

func TestResolveExpiredStatement(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf", 1, 10*time.Second)
	l.SetNow(trustNow.Add(11 * time.Second))
	if _, err := l.Resolve("leaf", ""); !errors.Is(err, impl.ErrExpiredStatement) {
		t.Fatalf("expired statement error = %v, want ErrExpiredStatement", err)
	}
}

func TestResolveChainDepth(t *testing.T) {
	l := impl.NewFederationTrustLedger(impl.FederationConfig{
		MaxChainDepth: 1,
		MaxStatements: 10,
		MaxMarks:      10,
	})
	l.SetNow(trustNow)
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "middle", 1, time.Hour)
	addStatement(t, l, "middle", "leaf", 1, time.Hour)
	if _, err := l.Resolve("leaf", ""); !errors.Is(err, impl.ErrChainDepth) {
		t.Fatalf("chain depth error = %v, want ErrChainDepth", err)
	}
}

func TestResolveShortestPath(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor-x", 2, time.Hour)
	addAnchor(t, l, "anchor-y", 1, time.Hour)
	addStatement(t, l, "anchor-x", "leaf", 1, time.Hour)
	addStatement(t, l, "anchor-y", "middle", 1, time.Hour)
	addStatement(t, l, "middle", "leaf", 1, time.Hour)
	chain := mustResolve(t, l, "leaf", "")
	if chain.Anchor != "anchor-x" || chain.Depth != 1 {
		t.Fatalf("chain = %+v, want shorter anchor-x path of depth 1", chain)
	}
}

func TestResolveAnchorPriority(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor-p", 2, time.Hour)
	addAnchor(t, l, "anchor-q", 1, time.Hour)
	addStatement(t, l, "anchor-p", "leaf", 1, time.Hour)
	addStatement(t, l, "anchor-q", "leaf", 1, time.Hour)
	chain := mustResolve(t, l, "leaf", "")
	if chain.Anchor != "anchor-q" || chain.Depth != 1 {
		t.Fatalf("chain = %+v, want higher priority anchor-q", chain)
	}
}

func TestResolveRevokedEntities(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "middle", 1, time.Hour)
	addStatement(t, l, "middle", "leaf", 1, time.Hour)
	mustResolve(t, l, "leaf", "")
	if got := l.RevokeEntity("middle"); got != 2 {
		t.Fatalf("RevokeEntity(middle) = %d, want 2", got)
	}
	if got := l.RevokeEntity("middle"); got != 0 {
		t.Fatalf("second RevokeEntity(middle) = %d, want 0", got)
	}
	if _, err := l.Resolve("leaf", ""); !errors.Is(err, impl.ErrNoTrustPath) {
		t.Fatalf("revoked intermediate error = %v, want ErrNoTrustPath", err)
	}
	if got := l.RevokeEntity("leaf"); got != 1 {
		t.Fatalf("RevokeEntity(leaf) = %d, want 1", got)
	}
	if _, err := l.Resolve("leaf", ""); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("revoked leaf error = %v, want ErrRevoked", err)
	}
}

func TestResolveRequiredMark(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf", 1, time.Hour)
	addTrustMark(t, l, "off-chain", "leaf", "verified", time.Hour)
	if _, err := l.Resolve("leaf", "verified"); !errors.Is(err, impl.ErrMarkMissing) {
		t.Fatalf("off-chain mark error = %v, want ErrMarkMissing", err)
	}
	addTrustMark(t, l, "anchor", "leaf", "verified", time.Hour)
	chain := mustResolve(t, l, "leaf", "verified")
	if len(chain.Marks) != 1 || chain.Marks[0] != "verified" {
		t.Fatalf("chain marks = %+v, want verified", chain.Marks)
	}
}

func TestRevokeSweepAndSnapshot(t *testing.T) {
	l := newFederationLedger()
	addAnchor(t, l, "anchor", 0, time.Hour)
	addStatement(t, l, "anchor", "leaf", 1, time.Hour)
	addTrustMark(t, l, "anchor", "leaf", "m", time.Hour)
	if got := l.RevokeEntity("leaf"); got != 1 {
		t.Fatalf("RevokeEntity(leaf) = %d, want 1", got)
	}
	if got := l.RevokeEntity("leaf"); got != 0 {
		t.Fatalf("second RevokeEntity(leaf) = %d, want 0", got)
	}
	if _, err := l.Resolve("leaf", ""); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("revoked resolve error = %v, want ErrRevoked", err)
	}
	if got := l.SweepExpired(); got != 0 {
		t.Fatalf("SweepExpired before expiry = %d, want 0", got)
	}
	l.SetNow(trustNow.Add(time.Hour + time.Second))
	if got := l.SweepExpired(); got != 3 {
		t.Fatalf("SweepExpired after expiry = %d, want 3", got)
	}
	if status, ok := l.Status("leaf"); !ok || !status.Revoked {
		t.Fatalf("status after sweep = %+v, %v; want revoked tombstone", status, ok)
	}

	source := newFederationLedger()
	addAnchor(t, source, "anchor-2", 0, 2*time.Hour)
	addStatement(t, source, "anchor-2", "leaf-2", 2, 2*time.Hour)
	addTrustMark(t, source, "anchor-2", "leaf-2", "trusted", 90*time.Minute)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFederationLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(trustNow)
	chain := mustResolve(t, restored, "leaf-2", "trusted")
	if chain.Anchor != "anchor-2" || chain.Depth != 1 || len(chain.Marks) != 1 {
		t.Fatalf("restored chain = %+v, want anchor-2 depth 1 with mark", chain)
	}
	if err := restored.Restore([]byte("broken-federation-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if chain := mustResolve(t, restored, "leaf-2", "trusted"); chain.Anchor != "anchor-2" {
		t.Fatalf("chain after bad restore = %+v, want anchor-2", chain)
	}
}
