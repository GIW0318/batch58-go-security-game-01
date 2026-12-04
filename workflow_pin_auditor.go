package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxFindings   = 100
	maxCachedWorkflows   = 100
	auditorSnapshotV1    = 1
	truncatedFindingName = "max-findings"
)

// Severity values used by audit findings.
const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
)

// Finding codes emitted by the auditor.
const (
	CodeUnpinnedAction    = "unpinned-action"
	CodeUntrustedSource   = "untrusted-source"
	CodeLocalAction       = "local-action"
	CodeSensitiveWrite    = "sensitive-trigger-write"
	CodeFindingsTruncated = "findings-truncated"
)

// Sentinel errors reported by the auditor.
var (
	ErrInvalidWorkflow = errors.New("invalid workflow")
	ErrInvalidPolicy   = errors.New("invalid audit policy")
	ErrInvalidWaiver   = errors.New("invalid waiver")
	ErrUnknownReport   = errors.New("report not found")
	ErrBadSnapshot     = errors.New("malformed auditor snapshot")
)

// AuditPolicy is the revisioned rule set used by the auditor.
type AuditPolicy struct {
	Revision          string
	RequireSHA        bool
	TrustedPublishers []string
	AllowLocalActions bool
	MaxFindings       int
	SensitiveTriggers []string
}

// StepSpec is one ordered workflow step.
type StepSpec struct {
	Index int
	Uses  string
	Run   string
}

// JobSpec is one workflow job.
type JobSpec struct {
	ID    string
	Steps []StepSpec
}

// WorkflowSpec is the audited workflow input.
type WorkflowSpec struct {
	ID          string
	Trigger     string
	Permissions map[string]string
	Jobs        []JobSpec
}

// Finding is one stable audit result.
type Finding struct {
	Code        string
	Severity    string
	StepIndex   int
	Target      string
	Fingerprint string
	Waived      bool
}

// AuditReport is the cached result for one workflow.
type AuditReport struct {
	WorkflowID     string
	WorkflowDigest string
	PolicyRevision string
	Findings       []Finding
	GeneratedAt    time.Time
}

// Waiver suppresses one finding fingerprint until an absolute time.
type Waiver struct {
	Fingerprint string
	Reason      string
	ExpiresAt   time.Time
}

// AuditorStats counts audits, findings and waivers.
type AuditorStats struct {
	Audits   int
	Findings int
	Waived   int
	Blocked  int
}

type cachedReport struct {
	Digest   string      `json:"digest"`
	Revision string      `json:"revision"`
	Report   AuditReport `json:"report"`
}

type auditorSnapshot struct {
	Version int                 `json:"version"`
	Policy  AuditPolicy         `json:"policy"`
	Reports []cachedReport      `json:"reports"`
	Waivers map[string][]Waiver `json:"waivers"`
	Stats   AuditorStats        `json:"stats"`
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// WorkflowPinAuditor audits workflow action references against a policy.
type WorkflowPinAuditor struct {
	policy AuditPolicy
	now    time.Time
	mu     sync.Mutex

	reports     map[string]cachedReport
	reportOrder []string
	waivers     map[string]map[string]Waiver
	audits      int
}

type referenceKind int

const (
	referenceLocal referenceKind = iota
	referenceDocker
	referenceExternal
)

type reference struct {
	kind   referenceKind
	owner  string
	pinned bool
}

// NewWorkflowPinAuditor builds an auditor with the given policy.
func NewWorkflowPinAuditor(policy AuditPolicy) *WorkflowPinAuditor {
	return &WorkflowPinAuditor{
		policy:  clonePolicy(policy),
		reports: make(map[string]cachedReport),
		waivers: make(map[string]map[string]Waiver),
	}
}

// Policy returns the active audit policy.
func (a *WorkflowPinAuditor) Policy() AuditPolicy {
	a.mu.Lock()
	defer a.mu.Unlock()
	return clonePolicy(a.policy)
}

// SetPolicy replaces the policy; the revision must change.
func (a *WorkflowPinAuditor) SetPolicy(policy AuditPolicy) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(policy.Revision) == "" || policy.Revision == a.policy.Revision {
		return ErrInvalidPolicy
	}
	a.policy = clonePolicy(policy)
	a.reports = make(map[string]cachedReport)
	a.reportOrder = nil
	return nil
}

