package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors reported by the DNS auditor.
var (
	ErrInvalidRecord     = errors.New("invalid dns record")
	ErrRecordBudget      = errors.New("dns record budget exceeded")
	ErrRecordNotFound    = errors.New("dns record not found")
	ErrInvalidProvider   = errors.New("invalid provider fingerprint")
	ErrResolutionLoop    = errors.New("cname resolution loop")
	ErrChainTooLong      = errors.New("cname chain exceeds hop limit")
	ErrSuppressionBudget = errors.New("suppression budget exceeded")
	ErrBadSnapshot       = errors.New("malformed dns audit snapshot")
)

// Audit outcome values.
const (
	OutcomeTakeover     = "takeover"
	OutcomeSafe         = "safe"
	OutcomeUndetermined = "undetermined"
	OutcomeSuppressed   = "suppressed"
)

// Record types understood by the auditor.
const (
	RecordCNAME = "CNAME"
	RecordA     = "A"
)

const (
	snapshotMagic   = "gsb/batch58-go-safety-vuln-07:dangling-dns-auditor"
	snapshotVersion = 1

	defaultMaxChainHops    = 32
	defaultQueryBudget     = 32
	defaultMaxRecords      = 4096
	defaultMaxSuppressions = 1024
)

// DnsAuditConfig carries the hop, budget and count limits.
type DnsAuditConfig struct {
	MaxChainHops    int
	QueryBudget     int
	MaxRecords      int
	MaxSuppressions int
}

// DnsRecord is one resolution record registered for auditing.
type DnsRecord struct {
	Name   string
	Type   string
	Target string
}

// ProviderFingerprint describes one cloud provider endpoint family.
type ProviderFingerprint struct {
	Suffix    string
	Provider  string
	Unclaimed bool
}

// DnsVerdict is the stored conclusion for one record name.
type DnsVerdict struct {
	Name          string
	Outcome       string
	Terminal      string
	Hops          int
	Provider      string
	Reason        string
	SuppressUntil time.Time
}

// AuditStats summarises the auditor.
type AuditStats struct {
	Records      int
	Providers    int
	Verdicts     int
	Suppressions int
	Queries      int
	Rejected     int
}

type dnsSnapshot struct {
	Magic              string                         `json:"magic"`
	Version            int                            `json:"version"`
	Records            map[string]map[string]string   `json:"records"`
	Providers          map[string]ProviderFingerprint `json:"providers"`
	Verdicts           map[string]DnsVerdict          `json:"verdicts"`
	Suppressions       map[string]time.Time           `json:"suppressions"`
	SuppressionReasons map[string]string              `json:"suppression_reasons,omitempty"`
	Queries            int                            `json:"queries"`
}

// DanglingDnsAuditor owns the record table, provider fingerprints, verdicts
// and time-boxed suppressions.
type DanglingDnsAuditor struct {
	cfg             DnsAuditConfig
	mu              sync.Mutex
	now             time.Time
	records         map[string]map[string]string
	providers       map[string]ProviderFingerprint
	verdicts        map[string]DnsVerdict
	suppress        map[string]time.Time
	suppressReasons map[string]string
	queries         int
	rejected        int
}

// NewDanglingDnsAuditor builds an empty auditor with the given limits.
func NewDanglingDnsAuditor(cfg DnsAuditConfig) *DanglingDnsAuditor {
	return &DanglingDnsAuditor{
		cfg:             cfg,
		now:             time.Now().UTC(),
		records:         make(map[string]map[string]string),
		providers:       make(map[string]ProviderFingerprint),
		verdicts:        make(map[string]DnsVerdict),
		suppress:        make(map[string]time.Time),
		suppressReasons: make(map[string]string),
	}
}

// Config returns the limits the auditor was built with.
func (a *DanglingDnsAuditor) Config() DnsAuditConfig {
	return a.cfg
}

// SetNow moves the module clock used for suppression expiry.
func (a *DanglingDnsAuditor) SetNow(now time.Time) {
	a.mu.Lock()
	a.now = now
	a.mu.Unlock()
}

func normalizeDomain(value string) string {
	return strings.TrimRight(strings.ToLower(value), ".")
}

func normalizeProviderSuffix(value string) string {
	return strings.TrimLeft(normalizeDomain(value), ".")
}

func validRecordType(recordType string) bool {
	return recordType == RecordCNAME || recordType == RecordA
}

func (a *DanglingDnsAuditor) effectiveConfigLocked() DnsAuditConfig {
	cfg := a.cfg
	if cfg.MaxChainHops <= 0 {
		cfg.MaxChainHops = defaultMaxChainHops
	}
	if cfg.QueryBudget <= 0 {
		cfg.QueryBudget = defaultQueryBudget
	}
	if cfg.MaxRecords <= 0 {
		cfg.MaxRecords = defaultMaxRecords
	}
	if cfg.MaxSuppressions <= 0 {
		cfg.MaxSuppressions = defaultMaxSuppressions
	}
	return cfg
}

