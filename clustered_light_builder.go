package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

type cellKey struct {
	x int
	y int
	z int
}

// ClusteredLightBuilder assigns spherical lights to a 3D cluster grid.
type ClusteredLightBuilder struct {
	cfg     ClusterConfig
	mu      sync.Mutex
	started bool
	built   bool
	frame   uint64
	lights  map[string]Light
	cells   map[cellKey][]string
	stats   BuildStats
}

// NewClusteredLightBuilder builds an empty builder with the given grid.
func NewClusteredLightBuilder(cfg ClusterConfig) *ClusteredLightBuilder {
	return &ClusteredLightBuilder{cfg: cfg, lights: map[string]Light{}}
}

// Config returns the grid and budget the builder was built with.
func (b *ClusteredLightBuilder) Config() ClusterConfig {
	return b.cfg
}

func (c ClusterConfig) valid() bool {
	return c.GridX > 0 && c.GridY > 0 && c.GridZ > 0 &&
		c.MaxLightsPerCell > 0 && c.MaxAssignments > 0 && c.CellSize > 0
}

// BeginFrame starts a new frame after the previous frame number.
func (b *ClusteredLightBuilder) BeginFrame(frame uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.cfg.valid() {
		return ErrInvalidConfig
	}
	if b.started && frame <= b.frame {
		return ErrInvalidFrame
	}
	b.started = true
	b.built = false
	b.frame = frame
	b.lights = make(map[string]Light)
	b.cells = nil
	b.stats = BuildStats{}
	return nil
}

// AddLight registers one light for the current frame.
func (b *ClusteredLightBuilder) AddLight(light Light) error {
	if light.ID == "" || light.Radius <= 0 || light.Intensity < 0 || light.Priority < 0 {
		return ErrInvalidLight
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.started {
		return ErrNoFrame
	}
	if b.built {
		return ErrAlreadyBuilt
	}
	b.lights[light.ID] = light
	return nil
}

// Build computes the per-cluster light assignment of the current frame.
func (b *ClusteredLightBuilder) Build() (BuildStats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.started {
		return BuildStats{}, ErrNoFrame
	}
	if b.built {
		return BuildStats{}, ErrAlreadyBuilt
	}
	candidates := make(map[cellKey][]Light)
	for _, light := range b.lights {
		light := light
		forEachCell(b.cfg, light, func(key cellKey) {
			candidates[key] = append(candidates[key], light)
		})
	}
	stats := BuildStats{Frame: b.frame, Lights: len(b.lights)}
	assigned := make(map[cellKey][]string)
	used := 0
	for x := 0; x < b.cfg.GridX; x++ {
		for y := 0; y < b.cfg.GridY; y++ {
			for z := 0; z < b.cfg.GridZ; z++ {
				key := cellKey{x: x, y: y, z: z}
				cands := candidates[key]
				if len(cands) == 0 {
					continue
				}
				sort.Slice(cands, func(i, j int) bool {
					if cands[i].Priority != cands[j].Priority {
						return cands[i].Priority > cands[j].Priority
					}
					if cands[i].Intensity != cands[j].Intensity {
						return cands[i].Intensity > cands[j].Intensity
					}
					return cands[i].ID < cands[j].ID
				})
				keep := b.cfg.MaxLightsPerCell
				if keep > len(cands) {
					keep = len(cands)
				}
				if len(cands) > b.cfg.MaxLightsPerCell {
					stats.OverflowCells++
					stats.DroppedLights += len(cands) - b.cfg.MaxLightsPerCell
				}
				if room := b.cfg.MaxAssignments - used; keep > room {
					stats.BudgetExceeded = true
					stats.DroppedLights += keep - room
					keep = room
				}
				if keep == 0 {
					continue
				}
				ids := make([]string, 0, keep)
				for _, light := range cands[:keep] {
					ids = append(ids, light.ID)
				}
				sort.Strings(ids)
				assigned[key] = ids
				used += keep
				stats.Cells++
			}
		}
	}
	stats.Assignments = used
	b.cells = assigned
	b.stats = stats
	b.built = true
	return stats, nil
}

// axisRange maps the closed interval [center-radius, center+radius] onto the
// clamped cell index range of one axis. Tangency with a cell boundary keeps
// the cells on both sides. ok is false when the interval misses the grid.
func axisRange(origin, size float64, cells int, center, radius float64) (lo, hi int, ok bool) {
	lo = int(math.Ceil((center-radius-origin)/size)) - 1
	hi = int(math.Floor((center + radius - origin) / size))
	if hi < 0 || lo >= cells {
		return 0, 0, false
	}
	if lo < 0 {
		lo = 0
	}
	if hi >= cells {
		hi = cells - 1
	}
	return lo, hi, true
}

func forEachCell(cfg ClusterConfig, light Light, visit func(cellKey)) {
	x0, x1, ok := axisRange(cfg.OriginX, cfg.CellSize, cfg.GridX, light.X, light.Radius)
	if !ok {
		return
	}
	y0, y1, ok := axisRange(cfg.OriginY, cfg.CellSize, cfg.GridY, light.Y, light.Radius)
	if !ok {
		return
	}
	z0, z1, ok := axisRange(cfg.OriginZ, cfg.CellSize, cfg.GridZ, light.Z, light.Radius)
	if !ok {
		return
	}
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			for z := z0; z <= z1; z++ {
				visit(cellKey{x: x, y: y, z: z})
			}
		}
	}
}