// SetNow moves the module clock used for waiver expiry.
func (a *WorkflowPinAuditor) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// Audit evaluates one workflow and caches its report.
func (a *WorkflowPinAuditor) Audit(wf WorkflowSpec) (AuditReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validWorkflow(wf) {
		return AuditReport{}, ErrInvalidWorkflow
	}
	digest, err := workflowDigest(wf)
	if err != nil {
		return AuditReport{}, err
	}

	if cached, ok := a.reports[wf.ID]; ok &&
		cached.Digest == digest && cached.Revision == a.policy.Revision &&
		a.waiverStateCurrentLocked(wf.ID, cached.Report) {
		a.touchReportLocked(wf.ID)
		return cloneReport(cached.Report), nil
	}

	report := a.evaluateLocked(wf, digest)
	a.reports[wf.ID] = cachedReport{
		Digest:   digest,
		Revision: a.policy.Revision,
		Report:   report,
	}
	a.touchReportLocked(wf.ID)
	a.evictReportsLocked()
	a.audits++
	return cloneReport(report), nil
}

// Report returns the cached report of one workflow.
func (a *WorkflowPinAuditor) Report(workflowID string) (AuditReport, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	cached, ok := a.reports[workflowID]
	if !ok {
		return AuditReport{}, false
	}
	return cloneReport(cached.Report), true
}

// Waive registers a time-bound suppression for one finding fingerprint.
func (a *WorkflowPinAuditor) Waive(workflowID, fingerprint, reason string, ttl time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(workflowID) == "" || strings.TrimSpace(fingerprint) == "" ||
		strings.TrimSpace(reason) == "" || ttl <= 0 {
		return ErrInvalidWaiver
	}

	cached, ok := a.reports[workflowID]
	if !ok {
		return ErrUnknownReport
	}

	group := a.waivers[workflowID]
	if group == nil {
		group = make(map[string]Waiver)
		a.waivers[workflowID] = group
	}
	group[fingerprint] = Waiver{
		Fingerprint: fingerprint,
		Reason:      reason,
		ExpiresAt:   a.now.Add(ttl),
	}

	for i := range cached.Report.Findings {
		if cached.Report.Findings[i].Fingerprint == fingerprint {
			cached.Report.Findings[i].Waived = true
		}
	}
	a.reports[workflowID] = cached
	return nil
}

// Waivers returns the live waivers of one workflow.
func (a *WorkflowPinAuditor) Waivers(workflowID string) []Waiver {
	a.mu.Lock()
	defer a.mu.Unlock()

	group := a.waivers[workflowID]
	out := make([]Waiver, 0, len(group))
	for _, waiver := range group {
		if a.now.Before(waiver.ExpiresAt) {
			out = append(out, waiver)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Fingerprint != out[j].Fingerprint {
			return out[i].Fingerprint < out[j].Fingerprint
		}
		return out[i].ExpiresAt.Before(out[j].ExpiresAt)
	})
	return out
}

// WorkflowCount returns the number of cached reports.
func (a *WorkflowPinAuditor) WorkflowCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.reports)
}

// Stats returns the counters of the auditor.
func (a *WorkflowPinAuditor) Stats() AuditorStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}

