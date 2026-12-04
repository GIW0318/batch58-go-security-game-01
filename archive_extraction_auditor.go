package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// Sentinel errors reported by the extraction auditor.
var (
	ErrInvalidPlanID = errors.New("invalid plan identifier")
	ErrInvalidPlan   = errors.New("plan has no entries")
	ErrInvalidRoot   = errors.New("invalid extraction root")
	ErrPlanExists    = errors.New("plan already exists with different entries")
	ErrPlanNotFound  = errors.New("plan not found")
	ErrPlanRejected  = errors.New("plan has rejected entries")
	ErrPlanState     = errors.New("plan is in the wrong state")
	ErrBadSnapshot   = errors.New("malformed extraction snapshot")
)

// Entry kind values.
const (
	EntryFile     = "file"
	EntryDir      = "dir"
	EntrySymlink  = "symlink"
	EntryHardlink = "hardlink"
)

// Plan status values.
const (
	PlanPending   = "pending"
	PlanCommitted = "committed"
	PlanRejected  = "rejected"
	PlanAborted   = "aborted"
)

// Rejection codes produced by the auditor.
const (
	CodeInvalidName    = "invalid_name"
	CodeDepth          = "depth"
	CodeKind           = "kind"
	CodeNegativeSize   = "negative_size"
	CodeSymlinkTarget  = "symlink_target"
	CodeSymlinkEscape  = "symlink_escape"
	CodeSymlinkLoop    = "symlink_loop"
	CodeSymlinkDepth   = "symlink_depth"
	CodeHardlinkTarget = "hardlink_target"
	CodeDuplicate      = "duplicate"
	CodeCaseCollision  = "case_collision"
	CodeSizeBudget     = "size_budget"
	CodeEntryBudget    = "entry_budget"
)

const snapshotVersion = 1

// ArchiveAuditConfig carries the root and the extraction budgets.
type ArchiveAuditConfig struct {
	Root          string
	MaxEntries    int
	MaxTotalBytes int64
	MaxDepth      int
	MaxLinkHops   int
	CaseFold      bool
}

// ArchiveEntry is one declared archive member.
type ArchiveEntry struct {
	Name   string
	Kind   string
	Target string
	Size   int64
	Mode   uint32
}

// ResolvedEntry is an accepted member with its final on-disk landing point.
type ResolvedEntry struct {
	Name     string
	Kind     string
	Resolved string
	Target   string
	Size     int64
	Mode     uint32
}

// Rejection records why one declared member was refused.
type Rejection struct {
	Name   string
	Code   string
	Detail string
}

// AuditReport is the complete audit result for one plan.
type AuditReport struct {
	PlanID     string
	Status     string
	Entries    []ResolvedEntry
	Rejections []Rejection
	TotalBytes int64
}

type planRecord struct {
	id          string
	fingerprint string
	status      string
	report      AuditReport
}

type snapshotPlan struct {
	ID          string      `json:"id"`
	Fingerprint string      `json:"fingerprint"`
	Status      string      `json:"status"`
	Report      AuditReport `json:"report"`
}

type snapshotDocument struct {
	Version int            `json:"version"`
	Plans   []snapshotPlan `json:"plans"`
}

// ArchiveExtractionAuditor audits extraction manifests before they are committed.
type ArchiveExtractionAuditor struct {
	cfg   ArchiveAuditConfig
	mu    sync.Mutex
	plans map[string]*planRecord
	order []string
}

// NewArchiveExtractionAuditor builds an auditor with the given root and budgets.
func NewArchiveExtractionAuditor(cfg ArchiveAuditConfig) *ArchiveExtractionAuditor {
	return &ArchiveExtractionAuditor{cfg: cfg, plans: make(map[string]*planRecord)}
}

// Config returns the auditor configuration.
func (a *ArchiveExtractionAuditor) Config() ArchiveAuditConfig {
	return a.cfg
}

