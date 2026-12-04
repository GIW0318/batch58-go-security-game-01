package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// AccessRights is a bit set of path access capabilities.
type AccessRights uint32

// Access rights understood by the composer.
const (
	AccessExecute AccessRights = 1 << iota
	AccessWriteFile
	AccessReadFile
	AccessReadDir
	AccessRemoveDir
	AccessRemoveFile
	AccessMakeChar
	AccessMakeDir
	AccessMakeReg
	AccessMakeSock
	AccessMakeFifo
	AccessMakeBlock
	AccessMakeSym
	AccessRefer
	AccessTruncate
	AccessIoctlDev
)

// Domain lifecycle states.
const (
	DomainDraft    = "draft"
	DomainEnforced = "enforced"
)

// Sentinel errors reported by the composer.
var (
	ErrUnknownDomain      = errors.New("unknown domain")
	ErrInvalidDomain      = errors.New("invalid domain")
	ErrDomainLimit        = errors.New("domain limit reached")
	ErrRuleLimit          = errors.New("rule limit reached")
	ErrDomainSealed       = errors.New("domain already enforced")
	ErrParentNotEnforced  = errors.New("parent domain not enforced")
	ErrRightUnsupported   = errors.New("access right not supported by abi")
	ErrNarrowingViolation = errors.New("access rights widen parent domain")
	ErrRuleOutsideHandled = errors.New("rule rights outside handled set")
	ErrInvalidPath        = errors.New("invalid path")
	ErrBadSnapshot        = errors.New("malformed composer snapshot")
)

// ComposerConfig carries the interface version and hard limits.
type ComposerConfig struct {
	ABI          int
	MaxDomains   int
	MaxRulesEach int
}

// DomainInfo describes one access domain.
type DomainInfo struct {
	ID         int
	Name       string
	ParentID   int
	Status     string
	Handled    AccessRights
	RuleCount  int
	EnforcedAt int64
}

// ComposerStats counts domains, rules and access decisions.
type ComposerStats struct {
	Domains  int
	Enforced int
	Rules    int
	Allowed  int
	Denied   int
}

// LandlockRuleComposer owns layered path-access domains.
type LandlockRuleComposer struct {
	cfg     ComposerConfig
	mu      sync.Mutex
	domains []*accessDomain
	allowed int
	denied  int
}

type accessDomain struct {
	id         int
	name       string
	parentID   int
	status     string
	handled    AccessRights
	rules      map[string]AccessRights
	enforcedAt int64
}

// NewLandlockRuleComposer builds a composer with a draft root domain.
func NewLandlockRuleComposer(cfg ComposerConfig) *LandlockRuleComposer {
	root := &accessDomain{
		id:       0,
		name:     "root",
		parentID: -1,
		status:   DomainDraft,
		handled:  supportedRights(cfg.ABI),
		rules:    make(map[string]AccessRights),
	}
	return &LandlockRuleComposer{
		cfg:     cfg,
		domains: []*accessDomain{root},
	}
}

// Config returns the limits the composer was built with.
func (c *LandlockRuleComposer) Config() ComposerConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// CreateDomain adds a child domain below an enforced parent.
func (c *LandlockRuleComposer) CreateDomain(parentID int, name string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	parent := c.domainLocked(parentID)
	if parent == nil {
		return 0, ErrUnknownDomain
	}
	if parent.status != DomainEnforced {
		return 0, ErrParentNotEnforced
	}
	if strings.TrimSpace(name) == "" {
		return 0, ErrInvalidDomain
	}
	if len(c.domains) >= c.cfg.MaxDomains {
		return 0, ErrDomainLimit
	}

	id := len(c.domains)
	child := &accessDomain{
		id:       id,
		name:     name,
		parentID: parentID,
		status:   DomainDraft,
		handled:  parent.handled,
		rules:    make(map[string]AccessRights),
	}
	c.domains = append(c.domains, child)
	return id, nil
}

// SetHandled declares the access rights a draft domain evaluates.
func (c *LandlockRuleComposer) SetHandled(domainID int, rights AccessRights) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	domain := c.domainLocked(domainID)
	if domain == nil {
		return ErrUnknownDomain
	}
	if domain.status == DomainEnforced {
		return ErrDomainSealed
	}
	if rights&^supportedRights(c.cfg.ABI) != 0 {
		return ErrRightUnsupported
	}
	if domain.parentID >= 0 {
		parent := c.domainLocked(domain.parentID)
		if parent == nil {
			return ErrUnknownDomain
		}
		if rights&^parent.handled != 0 {
			return ErrNarrowingViolation
		}
	}
	domain.handled = rights
	return nil
}

// AddPathRule adds one path rule to a draft domain.
func (c *LandlockRuleComposer) AddPathRule(domainID int, path string, rights AccessRights) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	domain := c.domainLocked(domainID)
	if domain == nil {
		return ErrUnknownDomain
	}
	if domain.status == DomainEnforced {
		return ErrDomainSealed
	}
	if rights&^supportedRights(c.cfg.ABI) != 0 {
		return ErrRightUnsupported
	}
	if !validAbsolutePath(path) {
		return ErrInvalidPath
	}
	if rights == 0 || rights&^domain.handled != 0 {
		return ErrRuleOutsideHandled
	}

	if _, exists := domain.rules[path]; !exists && len(domain.rules) >= c.cfg.MaxRulesEach {
		return ErrRuleLimit
	}
	domain.rules[path] = rights
	return nil
}

