package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-safety-sys-05"
)

func newComposer() *impl.LandlockRuleComposer {
	return impl.NewLandlockRuleComposer(impl.ComposerConfig{
		ABI:          5,
		MaxDomains:   4,
		MaxRulesEach: 4,
	})
}

func mustEnforce(t *testing.T, c *impl.LandlockRuleComposer, id int) {
	t.Helper()
	if err := c.Enforce(id); err != nil {
		t.Fatalf("Enforce(%d) failed: %v", id, err)
	}
}

func TestNewComposerCreatesDraftRoot(t *testing.T) {
	c := newComposer()
	if got := c.DomainCount(); got != 1 {
		t.Fatalf("DomainCount = %d, want 1", got)
	}
	info, ok := c.DomainInfo(0)
	if !ok {
		t.Fatal("DomainInfo(0) = missing, want root")
	}
	if info.Status != impl.DomainDraft || info.ParentID != -1 || info.Name != "root" {
		t.Fatalf("root domain = %+v, want draft root without parent", info)
	}
	if info.Handled == 0 {
		t.Fatal("root handled rights = 0, want abi supported rights")
	}
}

func TestCreateDomainRequiresEnforcedParent(t *testing.T) {
	c := newComposer()
	if _, err := c.CreateDomain(0, "child"); !errors.Is(err, impl.ErrParentNotEnforced) {
		t.Fatalf("child under draft parent error = %v, want ErrParentNotEnforced", err)
	}
	mustEnforce(t, c, 0)
	id, err := c.CreateDomain(0, "child")
	if err != nil {
		t.Fatalf("CreateDomain failed: %v", err)
	}
	if id != 1 {
		t.Fatalf("child id = %d, want 1", id)
	}
	info, ok := c.DomainInfo(id)
	if !ok || info.ParentID != 0 || info.Status != impl.DomainDraft || info.Name != "child" {
		t.Fatalf("child info = %+v, %v; want draft child of root", info, ok)
	}
}

func TestCreateDomainRejectsBadNameAndLimit(t *testing.T) {
	c := impl.NewLandlockRuleComposer(impl.ComposerConfig{ABI: 5, MaxDomains: 2, MaxRulesEach: 2})
	mustEnforce(t, c, 0)
	if _, err := c.CreateDomain(0, " "); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank name error = %v, want ErrInvalidDomain", err)
	}
	if _, err := c.CreateDomain(0, "one"); err != nil {
		t.Fatalf("CreateDomain(one) failed: %v", err)
	}
	if _, err := c.CreateDomain(0, "two"); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("domain over limit error = %v, want ErrDomainLimit", err)
	}
	if _, err := c.CreateDomain(99, "orphan"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("unknown parent error = %v, want ErrUnknownDomain", err)
	}
}

func TestSetHandledRejectedAfterEnforce(t *testing.T) {
	c := newComposer()
	mustEnforce(t, c, 0)
	if err := c.SetHandled(0, impl.AccessReadFile); !errors.Is(err, impl.ErrDomainSealed) {
		t.Fatalf("SetHandled on enforced domain error = %v, want ErrDomainSealed", err)
	}
	if err := c.SetHandled(99, impl.AccessReadFile); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("SetHandled on unknown domain error = %v, want ErrUnknownDomain", err)
	}
}

func TestSetHandledCannotWidenParent(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("root SetHandled failed: %v", err)
	}
	mustEnforce(t, c, 0)
	child, err := c.CreateDomain(0, "child")
	if err != nil {
		t.Fatalf("CreateDomain failed: %v", err)
	}
	if err := c.SetHandled(child, impl.AccessReadFile|impl.AccessWriteFile); !errors.Is(err, impl.ErrNarrowingViolation) {
		t.Fatalf("widening handled error = %v, want ErrNarrowingViolation", err)
	}
	if err := c.SetHandled(child, impl.AccessReadFile); err != nil {
		t.Fatalf("narrowed SetHandled failed: %v", err)
	}
}

func TestAddRuleRequiresRightsInsideHandled(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile|impl.AccessWriteFile); !errors.Is(err, impl.ErrRuleOutsideHandled) {
		t.Fatalf("wider rule error = %v, want ErrRuleOutsideHandled", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); err != nil {
		t.Fatalf("matching rule failed: %v", err)
	}
	if info, _ := c.DomainInfo(0); info.RuleCount != 1 {
		t.Fatalf("rule count = %d, want 1", info.RuleCount)
	}
}

func TestAddRuleRejectsRelativeOrEmptyPath(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	for _, path := range []string{"", "relative/path", " /srv/data "} {
		if err := c.AddPathRule(0, path, impl.AccessReadFile); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("AddPathRule(%q) error = %v, want ErrInvalidPath", path, err)
		}
	}
}

func TestAddRuleLimit(t *testing.T) {
	c := impl.NewLandlockRuleComposer(impl.ComposerConfig{ABI: 5, MaxDomains: 2, MaxRulesEach: 1})
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/a", impl.AccessReadFile); err != nil {
		t.Fatalf("first AddPathRule failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/b", impl.AccessReadFile); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("second AddPathRule error = %v, want ErrRuleLimit", err)
	}
}