// BeginPlan audits a declared member list and records the resulting plan.
func (a *ArchiveExtractionAuditor) BeginPlan(planID string, entries []ArchiveEntry) (AuditReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !isNormalizedAbsoluteRoot(a.cfg.Root) {
		return AuditReport{}, ErrInvalidRoot
	}
	if planID == "" {
		return AuditReport{}, ErrInvalidPlanID
	}
	if len(entries) == 0 {
		return AuditReport{}, ErrInvalidPlan
	}

	fingerprint := fingerprintEntries(entries)
	if existing, ok := a.plans[planID]; ok {
		if existing.fingerprint == fingerprint {
			return cloneReport(existing.report), nil
		}
		return AuditReport{}, ErrPlanExists
	}

	report := a.auditEntries(planID, entries)
	if a.plans == nil {
		a.plans = make(map[string]*planRecord)
	}
	a.plans[planID] = &planRecord{
		id:          planID,
		fingerprint: fingerprint,
		status:      report.Status,
		report:      report,
	}
	a.order = append(a.order, planID)
	return cloneReport(report), nil
}

// Commit marks a clean pending plan as committed.
func (a *ArchiveExtractionAuditor) Commit(planID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.plans[planID]
	if !ok {
		return ErrPlanNotFound
	}
	switch record.status {
	case PlanPending:
		if len(record.report.Rejections) != 0 {
			record.status = PlanRejected
			record.report.Status = PlanRejected
			return ErrPlanRejected
		}
		record.status = PlanCommitted
		record.report.Status = PlanCommitted
		return nil
	case PlanCommitted:
		return nil
	case PlanRejected:
		return ErrPlanRejected
	case PlanAborted:
		return ErrPlanState
	default:
		return ErrPlanState
	}
}

// Abort discards a pending plan.
func (a *ArchiveExtractionAuditor) Abort(planID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.plans[planID]
	if !ok {
		return ErrPlanNotFound
	}
	switch record.status {
	case PlanPending:
		record.status = PlanAborted
		record.report.Status = PlanAborted
		return nil
	case PlanAborted:
		return nil
	default:
		return ErrPlanState
	}
}

// Report returns the stored report for one plan.
func (a *ArchiveExtractionAuditor) Report(planID string) (AuditReport, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.plans[planID]
	if !ok {
		return AuditReport{}, false
	}
	return cloneReport(record.report), true
}

// PlanCount returns the number of audited plans.
func (a *ArchiveExtractionAuditor) PlanCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.plans)
}

// CommittedCount returns the number of committed plans.
func (a *ArchiveExtractionAuditor) CommittedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	count := 0
	for _, record := range a.plans {
		if record.status == PlanCommitted {
			count++
		}
	}
	return count
}

// Snapshot exports every plan and its immutable report.
func (a *ArchiveExtractionAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc := snapshotDocument{Version: snapshotVersion, Plans: make([]snapshotPlan, 0, len(a.plans))}
	seen := make(map[string]bool, len(a.plans))
	for _, planID := range a.order {
		record, ok := a.plans[planID]
		if !ok || seen[planID] {
			continue
		}
		seen[planID] = true
		doc.Plans = append(doc.Plans, snapshotPlan{
			ID:          record.id,
			Fingerprint: record.fingerprint,
			Status:      record.status,
			Report:      cloneReport(record.report),
		})
	}
	for planID, record := range a.plans {
		if seen[planID] {
			continue
		}
		doc.Plans = append(doc.Plans, snapshotPlan{
			ID:          record.id,
			Fingerprint: record.fingerprint,
			Status:      record.status,
			Report:      cloneReport(record.report),
		})
	}

	return json.Marshal(doc)
}