func (a *DanglingDnsAuditor) currentTimeLocked() time.Time {
	if a.now.IsZero() {
		return time.Now().UTC()
	}
	return a.now
}

func (a *DanglingDnsAuditor) recordCountLocked() int {
	count := 0
	for _, recordsByType := range a.records {
		count += len(recordsByType)
	}
	return count
}

func domainMatchesSuffix(domain, suffix string) bool {
	domain = normalizeDomain(domain)
	suffix = normalizeProviderSuffix(suffix)
	if domain == "" || suffix == "" {
		return false
	}
	return domain == suffix || strings.HasSuffix(domain, "."+suffix)
}

// RegisterRecord adds or replaces one resolution record.
func (a *DanglingDnsAuditor) RegisterRecord(record DnsRecord) error {
	name := normalizeDomain(record.Name)
	target := normalizeDomain(record.Target)

	a.mu.Lock()
	defer a.mu.Unlock()

	if name == "" || !validRecordType(record.Type) || target == "" {
		a.rejected++
		return ErrInvalidRecord
	}

	recordsByType := a.records[name]
	_, typeExists := false, false
	if recordsByType != nil {
		_, typeExists = recordsByType[record.Type]
	}

	if !typeExists && a.recordCountLocked() >= a.effectiveConfigLocked().MaxRecords {
		a.rejected++
		return ErrRecordBudget
	}

	if recordsByType == nil {
		recordsByType = make(map[string]string)
		a.records[name] = recordsByType
	}

	oldTarget, existed := recordsByType[record.Type]
	if existed && oldTarget == target {
		return nil
	}

	recordsByType[record.Type] = target
	if existed {
		delete(a.verdicts, name)
	}
	return nil
}

// RegisterProvider adds or replaces one provider fingerprint.
func (a *DanglingDnsAuditor) RegisterProvider(fingerprint ProviderFingerprint) error {
	suffix := normalizeProviderSuffix(fingerprint.Suffix)
	provider := strings.TrimSpace(fingerprint.Provider)

	a.mu.Lock()
	defer a.mu.Unlock()

	if suffix == "" || provider == "" {
		a.rejected++
		return ErrInvalidProvider
	}

	a.providers[suffix] = ProviderFingerprint{
		Suffix:    suffix,
		Provider:  provider,
		Unclaimed: fingerprint.Unclaimed,
	}
	return nil
}

func (a *DanglingDnsAuditor) matchProviderLocked(domain string) (ProviderFingerprint, bool) {
	var matched ProviderFingerprint
	matchedLength := -1

	for suffix, fingerprint := range a.providers {
		if !domainMatchesSuffix(domain, suffix) {
			continue
		}
		if len(suffix) > matchedLength {
			matched = fingerprint
			matchedLength = len(suffix)
		}
	}

	return matched, matchedLength >= 0
}

func (a *DanglingDnsAuditor) walkChainLocked(start string, queryBudget int, enforceBudget bool) ([]string, int, bool, error) {
	chain := []string{start}
	visited := map[string]struct{}{start: {}}
	current := start
	hops := 0
	maxChainHops := a.effectiveConfigLocked().MaxChainHops

	for {
		next, hasCNAME := a.records[current][RecordCNAME]
		if !hasCNAME || next == "" {
			return chain, hops, false, nil
		}

		if _, repeated := visited[next]; repeated {
			return nil, hops, false, ErrResolutionLoop
		}
		if hops >= maxChainHops {
			return nil, hops, false, ErrChainTooLong
		}
		if enforceBudget && queryBudget <= 0 {
			return chain, hops, true, nil
		}
		if enforceBudget {
			queryBudget--
			a.queries++
		}

		hops++
		chain = append(chain, next)
		visited[next] = struct{}{}
		current = next
	}
}

func (a *DanglingDnsAuditor) classifyTerminalLocked(name, terminal string, hops int) DnsVerdict {
	verdict := DnsVerdict{
		Name:     name,
		Terminal: terminal,
		Hops:     hops,
	}

	if address, hasAddress := a.records[terminal][RecordA]; hasAddress && address != "" {
		verdict.Outcome = OutcomeSafe
		verdict.Reason = "终点存在地址记录，目标当前可解析"
		if fingerprint, ok := a.matchProviderLocked(terminal); ok {
			verdict.Provider = fingerprint.Provider
		}
		return verdict
	}

	fingerprint, matched := a.matchProviderLocked(terminal)
	if !matched {
		verdict.Outcome = OutcomeUndetermined
		verdict.Reason = "终点不存在地址记录，且未命中任何已登记提供商后缀"
		return verdict
	}

	verdict.Provider = fingerprint.Provider
	if fingerprint.Unclaimed {
		verdict.Outcome = OutcomeTakeover
		verdict.Reason = "终点命中未占用提供商后缀 " + fingerprint.Suffix + "，同名存储桶可被重新注册"
		return verdict
	}

	verdict.Outcome = OutcomeSafe
	verdict.Reason = "终点命中已登记且在用的提供商后缀 " + fingerprint.Suffix
	return verdict
}

