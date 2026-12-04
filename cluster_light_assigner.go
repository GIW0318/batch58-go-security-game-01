package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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
	mu sync.Mutex

	cfg    GridConfig
	tick   uint64
	lights map[string]LightView

	hasFrame      bool
	frame         FrameAssignments
	clusterLights map[ClusterCoord][]string
}

// NewClusterLightAssigner creates an empty assigner.
func NewClusterLightAssigner(cfg GridConfig) *ClusterLightAssigner {
	return &ClusterLightAssigner{
		cfg:    cfg,
		lights: make(map[string]LightView),
	}
}

// Config returns the configured grid.
func (a *ClusterLightAssigner) Config() GridConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// ConfigureGrid replaces the grid and invalidates the frame cache.
func (a *ClusterLightAssigner) ConfigureGrid(cfg GridConfig) error {
	if err := validateGridConfig(cfg); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	a.invalidateFrameLocked()
	return nil
}

// UpsertLight inserts or replaces one light.
func (a *ClusterLightAssigner) UpsertLight(spec LightSpec) (LightView, error) {
	if err := validateLight(spec.ID, spec.X, spec.Y, spec.Z, spec.Radius, spec.Priority); err != nil {
		return LightView{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if err := validateGridConfig(a.cfg); err != nil {
		return LightView{}, err
	}
	if _, exists := a.lights[spec.ID]; !exists && len(a.lights) >= a.cfg.MaxLights {
		return LightView{}, ErrLightLimit
	}

	view := LightView{
		ID:       spec.ID,
		X:        spec.X,
		Y:        spec.Y,
		Z:        spec.Z,
		Radius:   spec.Radius,
		Priority: spec.Priority,
		Enabled:  spec.Enabled,
	}
	if a.lights == nil {
		a.lights = make(map[string]LightView)
	}
	a.lights[view.ID] = view
	a.invalidateFrameLocked()
	return view, nil
}

// RemoveLight removes one light and reports whether it existed.
func (a *ClusterLightAssigner) RemoveLight(id string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.lights[id]; !exists {
		return false, nil
	}
	delete(a.lights, id)
	a.invalidateFrameLocked()
	return true, nil
}

// SetTick advances the render frame number.
func (a *ClusterLightAssigner) SetTick(tick uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if tick < a.tick {
		return ErrTickOrder
	}
	if tick != a.tick {
		a.tick = tick
		a.invalidateFrameLocked()
	}
	return nil
}

// CurrentTick returns the current render frame number.
func (a *ClusterLightAssigner) CurrentTick() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tick
}

// BuildFrame builds the assignments for the current tick.
func (a *ClusterLightAssigner) BuildFrame() (FrameAssignments, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.hasFrame && a.frame.Tick == a.tick {
		return cloneFrame(a.frame), nil
	}
	if err := validateGridConfig(a.cfg); err != nil {
		return FrameAssignments{}, err
	}

	a.frame = a.buildFrameLocked()
	a.hasFrame = true
	return cloneFrame(a.frame), nil
}

// Assignments returns the cached assignments of the current tick.
func (a *ClusterLightAssigner) Assignments() (FrameAssignments, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.hasFrame || a.frame.Tick != a.tick {
		return FrameAssignments{}, false
	}
	return cloneFrame(a.frame), true
}

// ClusterLightsAt returns the light identifiers of one cluster.
func (a *ClusterLightAssigner) ClusterLightsAt(coord ClusterCoord) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := validateGridConfig(a.cfg); err != nil {
		return nil, err
	}
	if coord.X < 0 || coord.Y < 0 || coord.Z < 0 ||
		coord.X >= a.cfg.DimX || coord.Y >= a.cfg.DimY || coord.Z >= a.cfg.DimZ {
		return nil, ErrClusterRange
	}

	if !a.hasFrame || a.frame.Tick != a.tick {
		return []string{}, nil
	}
	lights, ok := a.clusterLights[coord]
	if !ok {
		return []string{}, nil
	}
	return append([]string{}, lights...), nil
}

// LightClusters returns the clusters covered by one light.
func (a *ClusterLightAssigner) LightClusters(id string) ([]ClusterCoord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	light, exists := a.lights[id]
	if !exists {
		return nil, false
	}
	if !light.Enabled || validateGridConfig(a.cfg) != nil {
		return []ClusterCoord{}, true
	}

	clusters := a.coveredClustersLocked(light)
	sort.Slice(clusters, func(i, j int) bool {
		return coordLess(clusters[i], clusters[j])
	})
	return clusters, true
}