// Restore replaces all plans from a snapshot.
func (a *ArchiveExtractionAuditor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Version != snapshotVersion || doc.Plans == nil {
		return ErrBadSnapshot
	}

	plans := make(map[string]*planRecord, len(doc.Plans))
	order := make([]string, 0, len(doc.Plans))
	for _, saved := range doc.Plans {
		if saved.ID == "" || !validFingerprint(saved.Fingerprint) {
			return ErrBadSnapshot
		}
		if _, exists := plans[saved.ID]; exists {
			return ErrBadSnapshot
		}
		if !validStatus(saved.Status) {
			return ErrBadSnapshot
		}
		if saved.Report.PlanID != saved.ID || saved.Report.Status != saved.Status {
			return ErrBadSnapshot
		}
		if !rejectionsConsistentWithStatus(saved.Status, saved.Report.Rejections) {
			return ErrBadSnapshot
		}
		if saved.Report.TotalBytes < 0 {
			return ErrBadSnapshot
		}

		plans[saved.ID] = &planRecord{
			id:          saved.ID,
			fingerprint: saved.Fingerprint,
			status:      saved.Status,
			report:      cloneReport(saved.Report),
		}
		order = append(order, saved.ID)
	}

	a.plans = plans
	a.order = order
	return nil
}

func (a *ArchiveExtractionAuditor) auditEntries(planID string, entries []ArchiveEntry) AuditReport {
	if len(entries) > a.cfg.MaxEntries {
		return AuditReport{
			PlanID: planID,
			Status: PlanRejected,
			Rejections: []Rejection{{
				Code:   CodeEntryBudget,
				Detail: fmt.Sprintf("entry count %d exceeds limit %d", len(entries), a.cfg.MaxEntries),
			}},
		}
	}

	report := AuditReport{
		PlanID:     planID,
		Status:     PlanPending,
		Entries:    make([]ResolvedEntry, 0, len(entries)),
		Rejections: make([]Rejection, 0),
	}
	resolver := newPathResolver(a.cfg.Root, a.cfg.CaseFold, a.cfg.MaxLinkHops)
	var totalBytes int64

	for _, entry := range entries {
		segments, code, detail := a.parseEntryName(entry.Name)
		if code != "" {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, code, detail))
			continue
		}
		if !validEntryKind(entry.Kind) {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, CodeKind, fmt.Sprintf("unknown entry kind %q", entry.Kind)))
			continue
		}
		if entry.Size < 0 {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, CodeNegativeSize, fmt.Sprintf("negative size %d", entry.Size)))
			continue
		}

		landing, code, detail := resolver.resolveNameSegments(segments)
		if code != "" {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, code, detail))
			continue
		}

		target := ""
		switch entry.Kind {
		case EntrySymlink:
			target, code, detail = resolver.checkSymlinkTarget(landing, entry.Target)
		case EntryHardlink:
			targetNode, targetCode, targetDetail := resolver.resolveHardlinkTarget(entry.Target)
			code, detail = targetCode, targetDetail
			if code == "" {
				target = targetNode.landing
			}
		}
		if code != "" {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, code, detail))
			continue
		}

		if _, exists := resolver.nodes.exact[landing]; exists {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, CodeDuplicate, fmt.Sprintf("landing point %q already used", landing)))
			continue
		}
		if resolver.caseFold {
			if _, exists := resolver.nodes.folded[foldPath(landing)]; exists {
				report.Rejections = append(report.Rejections, newRejection(entry.Name, CodeCaseCollision, fmt.Sprintf("case-folded landing point %q already used", landing)))
				continue
			}
		}

		if entry.Kind == EntryFile && sizeWouldExceed(totalBytes, entry.Size, a.cfg.MaxTotalBytes) {
			report.Rejections = append(report.Rejections, newRejection(entry.Name, CodeSizeBudget, fmt.Sprintf("expanded bytes %d exceed limit %d", totalBytes+entry.Size, a.cfg.MaxTotalBytes)))
			continue
		}

		resolved := ResolvedEntry{
			Name:     entry.Name,
			Kind:     entry.Kind,
			Resolved: landing,
			Target:   target,
			Size:     entry.Size,
			Mode:     entry.Mode & 0o777,
		}
		report.Entries = append(report.Entries, resolved)
		if entry.Kind == EntryFile {
			totalBytes += entry.Size
		}
		resolver.nodes.add(&auditNode{
			kind:    entry.Kind,
			landing: landing,
			target:  target,
		})
	}

	report.TotalBytes = totalBytes
	if len(report.Rejections) != 0 {
		report.Status = PlanRejected
	}
	return report
}