func (a *DanglingDnsAuditor) suppressionForLocked(name string) (time.Time, string, bool) {
	until, ok := a.suppress[name]
	if !ok {
		return time.Time{}, "", false
	}
	now := a.currentTimeLocked()
	if !until.After(now) {
		return time.Time{}, "", false
	}

	reason := a.suppressReasons[name]
	if reason == "" {
		reason = "记录已被人工抑制"
	}
	return until, reason, true
}

func maskVerdict(verdict DnsVerdict, until time.Time, reason string) DnsVerdict {
	verdict.Outcome = OutcomeSuppressed
	verdict.SuppressUntil = until
	verdict.Reason = reason
	return verdict
}

func (a *DanglingDnsAuditor) presentLocked(verdict DnsVerdict) DnsVerdict {
	if until, reason, active := a.suppressionForLocked(verdict.Name); active {
		return maskVerdict(verdict, until, reason)
	}
	return verdict
}

// Audit resolves one record name and stores the takeover verdict.
func (a *DanglingDnsAuditor) Audit(name string) (DnsVerdict, error) {
	key := normalizeDomain(name)

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.records[key]; !exists {
		a.rejected++
		return DnsVerdict{}, ErrRecordNotFound
	}

	cfg := a.effectiveConfigLocked()
	chain, hops, budgetExhausted, err := a.walkChainLocked(key, cfg.QueryBudget, true)
	if err != nil {
		a.rejected++
		return DnsVerdict{}, err
	}

	terminal := chain[len(chain)-1]
	var verdict DnsVerdict
	if budgetExhausted {
		verdict = DnsVerdict{
			Name:     key,
			Outcome:  OutcomeUndetermined,
			Terminal: terminal,
			Hops:     hops,
			Reason:   "查询预算耗尽，无法继续跟踪别名链",
		}
	} else {
		verdict = a.classifyTerminalLocked(key, terminal, hops)
	}

	a.verdicts[key] = verdict
	return a.presentLocked(verdict), nil
}

// AuditAll audits every registered record name in ascending order.
func (a *DanglingDnsAuditor) AuditAll() ([]DnsVerdict, error) {
	names := a.RecordNames()
	verdicts := make([]DnsVerdict, 0, len(names))

	for _, name := range names {
		verdict, err := a.Audit(name)
		if err != nil {
			return nil, err
		}
		verdicts = append(verdicts, verdict)
	}
	return verdicts, nil
}

// Lookup returns the last stored verdict for one record name.
func (a *DanglingDnsAuditor) Lookup(name string) (DnsVerdict, bool) {
	key := normalizeDomain(name)

	a.mu.Lock()
	defer a.mu.Unlock()

	stored, exists := a.verdicts[key]
	if until, reason, active := a.suppressionForLocked(key); active {
		if exists {
			return maskVerdict(stored, until, reason), true
		}
		return DnsVerdict{
			Name:          key,
			Outcome:       OutcomeSuppressed,
			Reason:        reason,
			SuppressUntil: until,
		}, true
	}

	if exists {
		return stored, true
	}
	return DnsVerdict{}, false
}

func (a *DanglingDnsAuditor) pruneSuppressionsLocked(now time.Time) {
	for name, until := range a.suppress {
		if !until.After(now) {
			delete(a.suppress, name)
			delete(a.suppressReasons, name)
		}
	}
}

// Suppress marks one record name as a false positive until an absolute time.
func (a *DanglingDnsAuditor) Suppress(name, reason string, ttl time.Duration) error {
	key := normalizeDomain(name)
	reason = strings.TrimSpace(reason)

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.records[key]; !exists {
		a.rejected++
		return ErrRecordNotFound
	}
	if reason == "" || ttl <= 0 {
		a.rejected++
		return ErrInvalidRecord
	}

	now := a.currentTimeLocked()
	a.pruneSuppressionsLocked(now)

	if _, exists := a.suppress[key]; !exists && len(a.suppress) >= a.effectiveConfigLocked().MaxSuppressions {
		a.rejected++
		return ErrSuppressionBudget
	}

	a.suppress[key] = now.Add(ttl)
	a.suppressReasons[key] = reason
	return nil
}

// SuppressedCount returns how many suppressions are still in force.
func (a *DanglingDnsAuditor) SuppressedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.currentTimeLocked()
	count := 0
	for _, until := range a.suppress {
		if until.After(now) {
			count++
		}
	}
	return count
}

