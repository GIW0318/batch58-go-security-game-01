package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// snapshotVersion is the on-wire version used by Snapshot and Restore.
const snapshotVersion = 1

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

// rulesetSnapshot is the serialized form of a guard.
type rulesetSnapshot struct {
	Version   int            `json:"version"`
	Committed []RulesetLayer `json:"committed"`
	Drafts    []RulesetLayer `json:"drafts"`
}

// LandlockRulesetGuard owns the stacked ruleset layers.
type LandlockRulesetGuard struct {
	cfg        LandlockConfig
	mu         sync.Mutex
	committed  []RulesetLayer
	drafts     map[string]*RulesetLayer
	draftOrder []string
	seq        int
}

// NewLandlockRulesetGuard builds an empty ruleset stack.
func NewLandlockRulesetGuard(cfg LandlockConfig) *LandlockRulesetGuard {
	return &LandlockRulesetGuard{cfg: cfg, drafts: make(map[string]*RulesetLayer)}
}

// Config returns the ruleset configuration.
func (g *LandlockRulesetGuard) Config() LandlockConfig {
	return g.cfg
}

// AddLayer creates a draft layer with the given handled access mask.
func (g *LandlockRulesetGuard) AddLayer(layerID string, handled AccessMask) (RulesetLayer, error) {
	if strings.TrimSpace(layerID) == "" {
		return RulesetLayer{}, ErrInvalidLayer
	}
	if !isKnownMask(handled) {
		return RulesetLayer{}, ErrInvalidAccess
	}
	if err := checkABISupport(g.cfg.ABI, handled); err != nil {
		return RulesetLayer{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.drafts[layerID]; ok {
		return RulesetLayer{}, ErrLayerExists
	}
	for _, layer := range g.committed {
		if layer.LayerID == layerID {
			return RulesetLayer{}, ErrLayerExists
		}
	}
	if len(g.committed) >= g.cfg.MaxLayers {
		return RulesetLayer{}, ErrLayerLimit
	}

	layer := RulesetLayer{
		LayerID: layerID,
		Handled: handled,
		Status:  LayerDraft,
	}
	g.drafts[layerID] = &layer
	g.draftOrder = append(g.draftOrder, layerID)
	return cloneLayer(layer), nil
}

// AddPathRule appends one path rule to a draft layer.
func (g *LandlockRulesetGuard) AddPathRule(layerID, rulePath string, access AccessMask) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	layer, ok := g.drafts[layerID]
	if !ok {
		for _, committed := range g.committed {
			if committed.LayerID == layerID {
				return ErrLayerNotDraft
			}
		}
		return ErrLayerNotFound
	}
	if !validRulePath(rulePath) {
		return ErrInvalidPath
	}
	if !isKnownMask(access) || access&^layer.Handled != 0 {
		return ErrInvalidAccess
	}
	for _, rule := range layer.Rules {
		if rule.Path == rulePath {
			return ErrDuplicateRule
		}
	}

	layer.Rules = append(layer.Rules, PathRule{Path: rulePath, Access: access})
	return nil
}

// CommitLayer atomically appends a draft layer to the stack.
func (g *LandlockRulesetGuard) CommitLayer(layerID string) (RulesetLayer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	layer, ok := g.drafts[layerID]
	if !ok {
		return RulesetLayer{}, ErrLayerNotFound
	}
	if len(layer.Rules) == 0 {
		return RulesetLayer{}, ErrEmptyLayer
	}
	if layer.Handled&^g.effectiveMaskLocked() != 0 {
		return RulesetLayer{}, ErrWidenForbidden
	}

	g.seq++
	committed := cloneLayer(*layer)
	committed.Status = LayerCommitted
	committed.CommittedSeq = g.seq
	g.committed = append(g.committed, committed)
	delete(g.drafts, layerID)
	g.removeDraftOrder(layerID)
	return cloneLayer(committed), nil
}

// AbortLayer discards a draft layer.
func (g *LandlockRulesetGuard) AbortLayer(layerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.drafts[layerID]; !ok {
		for _, layer := range g.committed {
			if layer.LayerID == layerID {
				return ErrLayerNotDraft
			}
		}
		return ErrLayerNotFound
	}
	delete(g.drafts, layerID)
	g.removeDraftOrder(layerID)
	return nil
}

// Layer returns a committed or draft layer by identifier.
func (g *LandlockRulesetGuard) Layer(layerID string) (RulesetLayer, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if layer, ok := g.drafts[layerID]; ok {
		return cloneLayer(*layer), true
	}
	for _, layer := range g.committed {
		if layer.LayerID == layerID {
			return cloneLayer(layer), true
		}
	}
	return RulesetLayer{}, false
}

// LayerCount returns the number of committed layers.
func (g *LandlockRulesetGuard) LayerCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.committed)
}