func (a *ArchiveExtractionAuditor) parseEntryName(name string) ([]string, string, string) {
	if name == "" {
		return nil, CodeInvalidName, "empty entry name"
	}
	if strings.Contains(name, "\\") {
		return nil, CodeInvalidName, "backslash is not a path separator"
	}
	if hasDrivePrefix(name) {
		return nil, CodeInvalidName, "drive letter prefixes are not allowed"
	}
	if strings.HasPrefix(name, "/") {
		return nil, CodeInvalidName, "entry name must be relative"
	}

	segments := strings.Split(name, "/")
	for _, segment := range segments {
		if segment == "" {
			return nil, CodeInvalidName, "empty path segment"
		}
		if segment == "." || segment == ".." {
			return nil, CodeInvalidName, fmt.Sprintf("unsafe path segment %q", segment)
		}
	}
	if len(segments) > a.cfg.MaxDepth {
		return nil, CodeDepth, fmt.Sprintf("path depth %d exceeds limit %d", len(segments), a.cfg.MaxDepth)
	}
	return segments, "", ""
}

func newRejection(name, code, detail string) Rejection {
	return Rejection{Name: name, Code: code, Detail: detail}
}

func validEntryKind(kind string) bool {
	switch kind {
	case EntryFile, EntryDir, EntrySymlink, EntryHardlink:
		return true
	default:
		return false
	}
}

func sizeWouldExceed(total, size, limit int64) bool {
	if total > limit {
		return true
	}
	return size > limit-total
}

func isNormalizedAbsoluteRoot(root string) bool {
	if root == "" || !filepath.IsAbs(root) {
		return false
	}
	return filepath.Clean(root) == root
}