// RecordNames returns the registered record names in ascending order.
func (a *DanglingDnsAuditor) RecordNames() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	names := make([]string, 0, len(a.records))
	for name := range a.records {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Chain returns the CNAME chain that starts at name.
func (a *DanglingDnsAuditor) Chain(name string) ([]string, error) {
	key := normalizeDomain(name)

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.records[key]; !exists {
		return nil, ErrRecordNotFound
	}

	chain, _, _, err := a.walkChainLocked(key, 0, false)
	if err != nil {
		return nil, err
	}
	return append([]string(nil), chain...), nil
}

// Stats summarises the auditor.
func (a *DanglingDnsAuditor) Stats() AuditStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.currentTimeLocked()
	suppressionCount := 0
	for _, until := range a.suppress {
		if until.After(now) {
			suppressionCount++
		}
	}

	return AuditStats{
		Records:      a.recordCountLocked(),
		Providers:    len(a.providers),
		Verdicts:     len(a.verdicts),
		Suppressions: suppressionCount,
		Queries:      a.queries,
		Rejected:     a.rejected,
	}
}

// Snapshot exports records, fingerprints, verdicts and suppressions.
func (a *DanglingDnsAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := dnsSnapshot{
		Magic:              snapshotMagic,
		Version:            snapshotVersion,
		Records:            a.records,
		Providers:          a.providers,
		Verdicts:           a.verdicts,
		Suppressions:       a.suppress,
		SuppressionReasons: a.suppressReasons,
		Queries:            a.queries,
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validateSnapshot(snapshot *dnsSnapshot) error {
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion || snapshot.Queries < 0 {
		return ErrBadSnapshot
	}

	for rawName, recordsByType := range snapshot.Records {
		name := normalizeDomain(rawName)
		if name == "" || len(recordsByType) == 0 {
			return ErrBadSnapshot
		}
		for recordType, rawTarget := range recordsByType {
			target := normalizeDomain(rawTarget)
			if !validRecordType(recordType) || target == "" {
				return ErrBadSnapshot
			}
		}
	}

	for rawSuffix, fingerprint := range snapshot.Providers {
		suffix := normalizeProviderSuffix(rawSuffix)
		if suffix == "" || strings.TrimSpace(fingerprint.Provider) == "" {
			return ErrBadSnapshot
		}
	}

	for rawName, verdict := range snapshot.Verdicts {
		if normalizeDomain(rawName) == "" {
			return ErrBadSnapshot
		}
		switch verdict.Outcome {
		case OutcomeTakeover, OutcomeSafe, OutcomeUndetermined, OutcomeSuppressed:
		default:
			return ErrBadSnapshot
		}
	}

	for rawName, until := range snapshot.Suppressions {
		if normalizeDomain(rawName) == "" || until.IsZero() {
			return ErrBadSnapshot
		}
	}

	return nil
}

// Restore replaces the whole auditor state from a snapshot.
func (a *DanglingDnsAuditor) Restore(data []byte) error {
	var snapshot dnsSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	records := make(map[string]map[string]string, len(snapshot.Records))
	for rawName, recordsByType := range snapshot.Records {
		name := normalizeDomain(rawName)
		normalizedByType := records[name]
		if normalizedByType == nil {
			normalizedByType = make(map[string]string)
			records[name] = normalizedByType
		}
		for recordType, target := range recordsByType {
			normalizedByType[recordType] = normalizeDomain(target)
		}
	}

	providers := make(map[string]ProviderFingerprint, len(snapshot.Providers))
	for rawSuffix, fingerprint := range snapshot.Providers {
		suffix := normalizeProviderSuffix(rawSuffix)
		fingerprint.Suffix = suffix
		fingerprint.Provider = strings.TrimSpace(fingerprint.Provider)
		providers[suffix] = fingerprint
	}

	verdicts := make(map[string]DnsVerdict, len(snapshot.Verdicts))
	for rawName, verdict := range snapshot.Verdicts {
		name := normalizeDomain(rawName)
		verdict.Name = name
		verdicts[name] = verdict
	}

	suppressions := make(map[string]time.Time, len(snapshot.Suppressions))
	for rawName, until := range snapshot.Suppressions {
		suppressions[normalizeDomain(rawName)] = until
	}

	suppressionReasons := make(map[string]string, len(snapshot.SuppressionReasons))
	for rawName, reason := range snapshot.SuppressionReasons {
		if trimmed := strings.TrimSpace(reason); trimmed != "" {
			suppressionReasons[normalizeDomain(rawName)] = trimmed
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.records = records
	a.providers = providers
	a.verdicts = verdicts
	a.suppress = suppressions
	a.suppressReasons = suppressionReasons
	a.queries = snapshot.Queries
	a.rejected = 0
	return nil
}
