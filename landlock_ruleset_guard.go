package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the ruleset guard.
var (
	ErrInvalidLayer    = errors.New("invalid layer")
	ErrLayerExists     = errors.New("layer already exists")
	ErrLayerNotFound   = errors.New("layer not found")
	ErrLayerLimit      = errors.New("layer limit reached")
	ErrLayerNotDraft   = errors.New("layer is not a draft")
	ErrEmptyLayer      = errors.New("layer has no path rules")
	ErrInvalidPath     = errors.New("invalid path rule")
	ErrInvalidAccess   = errors.New("invalid access mask")
	ErrDuplicateRule   = errors.New("duplicate path rule")
	ErrWidenForbidden  = errors.New("layer would widen permissions")
	ErrUnsupportedABI  = errors.New("access right unsupported by ABI")
	ErrAccessDenied    = errors.New("access denied")
	ErrBadSnapshot     = errors.New("malformed ruleset snapshot")
	ErrNothingToRemove = errors.New("no committed layer to remove")
)

// AccessMask is a bit set of file access rights.
type AccessMask uint32

// Access rights understood by the guard.
const (
	AccessReadFile AccessMask = 1 << iota
	AccessWriteFile
	AccessExecute
	AccessReadDir
	AccessRemoveFile
	AccessMakeDir
)

// AccessAll is the union of every known access right.
const AccessAll = AccessReadFile | AccessWriteFile | AccessExecute | AccessReadDir | AccessRemoveFile | AccessMakeDir

// Layer status values.
const (
	LayerDraft     = "draft"
	LayerCommitted = "committed"
)

// LandlockConfig carries the ABI, base mask and layer ceiling.
type LandlockConfig struct {
	ABI       int
	BaseMask  AccessMask
	MaxLayers int
}

// PathRule grants a mask beneath one path inside a layer.
type PathRule struct {
	Path   string
	Access AccessMask
}

// RulesetLayer is one draft or committed ruleset layer.
type RulesetLayer struct {
	LayerID      string
	Handled      AccessMask
	Status       string
	Rules        []PathRule
	CommittedSeq int
}

// LandlockRulesetGuard owns the stacked ruleset layers.
type LandlockRulesetGuard struct {
	cfg LandlockConfig
	mu  sync.Mutex
}

// NewLandlockRulesetGuard builds an empty ruleset stack.
func NewLandlockRulesetGuard(cfg LandlockConfig) *LandlockRulesetGuard {
	return &LandlockRulesetGuard{cfg: cfg}
}

// Config returns the ruleset configuration.
func (g *LandlockRulesetGuard) Config() LandlockConfig {
	return g.cfg
}

// AddLayer creates a draft layer with the given handled access mask.
func (g *LandlockRulesetGuard) AddLayer(layerID string, handled AccessMask) (RulesetLayer, error) {
	return RulesetLayer{}, errNotImplemented
}

// AddPathRule appends one path rule to a draft layer.
func (g *LandlockRulesetGuard) AddPathRule(layerID, rulePath string, access AccessMask) error {
	return errNotImplemented
}

// CommitLayer atomically appends a draft layer to the stack.
func (g *LandlockRulesetGuard) CommitLayer(layerID string) (RulesetLayer, error) {
	return RulesetLayer{}, errNotImplemented
}

// AbortLayer discards a draft layer.
func (g *LandlockRulesetGuard) AbortLayer(layerID string) error {
	return errNotImplemented
}

// Layer returns a committed or draft layer by identifier.
func (g *LandlockRulesetGuard) Layer(layerID string) (RulesetLayer, bool) {
	return RulesetLayer{}, false
}

// LayerCount returns the number of committed layers.
func (g *LandlockRulesetGuard) LayerCount() int {
	return 0
}

// DraftCount returns the number of draft layers.
func (g *LandlockRulesetGuard) DraftCount() int {
	return 0
}

// EffectiveMask returns the intersection of the base mask and all committed layers.
func (g *LandlockRulesetGuard) EffectiveMask() AccessMask {
	return 0
}

// Allowed returns the effective access mask at one path.
func (g *LandlockRulesetGuard) Allowed(rulePath string) AccessMask {
	return 0
}

// Check reports whether the requested access is fully allowed at the path.
func (g *LandlockRulesetGuard) Check(rulePath string, requested AccessMask) error {
	return errNotImplemented
}

// RemoveLastLayer pops the most recently committed layer.
func (g *LandlockRulesetGuard) RemoveLastLayer() (RulesetLayer, bool) {
	return RulesetLayer{}, false
}

// Snapshot exports committed layers and drafts in deterministic order.
func (g *LandlockRulesetGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole stack from a snapshot.
func (g *LandlockRulesetGuard) Restore(data []byte) error {
	return errNotImplemented
}
