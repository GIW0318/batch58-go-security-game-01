package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg        PumpConfig
	mu         sync.Mutex
	nodes      map[string]*sceneNode
	children   map[string][]string
	dirty      map[string]bool
	frame      int
	updates    int
	recomputed int
	deferred   int
}

// NewSceneTransformPump builds a pump with an identity root node.
func NewSceneTransformPump(cfg PumpConfig) *SceneTransformPump {
	root := &sceneNode{id: RootID, world: WorldTransform{Scale: 1}, resolved: true}
	return &SceneTransformPump{
		cfg:      cfg,
		nodes:    map[string]*sceneNode{RootID: root},
		children: map[string][]string{RootID: nil},
		dirty:    make(map[string]bool),
	}
}

// Config returns the limits the pump was built with.
func (p *SceneTransformPump) Config() PumpConfig {
	return p.cfg
}

// AddNode inserts one node under an existing parent.
func (p *SceneTransformPump) AddNode(id, parentID string, local LocalTransform) error {
	return errNotImplemented
}

// Reparent moves one node under another parent.
func (p *SceneTransformPump) Reparent(id, newParentID string) error {
	return errNotImplemented
}

// SetLocal replaces the local transform and dirties the subtree.
func (p *SceneTransformPump) SetLocal(id string, local LocalTransform) error {
	return errNotImplemented
}

// RemoveNode removes one node and its whole subtree.
func (p *SceneTransformPump) RemoveNode(id string) (int, error) {
	return 0, errNotImplemented
}

// Update recomputes up to the frame budget of dirty nodes.
func (p *SceneTransformPump) Update() (UpdateReport, error) {
	return UpdateReport{}, errNotImplemented
}

// WorldOf returns the last resolved world transform of one node.
func (p *SceneTransformPump) WorldOf(id string) (WorldTransform, bool) {
	return WorldTransform{}, false
}

// Dirty reports whether one node still waits for recompute.
func (p *SceneTransformPump) Dirty(id string) bool {
	return false
}

// DirtyCount returns how many nodes wait for recompute.
func (p *SceneTransformPump) DirtyCount() int {
	return 0
}

// NodeCount returns how many nodes exist, including the root.
func (p *SceneTransformPump) NodeCount() int {
	return 0
}

// ChildrenOf returns the direct children of one node in ascending order.
func (p *SceneTransformPump) ChildrenOf(id string) []string {
	return nil
}

// Frame returns how many update passes ran.
func (p *SceneTransformPump) Frame() int {
	return 0
}

// Stats summarises the pump.
func (p *SceneTransformPump) Stats() PumpStats {
	return PumpStats{}
}

// Snapshot exports the tree, resolved worlds and dirty marks.
func (p *SceneTransformPump) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pump state from a snapshot.
func (p *SceneTransformPump) Restore(data []byte) error {
	return errNotImplemented
}
