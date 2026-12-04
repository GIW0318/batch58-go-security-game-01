package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the cluster builder.
var (
	ErrInvalidConfig = errors.New("invalid cluster config")
	ErrInvalidFrame  = errors.New("invalid frame order")
	ErrNoFrame       = errors.New("no frame started")
	ErrInvalidLight  = errors.New("invalid light")
	ErrLightLimit    = errors.New("light limit reached")
	ErrAlreadyBuilt  = errors.New("frame already built")
	ErrBadSnapshot   = errors.New("malformed cluster snapshot")
	ErrClusterRange  = errors.New("cluster index out of range")
)

// ClusterConfig carries the grid shape and the hard budgets.
type ClusterConfig struct {
	GridX            int
	GridY            int
	GridZ            int
	MaxLightsPerCell int
	MaxAssignments   int
	OriginX          float64
	OriginY          float64
	OriginZ          float64
	CellSize         float64
}

// Light is one spherical light registered for the current frame.
type Light struct {
	ID        string
	X         float64
	Y         float64
	Z         float64
	Radius    float64
	Intensity float64
	Priority  int
}

// BuildStats describes one frame's light assignment.
type BuildStats struct {
	Frame          uint64
	Lights         int
	Cells          int
	Assignments    int
	OverflowCells  int
	DroppedLights  int
	BudgetExceeded bool
}

// ClusteredLightBuilder assigns spherical lights to a 3D cluster grid.
type ClusteredLightBuilder struct {
	cfg ClusterConfig
	mu  sync.Mutex
}

// NewClusteredLightBuilder builds an empty builder with the given grid.
func NewClusteredLightBuilder(cfg ClusterConfig) *ClusteredLightBuilder {
	return &ClusteredLightBuilder{cfg: cfg}
}

// Config returns the grid and budget the builder was built with.
func (b *ClusteredLightBuilder) Config() ClusterConfig {
	return b.cfg
}

// BeginFrame starts a new frame after the previous frame number.
func (b *ClusteredLightBuilder) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// AddLight registers one light for the current frame.
func (b *ClusteredLightBuilder) AddLight(light Light) error {
	return errNotImplemented
}

// Build computes the per-cluster light assignment of the current frame.
func (b *ClusteredLightBuilder) Build() (BuildStats, error) {
	return BuildStats{}, errNotImplemented
}

// ClusterLights returns the light identifiers of one cluster.
func (b *ClusteredLightBuilder) ClusterLights(x, y, z int) []string {
	return nil
}

// LightCount returns the number of lights registered in the current frame.
func (b *ClusteredLightBuilder) LightCount() int {
	return 0
}

// OverflowClusters returns how many clusters exceeded the per-cluster limit.
func (b *ClusteredLightBuilder) OverflowClusters() int {
	return 0
}

// Stats returns the statistics of the last completed build.
func (b *ClusteredLightBuilder) Stats() BuildStats {
	return BuildStats{}
}

// Snapshot exports the frame, lights, assignment and statistics.
func (b *ClusteredLightBuilder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole builder state from a snapshot.
func (b *ClusteredLightBuilder) Restore(data []byte) error {
	return errNotImplemented
}