// ClusterLights returns the light identifiers of one cluster.
func (b *ClusteredLightBuilder) ClusterLights(x, y, z int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.built {
		return nil
	}
	if x < 0 || y < 0 || z < 0 || x >= b.cfg.GridX || y >= b.cfg.GridY || z >= b.cfg.GridZ {
		return nil
	}
	ids := b.cells[cellKey{x: x, y: y, z: z}]
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	copy(out, ids)
	return out
}

// LightCount returns the number of lights registered in the current frame.
func (b *ClusteredLightBuilder) LightCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.lights)
}

// OverflowClusters returns how many clusters exceeded the per-cluster limit.
func (b *ClusteredLightBuilder) OverflowClusters() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats.OverflowCells
}

// Stats returns the statistics of the last completed build.
func (b *ClusteredLightBuilder) Stats() BuildStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

const snapshotVersion = 1

type snapshotCell struct {
	X   int      `json:"x"`
	Y   int      `json:"y"`
	Z   int      `json:"z"`
	IDs []string `json:"ids"`
}

type snapshotState struct {
	Version int            `json:"version"`
	Started bool           `json:"started"`
	Built   bool           `json:"built"`
	Frame   uint64         `json:"frame"`
	Lights  []Light        `json:"lights"`
	Cells   []snapshotCell `json:"cells"`
	Stats   BuildStats     `json:"stats"`
}

// Snapshot exports the frame, lights, assignment and statistics.
func (b *ClusteredLightBuilder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := snapshotState{
		Version: snapshotVersion,
		Started: b.started,
		Built:   b.built,
		Frame:   b.frame,
		Stats:   b.stats,
	}
	for _, light := range b.lights {
		state.Lights = append(state.Lights, light)
	}
	sort.Slice(state.Lights, func(i, j int) bool { return state.Lights[i].ID < state.Lights[j].ID })
	keys := make([]cellKey, 0, len(b.cells))
	for key := range b.cells {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].x != keys[j].x {
			return keys[i].x < keys[j].x
		}
		if keys[i].y != keys[j].y {
			return keys[i].y < keys[j].y
		}
		return keys[i].z < keys[j].z
	})
	for _, key := range keys {
		ids := make([]string, len(b.cells[key]))
		copy(ids, b.cells[key])
		state.Cells = append(state.Cells, snapshotCell{X: key.x, Y: key.y, Z: key.z, IDs: ids})
	}
	return json.Marshal(state)
}

// Restore replaces the whole builder state from a snapshot.
func (b *ClusteredLightBuilder) Restore(data []byte) error {
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	lights := make(map[string]Light, len(state.Lights))
	for _, light := range state.Lights {
		lights[light.ID] = light
	}
	cells := make(map[cellKey][]string, len(state.Cells))
	for _, cell := range state.Cells {
		ids := make([]string, len(cell.IDs))
		copy(ids, cell.IDs)
		cells[cellKey{x: cell.X, y: cell.Y, z: cell.Z}] = ids
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.started = state.Started
	b.built = state.Built
	b.frame = state.Frame
	b.lights = lights
	b.cells = cells
	b.stats = state.Stats
	return nil
}
