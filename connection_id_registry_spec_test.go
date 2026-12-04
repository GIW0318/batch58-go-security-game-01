package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func specRegistry() *ConnectionIDRegistry {
	return NewConnectionIDRegistry(CIDConfig{MaxActivePerConnection: 3, MaxConnections: 2})
}

func TestSpecConfigRoundTrip(t *testing.T) {
	cfg := CIDConfig{MaxActivePerConnection: 7, MaxConnections: 9}
	r := NewConnectionIDRegistry(cfg)
	if got := r.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
}

func TestSpecValidationWhitespace(t *testing.T) {
	r := specRegistry()
	if _, err := r.OpenConnection("   ", "a1b2c3d4"); !errors.Is(err, ErrInvalidConnection) {
		t.Fatalf("whitespace conn id error = %v, want ErrInvalidConnection", err)
	}
	if _, err := r.OpenConnection("conn-1", " a1b2c3d4"); !errors.Is(err, ErrInvalidPrefix) {
		t.Fatalf("whitespace prefix error = %v, want ErrInvalidPrefix", err)
	}
	if _, err := r.OpenConnection("conn-1", "A1B2C3D4"); !errors.Is(err, ErrInvalidPrefix) {
		t.Fatalf("uppercase prefix error = %v, want ErrInvalidPrefix", err)
	}
}

func TestSpecResetTokenDuplicateAndCloseLifecycle(t *testing.T) {
	r := specRegistry()
	if _, err := r.ResetToken("conn-1"); !errors.Is(err, ErrUnknownConnection) {
		t.Fatalf("token before open = %v, want ErrUnknownConnection", err)
	}
	if _, ok := r.ResetTokenOf("conn-1"); ok {
		t.Fatal("ResetTokenOf before open reported true")
	}
	if _, err := r.OpenConnection("conn-1", "a1b2c3d4"); err != nil {
		t.Fatal(err)
	}
	token, err := r.ResetToken("conn-1")
	if err != nil || token == "" {
		t.Fatalf("first ResetToken = %q/%v", token, err)
	}
	if _, err := r.ResetToken("conn-1"); !errors.Is(err, ErrResetTokenExists) {
		t.Fatalf("duplicate ResetToken = %v, want ErrResetTokenExists", err)
	}
	if got, ok := r.ResetTokenOf("conn-1"); !ok || got != token {
		t.Fatalf("ResetTokenOf = %q/%v, want %q/true", got, ok, token)
	}
	if err := r.CloseConnection("conn-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.ResetTokenOf("conn-1"); ok {
		t.Fatal("ResetTokenOf after close reported true")
	}
	if _, err := r.ResetToken("conn-1"); !errors.Is(err, ErrUnknownConnection) {
		t.Fatalf("ResetToken after close = %v, want ErrUnknownConnection", err)
	}

	// Reopening starts a fresh generation and a fresh token slot.
	handle, err := r.OpenConnection("conn-1", "a1b2c3d4")
	if err != nil || handle.Generation != 2 {
		t.Fatalf("reopen handle = %+v/%v, want generation 2", handle, err)
	}
	newToken, err := r.ResetToken("conn-1")
	if err != nil || newToken == "" || newToken == token {
		t.Fatalf("token after reopen = %q/%v, want a fresh non-empty token", newToken, err)
	}
}

