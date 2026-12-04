package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-auth-18"
)

var screenNow = time.Date(2026, 6, 3, 11, 0, 0, 0, time.UTC)

func newScreeningGate() *impl.CredentialScreeningGate {
	g := impl.NewCredentialScreeningGate(impl.ScreeningConfig{
		PrefixLength:        8,
		MatchThreshold:      3,
		TicketTTL:           10 * time.Minute,
		MaxTicketsPerTenant: 4,
		MaxShards:           3,
	})
	g.SetNow(screenNow)
	return g
}

func digestParts(secret string) (string, string) {
	sum := sha256.Sum256([]byte(secret))
	full := hex.EncodeToString(sum[:])
	return full[:8], full[8:]
}

func shardFor(secret string, count int) impl.CorpusShard {
	prefix, suffix := digestParts(secret)
	return impl.CorpusShard{
		Prefix:     prefix,
		Generation: 1,
		Entries:    map[string]int{suffix: count},
	}
}

func shardWithEntry(prefix, suffix string, generation uint64, count int) impl.CorpusShard {
	return impl.CorpusShard{
		Prefix:     prefix,
		Generation: generation,
		Entries:    map[string]int{suffix: count},
	}
}

func loadShard(t *testing.T, g *impl.CredentialScreeningGate, shard impl.CorpusShard) {
	t.Helper()
	if err := g.LoadShard(shard); err != nil {
		t.Fatalf("LoadShard(%q) failed: %v", shard.Prefix, err)
	}
}

func screenSecret(t *testing.T, g *impl.CredentialScreeningGate, tenant, principal, secret, requestID string, generation uint64) impl.ScreeningTicket {
	t.Helper()
	ticket, err := g.Screen(impl.ScreeningRequest{
		TenantID:         tenant,
		PrincipalID:      principal,
		Secret:           secret,
		CorpusGeneration: generation,
		RequestID:        requestID,
	})
	if err != nil {
		t.Fatalf("Screen(%q) failed: %v", requestID, err)
	}
	return ticket
}

func TestLoadShardValidatesPrefixAndEntries(t *testing.T) {
	g := newScreeningGate()
	prefix, suffix := digestParts("secret-a")
	if err := g.LoadShard(shardWithEntry("XYZ", suffix, 1, 1)); !errors.Is(err, impl.ErrShardInvalid) {
		t.Fatalf("bad hex prefix error = %v, want ErrShardInvalid", err)
	}
	if err := g.LoadShard(shardWithEntry("1234", suffix, 1, 1)); !errors.Is(err, impl.ErrShardInvalid) {
		t.Fatalf("short prefix error = %v, want ErrShardInvalid", err)
	}
	if err := g.LoadShard(shardWithEntry(prefix, suffix, 0, 1)); !errors.Is(err, impl.ErrShardInvalid) {
		t.Fatalf("zero generation error = %v, want ErrShardInvalid", err)
	}
	if err := g.LoadShard(shardWithEntry(prefix, "short", 1, 1)); !errors.Is(err, impl.ErrShardInvalid) {
		t.Fatalf("bad suffix error = %v, want ErrShardInvalid", err)
	}
	if err := g.LoadShard(shardWithEntry(prefix, suffix, 1, 0)); !errors.Is(err, impl.ErrShardInvalid) {
		t.Fatalf("zero count error = %v, want ErrShardInvalid", err)
	}
	loadShard(t, g, shardWithEntry(prefix, suffix, 1, 2))
	info, ok := g.ShardStatus(prefix)
	if !ok || info.Generation != 1 || info.EntryCount != 1 {
		t.Fatalf("ShardStatus = %+v, %v; want generation 1 with one entry", info, ok)
	}
	if got := g.ShardCount(); got != 1 {
		t.Fatalf("ShardCount = %d, want 1", got)
	}
}

func TestLoadShardRequiresNewerGeneration(t *testing.T) {
	g := newScreeningGate()
	prefix, suffix := digestParts("secret-a")
	loadShard(t, g, shardWithEntry(prefix, suffix, 5, 1))
	if err := g.LoadShard(shardWithEntry(prefix, suffix, 4, 1)); !errors.Is(err, impl.ErrShardStale) {
		t.Fatalf("lower generation error = %v, want ErrShardStale", err)
	}
	info, _ := g.ShardStatus(prefix)
	if info.Generation != 5 {
		t.Fatalf("generation after rejected load = %d, want 5", info.Generation)
	}
}