// RemovePathRule removes one path rule from a draft domain.
func (c *LandlockRuleComposer) RemovePathRule(domainID int, path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	domain := c.domainLocked(domainID)
	if domain == nil || domain.status != DomainDraft {
		return false
	}
	if _, ok := domain.rules[path]; !ok {
		return false
	}
	delete(domain.rules, path)
	return true
}

// Enforce seals a draft domain and makes its rights effective.
func (c *LandlockRuleComposer) Enforce(domainID int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	domain := c.domainLocked(domainID)
	if domain == nil {
		return ErrUnknownDomain
	}
	if domain.status == DomainEnforced {
		return ErrDomainSealed
	}
	domain.status = DomainEnforced
	domain.enforcedAt = time.Now().UnixNano()
	return nil
}

// Effective returns the effective rights of one path inside a domain.
func (c *LandlockRuleComposer) Effective(domainID int, path string) AccessRights {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.effectiveLocked(domainID, path)
}

// Allowed reports whether every requested right is effective.
func (c *LandlockRuleComposer) Allowed(domainID int, path string, requested AccessRights) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	effective := c.effectiveLocked(domainID, path)
	if requested&^effective == 0 {
		c.allowed++
		return true
	}
	c.denied++
	return false
}

// DomainInfo returns a copy of one domain description.
func (c *LandlockRuleComposer) DomainInfo(domainID int) (DomainInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	domain := c.domainLocked(domainID)
	if domain == nil {
		return DomainInfo{}, false
	}
	return DomainInfo{
		ID:         domain.id,
		Name:       domain.name,
		ParentID:   domain.parentID,
		Status:     domain.status,
		Handled:    domain.handled,
		RuleCount:  len(domain.rules),
		EnforcedAt: domain.enforcedAt,
	}, true
}

// DomainCount returns the number of domains, including the root.
func (c *LandlockRuleComposer) DomainCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.domains)
}

// Stats returns the counters of the composer.
func (c *LandlockRuleComposer) Stats() ComposerStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := ComposerStats{
		Domains: len(c.domains),
		Allowed: c.allowed,
		Denied:  c.denied,
	}
	for _, domain := range c.domains {
		if domain.status == DomainEnforced {
			stats.Enforced++
		}
		stats.Rules += len(domain.rules)
	}
	return stats
}