func hasDrivePrefix(value string) bool {
	if len(value) < 2 || value[1] != ':' {
		return false
	}
	c := value[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func foldPath(value string) string {
	return strings.ToLower(value)
}

func fingerprintEntries(entries []ArchiveEntry) string {
	var payload bytes.Buffer
	for _, entry := range entries {
		writeFingerprintField(&payload, entry.Name)
		writeFingerprintField(&payload, entry.Kind)
		writeFingerprintField(&payload, entry.Target)
		_ = binary.Write(&payload, binary.LittleEndian, entry.Size)
		_ = binary.Write(&payload, binary.LittleEndian, entry.Mode)
	}
	sum := sha256.Sum256(payload.Bytes())
	return hex.EncodeToString(sum[:])
}

func writeFingerprintField(payload *bytes.Buffer, value string) {
	_ = binary.Write(payload, binary.LittleEndian, uint64(len(value)))
	payload.WriteString(value)
}

func validFingerprint(value string) bool {
	return value != ""
}

func validStatus(status string) bool {
	switch status {
	case PlanPending, PlanCommitted, PlanRejected, PlanAborted:
		return true
	default:
		return false
	}
}

func rejectionsConsistentWithStatus(status string, rejections []Rejection) bool {
	switch status {
	case PlanPending, PlanCommitted, PlanAborted:
		return len(rejections) == 0
	case PlanRejected:
		return len(rejections) != 0
	default:
		return false
	}
}

func cloneReport(report AuditReport) AuditReport {
	cloned := report
	cloned.Entries = make([]ResolvedEntry, len(report.Entries))
	copy(cloned.Entries, report.Entries)
	cloned.Rejections = make([]Rejection, len(report.Rejections))
	copy(cloned.Rejections, report.Rejections)
	return cloned
}

type auditNode struct {
	kind    string
	landing string
	target  string
}

type nodeSet struct {
	exact  map[string]*auditNode
	folded map[string]*auditNode
}

func newNodeSet(caseFold bool) *nodeSet {
	set := &nodeSet{exact: make(map[string]*auditNode)}
	if caseFold {
		set.folded = make(map[string]*auditNode)
	}
	return set
}

func (s *nodeSet) get(path string) *auditNode {
	if node, ok := s.exact[path]; ok {
		return node
	}
	if s.folded != nil {
		if node, ok := s.folded[foldPath(path)]; ok {
			return node
		}
	}
	return nil
}

func (s *nodeSet) add(node *auditNode) {
	s.exact[node.landing] = node
	if s.folded != nil {
		s.folded[foldPath(node.landing)] = node
	}
}

type resolveState struct {
	visited map[*auditNode]bool
	hops    int
}

type pathResolver struct {
	root     string
	caseFold bool
	maxHops  int
	nodes    *nodeSet
}

func newPathResolver(root string, caseFold bool, maxHops int) *pathResolver {
	return &pathResolver{
		root:     root,
		caseFold: caseFold,
		maxHops:  maxHops,
		nodes:    newNodeSet(caseFold),
	}
}

func (r *pathResolver) resolveNameSegments(segments []string) (string, string, string) {
	state := &resolveState{visited: make(map[*auditNode]bool)}
	return r.walk(r.root, segments, state)
}

func (r *pathResolver) walk(current string, segments []string, state *resolveState) (string, string, string) {
	for _, segment := range segments {
		next := filepath.Join(current, segment)
		if !r.withinRoot(next) {
			return "", CodeSymlinkEscape, fmt.Sprintf("path %q escapes extraction root", next)
		}

		node := r.nodes.get(next)
		if node != nil && node.kind == EntrySymlink {
			if state.visited[node] {
				return "", CodeSymlinkLoop, fmt.Sprintf("symlink loop at %q", node.landing)
			}
			state.visited[node] = true
			state.hops++
			if state.hops > r.maxHops {
				return "", CodeSymlinkDepth, fmt.Sprintf("symlink chain exceeds %d hops", r.maxHops)
			}

			resolved, code, detail := r.resolveAbsolute(node.target, state)
			if code != "" {
				return "", code, detail
			}
			next = resolved
		}
		current = next
	}
	return current, "", ""
}

func (r *pathResolver) resolveAbsolute(absolute string, state *resolveState) (string, string, string) {
	if !r.withinRoot(absolute) {
		return "", CodeSymlinkEscape, fmt.Sprintf("path %q escapes extraction root", absolute)
	}
	relative, err := filepath.Rel(r.root, absolute)
	if err != nil {
		return "", CodeSymlinkEscape, fmt.Sprintf("cannot resolve path %q: %v", absolute, err)
	}
	if relative == "." {
		return r.root, "", ""
	}
	return r.walk(r.root, strings.Split(relative, "/"), state)
}

func (r *pathResolver) checkSymlinkTarget(linkLanding, target string) (string, string, string) {
	if target == "" {
		return "", CodeSymlinkTarget, "empty symlink target"
	}
	if hasDrivePrefix(target) {
		if len(target) >= 3 && target[2] == '/' {
			return "", CodeSymlinkTarget, "absolute drive-letter symlink target"
		}
		return "", CodeSymlinkEscape, "drive-prefixed symlink target is not allowed"
	}
	if strings.HasPrefix(target, "/") {
		return "", CodeSymlinkTarget, "absolute symlink target is not allowed"
	}
	if strings.Contains(target, "\\") {
		return "", CodeSymlinkEscape, "backslash in symlink target is not allowed"
	}

	absolute := filepath.Join(filepath.Dir(linkLanding), target)
	if !r.withinRoot(absolute) {
		return "", CodeSymlinkEscape, fmt.Sprintf("symlink target %q escapes extraction root", absolute)
	}

	state := &resolveState{visited: make(map[*auditNode]bool)}
	resolved, code, detail := r.resolveAbsolute(absolute, state)
	if code != "" {
		return "", code, detail
	}
	if !r.withinRoot(resolved) {
		return "", CodeSymlinkEscape, fmt.Sprintf("resolved symlink target %q escapes extraction root", resolved)
	}
	if r.pathsEqual(resolved, linkLanding) || r.pathContains(linkLanding, resolved) {
		return "", CodeSymlinkLoop, fmt.Sprintf("symlink %q resolves to itself", linkLanding)
	}
	if r.pathsEqual(absolute, linkLanding) || r.pathContains(linkLanding, absolute) {
		return "", CodeSymlinkLoop, fmt.Sprintf("symlink %q points into itself", linkLanding)
	}
	return absolute, "", ""
}

func (r *pathResolver) resolveHardlinkTarget(target string) (*auditNode, string, string) {
	segments, ok := parseHardlinkTarget(target)
	if !ok {
		return nil, CodeHardlinkTarget, fmt.Sprintf("invalid hardlink target %q", target)
	}

	state := &resolveState{visited: make(map[*auditNode]bool)}
	current := r.root
	for index, segment := range segments {
		next := filepath.Join(current, segment)
		if !r.withinRoot(next) {
			return nil, CodeHardlinkTarget, fmt.Sprintf("hardlink target %q escapes extraction root", target)
		}
		node := r.nodes.get(next)
		if index < len(segments)-1 {
			if node != nil && node.kind == EntrySymlink {
				if state.visited[node] {
					return nil, CodeHardlinkTarget, fmt.Sprintf("hardlink target %q follows a symlink loop", target)
				}
				state.visited[node] = true
				state.hops++
				if state.hops > r.maxHops {
					return nil, CodeHardlinkTarget, fmt.Sprintf("hardlink target %q follows too many symlinks", target)
				}
				resolved, code, detail := r.resolveAbsolute(node.target, state)
				if code != "" {
					return nil, CodeHardlinkTarget, fmt.Sprintf("hardlink target %q is unusable: %s", target, detail)
				}
				next = resolved
			}
			current = next
			continue
		}
		if node == nil {
			return nil, CodeHardlinkTarget, fmt.Sprintf("hardlink target %q has not been accepted", target)
		}
		if node.kind != EntryFile {
			return nil, CodeHardlinkTarget, fmt.Sprintf("hardlink target %q is not a regular file", target)
		}
		return node, "", ""
	}
	return nil, CodeHardlinkTarget, "empty hardlink target"
}

func parseHardlinkTarget(target string) ([]string, bool) {
	if target == "" || strings.Contains(target, "\\") || hasDrivePrefix(target) || strings.HasPrefix(target, "/") {
		return nil, false
	}
	segments := strings.Split(target, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, false
		}
	}
	return segments, len(segments) > 0
}

func (r *pathResolver) withinRoot(path string) bool {
	relative, err := filepath.Rel(r.root, path)
	if err != nil {
		return false
	}
	if relative == "." {
		return true
	}
	if filepath.IsAbs(relative) || relative == ".." {
		return false
	}
	return !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func (r *pathResolver) pathsEqual(left, right string) bool {
	if r.caseFold {
		return foldPath(left) == foldPath(right)
	}
	return left == right
}

// pathContains reports whether child is the same as parent or below it.
func (r *pathResolver) pathContains(parent, child string) bool {
	left, right := parent, child
	if r.caseFold {
		left, right = foldPath(left), foldPath(right)
	}
	if left == right {
		return true
	}
	return strings.HasPrefix(right, left+string(filepath.Separator))
}
