package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg ComposerConfig
	mu  sync.Mutex
}

// NewLandlockRuleComposer builds a composer with a draft root domain.
func NewLandlockRuleComposer(cfg ComposerConfig) *LandlockRuleComposer {
	return &LandlockRuleComposer{cfg: cfg}
}

// Config returns the limits the composer was built with.
func (c *LandlockRuleComposer) Config() ComposerConfig {
	return c.cfg
}

// CreateDomain adds a child domain below an enforced parent.
func (c *LandlockRuleComposer) CreateDomain(parentID int, name string) (int, error) {
	return 0, errNotImplemented
}

// SetHandled declares the access rights a draft domain evaluates.
func (c *LandlockRuleComposer) SetHandled(domainID int, rights AccessRights) error {
	return errNotImplemented
}

// AddPathRule adds one path rule to a draft domain.
func (c *LandlockRuleComposer) AddPathRule(domainID int, path string, rights AccessRights) error {
	return errNotImplemented
}

// RemovePathRule removes one path rule from a draft domain.
func (c *LandlockRuleComposer) RemovePathRule(domainID int, path string) bool {
	return false
}

// Enforce seals a draft domain and makes its rights effective.
func (c *LandlockRuleComposer) Enforce(domainID int) error {
	return errNotImplemented
}

// Effective returns the effective rights of one path inside a domain.
func (c *LandlockRuleComposer) Effective(domainID int, path string) AccessRights {
	return 0
}

// Allowed reports whether every requested right is effective.
func (c *LandlockRuleComposer) Allowed(domainID int, path string, requested AccessRights) bool {
	return false
}

// DomainInfo returns a copy of one domain description.
func (c *LandlockRuleComposer) DomainInfo(domainID int) (DomainInfo, bool) {
	return DomainInfo{}, false
}

// DomainCount returns the number of domains, including the root.
func (c *LandlockRuleComposer) DomainCount() int {
	return 0
}

// Stats returns the counters of the composer.
func (c *LandlockRuleComposer) Stats() ComposerStats {
	return ComposerStats{}
}

// Snapshot exports every domain, rule and sealed state.
func (c *LandlockRuleComposer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole composer state from a snapshot.
func (c *LandlockRuleComposer) Restore(data []byte) error {
	return errNotImplemented
}
