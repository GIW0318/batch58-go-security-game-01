package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-05"
)

var policyNow = time.Date(2026, 6, 2, 9, 0, 0, 0, time.UTC)

func newPolicyGate() *impl.MtaStsPolicyGate {
	g := impl.NewMtaStsPolicyGate(impl.GateConfig{
		MaxPolicies:   4,
		MaxAgeCap:     24 * time.Hour,
		MaxMXPatterns: 4,
	})
	g.SetNow(policyNow)
	return g
}

func policyRequest(domain, mode string, maxAge time.Duration, patterns ...string) impl.PolicyRequest {
	return impl.PolicyRequest{
		Domain:     domain,
		Mode:       mode,
		MaxAge:     maxAge,
		MXPatterns: patterns,
		PolicyID:   "policy-" + domain + "-" + mode,
	}
}

func TestInstallRejectsInvalidInputs(t *testing.T) {
	g := newPolicyGate()
	cases := []impl.PolicyRequest{
		policyRequest(" ", impl.PolicyModeEnforce, time.Hour, "mx.example.com"),
		policyRequest("example.com", "audit", time.Hour, "mx.example.com"),
		policyRequest("example.com", impl.PolicyModeEnforce, 0, "mx.example.com"),
		policyRequest("example.com", impl.PolicyModeEnforce, time.Hour, "bad*pattern"),
		policyRequest("example.com", impl.PolicyModeEnforce, time.Hour),
	}
	for i, req := range cases {
		if _, err := g.InstallPolicy(req); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d error = %v, want ErrInvalidPolicy", i, err)
		}
	}
	if got := g.PolicyCount(); got != 0 {
		t.Fatalf("policy count after rejected installs = %d, want 0", got)
	}
}

func TestInstallNormalizesDomainAndPatterns(t *testing.T) {
	g := newPolicyGate()
	policy, err := g.InstallPolicy(policyRequest("Example.COM.", impl.PolicyModeEnforce, time.Hour, "MX.Example.COM.", "*.Example.COM."))
	if err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	if policy.Domain != "example.com" {
		t.Fatalf("policy domain = %q, want example.com", policy.Domain)
	}
	if len(policy.MXPatterns) != 2 || policy.MXPatterns[0] != "mx.example.com" || policy.MXPatterns[1] != "*.example.com" {
		t.Fatalf("policy patterns = %#v, want normalized lower-case list", policy.MXPatterns)
	}
	if !policy.ExpiresAt.Equal(policyNow.Add(time.Hour)) {
		t.Fatalf("policy expiry = %v, want %v", policy.ExpiresAt, policyNow.Add(time.Hour))
	}
}

func TestLookupReturnsCopyAndMissing(t *testing.T) {
	g := newPolicyGate()
	if _, ok := g.Lookup("missing.example"); ok {
		t.Fatal("Lookup(missing.example) = found, want missing")
	}
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeTesting, time.Hour, "mx.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	first, ok := g.Lookup("example.com")
	if !ok || first.Mode != impl.PolicyModeTesting {
		t.Fatalf("Lookup(example.com) = %+v, %v; want testing policy", first, ok)
	}
	first.MXPatterns[0] = "mutated.example.com"
	second, _ := g.Lookup("example.com")
	if second.MXPatterns[0] != "mx.example.com" {
		t.Fatalf("stored patterns mutated through lookup: %#v", second.MXPatterns)
	}
}

func TestLookupHidesPolicyAtExpiryBoundary(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeEnforce, 5*time.Minute, "mx.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	g.SetNow(policyNow.Add(5*time.Minute - time.Nanosecond))
	if _, ok := g.Lookup("example.com"); !ok {
		t.Fatal("Lookup just before expiry = missing, want found")
	}
	g.SetNow(policyNow.Add(5 * time.Minute))
	if _, ok := g.Lookup("example.com"); ok {
		t.Fatal("Lookup at expiry = found, want hidden")
	}
}