func TestShardBudgetRejectsExtraPrefix(t *testing.T) {
	g := newScreeningGate()
	for _, prefix := range []string{"aaaaaaaa", "bbbbbbbb", "cccccccc"} {
		loadShard(t, g, shardWithEntry(prefix, strings.Repeat("ab", 28), uint64(1), 1))
	}
	if err := g.LoadShard(shardWithEntry("dddddddd", strings.Repeat("cd", 28), 1, 1)); !errors.Is(err, impl.ErrShardBudget) {
		t.Fatalf("over shard budget error = %v, want ErrShardBudget", err)
	}
	if got := g.ShardCount(); got != 3 {
		t.Fatalf("ShardCount = %d, want 3", got)
	}
}

func TestScreenIssuesTicketForCleanSecret(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("clean-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("12", 28), 2, 1))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "clean-secret", "req-1", 2)
	wantPrefix, wantSuffix := digestParts("clean-secret")
	if ticket.Prefix != wantPrefix || ticket.Suffix != wantSuffix {
		t.Fatalf("ticket parts = %q/%q, want %q/%q", ticket.Prefix, ticket.Suffix, wantPrefix, wantSuffix)
	}
	if ticket.Status != impl.TicketPending || ticket.Generation != 2 {
		t.Fatalf("ticket = %+v, want pending at generation 2", ticket)
	}
	if !ticket.ExpiresAt.Equal(screenNow.Add(10 * time.Minute)) {
		t.Fatalf("ticket expiry = %v, want %v", ticket.ExpiresAt, screenNow.Add(10*time.Minute))
	}
	if ticket.TenantID != "tenant-1" || ticket.PrincipalID != "principal-1" {
		t.Fatalf("ticket binding = %+v, want tenant-1/principal-1", ticket)
	}
	if got := g.TenantTicketCount("tenant-1"); got != 1 {
		t.Fatalf("TenantTicketCount = %d, want 1", got)
	}
}

func TestScreenBlocksCompromisedSecretAtThreshold(t *testing.T) {
	g := newScreeningGate()
	loadShard(t, g, shardFor("leaked-secret", 3))
	if _, err := g.Screen(impl.ScreeningRequest{TenantID: "tenant-1", PrincipalID: "principal-1", Secret: "leaked-secret", CorpusGeneration: 1, RequestID: "req-leak"}); !errors.Is(err, impl.ErrCredentialCompromised) {
		t.Fatalf("compromised error = %v, want ErrCredentialCompromised", err)
	}
	if got := g.TenantTicketCount("tenant-1"); got != 0 {
		t.Fatalf("tenant tickets after block = %d, want 0", got)
	}
	if got := g.Stats().BlockedScreens; got != 1 {
		t.Fatalf("BlockedScreens = %d, want 1", got)
	}
}

func TestScreenAllowsCountBelowThreshold(t *testing.T) {
	g := newScreeningGate()
	loadShard(t, g, shardFor("weak-secret", 2))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "weak-secret", "req-below", 1)
	if ticket.TicketID == "" || ticket.Status != impl.TicketPending {
		t.Fatalf("ticket = %+v, want pending with id", ticket)
	}
}

func TestScreenRequiresLoadedShard(t *testing.T) {
	g := newScreeningGate()
	if _, err := g.Screen(impl.ScreeningRequest{TenantID: "tenant-1", PrincipalID: "principal-1", Secret: "no-shard", CorpusGeneration: 1, RequestID: "req-1"}); !errors.Is(err, impl.ErrShardUnavailable) {
		t.Fatalf("missing shard error = %v, want ErrShardUnavailable", err)
	}
	prefix, _ := digestParts("no-shard")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("34", 28), 1, 1))
	if _, err := g.Screen(impl.ScreeningRequest{TenantID: "tenant-1", PrincipalID: "principal-1", Secret: "no-shard", CorpusGeneration: 2, RequestID: "req-2"}); !errors.Is(err, impl.ErrShardUnavailable) {
		t.Fatalf("old shard error = %v, want ErrShardUnavailable", err)
	}
}

