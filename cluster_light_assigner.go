package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the cluster light assigner.
var (
	ErrInvalidConfig = errors.New("invalid grid config")
	ErrInvalidLight  = errors.New("invalid light spec")
	ErrLightLimit    = errors.New("light limit reached")
	ErrTickOrder     = errors.New("tick order violation")
	ErrClusterRange  = errors.New("cluster coordinate out of range")
	ErrBadSnapshot   = errors.New("malformed assigner snapshot")
)

// GridConfig describes the three dimensional cluster grid.
type GridConfig struct {
	MinX                float64
	MinY                float64
	MinZ                float64
	CellSize            float64
	DimX                int
	DimY                int
	DimZ                int
	MaxLights           int
	MaxLightsPerCluster int
}

// LightSpec is one spherical light source.
type LightSpec struct {
	ID       string
	X        float64
	Y        float64
	Z        float64
	Radius   float64
	Priority int
	Enabled  bool
}

// LightView is the stored form of a light.
type LightView struct {
	ID       string
	X        float64
	Y        float64
	Z        float64
	Radius   float64
	Priority int
	Enabled  bool
}

// ClusterCoord identifies one cell of the grid.
type ClusterCoord struct {
	X int
	Y int
	Z int
}

// ClusterAssignment is the light list of one non-empty cluster.
type ClusterAssignment struct {
	Coord   ClusterCoord
	Lights  []string
	Dropped int
}

// FrameAssignments is the result of one build for one tick.
type FrameAssignments struct {
	Tick       uint64
	Clusters   []ClusterAssignment
	References int
	Dropped    int
}

// GridStats summarizes the current state.
type GridStats struct {
	Lights     int
	Clusters   int
	References int
	Dropped    int
	Tick       uint64
}

// ClusterLightAssigner builds light to cluster coverage per render frame.
type ClusterLightAssigner struct {
	mu  sync.Mutex
	cfg GridConfig
}

// NewClusterLightAssigner creates an empty assigner.
func NewClusterLightAssigner(cfg GridConfig) *ClusterLightAssigner {
	return &ClusterLightAssigner{cfg: cfg}
}

// Config returns the configured grid.
func (a *ClusterLightAssigner) Config() GridConfig {
	return a.cfg
}

// ConfigureGrid replaces the grid and invalidates the frame cache.
func (a *ClusterLightAssigner) ConfigureGrid(cfg GridConfig) error {
	return errNotImplemented
}

// UpsertLight inserts or replaces one light.
func (a *ClusterLightAssigner) UpsertLight(spec LightSpec) (LightView, error) {
	return LightView{}, errNotImplemented
}

// RemoveLight removes one light and reports whether it existed.
func (a *ClusterLightAssigner) RemoveLight(id string) (bool, error) {
	return false, errNotImplemented
}

// SetTick advances the render frame number.
func (a *ClusterLightAssigner) SetTick(tick uint64) error {
	return errNotImplemented
}

// CurrentTick returns the current render frame number.
func (a *ClusterLightAssigner) CurrentTick() uint64 {
	return 0
}

// BuildFrame builds the assignments for the current tick.
func (a *ClusterLightAssigner) BuildFrame() (FrameAssignments, error) {
	return FrameAssignments{}, errNotImplemented
}

// Assignments returns the cached assignments of the current tick.
func (a *ClusterLightAssigner) Assignments() (FrameAssignments, bool) {
	return FrameAssignments{}, false
}

// ClusterLightsAt returns the light identifiers of one cluster.
func (a *ClusterLightAssigner) ClusterLightsAt(coord ClusterCoord) ([]string, error) {
	return nil, errNotImplemented
}

// LightClusters returns the clusters covered by one light.
func (a *ClusterLightAssigner) LightClusters(id string) ([]ClusterCoord, bool) {
	return nil, false
}

// Stats returns counters of the last built frame.
func (a *ClusterLightAssigner) Stats() GridStats {
	return GridStats{}
}

// Snapshot serializes lights, grid and tick.
func (a *ClusterLightAssigner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole assigner state from a snapshot.
func (a *ClusterLightAssigner) Restore(data []byte) error {
	return errNotImplemented
}