// DraftCount returns the number of draft layers.
func (g *LandlockRulesetGuard) DraftCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.drafts)
}

// EffectiveMask returns the intersection of the base mask and all committed layers.
func (g *LandlockRulesetGuard) EffectiveMask() AccessMask {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.effectiveMaskLocked()
}

// Allowed returns the effective access mask at one path.
func (g *LandlockRulesetGuard) Allowed(rulePath string) AccessMask {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.committed) == 0 {
		return 0
	}
	var allowed AccessMask
	for i, layer := range g.committed {
		mask, ok := layerMaskForPath(layer, rulePath)
		if !ok {
			return 0
		}
		if i == 0 {
			allowed = mask
		} else {
			allowed &= mask
		}
	}
	return allowed
}

// Check reports whether the requested access is fully allowed at the path.
func (g *LandlockRulesetGuard) Check(rulePath string, requested AccessMask) error {
	if !validRulePath(rulePath) {
		return ErrInvalidPath
	}
	if !isKnownMask(requested) {
		return ErrInvalidAccess
	}
	if requested&^g.Allowed(rulePath) != 0 {
		return ErrAccessDenied
	}
	return nil
}

// RemoveLastLayer pops the most recently committed layer.
func (g *LandlockRulesetGuard) RemoveLastLayer() (RulesetLayer, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.committed) == 0 {
		return RulesetLayer{}, false
	}
	last := len(g.committed) - 1
	removed := g.committed[last]
	g.committed = g.committed[:last]
	return cloneLayer(removed), true
}