// Stats returns counters of the last built frame.
func (a *ClusterLightAssigner) Stats() GridStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := GridStats{
		Lights: len(a.lights),
		Tick:   a.tick,
	}
	if a.hasFrame && a.frame.Tick == a.tick {
		stats.Clusters = len(a.frame.Clusters)
		stats.References = a.frame.References
		stats.Dropped = a.frame.Dropped
	}
	return stats
}

// Snapshot serializes lights, grid and tick.
func (a *ClusterLightAssigner) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	lights := make([]LightView, 0, len(a.lights))
	for _, light := range a.lights {
		lights = append(lights, light)
	}
	sort.Slice(lights, func(i, j int) bool {
		return lights[i].ID < lights[j].ID
	})

	data, err := json.Marshal(assignerSnapshot{
		Version: 1,
		Config:  a.cfg,
		Tick:    a.tick,
		Lights:  lights,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole assigner state from a snapshot.
func (a *ClusterLightAssigner) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snapshot assignerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	if err := validateGridConfig(snapshot.Config); err != nil {
		return ErrBadSnapshot
	}

	lights := make(map[string]LightView, len(snapshot.Lights))
	for _, light := range snapshot.Lights {
		if _, exists := lights[light.ID]; exists {
			return ErrBadSnapshot
		}
		if err := validateLight(light.ID, light.X, light.Y, light.Z, light.Radius, light.Priority); err != nil {
			return ErrBadSnapshot
		}
		lights[light.ID] = light
	}
	if snapshot.Tick < a.tick {
		return ErrTickOrder
	}

	a.cfg = snapshot.Config
	a.tick = snapshot.Tick
	a.lights = lights
	a.invalidateFrameLocked()
	return nil
}

type assignerSnapshot struct {
	Version int         `json:"version"`
	Config  GridConfig  `json:"config"`
	Tick    uint64      `json:"tick"`
	Lights  []LightView `json:"lights"`
}

type candidateLight struct {
	id       string
	priority int
}

func validateGridConfig(cfg GridConfig) error {
	if math.IsNaN(cfg.MinX) || math.IsInf(cfg.MinX, 0) ||
		math.IsNaN(cfg.MinY) || math.IsInf(cfg.MinY, 0) ||
		math.IsNaN(cfg.MinZ) || math.IsInf(cfg.MinZ, 0) ||
		math.IsNaN(cfg.CellSize) || math.IsInf(cfg.CellSize, 0) || cfg.CellSize <= 0 ||
		cfg.DimX <= 0 || cfg.DimY <= 0 || cfg.DimZ <= 0 ||
		cfg.MaxLights < 0 || cfg.MaxLightsPerCluster < 0 ||
		cfg.MaxLightsPerCluster > cfg.MaxLights {
		return ErrInvalidConfig
	}
	return nil
}

func validateLight(id string, x, y, z, radius float64, priority int) error {
	if id == "" || radius <= 0 ||
		math.IsNaN(x) || math.IsInf(x, 0) ||
		math.IsNaN(y) || math.IsInf(y, 0) ||
		math.IsNaN(z) || math.IsInf(z, 0) ||
		math.IsNaN(radius) || math.IsInf(radius, 0) ||
		priority < 0 {
		return ErrInvalidLight
	}
	return nil
}

func (a *ClusterLightAssigner) invalidateFrameLocked() {
	a.hasFrame = false
	a.frame = FrameAssignments{}
	a.clusterLights = nil
}

func (a *ClusterLightAssigner) buildFrameLocked() FrameAssignments {
	candidates := make(map[ClusterCoord][]candidateLight)
	for _, light := range a.lights {
		if !light.Enabled {
			continue
		}
		for _, coord := range a.coveredClustersLocked(light) {
			candidates[coord] = append(candidates[coord], candidateLight{
				id:       light.ID,
				priority: light.Priority,
			})
		}
	}

	clusters := make([]ClusterAssignment, 0, len(candidates))
	clusterLights := make(map[ClusterCoord][]string, len(candidates))
	references := 0
	droppedTotal := 0

	for coord, candidates := range candidates {
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].priority != candidates[j].priority {
				return candidates[i].priority > candidates[j].priority
			}
			return candidates[i].id < candidates[j].id
		})

		keep := len(candidates)
		if keep > a.cfg.MaxLightsPerCluster {
			keep = a.cfg.MaxLightsPerCluster
		}
		dropped := len(candidates) - keep
		droppedTotal += dropped
		references += keep
		if keep == 0 {
			continue
		}

		lights := make([]string, keep)
		for i := 0; i < keep; i++ {
			lights[i] = candidates[i].id
		}
		clusters = append(clusters, ClusterAssignment{
			Coord:   coord,
			Lights:  lights,
			Dropped: dropped,
		})
		clusterLights[coord] = lights
	}

	sort.Slice(clusters, func(i, j int) bool {
		return coordLess(clusters[i].Coord, clusters[j].Coord)
	})
	a.clusterLights = clusterLights

	return FrameAssignments{
		Tick:       a.tick,
		Clusters:   clusters,
		References: references,
		Dropped:    droppedTotal,
	}
}