func TestScreenRejectsDuplicateRequestID(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("dup-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("56", 28), 1, 1))
	screenSecret(t, g, "tenant-1", "principal-1", "dup-secret", "req-dup", 1)
	if _, err := g.Screen(impl.ScreeningRequest{TenantID: "tenant-1", PrincipalID: "principal-2", Secret: "dup-secret", CorpusGeneration: 1, RequestID: "req-dup"}); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
	if got := g.TenantTicketCount("tenant-1"); got != 1 {
		t.Fatalf("TenantTicketCount = %d, want 1", got)
	}
}

func TestScreenEnforcesTenantQuota(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("quota-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("78", 28), 1, 1))
	for i := 0; i < 4; i++ {
		screenSecret(t, g, "tenant-1", "principal-1", "quota-secret", "req-q"+string(rune('a'+i)), 1)
	}
	if _, err := g.Screen(impl.ScreeningRequest{TenantID: "tenant-1", PrincipalID: "principal-1", Secret: "quota-secret", CorpusGeneration: 1, RequestID: "req-over"}); !errors.Is(err, impl.ErrTenantQuota) {
		t.Fatalf("quota error = %v, want ErrTenantQuota", err)
	}
	if got := g.TenantTicketCount("tenant-1"); got != 4 {
		t.Fatalf("TenantTicketCount = %d, want 4", got)
	}
}

func TestCommitConsumesTicket(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("commit-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("9a", 28), 1, 1))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "commit-secret", "req-c1", 1)
	decision, err := g.Commit(ticket.TicketID)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if !decision.Allowed || decision.TicketID != ticket.TicketID || decision.MatchCount != 0 {
		t.Fatalf("decision = %+v, want allowed with zero matches", decision)
	}
	if !decision.DecidedAt.Equal(screenNow) {
		t.Fatalf("DecidedAt = %v, want %v", decision.DecidedAt, screenNow)
	}
	if got := g.TenantTicketCount("tenant-1"); got != 0 {
		t.Fatalf("TenantTicketCount after commit = %d, want 0", got)
	}
	if _, err := g.Commit(ticket.TicketID); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("second Commit error = %v, want ErrTicketConsumed", err)
	}
}

func TestCommitRejectsUnknownTicket(t *testing.T) {
	g := newScreeningGate()
	if _, err := g.Commit("missing-ticket"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketNotFound", err)
	}
}

func TestCommitExpiresAtDeadlineAndSweepReleasesQuota(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("expire-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("bc", 28), 1, 1))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "expire-secret", "req-e1", 1)
	g.SetNow(screenNow.Add(10 * time.Minute))
	if _, err := g.Commit(ticket.TicketID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("commit at expiry error = %v, want ErrTicketExpired", err)
	}
	if got := g.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := g.TenantTicketCount("tenant-1"); got != 0 {
		t.Fatalf("TenantTicketCount after sweep = %d, want 0", got)
	}
	if got := g.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	if _, err := g.Commit(ticket.TicketID); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("commit after sweep error = %v, want ErrTicketNotFound", err)
	}
}

func TestConcurrentCommitSingleWinner(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("race-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("de", 28), 1, 1))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "race-secret", "req-race", 1)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Commit(ticket.TicketID)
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
		case errors.Is(err, impl.ErrTicketConsumed):
		default:
			t.Fatalf("concurrent commit error = %v, want nil or ErrTicketConsumed", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted commits = %d, want exactly 1", accepted)
	}
}

func TestSnapshotRestorePreservesShardsAndTickets(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("snap-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("ef", 28), 2, 1))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "snap-secret", "req-s1", 2)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScreeningGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(screenNow)
	info, ok := restored.ShardStatus(prefix)
	if !ok || info.Generation != 2 {
		t.Fatalf("restored shard = %+v, %v; want generation 2", info, ok)
	}
	if got := restored.TenantTicketCount("tenant-1"); got != 1 {
		t.Fatalf("restored tenant count = %d, want 1", got)
	}
	if _, err := restored.Commit(ticket.TicketID); err != nil {
		t.Fatalf("commit after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newScreeningGate()
	prefix, _ := digestParts("keep-secret")
	loadShard(t, g, shardWithEntry(prefix, strings.Repeat("fa", 28), 1, 1))
	ticket := screenSecret(t, g, "tenant-1", "principal-1", "keep-secret", "req-k1", 1)
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := g.ShardCount(); got != 1 {
		t.Fatalf("ShardCount after bad restore = %d, want 1", got)
	}
	if _, err := g.Commit(ticket.TicketID); err != nil {
		t.Fatalf("commit after bad restore failed: %v", err)
	}
}