// Snapshot exports every domain, rule and sealed state.
func (c *LandlockRuleComposer) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := composerSnapshot{
		Version: snapshotVersion,
		Allowed: c.allowed,
		Denied:  c.denied,
		Domains: make([]domainSnapshot, 0, len(c.domains)),
	}
	for _, domain := range c.domains {
		rules := make([]ruleSnapshot, 0, len(domain.rules))
		for path, rights := range domain.rules {
			rules = append(rules, ruleSnapshot{Path: path, Rights: rights})
		}
		sort.Slice(rules, func(i, j int) bool {
			return rules[i].Path < rules[j].Path
		})
		snapshot.Domains = append(snapshot.Domains, domainSnapshot{
			ID:         domain.id,
			Name:       domain.name,
			ParentID:   domain.parentID,
			Status:     domain.status,
			Handled:    domain.handled,
			Rules:      rules,
			EnforcedAt: domain.enforcedAt,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole composer state from a snapshot.
func (c *LandlockRuleComposer) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot, err := decodeSnapshot(data)
	if err != nil || !c.validSnapshotLocked(snapshot) {
		return ErrBadSnapshot
	}

	domains := make([]*accessDomain, len(snapshot.Domains))
	for i, saved := range snapshot.Domains {
		rules := make(map[string]AccessRights, len(saved.Rules))
		for _, rule := range saved.Rules {
			rules[rule.Path] = rule.Rights
		}
		domains[i] = &accessDomain{
			id:         saved.ID,
			name:       saved.Name,
			parentID:   saved.ParentID,
			status:     saved.Status,
			handled:    saved.Handled,
			rules:      rules,
			enforcedAt: saved.EnforcedAt,
		}
	}

	c.domains = domains
	c.allowed = snapshot.Allowed
	c.denied = snapshot.Denied
	return nil
}

const snapshotVersion = 1

type composerSnapshot struct {
	Version int              `json:"version"`
	Allowed int              `json:"allowed"`
	Denied  int              `json:"denied"`
	Domains []domainSnapshot `json:"domains"`
}

type domainSnapshot struct {
	ID         int            `json:"id"`
	Name       string         `json:"name"`
	ParentID   int            `json:"parent_id"`
	Status     string         `json:"status"`
	Handled    AccessRights   `json:"handled"`
	Rules      []ruleSnapshot `json:"rules"`
	EnforcedAt int64          `json:"enforced_at"`
}

type ruleSnapshot struct {
	Path   string       `json:"path"`
	Rights AccessRights `json:"rights"`
}

func supportedRights(abi int) AccessRights {
	const baseRights = AccessExecute | AccessWriteFile | AccessReadFile |
		AccessReadDir | AccessRemoveDir | AccessRemoveFile | AccessMakeChar |
		AccessMakeDir | AccessMakeReg | AccessMakeSock | AccessMakeFifo |
		AccessMakeBlock | AccessMakeSym

	rights := AccessRights(0)
	if abi >= 1 {
		rights |= baseRights
	}
	if abi >= 2 {
		rights |= AccessRefer
	}
	if abi >= 3 {
		rights |= AccessTruncate
	}
	if abi >= 5 {
		rights |= AccessIoctlDev
	}
	return rights
}

func validAbsolutePath(path string) bool {
	return path != "" &&
		strings.TrimSpace(path) == path &&
		strings.HasPrefix(path, "/")
}

func pathCoveredBy(rulePath, path string) bool {
	rulePath = normalizeCoveragePath(rulePath)
	path = normalizeCoveragePath(path)
	if rulePath == path {
		return true
	}
	if rulePath == "/" {
		return path != "" && strings.HasPrefix(path, "/")
	}
	return strings.HasPrefix(path, rulePath+"/")
}

func normalizeCoveragePath(path string) string {
	for len(path) > 1 && strings.HasSuffix(path, "/") {
		path = path[:len(path)-1]
	}
	return path
}

func (c *LandlockRuleComposer) domainLocked(domainID int) *accessDomain {
	if domainID < 0 || domainID >= len(c.domains) {
		return nil
	}
	return c.domains[domainID]
}

func (c *LandlockRuleComposer) effectiveLocked(domainID int, path string) AccessRights {
	domain := c.domainLocked(domainID)
	if domain == nil || domain.status != DomainEnforced {
		return 0
	}

	var rights AccessRights
	var matched string
	for rulePath, ruleRights := range domain.rules {
		if pathCoveredBy(rulePath, path) &&
			(matched == "" || len(normalizeCoveragePath(rulePath)) > len(normalizeCoveragePath(matched))) {
			matched = rulePath
			rights = ruleRights
		}
	}
	if matched == "" {
		return 0
	}

	rights &= domain.handled
	for parentID := domain.parentID; parentID >= 0; {
		parent := c.domainLocked(parentID)
		if parent == nil || parent.status != DomainEnforced {
			return 0
		}
		rights &= parent.rightsAtLocked(path)
		parentID = parent.parentID
	}
	return rights
}

func (d *accessDomain) rightsAtLocked(path string) AccessRights {
	var rights AccessRights
	var matched string
	for rulePath, ruleRights := range d.rules {
		if pathCoveredBy(rulePath, path) &&
			(matched == "" || len(normalizeCoveragePath(rulePath)) > len(normalizeCoveragePath(matched))) {
			matched = rulePath
			rights = ruleRights
		}
	}
	if matched == "" {
		return 0
	}
	return rights & d.handled
}

func decodeSnapshot(data []byte) (composerSnapshot, error) {
	var snapshot composerSnapshot
	if len(data) == 0 {
		return snapshot, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return snapshot, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = ErrBadSnapshot
		}
		return snapshot, err
	}
	if snapshot.Version != snapshotVersion {
		return snapshot, ErrBadSnapshot
	}
	return snapshot, nil
}

func (c *LandlockRuleComposer) validSnapshotLocked(snapshot composerSnapshot) bool {
	if snapshot.Allowed < 0 || snapshot.Denied < 0 || len(snapshot.Domains) == 0 {
		return false
	}
	if len(snapshot.Domains) > c.cfg.MaxDomains {
		return false
	}
	if snapshot.Domains[0].ID != 0 ||
		snapshot.Domains[0].Name != "root" ||
		snapshot.Domains[0].ParentID != -1 {
		return false
	}

	supported := supportedRights(c.cfg.ABI)
	for i, saved := range snapshot.Domains {
		if saved.ID != i ||
			strings.TrimSpace(saved.Name) == "" ||
			(saved.Status != DomainDraft && saved.Status != DomainEnforced) ||
			saved.Handled&^supported != 0 {
			return false
		}
		if i > 0 {
			if saved.ParentID < 0 || saved.ParentID >= i ||
				snapshot.Domains[saved.ParentID].Status != DomainEnforced ||
				saved.Handled&^snapshot.Domains[saved.ParentID].Handled != 0 {
				return false
			}
		}
		if len(saved.Rules) > c.cfg.MaxRulesEach {
			return false
		}

		seen := make(map[string]struct{}, len(saved.Rules))
		for _, rule := range saved.Rules {
			if !validAbsolutePath(rule.Path) || rule.Rights == 0 ||
				rule.Rights&^supported != 0 {
				return false
			}
			if _, duplicate := seen[rule.Path]; duplicate {
				return false
			}
			seen[rule.Path] = struct{}{}
		}
	}
	return true
}