func (a *ClusterLightAssigner) coveredClustersLocked(light LightView) []ClusterCoord {
	xStart, xEnd, okX := clusterIndexRange(light.X, light.Radius, a.cfg.MinX, a.cfg.CellSize, a.cfg.DimX)
	if !okX {
		return []ClusterCoord{}
	}
	yStart, yEnd, okY := clusterIndexRange(light.Y, light.Radius, a.cfg.MinY, a.cfg.CellSize, a.cfg.DimY)
	if !okY {
		return []ClusterCoord{}
	}
	zStart, zEnd, okZ := clusterIndexRange(light.Z, light.Radius, a.cfg.MinZ, a.cfg.CellSize, a.cfg.DimZ)
	if !okZ {
		return []ClusterCoord{}
	}

	clusters := make([]ClusterCoord, 0)
	for z := zStart; z <= zEnd; z++ {
		for y := yStart; y <= yEnd; y++ {
			for x := xStart; x <= xEnd; x++ {
				coord := ClusterCoord{X: x, Y: y, Z: z}
				if a.lightCoversCluster(light, coord) {
					clusters = append(clusters, coord)
				}
			}
		}
	}
	return clusters
}

func (a *ClusterLightAssigner) lightCoversCluster(light LightView, coord ClusterCoord) bool {
	minX := a.cfg.MinX + float64(coord.X)*a.cfg.CellSize
	minY := a.cfg.MinY + float64(coord.Y)*a.cfg.CellSize
	minZ := a.cfg.MinZ + float64(coord.Z)*a.cfg.CellSize
	dx := axisDistance(light.X, minX, a.cfg.CellSize)
	dy := axisDistance(light.Y, minY, a.cfg.CellSize)
	dz := axisDistance(light.Z, minZ, a.cfg.CellSize)
	return math.Hypot(math.Hypot(dx, dy), dz) <= light.Radius
}

func axisDistance(value, min, cellSize float64) float64 {
	max := min + cellSize
	if value < min {
		return min - value
	}
	if value > max {
		return value - max
	}
	return 0
}

func clusterIndexRange(center, radius, origin, cellSize float64, dim int) (int, int, bool) {
	lower := math.Floor((center-radius-origin)/cellSize) - 1
	upper := math.Ceil((center+radius-origin)/cellSize) + 1
	if math.IsNaN(lower) || math.IsNaN(upper) || upper < 0 || lower >= float64(dim) {
		return 0, 0, false
	}

	start := 0
	if !math.IsInf(lower, -1) {
		start = int(lower)
		if start < 0 {
			start = 0
		}
	}
	end := dim - 1
	if !math.IsInf(upper, 1) {
		end = int(upper)
		if end >= dim {
			end = dim - 1
		}
	}
	if start > end {
		return 0, 0, false
	}
	return start, end, true
}

func coordLess(left, right ClusterCoord) bool {
	if left.Z != right.Z {
		return left.Z < right.Z
	}
	if left.Y != right.Y {
		return left.Y < right.Y
	}
	return left.X < right.X
}

func cloneFrame(frame FrameAssignments) FrameAssignments {
	clone := frame
	clone.Clusters = make([]ClusterAssignment, len(frame.Clusters))
	for i, cluster := range frame.Clusters {
		clone.Clusters[i] = cluster
		clone.Clusters[i].Lights = append([]string{}, cluster.Lights...)
	}
	return clone
}
