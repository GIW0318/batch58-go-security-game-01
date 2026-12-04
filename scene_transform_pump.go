package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Sentinel errors reported by the transform pump.
var (
	ErrInvalidNode      = errors.New("invalid scene node")
	ErrNodeExists       = errors.New("scene node already exists")
	ErrNodeNotFound     = errors.New("scene node not found")
	ErrNodeBudget       = errors.New("scene node budget exceeded")
	ErrRootProtected    = errors.New("root node is protected")
	ErrCycle            = errors.New("reparent would create a cycle")
	ErrInvalidTransform = errors.New("invalid local transform")
	ErrBadSnapshot      = errors.New("malformed transform snapshot")
)

// RootID is the identifier of the implicit scene root.
const RootID = "root"

// PumpConfig carries the node and recompute limits.
type PumpConfig struct {
	NodeLimit       int
	RecomputeBudget int
	MaxLocalScale   float64
}

// LocalTransform is the transform stored on one scene node.
type LocalTransform struct {
	X            float64
	Y            float64
	Scale        float64
	QuarterTurns int
}

// WorldTransform is the resolved transform in scene space.
type WorldTransform struct {
	X            float64
	Y            float64
	Scale        float64
	QuarterTurns int
}

// UpdateReport describes one recompute pass.
type UpdateReport struct {
	Frame      int
	Recomputed int
	Remaining  int
}

// PumpStats summarises the pump.
type PumpStats struct {
	Nodes      int
	Dirty      int
	Frame      int
	Updates    int
	Recomputed int
	Deferred   int
}

type sceneNode struct {
	id       string
	parent   string
	local    LocalTransform
	world    WorldTransform
	resolved bool
}

// SceneTransformPump owns the scene tree, dirty marks and the frame budget.
type SceneTransformPump struct {
	cfg         PumpConfig
	mu          sync.Mutex
	nodes       map[string]*sceneNode
	children    map[string][]string
	dirty       map[string]bool
	deferredSet map[string]bool
	frame       int
	updates     int
	recomputed  int
	deferred    int
}

// NewSceneTransformPump builds a pump with an identity root node.
func NewSceneTransformPump(cfg PumpConfig) *SceneTransformPump {
	root := &sceneNode{id: RootID, world: WorldTransform{Scale: 1}, resolved: true}
	return &SceneTransformPump{
		cfg:         cfg,
		nodes:       map[string]*sceneNode{RootID: root},
		children:    map[string][]string{RootID: nil},
		dirty:       make(map[string]bool),
		deferredSet: make(map[string]bool),
	}
}

// Config returns the limits the pump was built with.
func (p *SceneTransformPump) Config() PumpConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

func validLocal(local LocalTransform, maxScale float64) bool {
	if math.IsNaN(local.X) || math.IsInf(local.X, 0) ||
		math.IsNaN(local.Y) || math.IsInf(local.Y, 0) {
		return false
	}
	if math.IsNaN(local.Scale) || math.IsInf(local.Scale, 0) || local.Scale <= 0 {
		return false
	}
	if maxScale > 0 && local.Scale > maxScale {
		return false
	}
	return local.QuarterTurns >= 0 && local.QuarterTurns <= 3
}

// markDirtySubtree dirties one node and every descendant.
func (p *SceneTransformPump) markDirtySubtree(id string) {
	p.dirty[id] = true
	for _, child := range p.children[id] {
		p.markDirtySubtree(child)
	}
}

// depthOf counts the hops from one node up to the root.
func (p *SceneTransformPump) depthOf(id string) int {
	depth := 0
	for cur := id; cur != RootID; {
		node, ok := p.nodes[cur]
		if !ok {
			break
		}
		cur = node.parent
		depth++
	}
	return depth
}

// composeWorld applies a parent world transform to a local transform.
func composeWorld(parent WorldTransform, local LocalTransform) WorldTransform {
	x, y := local.X, local.Y
	switch parent.QuarterTurns & 3 {
	case 1:
		x, y = -y, x
	case 2:
		x, y = -x, -y
	case 3:
		x, y = y, -x
	}
	return WorldTransform{
		X:            parent.X + parent.Scale*x,
		Y:            parent.Y + parent.Scale*y,
		Scale:        parent.Scale * local.Scale,
		QuarterTurns: (parent.QuarterTurns + local.QuarterTurns) & 3,
	}
}