func TestSpecReopenGenerationIsolation(t *testing.T) {
	r := specRegistry()
	const connID = "conn-migrate"
	const prefix = "7f3a9c21"

	firstHandle, err := r.OpenConnection(connID, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if firstHandle.Generation != 1 {
		t.Fatalf("first generation = %d, want 1", firstHandle.Generation)
	}

	first, err := r.IssueCID(connID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.IssueCID(connID)
	if err != nil {
		t.Fatal(err)
	}

	before, err := r.ActiveCIDs(connID)
	if err != nil {
		t.Fatal(err)
	}
	wantBefore := []string{first.Value, second.Value}
	if len(before) != len(wantBefore) || before[0] != wantBefore[0] || before[1] != wantBefore[1] {
		t.Fatalf("before-migration active = %v, want %v", before, wantBefore)
	}

	migrated, err := r.Migrate(connID)
	if err != nil {
		t.Fatal(err)
	}

	wantFirst := formatCIDValue(prefix, 1)
	wantSecond := formatCIDValue(prefix, 2)
	wantMigrated := formatCIDValue(prefix, 3)
	if first.Value != wantFirst || second.Value != wantSecond || migrated.Value != wantMigrated {
		t.Fatalf("values = %q %q %q, want %q %q %q", first.Value, second.Value, migrated.Value, wantFirst, wantSecond, wantMigrated)
	}
	if migrated.Generation != 1 {
		t.Fatalf("migrated generation = %d, want 1", migrated.Generation)
	}

	after, err := r.ActiveCIDs(connID)
	if err != nil {
		t.Fatal(err)
	}
	wantAfter := []string{second.Value, migrated.Value}
	if len(after) != len(wantAfter) || after[0] != wantAfter[0] || after[1] != wantAfter[1] {
		t.Fatalf("after-migration active = %v, want %v", after, wantAfter)
	}

	if _, err := r.Resolve(first.Value); !errors.Is(err, ErrCIDRetired) {
		t.Fatalf("oldest %s resolve = %v, want ErrCIDRetired", first.Value, err)
	}
	if resolved, err := r.Resolve(second.Value); err != nil || resolved.ConnectionID != connID || resolved.Generation != 1 {
		t.Fatalf("surviving %s resolve = %+v/%v, want conn-migrate gen1", second.Value, resolved, err)
	}

	if err := r.CloseConnection(connID); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{first.Value, second.Value, migrated.Value} {
		if _, err := r.Resolve(value); !errors.Is(err, ErrCIDRetired) {
			t.Fatalf("post-close resolve %s = %v, want ErrCIDRetired", value, err)
		}
	}

	reopened, err := r.OpenConnection(connID, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Generation != firstHandle.Generation+1 || reopened.Generation != 2 {
		t.Fatalf("reopened generation = %d, want %d", reopened.Generation, firstHandle.Generation+1)
	}

	reissued, err := r.IssueCID(connID)
	if err != nil {
		t.Fatal(err)
	}
	if want := formatCIDValue(prefix, 4); reissued.Value != want {
		t.Fatalf("post-reopen CID = %s, want %s", reissued.Value, want)
	}
	if reissued.Generation != 2 {
		t.Fatalf("post-reopen CID generation = %d, want 2", reissued.Generation)
	}

	// The old generation identifier stays retired at the resolve entry and can
	// never be reported under the new generation.
	if _, err := r.Resolve(first.Value); !errors.Is(err, ErrCIDRetired) {
		t.Fatalf("old-gen %s after reopen resolve = %v, want ErrCIDRetired", first.Value, err)
	}
	resolvedNew, err := r.Resolve(reissued.Value)
	if err != nil || resolvedNew.Generation != 2 || resolvedNew.ConnectionID != connID {
		t.Fatalf("new-gen %s resolve = %+v/%v, want conn-migrate gen2", reissued.Value, resolvedNew, err)
	}
	active, err := r.ActiveCIDs(connID)
	if err != nil || len(active) != 1 || active[0] != reissued.Value {
		t.Fatalf("active after reopen = %v/%v, want [%s]", active, err, reissued.Value)
	}

	stats := r.Stats()
	if stats.Connections != 1 || stats.ActiveCIDs != 1 || stats.IssuedTotal != 4 || stats.RetiredTotal != 3 {
		t.Fatalf("stats = %+v, want connections=1 active=1 issued=4 retired=3", stats)
	}
}

func TestSpecMigrateAtCapOneAtomicAndSeqNotBurned(t *testing.T) {
	r := NewConnectionIDRegistry(CIDConfig{MaxActivePerConnection: 1, MaxConnections: 1})
	if _, err := r.OpenConnection("c", "00000001"); err != nil {
		t.Fatal(err)
	}
	first, err := r.IssueCID("c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Migrate("c"); !errors.Is(err, ErrCIDBudget) {
		t.Fatalf("migrate at cap1 = %v, want ErrCIDBudget", err)
	}
	if resolved, err := r.Resolve(first.Value); err != nil || resolved.Value != first.Value {
		t.Fatalf("c1 disturbed by failed migrate: %+v/%v", resolved, err)
	}
	active, _ := r.ActiveCIDs("c")
	if len(active) != 1 || active[0] != first.Value {
		t.Fatalf("active after failed migrate = %v, want [%s]", active, first.Value)
	}
	if err := r.RetireCID("c", first.Value); err != nil {
		t.Fatal(err)
	}
	// The rejected issuance must not consume the global sequence.
	second, err := r.IssueCID("c")
	if err != nil {
		t.Fatal(err)
	}
	if want := "00000001-00000002"; second.Value != want {
		t.Fatalf("second CID = %s, want %s (sequence must not be burned)", second.Value, want)
	}
}

func TestSpecSnapshotRestoreContinuesGlobalSequence(t *testing.T) {
	r := specRegistry()
	if _, err := r.OpenConnection("conn-1", "a1b2c3d4"); err != nil {
		t.Fatal(err)
	}
	first, err := r.IssueCID("conn-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.IssueCID("conn-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RetireCID("conn-1", first.Value); err != nil {
		t.Fatal(err)
	}
	token, err := r.ResetToken("conn-1")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := r.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("snapshot = %d bytes/%v", len(snap), err)
	}

	// Drift away from the snapshot, then restore.
	if err := r.CloseConnection("conn-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.OpenConnection("conn-2", "11111111"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.IssueCID("conn-2"); err != nil {
		t.Fatal(err)
	}
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	if _, ok := r.Connection("conn-2"); ok {
		t.Fatal("conn-2 must be replaced by snapshot state")
	}
	handle, ok := r.Connection("conn-1")
	if !ok || handle.Generation != 1 || handle.RoutePrefix != "a1b2c3d4" {
		t.Fatalf("restored conn-1 = %+v/%v", handle, ok)
	}
	if got, ok := r.ResetTokenOf("conn-1"); !ok || got != token {
		t.Fatalf("restored token = %q/%v, want %q/true", got, ok, token)
	}
	if _, err := r.Resolve(first.Value); !errors.Is(err, ErrCIDRetired) {
		t.Fatalf("retired CID after restore = %v, want ErrCIDRetired", err)
	}
	if resolved, err := r.Resolve(second.Value); err != nil || resolved.ConnectionID != "conn-1" || resolved.Generation != 1 {
		t.Fatalf("active CID after restore = %+v/%v", resolved, err)
	}

	next, err := r.IssueCID("conn-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a1b2c3d4-00000003"; next.Value != want {
		t.Fatalf("post-restore CID = %s, want %s", next.Value, want)
	}
	for _, old := range []string{first.Value, second.Value} {
		if next.Value == old {
			t.Fatalf("new CID %s duplicates pre-snapshot %s", next.Value, old)
		}
	}

	// Restore the original snapshot into a fresh registry and continue there.
	fresh := NewConnectionIDRegistry(CIDConfig{MaxActivePerConnection: 3})
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("fresh Restore failed: %v", err)
	}
	active, err := fresh.ActiveCIDs("conn-1")
	if err != nil || len(active) != 1 || active[0] != second.Value {
		t.Fatalf("fresh restored active = %v/%v, want [%s]", active, err, second.Value)
	}
	freshNext, err := fresh.IssueCID("conn-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a1b2c3d4-00000003"; freshNext.Value != want {
		t.Fatalf("fresh post-restore CID = %s, want %s", freshNext.Value, want)
	}

	// A second snapshot/restore cycle keeps the global sequence monotonic.
	snap2, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	again := NewConnectionIDRegistry(CIDConfig{MaxActivePerConnection: 3, MaxConnections: 2})
	if err := again.Restore(snap2); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	againNext, err := again.IssueCID("conn-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a1b2c3d4-00000004"; againNext.Value != want {
		t.Fatalf("second-cycle CID = %s, want %s", againNext.Value, want)
	}
}

func TestSpecRestoreRejectsSemanticallyBadPayload(t *testing.T) {
	r := specRegistry()
	if _, err := r.OpenConnection("conn-1", "a1b2c3d4"); err != nil {
		t.Fatal(err)
	}
	cid, err := r.IssueCID("conn-1")
	if err != nil {
		t.Fatal(err)
	}

	badPayloads := [][]byte{
		[]byte(`{"version":99,"connections":[],"cids":[]}`),
		[]byte(`{"version":1,"seq":1,"issuedTotal":1,"retiredTotal":0,"generations":{},"connections":[{"id":"conn-x","prefix":"BAD","generation":1,"hasToken":false,"active":[]}],"cids":[]}`),
		[]byte(`{"version":1,"seq":1,"issuedTotal":1,"retiredTotal":0,"generations":{},"connections":[{"id":"conn-1","prefix":"a1b2c3d4","generation":1,"hasToken":false,"active":["a1b2c3d4-00000001"]}],"cids":[{"value":"a1b2c3d4-00000001","seq":2,"connID":"conn-1","generation":1,"retired":false}]}`),
		[]byte(`not json at all`),
	}
	for index, payload := range badPayloads {
		if err := r.Restore(payload); !errors.Is(err, ErrBadSnapshot) {
			t.Fatalf("payload %d Restore error = %v, want ErrBadSnapshot", index, err)
		}
	}
	if _, err := r.Resolve(cid.Value); err != nil {
		t.Fatalf("state disturbed by failed restores: %v", err)
	}
	if _, ok := r.Connection("conn-1"); !ok {
		t.Fatal("conn-1 lost after failed restores")
	}
}

func TestSpecConcurrentMigrationInvariants(t *testing.T) {
	r := NewConnectionIDRegistry(CIDConfig{MaxActivePerConnection: 64, MaxConnections: 4})
	const connCount = 2
	const seed = 3
	for i := 0; i < connCount; i++ {
		connID := fmt.Sprintf("c%d", i)
		prefix := fmt.Sprintf("%08x", 0x10000000+i)
		if _, err := r.OpenConnection(connID, prefix); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < seed; j++ {
			if _, err := r.IssueCID(connID); err != nil {
				t.Fatal(err)
			}
		}
	}

	const goroutines = 8
	const iterations = 100
	var wg sync.WaitGroup
	var counterMu sync.Mutex
	successes := 0
	errCh := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(goroutine int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				connID := fmt.Sprintf("c%d", (goroutine+i)%connCount)
				if _, err := r.Migrate(connID); err != nil {
					errCh <- err
					return
				}
				counterMu.Lock()
				successes++
				counterMu.Unlock()
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Migrate failed: %v", err)
	}

	for i := 0; i < connCount; i++ {
		connID := fmt.Sprintf("c%d", i)
		active, err := r.ActiveCIDs(connID)
		if err != nil {
			t.Fatal(err)
		}
		if len(active) != seed {
			t.Fatalf("conn %s active = %d, want steady state %d", connID, len(active), seed)
		}
		var previousSeq int64
		for _, value := range active {
			record := r.cids[value]
			if record == nil {
				t.Fatalf("active value %s missing from global index", value)
			}
			if record.retired {
				t.Fatalf("active value %s marked retired", value)
			}
			if record.seq <= previousSeq {
				t.Fatalf("active order not oldest-first by seq: %v", active)
			}
			previousSeq = record.seq
		}
	}

	stats := r.Stats()
	wantIssued := int64(connCount*seed + successes)
	if stats.IssuedTotal != wantIssued {
		t.Fatalf("IssuedTotal = %d, want %d (successes=%d)", stats.IssuedTotal, wantIssued, successes)
	}
	if stats.RetiredTotal != int64(successes) {
		t.Fatalf("RetiredTotal = %d, want %d", stats.RetiredTotal, successes)
	}
	if stats.Connections != connCount || stats.ActiveCIDs != connCount*seed {
		t.Fatalf("stats = %+v", stats)
	}
	if int64(len(r.cids)) != stats.IssuedTotal {
		t.Fatalf("global index size %d != IssuedTotal %d", len(r.cids), stats.IssuedTotal)
	}
	seenSeq := make(map[int64]struct{}, len(r.cids))
	for value, record := range r.cids {
		if _, dup := seenSeq[record.seq]; dup {
			t.Fatalf("duplicate global sequence %d", record.seq)
		}
		seenSeq[record.seq] = struct{}{}
		if record.value != value {
			t.Fatalf("index key %s != record value %s", value, record.value)
		}
	}
}