func TestRemoveRuleOnlyDraft(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); err != nil {
		t.Fatalf("AddPathRule failed: %v", err)
	}
	if !c.RemovePathRule(0, "/srv/data") {
		t.Fatal("RemovePathRule = false, want true")
	}
	if c.RemovePathRule(0, "/srv/data") {
		t.Fatal("second RemovePathRule = true, want false")
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); err != nil {
		t.Fatalf("re-add failed: %v", err)
	}
	mustEnforce(t, c, 0)
	if c.RemovePathRule(0, "/srv/data") {
		t.Fatal("RemovePathRule on enforced domain = true, want false")
	}
}

func TestEnforceSealsDomainAndRules(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	mustEnforce(t, c, 0)
	if err := c.Enforce(0); !errors.Is(err, impl.ErrDomainSealed) {
		t.Fatalf("second Enforce error = %v, want ErrDomainSealed", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); !errors.Is(err, impl.ErrDomainSealed) {
		t.Fatalf("AddPathRule after enforce error = %v, want ErrDomainSealed", err)
	}
	info, _ := c.DomainInfo(0)
	if info.Status != impl.DomainEnforced {
		t.Fatalf("status after enforce = %q, want enforced", info.Status)
	}
}

func TestEffectiveUnionsRulesWithinHandled(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile|impl.AccessWriteFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv", impl.AccessReadFile|impl.AccessWriteFile); err != nil {
		t.Fatalf("AddPathRule(/srv) failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); err != nil {
		t.Fatalf("AddPathRule(/srv/data) failed: %v", err)
	}
	mustEnforce(t, c, 0)
	if got := c.Effective(0, "/srv/data"); got != impl.AccessReadFile {
		t.Fatalf("Effective(/srv/data) = %v, want read only", got)
	}
	if got := c.Effective(0, "/srv/logs"); got != impl.AccessReadFile|impl.AccessWriteFile {
		t.Fatalf("Effective(/srv/logs) = %v, want read and write", got)
	}
	if got := c.Effective(0, "/other"); got != 0 {
		t.Fatalf("Effective(/other) = %v, want none", got)
	}
}

func TestAllowedRequiresEveryRequestedRight(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile|impl.AccessWriteFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); err != nil {
		t.Fatalf("AddPathRule failed: %v", err)
	}
	mustEnforce(t, c, 0)
	if !c.Allowed(0, "/srv/data", impl.AccessReadFile) {
		t.Fatal("Allowed(read) = false, want true")
	}
	if c.Allowed(0, "/srv/data", impl.AccessReadFile|impl.AccessWriteFile) {
		t.Fatal("Allowed(read+write) = true, want false")
	}
	if !c.Allowed(0, "/srv/data", 0) {
		t.Fatal("Allowed(no rights) = false, want true")
	}
	stats := c.Stats()
	if stats.Allowed != 2 || stats.Denied != 1 {
		t.Fatalf("stats = %+v, want two allowed and one denied", stats)
	}
}

func TestDomainInfoAndStats(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv", impl.AccessReadFile); err != nil {
		t.Fatalf("AddPathRule failed: %v", err)
	}
	mustEnforce(t, c, 0)
	if _, err := c.CreateDomain(0, "child"); err != nil {
		t.Fatalf("CreateDomain failed: %v", err)
	}
	stats := c.Stats()
	if stats.Domains != 2 || stats.Enforced != 1 || stats.Rules != 1 {
		t.Fatalf("stats = %+v, want 2 domains, 1 enforced, 1 rule", stats)
	}
	if _, ok := c.DomainInfo(42); ok {
		t.Fatal("DomainInfo(42) = found, want missing")
	}
}

func TestSnapshotRestorePreservesRulesAndStatus(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile|impl.AccessWriteFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.AddPathRule(0, "/srv/data", impl.AccessReadFile); err != nil {
		t.Fatalf("AddPathRule failed: %v", err)
	}
	mustEnforce(t, c, 0)
	child, err := c.CreateDomain(0, "child")
	if err != nil {
		t.Fatalf("CreateDomain failed: %v", err)
	}
	if err := c.SetHandled(child, impl.AccessReadFile); err != nil {
		t.Fatalf("child SetHandled failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newComposer()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Effective(0, "/srv/data"); got != impl.AccessReadFile {
		t.Fatalf("restored effective = %v, want read", got)
	}
	if info, ok := restored.DomainInfo(child); !ok || info.Status != impl.DomainDraft {
		t.Fatalf("restored child = %+v, %v; want draft child", info, ok)
	}
	if err := restored.AddPathRule(0, "/srv/logs", impl.AccessReadFile); !errors.Is(err, impl.ErrDomainSealed) {
		t.Fatalf("restored root not sealed: error = %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	c := newComposer()
	if err := c.SetHandled(0, impl.AccessReadFile); err != nil {
		t.Fatalf("SetHandled failed: %v", err)
	}
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if info, ok := c.DomainInfo(0); !ok || info.Handled != impl.AccessReadFile {
		t.Fatalf("domain after bad restore = %+v, %v; want unchanged", info, ok)
	}
}
