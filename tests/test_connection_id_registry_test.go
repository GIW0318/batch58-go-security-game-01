package task

import (
	"errors"
	"strings"
	"testing"

	impl "gsb/batch58-go-safety-net-06"
)

func newCIDRegistry(cfg impl.CIDConfig) *impl.ConnectionIDRegistry {
	if cfg.MaxActivePerConnection == 0 {
		cfg.MaxActivePerConnection = 3
	}
	if cfg.MaxConnections == 0 {
		cfg.MaxConnections = 2
	}
	return impl.NewConnectionIDRegistry(cfg)
}

func mustOpenConnection(t *testing.T, r *impl.ConnectionIDRegistry, connID, prefix string) impl.ConnectionHandle {
	t.Helper()
	handle, err := r.OpenConnection(connID, prefix)
	if err != nil {
		t.Fatalf("OpenConnection(%q, %q) failed: %v", connID, prefix, err)
	}
	return handle
}

func mustIssueCID(t *testing.T, r *impl.ConnectionIDRegistry, connID string) impl.ConnectionID {
	t.Helper()
	cid, err := r.IssueCID(connID)
	if err != nil {
		t.Fatalf("IssueCID(%q) failed: %v", connID, err)
	}
	return cid
}

func TestOpenConnectionValidation(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	if _, err := r.OpenConnection("", "a1b2c3d4"); !errors.Is(err, impl.ErrInvalidConnection) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConnection", err)
	}
	badPrefixes := []string{"", "abc", "abcdefghi", "ABCDEF12", "zzzzzzzz", "a1b2-c3d"}
	for _, prefix := range badPrefixes {
		if _, err := r.OpenConnection("conn-1", prefix); !errors.Is(err, impl.ErrInvalidPrefix) {
			t.Fatalf("OpenConnection(prefix=%q) error = %v, want ErrInvalidPrefix", prefix, err)
		}
	}
	handle := mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	if handle.ConnectionID != "conn-1" || handle.Generation != 1 || handle.RoutePrefix != "a1b2c3d4" {
		t.Fatalf("handle = %+v, want conn-1 gen1 prefix a1b2c3d4", handle)
	}
	got, ok := r.Connection("conn-1")
	if !ok || got.Generation != 1 {
		t.Fatalf("Connection(conn-1) = %+v/%v, want gen1/true", got, ok)
	}
}

func TestOpenConnectionUniquenessAndLimit(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{MaxConnections: 2})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	if _, err := r.OpenConnection("conn-1", "11111111"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	if _, err := r.OpenConnection("conn-2", "a1b2c3d4"); !errors.Is(err, impl.ErrPrefixInUse) {
		t.Fatalf("duplicate prefix error = %v, want ErrPrefixInUse", err)
	}
	mustOpenConnection(t, r, "conn-2", "11111111")
	if _, err := r.OpenConnection("conn-3", "22222222"); !errors.Is(err, impl.ErrConnectionLimit) {
		t.Fatalf("third connection error = %v, want ErrConnectionLimit", err)
	}
}

func TestIssueCIDOrderAndFormat(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	if _, err := r.IssueCID("conn-1"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("issue before open error = %v, want ErrUnknownConnection", err)
	}
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	first := mustIssueCID(t, r, "conn-1")
	second := mustIssueCID(t, r, "conn-1")
	if !strings.HasPrefix(first.Value, "a1b2c3d4-") || !strings.HasPrefix(second.Value, "a1b2c3d4-") {
		t.Fatalf("identifiers = %q/%q, want prefix a1b2c3d4-", first.Value, second.Value)
	}
	if first.Value == second.Value {
		t.Fatalf("identifiers repeated: %q", first.Value)
	}
	if first.ConnectionID != "conn-1" || first.Generation != 1 {
		t.Fatalf("identifier = %+v, want conn-1 gen1", first)
	}
	active, err := r.ActiveCIDs("conn-1")
	if err != nil || len(active) != 2 || active[0] != first.Value || active[1] != second.Value {
		t.Fatalf("ActiveCIDs = %v/%v, want [%s %s]/nil", active, err, first.Value, second.Value)
	}
	if stats := r.Stats(); stats.IssuedTotal != 2 || stats.ActiveCIDs != 2 {
		t.Fatalf("stats = %+v, want issued 2 active 2", stats)
	}
}

func TestIssueCIDBudget(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{MaxActivePerConnection: 2})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	mustIssueCID(t, r, "conn-1")
	mustIssueCID(t, r, "conn-1")
	if _, err := r.IssueCID("conn-1"); !errors.Is(err, impl.ErrCIDBudget) {
		t.Fatalf("third identifier error = %v, want ErrCIDBudget", err)
	}
	active, err := r.ActiveCIDs("conn-1")
	if err != nil || len(active) != 2 {
		t.Fatalf("ActiveCIDs = %v/%v, want 2/nil", active, err)
	}
}