// Snapshot exports committed layers and drafts in deterministic order.
func (g *LandlockRulesetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := rulesetSnapshot{
		Version:   snapshotVersion,
		Committed: make([]RulesetLayer, 0, len(g.committed)),
		Drafts:    make([]RulesetLayer, 0, len(g.draftOrder)),
	}
	for _, layer := range g.committed {
		snap.Committed = append(snap.Committed, cloneLayer(layer))
	}
	for _, id := range g.draftOrder {
		snap.Drafts = append(snap.Drafts, cloneLayer(*g.drafts[id]))
	}
	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole stack from a snapshot.
func (g *LandlockRulesetGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap rulesetSnapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	committed := make([]RulesetLayer, 0, len(snap.Committed))
	drafts := make(map[string]*RulesetLayer)
	draftOrder := make([]string, 0, len(snap.Drafts))
	seenIDs := make(map[string]struct{})

	effective := g.cfg.BaseMask
	for i, layer := range snap.Committed {
		if err := validateRestoredLayer(layer, LayerCommitted, g.cfg, true); err != nil {
			return err
		}
		if _, ok := seenIDs[layer.LayerID]; ok {
			return ErrBadSnapshot
		}
		if layer.Handled&^effective != 0 {
			return ErrBadSnapshot
		}
		effective &= layer.Handled
		layer.CommittedSeq = i + 1
		committed = append(committed, cloneLayer(layer))
		seenIDs[layer.LayerID] = struct{}{}
	}
	if len(committed) > g.cfg.MaxLayers {
		return ErrBadSnapshot
	}
	for _, layer := range snap.Drafts {
		if err := validateRestoredLayer(layer, LayerDraft, g.cfg, false); err != nil {
			return err
		}
		if _, ok := seenIDs[layer.LayerID]; ok {
			return ErrBadSnapshot
		}
		copied := cloneLayer(layer)
		copied.Status = LayerDraft
		copied.CommittedSeq = 0
		drafts[layer.LayerID] = &copied
		draftOrder = append(draftOrder, layer.LayerID)
		seenIDs[layer.LayerID] = struct{}{}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.committed = committed
	g.drafts = drafts
	g.draftOrder = draftOrder
	g.seq = len(committed)
	return nil
}

func (g *LandlockRulesetGuard) effectiveMaskLocked() AccessMask {
	mask := g.cfg.BaseMask
	for _, layer := range g.committed {
		mask &= layer.Handled
	}
	return mask
}

func (g *LandlockRulesetGuard) removeDraftOrder(layerID string) {
	for i, id := range g.draftOrder {
		if id == layerID {
			g.draftOrder = append(g.draftOrder[:i], g.draftOrder[i+1:]...)
			return
		}
	}
}

// layerMaskForPath returns the access granted by the single deepest matching
// rule of one layer. Parent and child rules are never merged.
func layerMaskForPath(layer RulesetLayer, target string) (AccessMask, bool) {
	bestIndex := -1
	for i, rule := range layer.Rules {
		if !pathPrefixed(rule.Path, target) {
			continue
		}
		if bestIndex == -1 || len(rule.Path) > len(layer.Rules[bestIndex].Path) {
			bestIndex = i
		}
	}
	if bestIndex == -1 {
		return 0, false
	}
	return layer.Rules[bestIndex].Access, true
}

func validateRestoredLayer(layer RulesetLayer, status string, cfg LandlockConfig, requireRules bool) error {
	if strings.TrimSpace(layer.LayerID) == "" || layer.Status != status {
		return ErrBadSnapshot
	}
	if !isKnownMask(layer.Handled) {
		return ErrBadSnapshot
	}
	if err := checkABISupport(cfg.ABI, layer.Handled); err != nil {
		return ErrBadSnapshot
	}
	if requireRules && len(layer.Rules) == 0 {
		return ErrBadSnapshot
	}
	seenPaths := make(map[string]struct{})
	for _, rule := range layer.Rules {
		if !validRulePath(rule.Path) {
			return ErrBadSnapshot
		}
		if _, ok := seenPaths[rule.Path]; ok {
			return ErrBadSnapshot
		}
		seenPaths[rule.Path] = struct{}{}
		if !isKnownMask(rule.Access) || rule.Access&^layer.Handled != 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}

func checkABISupport(abi int, handled AccessMask) error {
	if abi < 1 {
		return ErrUnsupportedABI
	}
	if abi < 2 && handled&AccessMakeDir != 0 {
		return ErrUnsupportedABI
	}
	return nil
}

func isKnownMask(mask AccessMask) bool {
	return mask != 0 && mask&^AccessAll == 0
}

func validRulePath(rulePath string) bool {
	if rulePath == "" || rulePath[0] != '/' {
		return false
	}
	if rulePath == "/" {
		return true
	}
	if strings.HasSuffix(rulePath, "/") || strings.Contains(rulePath, "//") {
		return false
	}
	for _, segment := range strings.Split(rulePath, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func pathPrefixed(rulePath, target string) bool {
	if rulePath == "/" {
		return true
	}
	if target == rulePath {
		return true
	}
	return strings.HasPrefix(target, rulePath+"/")
}

func cloneLayer(layer RulesetLayer) RulesetLayer {
	copied := layer
	if layer.Rules != nil {
		copied.Rules = append([]PathRule(nil), layer.Rules...)
	}
	return copied
}