func TestInstallReplacesPolicyForSameDomain(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeTesting, time.Hour, "mx.example.com")); err != nil {
		t.Fatalf("first InstallPolicy failed: %v", err)
	}
	g.SetNow(policyNow.Add(10 * time.Minute))
	second, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeEnforce, 2*time.Hour, "mx.example.com"))
	if err != nil {
		t.Fatalf("second InstallPolicy failed: %v", err)
	}
	if got := g.PolicyCount(); got != 1 {
		t.Fatalf("policy count after replacement = %d, want 1", got)
	}
	if second.Mode != impl.PolicyModeEnforce {
		t.Fatalf("replacement mode = %q, want enforce", second.Mode)
	}
	if want := policyNow.Add(10*time.Minute + 2*time.Hour); !second.ExpiresAt.Equal(want) {
		t.Fatalf("replacement expiry = %v, want %v", second.ExpiresAt, want)
	}
}

func TestInstallSamePolicyIsIdempotent(t *testing.T) {
	g := newPolicyGate()
	req := policyRequest("example.com", impl.PolicyModeEnforce, time.Hour, "mx.example.com")
	first, err := g.InstallPolicy(req)
	if err != nil {
		t.Fatalf("first InstallPolicy failed: %v", err)
	}
	g.SetNow(policyNow.Add(20 * time.Minute))
	second, err := g.InstallPolicy(req)
	if err != nil {
		t.Fatalf("second InstallPolicy failed: %v", err)
	}
	if !second.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatalf("idempotent install expiry = %v, want %v", second.ExpiresAt, first.ExpiresAt)
	}
	stats := g.Stats()
	if stats.Installed != 1 || stats.Replaced != 0 {
		t.Fatalf("stats after idempotent install = %+v, want one install and no replacement", stats)
	}
}

func TestPolicyLimitRejectsNewDomain(t *testing.T) {
	g := impl.NewMtaStsPolicyGate(impl.GateConfig{MaxPolicies: 2, MaxAgeCap: 24 * time.Hour, MaxMXPatterns: 4})
	g.SetNow(policyNow)
	for _, domain := range []string{"one.example", "two.example"} {
		if _, err := g.InstallPolicy(policyRequest(domain, impl.PolicyModeTesting, time.Hour, "mx."+domain)); err != nil {
			t.Fatalf("InstallPolicy(%s) failed: %v", domain, err)
		}
	}
	if _, err := g.InstallPolicy(policyRequest("three.example", impl.PolicyModeTesting, time.Hour, "mx.three.example")); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("over-limit error = %v, want ErrPolicyLimit", err)
	}
	if _, err := g.InstallPolicy(policyRequest("one.example", impl.PolicyModeEnforce, time.Hour, "mx.one.example")); err != nil {
		t.Fatalf("replacement at limit failed: %v", err)
	}
	if got := g.PolicyCount(); got != 2 {
		t.Fatalf("policy count = %d, want 2", got)
	}
}

func TestPatternLimitRejectsTooManyPatterns(t *testing.T) {
	g := impl.NewMtaStsPolicyGate(impl.GateConfig{MaxPolicies: 4, MaxAgeCap: 24 * time.Hour, MaxMXPatterns: 2})
	g.SetNow(policyNow)
	req := policyRequest("example.com", impl.PolicyModeEnforce, time.Hour, "a.example.com", "b.example.com", "c.example.com")
	if _, err := g.InstallPolicy(req); !errors.Is(err, impl.ErrPatternLimit) {
		t.Fatalf("pattern over-limit error = %v, want ErrPatternLimit", err)
	}
	if got := g.PolicyCount(); got != 0 {
		t.Fatalf("policy count after rejected patterns = %d, want 0", got)
	}
}

func TestAuthorizeUnknownDomainAllows(t *testing.T) {
	g := newPolicyGate()
	verdict := g.Authorize("unknown.example", "mx.unknown.example")
	if !verdict.Allowed {
		t.Fatalf("unknown domain verdict = %+v, want allowed", verdict)
	}
	if verdict.Mode != impl.PolicyModeNone {
		t.Fatalf("unknown domain mode = %q, want none", verdict.Mode)
	}
	if verdict.Reason == "" {
		t.Fatal("unknown domain verdict has empty reason")
	}
}