// AddNode inserts one node under an existing parent.
func (p *SceneTransformPump) AddNode(id, parentID string, local LocalTransform) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id == "" {
		return ErrInvalidNode
	}
	if _, ok := p.nodes[id]; ok {
		return ErrNodeExists
	}
	if _, ok := p.nodes[parentID]; !ok {
		return ErrNodeNotFound
	}
	if !validLocal(local, p.cfg.MaxLocalScale) {
		return ErrInvalidTransform
	}
	if p.cfg.NodeLimit > 0 && len(p.nodes) >= p.cfg.NodeLimit {
		return ErrNodeBudget
	}
	p.nodes[id] = &sceneNode{id: id, parent: parentID, local: local}
	p.children[parentID] = append(p.children[parentID], id)
	p.children[id] = nil
	p.dirty[id] = true
	return nil
}

// Reparent moves one node under another parent.
func (p *SceneTransformPump) Reparent(id, newParentID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id == RootID {
		return ErrRootProtected
	}
	node, ok := p.nodes[id]
	if !ok {
		return ErrNodeNotFound
	}
	if _, ok := p.nodes[newParentID]; !ok {
		return ErrNodeNotFound
	}
	if node.parent == newParentID {
		return nil
	}
	for cur := newParentID; cur != RootID; {
		if cur == id {
			return ErrCycle
		}
		cur = p.nodes[cur].parent
	}
	if id == newParentID {
		return ErrCycle
	}
	p.children[node.parent] = removeChild(p.children[node.parent], id)
	p.children[newParentID] = append(p.children[newParentID], id)
	node.parent = newParentID
	p.markDirtySubtree(id)
	return nil
}

func removeChild(list []string, id string) []string {
	for i, child := range list {
		if child == id {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

// SetLocal replaces the local transform and dirties the subtree.
func (p *SceneTransformPump) SetLocal(id string, local LocalTransform) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id == RootID {
		return ErrRootProtected
	}
	node, ok := p.nodes[id]
	if !ok {
		return ErrNodeNotFound
	}
	if !validLocal(local, p.cfg.MaxLocalScale) {
		return ErrInvalidTransform
	}
	node.local = local
	p.markDirtySubtree(id)
	return nil
}

// RemoveNode removes one node and its whole subtree.
func (p *SceneTransformPump) RemoveNode(id string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id == RootID {
		return 0, ErrRootProtected
	}
	node, ok := p.nodes[id]
	if !ok {
		return 0, ErrNodeNotFound
	}
	removed := p.removeSubtree(id)
	p.children[node.parent] = removeChild(p.children[node.parent], id)
	return removed, nil
}

func (p *SceneTransformPump) removeSubtree(id string) int {
	removed := 1
	for _, child := range p.children[id] {
		removed += p.removeSubtree(child)
	}
	delete(p.nodes, id)
	delete(p.children, id)
	delete(p.dirty, id)
	delete(p.deferredSet, id)
	return removed
}

// Update recomputes up to the frame budget of dirty nodes.
func (p *SceneTransformPump) Update() (UpdateReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frame++
	p.updates++
	budget := p.cfg.RecomputeBudget
	if budget <= 0 || budget > len(p.dirty) {
		budget = len(p.dirty)
	}
	candidates := make([]string, 0, len(p.dirty))
	for id := range p.dirty {
		candidates = append(candidates, id)
	}
	sort.Slice(candidates, func(i, j int) bool {
		di, dj := p.depthOf(candidates[i]), p.depthOf(candidates[j])
		if di != dj {
			return di < dj
		}
		return candidates[i] < candidates[j]
	})
	recomputed := 0
	for _, id := range candidates {
		if recomputed >= budget {
			break
		}
		node, ok := p.nodes[id]
		if !ok {
			delete(p.dirty, id)
			continue
		}
		if node.parent != "" && p.dirty[node.parent] {
			continue
		}
		node.world = composeWorld(p.nodes[node.parent].world, node.local)
		node.resolved = true
		delete(p.dirty, id)
		recomputed++
		p.recomputed++
		if p.deferredSet[id] {
			p.deferred++
			delete(p.deferredSet, id)
		}
	}
	for id := range p.dirty {
		p.deferredSet[id] = true
	}
	return UpdateReport{Frame: p.frame, Recomputed: recomputed, Remaining: len(p.dirty)}, nil
}

// WorldOf returns the last resolved world transform of one node.
func (p *SceneTransformPump) WorldOf(id string) (WorldTransform, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	node, ok := p.nodes[id]
	if !ok {
		return WorldTransform{}, false
	}
	return node.world, true
}

// Dirty reports whether one node still waits for recompute.
func (p *SceneTransformPump) Dirty(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dirty[id]
}

// DirtyCount returns how many nodes wait for recompute.
func (p *SceneTransformPump) DirtyCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.dirty)
}