func TestResolveActiveIdentifier(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	cid := mustIssueCID(t, r, "conn-1")
	resolved, err := r.Resolve(cid.Value)
	if err != nil {
		t.Fatalf("Resolve(%q) failed: %v", cid.Value, err)
	}
	if resolved.ConnectionID != "conn-1" || resolved.Generation != 1 || resolved.Value != cid.Value {
		t.Fatalf("resolved = %+v, want conn-1 gen1 %q", resolved, cid.Value)
	}
	if _, err := r.Resolve("deadbeef-00000001"); !errors.Is(err, impl.ErrUnknownCID) {
		t.Fatalf("unknown identifier error = %v, want ErrUnknownCID", err)
	}
	if _, err := r.Resolve(""); !errors.Is(err, impl.ErrUnknownCID) {
		t.Fatalf("blank identifier error = %v, want ErrUnknownCID", err)
	}
}

func TestRetireCID(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	first := mustIssueCID(t, r, "conn-1")
	second := mustIssueCID(t, r, "conn-1")
	if err := r.RetireCID("conn-1", first.Value); err != nil {
		t.Fatalf("RetireCID failed: %v", err)
	}
	if _, err := r.Resolve(first.Value); !errors.Is(err, impl.ErrCIDRetired) {
		t.Fatalf("retired identifier resolve error = %v, want ErrCIDRetired", err)
	}
	active, err := r.ActiveCIDs("conn-1")
	if err != nil || len(active) != 1 || active[0] != second.Value {
		t.Fatalf("ActiveCIDs = %v/%v, want [%s]/nil", active, err, second.Value)
	}
	if err := r.RetireCID("conn-1", first.Value); !errors.Is(err, impl.ErrCIDRetired) {
		t.Fatalf("second retirement error = %v, want ErrCIDRetired", err)
	}
}

func TestRetireCIDUnknown(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	mustOpenConnection(t, r, "conn-2", "11111111")
	cid := mustIssueCID(t, r, "conn-1")
	if err := r.RetireCID("missing", cid.Value); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("unknown connection retirement error = %v, want ErrUnknownConnection", err)
	}
	if err := r.RetireCID("conn-2", cid.Value); !errors.Is(err, impl.ErrUnknownCID) {
		t.Fatalf("foreign identifier retirement error = %v, want ErrUnknownCID", err)
	}
	if err := r.RetireCID("conn-1", "a1b2c3d4-99999999"); !errors.Is(err, impl.ErrUnknownCID) {
		t.Fatalf("never issued identifier error = %v, want ErrUnknownCID", err)
	}
}

func TestMigrateBelowBudget(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{MaxActivePerConnection: 3})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	first := mustIssueCID(t, r, "conn-1")
	second := mustIssueCID(t, r, "conn-1")
	migrated, err := r.Migrate("conn-1")
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if migrated.Value == first.Value || migrated.Value == second.Value {
		t.Fatalf("migrated identifier = %q, want a fresh value", migrated.Value)
	}
	if _, err := r.Resolve(first.Value); !errors.Is(err, impl.ErrCIDRetired) {
		t.Fatalf("oldest identifier resolve error = %v, want ErrCIDRetired", err)
	}
	if _, err := r.Resolve(second.Value); err != nil {
		t.Fatalf("second identifier should stay active: %v", err)
	}
	active, err := r.ActiveCIDs("conn-1")
	if err != nil || len(active) != 2 || active[1] != migrated.Value {
		t.Fatalf("ActiveCIDs = %v/%v, want 2 entries ending %q", active, err, migrated.Value)
	}
}

func TestMigrateAtBudgetIsAtomic(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{MaxActivePerConnection: 2})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	first := mustIssueCID(t, r, "conn-1")
	second := mustIssueCID(t, r, "conn-1")
	if _, err := r.Migrate("conn-1"); !errors.Is(err, impl.ErrCIDBudget) {
		t.Fatalf("migrate at budget error = %v, want ErrCIDBudget", err)
	}
	for _, cid := range []string{first.Value, second.Value} {
		if _, err := r.Resolve(cid); err != nil {
			t.Fatalf("identifier %q was disturbed by failed migrate: %v", cid, err)
		}
	}
	active, err := r.ActiveCIDs("conn-1")
	if err != nil || len(active) != 2 {
		t.Fatalf("ActiveCIDs after failed migrate = %v/%v, want 2/nil", active, err)
	}
}