// Snapshot exports reports, waivers, policy and counters.
func (a *WorkflowPinAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := auditorSnapshot{
		Version: auditorSnapshotV1,
		Policy:  clonePolicy(a.policy),
		Reports: make([]cachedReport, 0, len(a.reports)),
		Waivers: make(map[string][]Waiver, len(a.waivers)),
		Stats:   a.statsLocked(),
	}

	seen := make(map[string]struct{}, len(a.reports))
	for _, id := range a.reportOrder {
		cached, ok := a.reports[id]
		if !ok {
			continue
		}
		state.Reports = append(state.Reports, cloneCachedReport(cached))
		seen[id] = struct{}{}
	}
	if len(seen) != len(a.reports) {
		extra := make([]string, 0, len(a.reports)-len(seen))
		for id := range a.reports {
			if _, ok := seen[id]; !ok {
				extra = append(extra, id)
			}
		}
		sort.Strings(extra)
		for _, id := range extra {
			state.Reports = append(state.Reports, cloneCachedReport(a.reports[id]))
		}
	}

	for workflowID, group := range a.waivers {
		list := make([]Waiver, 0, len(group))
		for _, waiver := range group {
			list = append(list, waiver)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Fingerprint != list[j].Fingerprint {
				return list[i].Fingerprint < list[j].Fingerprint
			}
			return list[i].ExpiresAt.Before(list[j].ExpiresAt)
		})
		state.Waivers[workflowID] = list
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Version:  auditorSnapshotV1,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  json.RawMessage(payload),
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole auditor state from a snapshot.
func (a *WorkflowPinAuditor) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	reports := make(map[string]cachedReport, len(state.Reports))
	order := make([]string, 0, len(state.Reports))
	for _, cached := range state.Reports {
		id := cached.Report.WorkflowID
		if id == "" {
			return ErrBadSnapshot
		}
		if _, exists := reports[id]; exists {
			return ErrBadSnapshot
		}
		reports[id] = cloneCachedReport(cached)
		order = append(order, id)
	}

	waivers := make(map[string]map[string]Waiver, len(state.Waivers))
	for workflowID, list := range state.Waivers {
		if workflowID == "" {
			return ErrBadSnapshot
		}
		group := make(map[string]Waiver, len(list))
		for _, waiver := range list {
			if strings.TrimSpace(waiver.Fingerprint) == "" || strings.TrimSpace(waiver.Reason) == "" {
				return ErrBadSnapshot
			}
			group[waiver.Fingerprint] = waiver
		}
		waivers[workflowID] = group
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.policy = clonePolicy(state.Policy)
	a.reports = reports
	a.reportOrder = order
	a.waivers = waivers
	a.audits = state.Stats.Audits
	return nil
}

func (a *WorkflowPinAuditor) evaluateLocked(wf WorkflowSpec, digest string) AuditReport {
	raw := make([]Finding, 0)
	trigger := strings.TrimSpace(wf.Trigger)
	if sensitiveTrigger(trigger, a.policy.SensitiveTriggers) && hasWritePermission(wf.Permissions) {
		raw = append(raw, Finding{
			Code:        CodeSensitiveWrite,
			Severity:    SeverityHigh,
			StepIndex:   -1,
			Target:      trigger,
			Fingerprint: findingFingerprint(wf.ID, -1, CodeSensitiveWrite, trigger, "sensitive-trigger"),
		})
	}

	trusted := publisherSet(a.policy.TrustedPublishers)
	for jobIndex, job := range wf.Jobs {
		for stepIndex, step := range job.Steps {
			if strings.TrimSpace(step.Uses) == "" {
				continue
			}
			ref := classifyReference(step.Uses)
			code, severity, found := classifyFinding(ref, trusted, a.policy)
			if !found {
				continue
			}
			identity := strconv.Itoa(jobIndex) + ":" + strconv.Itoa(stepIndex)
			raw = append(raw, Finding{
				Code:        code,
				Severity:    severity,
				StepIndex:   step.Index,
				Target:      step.Uses,
				Fingerprint: findingFingerprint(wf.ID, step.Index, code, step.Uses, identity),
			})
		}
	}

	sortFindings(raw)
	raw = truncateFindings(raw, a.policy.MaxFindings, wf.ID)
	a.applyWaiversLocked(wf.ID, raw)

	return AuditReport{
		WorkflowID:     wf.ID,
		WorkflowDigest: digest,
		PolicyRevision: a.policy.Revision,
		Findings:       raw,
		GeneratedAt:    a.now,
	}
}

func (a *WorkflowPinAuditor) applyWaiversLocked(workflowID string, findings []Finding) {
	for i := range findings {
		if a.waiverLiveLocked(workflowID, findings[i].Fingerprint) {
			findings[i].Waived = true
		}
	}
}

func (a *WorkflowPinAuditor) waiverStateCurrentLocked(workflowID string, report AuditReport) bool {
	for _, finding := range report.Findings {
		if finding.Waived != a.waiverLiveLocked(workflowID, finding.Fingerprint) {
			return false
		}
	}
	return true
}

func (a *WorkflowPinAuditor) waiverLiveLocked(workflowID, fingerprint string) bool {
	group := a.waivers[workflowID]
	if group == nil {
		return false
	}
	waiver, ok := group[fingerprint]
	return ok && a.now.Before(waiver.ExpiresAt)
}

func (a *WorkflowPinAuditor) touchReportLocked(workflowID string) {
	next := a.reportOrder[:0]
	for _, id := range a.reportOrder {
		if id != workflowID {
			next = append(next, id)
		}
	}
	a.reportOrder = append(next, workflowID)
}

func (a *WorkflowPinAuditor) evictReportsLocked() {
	for len(a.reports) > maxCachedWorkflows {
		if len(a.reportOrder) == 0 {
			return
		}
		id := a.reportOrder[0]
		a.reportOrder = a.reportOrder[1:]
		delete(a.reports, id)
	}
}

func (a *WorkflowPinAuditor) statsLocked() AuditorStats {
	stats := AuditorStats{Audits: a.audits}
	for workflowID, cached := range a.reports {
		stats.Findings += len(cached.Report.Findings)
		blocked := false
		for _, finding := range cached.Report.Findings {
			if a.waiverLiveLocked(workflowID, finding.Fingerprint) {
				stats.Waived++
				continue
			}
			if finding.Severity == SeverityHigh {
				blocked = true
			}
		}
		if blocked {
			stats.Blocked++
		}
	}
	return stats
}

func validWorkflow(wf WorkflowSpec) bool {
	if strings.TrimSpace(wf.ID) == "" || strings.TrimSpace(wf.Trigger) == "" || len(wf.Jobs) == 0 {
		return false
	}
	steps := 0
	for _, job := range wf.Jobs {
		for _, step := range job.Steps {
			if strings.TrimSpace(step.Uses) == "" && strings.TrimSpace(step.Run) == "" {
				return false
			}
			steps++
		}
	}
	return steps > 0
}

func workflowDigest(wf WorkflowSpec) (string, error) {
	payload, err := json.Marshal(wf)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func classifyReference(raw string) reference {
	uses := strings.TrimSpace(raw)
	if strings.HasPrefix(uses, "./") {
		return reference{kind: referenceLocal}
	}
	if strings.HasPrefix(uses, "docker://") {
		image := strings.TrimPrefix(uses, "docker://")
		at := strings.LastIndex(image, "@")
		pinned := at >= 0 && isCommitSHA(image[at+1:])
		return reference{kind: referenceDocker, pinned: pinned}
	}

	at := strings.LastIndex(uses, "@")
	location := uses
	ref := ""
	if at >= 0 {
		location = uses[:at]
		ref = uses[at+1:]
	}
	owner := ""
	if slash := strings.Index(location, "/"); slash >= 0 {
		owner = location[:slash]
	}
	return reference{
		kind:   referenceExternal,
		owner:  owner,
		pinned: isCommitSHA(ref),
	}
}

func classifyFinding(ref reference, trusted map[string]struct{}, policy AuditPolicy) (string, string, bool) {
	if ref.kind == referenceLocal {
		if policy.AllowLocalActions {
			return "", "", false
		}
		return CodeLocalAction, SeverityMedium, true
	}
	if policy.RequireSHA && !ref.pinned {
		return CodeUnpinnedAction, SeverityHigh, true
	}
	if !ref.pinned {
		if _, ok := trusted[ref.owner]; !ok {
			return CodeUntrustedSource, SeverityHigh, true
		}
	}
	return "", "", false
}

func isCommitSHA(ref string) bool {
	if len(ref) != 40 {
		return false
	}
	for _, r := range ref {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func publisherSet(publishers []string) map[string]struct{} {
	set := make(map[string]struct{}, len(publishers))
	for _, publisher := range publishers {
		publisher = strings.TrimSpace(publisher)
		if publisher != "" {
			set[publisher] = struct{}{}
		}
	}
	return set
}

func sensitiveTrigger(trigger string, sensitive []string) bool {
	for _, candidate := range sensitive {
		if strings.TrimSpace(candidate) == trigger {
			return true
		}
	}
	return false
}

func hasWritePermission(permissions map[string]string) bool {
	for _, value := range permissions {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "write" || value == "write-all" {
			return true
		}
	}
	return false
}

func findingFingerprint(workflowID string, stepIndex int, code, target, identity string) string {
	parts := []string{
		workflowID,
		strconv.Itoa(stepIndex),
		code,
		target,
		identity,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func sortFindings(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].StepIndex != findings[j].StepIndex {
			return findings[i].StepIndex < findings[j].StepIndex
		}
		if findings[i].Code != findings[j].Code {
			return findings[i].Code < findings[j].Code
		}
		return findings[i].Target < findings[j].Target
	})
}

func truncateFindings(findings []Finding, max int, workflowID string) []Finding {
	if max <= 0 {
		max = defaultMaxFindings
	}
	if len(findings) <= max {
		return findings
	}

	marker := Finding{
		Code:        CodeFindingsTruncated,
		Severity:    SeverityLow,
		StepIndex:   -1,
		Target:      truncatedFindingName,
		Fingerprint: findingFingerprint(workflowID, -1, CodeFindingsTruncated, truncatedFindingName, "truncated"),
	}
	if max == 1 {
		return []Finding{marker}
	}
	out := make([]Finding, 0, max)
	out = append(out, findings[:max-1]...)
	out = append(out, marker)
	return out
}

func clonePolicy(policy AuditPolicy) AuditPolicy {
	if policy.TrustedPublishers != nil {
		policy.TrustedPublishers = append([]string{}, policy.TrustedPublishers...)
	}
	if policy.SensitiveTriggers != nil {
		policy.SensitiveTriggers = append([]string{}, policy.SensitiveTriggers...)
	}
	return policy
}

func cloneReport(report AuditReport) AuditReport {
	if report.Findings != nil {
		report.Findings = append([]Finding{}, report.Findings...)
	}
	return report
}

func cloneCachedReport(cached cachedReport) cachedReport {
	cached.Report = cloneReport(cached.Report)
	return cached
}

func decodeSnapshot(data []byte) (auditorSnapshot, error) {
	var envelope snapshotEnvelope
	if len(data) == 0 || json.Unmarshal(data, &envelope) != nil ||
		envelope.Version != auditorSnapshotV1 || len(envelope.Payload) == 0 {
		return auditorSnapshot{}, ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if !strings.EqualFold(envelope.Checksum, hex.EncodeToString(sum[:])) {
		return auditorSnapshot{}, ErrBadSnapshot
	}

	var state auditorSnapshot
	if json.Unmarshal(envelope.Payload, &state) != nil || state.Version != auditorSnapshotV1 ||
		len(state.Reports) > maxCachedWorkflows {
		return auditorSnapshot{}, ErrBadSnapshot
	}
	for _, cached := range state.Reports {
		if cached.Report.WorkflowID == "" || cached.Report.PolicyRevision != state.Policy.Revision {
			return auditorSnapshot{}, ErrBadSnapshot
		}
	}
	return state, nil
}