// NodeCount returns how many nodes exist, including the root.
func (p *SceneTransformPump) NodeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.nodes)
}

// ChildrenOf returns the direct children of one node in ascending order.
func (p *SceneTransformPump) ChildrenOf(id string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.nodes[id]; !ok {
		return nil
	}
	out := append([]string(nil), p.children[id]...)
	sort.Strings(out)
	return out
}

// Frame returns how many update passes ran.
func (p *SceneTransformPump) Frame() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.frame
}

// Stats summarises the pump.
func (p *SceneTransformPump) Stats() PumpStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PumpStats{
		Nodes:      len(p.nodes),
		Dirty:      len(p.dirty),
		Frame:      p.frame,
		Updates:    p.updates,
		Recomputed: p.recomputed,
		Deferred:   p.deferred,
	}
}

type snapshotNode struct {
	ID       string         `json:"id"`
	Parent   string         `json:"parent"`
	Local    LocalTransform `json:"local"`
	World    WorldTransform `json:"world"`
	Resolved bool           `json:"resolved"`
}

type snapshotData struct {
	Config     PumpConfig     `json:"config"`
	Frame      int            `json:"frame"`
	Updates    int            `json:"updates"`
	Recomputed int            `json:"recomputed"`
	Deferred   int            `json:"deferred"`
	Nodes      []snapshotNode `json:"nodes"`
	Dirty      []string       `json:"dirty"`
}

// Snapshot exports the tree, resolved worlds and dirty marks.
func (p *SceneTransformPump) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	data := snapshotData{
		Config:     p.cfg,
		Frame:      p.frame,
		Updates:    p.updates,
		Recomputed: p.recomputed,
		Deferred:   p.deferred,
		Nodes:      make([]snapshotNode, 0, len(p.nodes)),
		Dirty:      make([]string, 0, len(p.dirty)),
	}
	ids := make([]string, 0, len(p.nodes))
	for id := range p.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		node := p.nodes[id]
		data.Nodes = append(data.Nodes, snapshotNode{
			ID:       node.id,
			Parent:   node.parent,
			Local:    node.local,
			World:    node.world,
			Resolved: node.resolved,
		})
	}
	for id := range p.dirty {
		data.Dirty = append(data.Dirty, id)
	}
	sort.Strings(data.Dirty)
	return json.Marshal(data)
}

// Restore replaces the whole pump state from a snapshot.
func (p *SceneTransformPump) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	nodes := make(map[string]*sceneNode, len(snap.Nodes))
	children := make(map[string][]string, len(snap.Nodes))
	for _, sn := range snap.Nodes {
		if sn.ID == "" {
			return ErrBadSnapshot
		}
		if _, dup := nodes[sn.ID]; dup {
			return ErrBadSnapshot
		}
		nodes[sn.ID] = &sceneNode{
			id:       sn.ID,
			parent:   sn.Parent,
			local:    sn.Local,
			world:    sn.World,
			resolved: sn.Resolved,
		}
		children[sn.ID] = nil
	}
	root, ok := nodes[RootID]
	if !ok || root.parent != "" {
		return ErrBadSnapshot
	}
	for id, node := range nodes {
		if id == RootID {
			continue
		}
		if _, ok := nodes[node.parent]; !ok {
			return ErrBadSnapshot
		}
		children[node.parent] = append(children[node.parent], id)
	}
	for id := range nodes {
		seen := map[string]bool{id: true}
		for cur := nodes[id].parent; cur != ""; cur = nodes[cur].parent {
			if seen[cur] {
				return ErrBadSnapshot
			}
			seen[cur] = true
		}
		if !seen[RootID] {
			return ErrBadSnapshot
		}
	}
	dirty := make(map[string]bool, len(snap.Dirty))
	for _, id := range snap.Dirty {
		if _, ok := nodes[id]; !ok {
			return ErrBadSnapshot
		}
		dirty[id] = true
	}
	deferredSet := make(map[string]bool, len(dirty))
	for id := range dirty {
		deferredSet[id] = true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nodes = nodes
	p.children = children
	p.dirty = dirty
	p.deferredSet = deferredSet
	p.frame = snap.Frame
	p.updates = snap.Updates
	p.recomputed = snap.Recomputed
	p.deferred = snap.Deferred
	return nil
}