func TestCloseConnection(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	first := mustIssueCID(t, r, "conn-1")
	second := mustIssueCID(t, r, "conn-1")
	if err := r.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if _, err := r.ActiveCIDs("conn-1"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("ActiveCIDs after close error = %v, want ErrUnknownConnection", err)
	}
	for _, cid := range []string{first.Value, second.Value} {
		if _, err := r.Resolve(cid); !errors.Is(err, impl.ErrCIDRetired) {
			t.Fatalf("resolve %q after close error = %v, want ErrCIDRetired", cid, err)
		}
	}
	if err := r.CloseConnection("conn-1"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("second close error = %v, want ErrUnknownConnection", err)
	}
	if _, err := r.IssueCID("conn-1"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("issue after close error = %v, want ErrUnknownConnection", err)
	}
	if stats := r.Stats(); stats.Connections != 0 || stats.ActiveCIDs != 0 {
		t.Fatalf("stats after close = %+v, want no connections or active identifiers", stats)
	}
}

func TestCloseReleasesPrefix(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	if err := r.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	handle := mustOpenConnection(t, r, "conn-2", "a1b2c3d4")
	if handle.ConnectionID != "conn-2" || handle.Generation != 1 {
		t.Fatalf("handle for reused prefix = %+v, want conn-2 gen1", handle)
	}
}

func TestResetToken(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	if _, err := r.ResetToken("conn-1"); !errors.Is(err, impl.ErrUnknownConnection) {
		t.Fatalf("token before open error = %v, want ErrUnknownConnection", err)
	}
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	token, err := r.ResetToken("conn-1")
	if err != nil || token == "" {
		t.Fatalf("ResetToken = %q/%v, want non-empty/nil", token, err)
	}
	stored, ok := r.ResetTokenOf("conn-1")
	if !ok || stored != token {
		t.Fatalf("ResetTokenOf = %q/%v, want %q/true", stored, ok, token)
	}
	if _, ok := r.ResetTokenOf("conn-2"); ok {
		t.Fatal("ResetTokenOf(conn-2) reported true")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{MaxActivePerConnection: 3})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	first := mustIssueCID(t, r, "conn-1")
	second := mustIssueCID(t, r, "conn-1")
	if err := r.RetireCID("conn-1", first.Value); err != nil {
		t.Fatalf("RetireCID failed: %v", err)
	}
	if _, err := r.ResetToken("conn-1"); err != nil {
		t.Fatalf("ResetToken failed: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil || len(snap) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want non-empty/nil", len(snap), err)
	}
	if err := r.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection after snapshot failed: %v", err)
	}
	mustOpenConnection(t, r, "conn-2", "11111111")
	mustIssueCID(t, r, "conn-2")
	if err := r.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	resolved, err := r.Resolve(second.Value)
	if err != nil || resolved.ConnectionID != "conn-1" {
		t.Fatalf("active identifier after restore = %+v/%v, want conn-1/nil", resolved, err)
	}
	if _, err := r.Resolve(first.Value); !errors.Is(err, impl.ErrCIDRetired) {
		t.Fatalf("retired identifier after restore error = %v, want ErrCIDRetired", err)
	}
	if _, ok := r.Connection("conn-2"); ok {
		t.Fatal("conn-2 survived restore")
	}
	if _, err := r.OpenConnection("conn-3", "a1b2c3d4"); !errors.Is(err, impl.ErrPrefixInUse) {
		t.Fatalf("prefix after restore error = %v, want ErrPrefixInUse", err)
	}
	if stats := r.Stats(); stats.Connections != 1 || stats.ActiveCIDs != 1 {
		t.Fatalf("stats after restore = %+v, want 1 connection and 1 active identifier", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	cid := mustIssueCID(t, r, "conn-1")
	if err := r.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	invalid := []byte(`{"connections":[{"id":"conn-x","prefix":"BAD","generation":1}]}`)
	if err := r.Restore(invalid); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("invalid state restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := r.Resolve(cid.Value); err != nil {
		t.Fatalf("identifier disturbed by failed restore: %v", err)
	}
	if _, ok := r.Connection("conn-1"); !ok {
		t.Fatal("conn-1 lost after failed restore")
	}
}

func TestStatsCounters(t *testing.T) {
	r := newCIDRegistry(impl.CIDConfig{})
	mustOpenConnection(t, r, "conn-1", "a1b2c3d4")
	mustOpenConnection(t, r, "conn-2", "11111111")
	cid := mustIssueCID(t, r, "conn-1")
	if err := r.RetireCID("conn-1", cid.Value); err != nil {
		t.Fatalf("RetireCID failed: %v", err)
	}
	if err := r.CloseConnection("conn-2"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	stats := r.Stats()
	if stats.Connections != 1 || stats.ActiveCIDs != 0 || stats.IssuedTotal != 1 || stats.RetiredTotal != 1 {
		t.Fatalf("stats = %+v, want connections 1 active 0 issued 1 retired 1", stats)
	}
}