func TestAuthorizeTestingModeAllowsUnmatched(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeTesting, time.Hour, "mx.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	verdict := g.Authorize("example.com", "relay.other.example")
	if !verdict.Allowed {
		t.Fatalf("testing unmatched verdict = %+v, want allowed with observation", verdict)
	}
	if verdict.Mode != impl.PolicyModeTesting {
		t.Fatalf("testing verdict mode = %q, want testing", verdict.Mode)
	}
	if verdict.Reason != "testing-unmatched" {
		t.Fatalf("testing unmatched reason = %q, want testing-unmatched", verdict.Reason)
	}
	if verdict.MatchedPattern != "" {
		t.Fatalf("testing unmatched matched pattern = %q, want empty", verdict.MatchedPattern)
	}
}

func TestAuthorizeEnforceRequiresMatch(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeEnforce, time.Hour, "mx.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	allowed := g.Authorize("example.com", "MX.Example.com.")
	if !allowed.Allowed || allowed.Mode != impl.PolicyModeEnforce || allowed.MatchedPattern != "mx.example.com" {
		t.Fatalf("exact match verdict = %+v, want allowed via mx.example.com", allowed)
	}
	denied := g.Authorize("example.com", "relay.other.example")
	if denied.Allowed {
		t.Fatalf("enforce unmatched verdict = %+v, want denied", denied)
	}
	if denied.Reason != "mx-not-covered" {
		t.Fatalf("enforce unmatched reason = %q, want mx-not-covered", denied.Reason)
	}
}

func TestAuthorizeEnforceAcceptsWildcard(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeEnforce, time.Hour, "*.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	verdict := g.Authorize("example.com", "mx.eu.example.com")
	if !verdict.Allowed || verdict.MatchedPattern != "*.example.com" {
		t.Fatalf("wildcard verdict = %+v, want allowed via *.example.com", verdict)
	}
}

func TestExpireRemovesExpiredPolicies(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("short.example", impl.PolicyModeEnforce, 5*time.Minute, "mx.short.example")); err != nil {
		t.Fatalf("InstallPolicy(short) failed: %v", err)
	}
	if _, err := g.InstallPolicy(policyRequest("long.example", impl.PolicyModeEnforce, 2*time.Hour, "mx.long.example")); err != nil {
		t.Fatalf("InstallPolicy(long) failed: %v", err)
	}
	g.SetNow(policyNow.Add(10 * time.Minute))
	if got := g.Expire(); got != 1 {
		t.Fatalf("Expire = %d, want 1", got)
	}
	if _, ok := g.Lookup("short.example"); ok {
		t.Fatal("expired policy still visible")
	}
	if _, ok := g.Lookup("long.example"); !ok {
		t.Fatal("live policy removed by Expire")
	}
	if got := g.Expire(); got != 0 {
		t.Fatalf("second Expire = %d, want 0", got)
	}
	if got := g.Stats().Expired; got != 1 {
		t.Fatalf("expired counter = %d, want 1", got)
	}
}

func TestRemovePolicyIsIdempotent(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeEnforce, time.Hour, "mx.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	if !g.RemovePolicy("Example.com.") {
		t.Fatal("RemovePolicy = false, want true")
	}
	if g.RemovePolicy("example.com") {
		t.Fatal("second RemovePolicy = true, want false")
	}
	if _, ok := g.Lookup("example.com"); ok {
		t.Fatal("removed policy still visible")
	}
}

func TestSnapshotRestorePreservesExpiryAndRejectsBadData(t *testing.T) {
	g := newPolicyGate()
	if _, err := g.InstallPolicy(policyRequest("example.com", impl.PolicyModeEnforce, 2*time.Hour, "mx.example.com")); err != nil {
		t.Fatalf("InstallPolicy failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPolicyGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	g.SetNow(policyNow.Add(30 * time.Minute))
	restored.SetNow(policyNow.Add(30 * time.Minute))
	original, okOriginal := g.Lookup("example.com")
	copied, okCopied := restored.Lookup("example.com")
	if !okOriginal || !okCopied {
		t.Fatalf("lookup after restore = %v/%v, want found", okOriginal, okCopied)
	}
	if !copied.ExpiresAt.Equal(original.ExpiresAt) {
		t.Fatalf("restored expiry = %v, want %v", copied.ExpiresAt, original.ExpiresAt)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup("example.com"); !ok {
		t.Fatal("bad restore changed existing policies")
	}
}
