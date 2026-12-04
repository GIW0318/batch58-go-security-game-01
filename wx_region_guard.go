package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Region protection states.
const (
	RegionWritable   = "writable"
	RegionExecutable = "executable"
)

// Sentinel errors reported by the W^X region guard.
var (
	ErrInvalidRegion  = errors.New("invalid region")
	ErrRegionExists   = errors.New("region already reserved")
	ErrRegionLimit    = errors.New("region budget reached")
	ErrUnknownRegion  = errors.New("region not reserved")
	ErrBudgetExceeded = errors.New("executable byte budget exceeded")
	ErrNotWritable    = errors.New("region is not writable")
	ErrOutOfBounds    = errors.New("write outside region")
	ErrAlreadySealed  = errors.New("region already sealed")
	ErrNotSealed      = errors.New("region is not sealed")
	ErrNotExecutable  = errors.New("region is not executable")
	ErrRegionBusy     = errors.New("region still has execution leases")
	ErrUnknownLease   = errors.New("execution lease not issued")
	ErrStaleLease     = errors.New("execution lease generation is stale")
	ErrBadSnapshot    = errors.New("malformed region snapshot")
)

const (
	defaultPageSize       int64 = 4096
	regionSnapshotVersion       = 1
)

var leaseTokenCounter atomic.Uint64

// WxConfig carries the page size, region cap and executable byte budget.
type WxConfig struct {
	MaxRegions         int
	MaxExecutableBytes int64
	PageSize           int64
}

// RegionInfo is the observable summary of one region.
type RegionInfo struct {
	ID         string
	Bytes      int64
	State      string
	Generation int
}

// ExecLease is one pinned execution right on a sealed region.
type ExecLease struct {
	RegionID   string
	Token      uint64
	Generation int
}

// WxStats reports guard counters.
type WxStats struct {
	Regions         int
	ExecutableBytes int64
	ActiveLeases    int
	Seals           int
}

type wxRegion struct {
	id         string
	bytes      int64
	state      string
	generation int
	leases     int
}

type leaseRecord struct {
	lease  ExecLease
	active bool
}

// WxRegionGuard owns writable and executable memory regions and the
// execution leases that block protection changes.
type WxRegionGuard struct {
	cfg WxConfig

	mu sync.Mutex

	regions         map[string]*wxRegion
	leases          map[uint64]*leaseRecord
	reservedBytes   int64
	executableBytes int64
	sealCount       int
}

// NewWxRegionGuard builds an empty guard with the given limits.
func NewWxRegionGuard(cfg WxConfig) *WxRegionGuard {
	if cfg.PageSize <= 0 {
		cfg.PageSize = defaultPageSize
	}
	return &WxRegionGuard{
		cfg:     cfg,
		regions: make(map[string]*wxRegion),
		leases:  make(map[uint64]*leaseRecord),
	}
}

// Config returns the limits the guard was built with.
func (g *WxRegionGuard) Config() WxConfig {
	return g.cfg
}

// Reserve reserves one writable region and charges the byte budget.
func (g *WxRegionGuard) Reserve(id string, size int64) (RegionInfo, error) {
	if strings.TrimSpace(id) == "" || size <= 0 || size%g.cfg.PageSize != 0 {
		return RegionInfo{}, ErrInvalidRegion
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.regions[id]; ok {
		return RegionInfo{}, ErrRegionExists
	}
	if g.cfg.MaxRegions > 0 && len(g.regions) >= g.cfg.MaxRegions {
		return RegionInfo{}, ErrRegionLimit
	}
	if size > math.MaxInt64-g.reservedBytes {
		return RegionInfo{}, ErrBudgetExceeded
	}
	if g.cfg.MaxExecutableBytes > 0 {
		if size > g.cfg.MaxExecutableBytes || g.reservedBytes > g.cfg.MaxExecutableBytes-size {
			return RegionInfo{}, ErrBudgetExceeded
		}
	}

	region := &wxRegion{
		id:    id,
		bytes: size,
		state: RegionWritable,
	}
	g.regions[id] = region
	g.reservedBytes += size
	return regionInfo(region), nil
}

// Write records one write inside a writable region.
func (g *WxRegionGuard) Write(id string, offset, n int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	region, ok := g.regions[id]
	if !ok {
		return ErrUnknownRegion
	}
	if region.state != RegionWritable {
		return ErrNotWritable
	}
	if offset < 0 || n <= 0 || offset > region.bytes || n > region.bytes-offset {
		return ErrOutOfBounds
	}
	return nil
}

// Seal moves one region from writable to executable.
func (g *WxRegionGuard) Seal(id string) (RegionInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	region, ok := g.regions[id]
	if !ok {
		return RegionInfo{}, ErrUnknownRegion
	}
	if region.state == RegionExecutable {
		return RegionInfo{}, ErrAlreadySealed
	}

	region.state = RegionExecutable
	region.generation++
	g.executableBytes += region.bytes
	g.sealCount++
	return regionInfo(region), nil
}

// Unseal moves one unleased executable region back to writable.
func (g *WxRegionGuard) Unseal(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	region, ok := g.regions[id]
	if !ok {
		return ErrUnknownRegion
	}
	if region.state == RegionWritable {
		return ErrNotSealed
	}
	if region.leases > 0 {
		return ErrRegionBusy
	}

	region.state = RegionWritable
	region.generation++
	g.executableBytes -= region.bytes
	return nil
}

// Acquire pins one executable region for the caller.
func (g *WxRegionGuard) Acquire(id string) (ExecLease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	region, ok := g.regions[id]
	if !ok {
		return ExecLease{}, ErrUnknownRegion
	}
	if region.state != RegionExecutable {
		return ExecLease{}, ErrNotExecutable
	}

	token := nextLeaseToken()

	lease := ExecLease{
		RegionID:   region.id,
		Token:      token,
		Generation: region.generation,
	}
	g.leases[token] = &leaseRecord{lease: lease, active: true}
	region.leases++
	return lease, nil
}

// Release releases one execution lease; releasing twice is harmless.
func (g *WxRegionGuard) Release(lease ExecLease) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.leases[lease.Token]
	if !ok {
		return ErrUnknownLease
	}
	if !record.active {
		return nil
	}
	if record.lease.RegionID != lease.RegionID || record.lease.Generation != lease.Generation {
		return ErrStaleLease
	}

	region, ok := g.regions[record.lease.RegionID]
	if !ok {
		return ErrUnknownRegion
	}
	record.active = false
	region.leases--
	return nil
}

// Free releases one unleased region and returns its budget.
func (g *WxRegionGuard) Free(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	region, ok := g.regions[id]
	if !ok {
		return ErrUnknownRegion
	}
	if region.leases > 0 {
		return ErrRegionBusy
	}

	if region.state == RegionExecutable {
		g.executableBytes -= region.bytes
	}
	g.reservedBytes -= region.bytes
	delete(g.regions, id)
	return nil
}

// Info returns one region summary.
func (g *WxRegionGuard) Info(id string) (RegionInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	region, ok := g.regions[id]
	if !ok {
		return RegionInfo{}, false
	}
	return regionInfo(region), true
}

// List returns every region ordered by identifier.
func (g *WxRegionGuard) List() []RegionInfo {
	g.mu.Lock()
	defer g.mu.Unlock()

	regions := make([]RegionInfo, 0, len(g.regions))
	for _, region := range g.regions {
		regions = append(regions, regionInfo(region))
	}
	sort.Slice(regions, func(i, j int) bool { return regions[i].ID < regions[j].ID })
	return regions
}

// ExecutableBytes returns the bytes currently in executable state.
func (g *WxRegionGuard) ExecutableBytes() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.executableBytes
}

type regionSnapshot struct {
	ID         *string `json:"id"`
	Bytes      *int64  `json:"bytes"`
	State      *string `json:"state"`
	Generation *int    `json:"generation"`
}

type guardSnapshot struct {
	Version *int             `json:"version"`
	Regions []regionSnapshot `json:"regions"`
	Seals   *int             `json:"seals"`
}

// Snapshot exports regions and counters, without execution leases.
func (g *WxRegionGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	version := regionSnapshotVersion
	seals := g.sealCount
	regions := make([]regionSnapshot, 0, len(g.regions))
	for _, region := range g.regions {
		id := region.id
		size := region.bytes
		state := region.state
		generation := region.generation
		regions = append(regions, regionSnapshot{
			ID:         &id,
			Bytes:      &size,
			State:      &state,
			Generation: &generation,
		})
	}
	sort.Slice(regions, func(i, j int) bool { return *regions[i].ID < *regions[j].ID })

	return json.Marshal(guardSnapshot{
		Version: &version,
		Regions: regions,
		Seals:   &seals,
	})
}

// Restore replaces the whole guard state from a snapshot.
func (g *WxRegionGuard) Restore(data []byte) error {
	doc, err := decodeSnapshot(data, g.cfg)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.regions = doc.regions
	g.reservedBytes = doc.reservedBytes
	g.executableBytes = doc.executableBytes
	g.sealCount = doc.seals
	g.leases = make(map[uint64]*leaseRecord)
	return nil
}

// Stats reports guard counters.
func (g *WxRegionGuard) Stats() WxStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	activeLeases := 0
	for _, record := range g.leases {
		if record.active {
			activeLeases++
		}
	}
	return WxStats{
		Regions:         len(g.regions),
		ExecutableBytes: g.executableBytes,
		ActiveLeases:    activeLeases,
		Seals:           g.sealCount,
	}
}

type decodedSnapshot struct {
	regions         map[string]*wxRegion
	reservedBytes   int64
	executableBytes int64
	seals           int
}

func decodeSnapshot(data []byte, cfg WxConfig) (decodedSnapshot, error) {
	if len(data) == 0 {
		return decodedSnapshot{}, ErrBadSnapshot
	}

	var doc guardSnapshot
	if err := json.Unmarshal(data, &doc); err != nil {
		return decodedSnapshot{}, ErrBadSnapshot
	}
	if doc.Version == nil || *doc.Version != regionSnapshotVersion || doc.Regions == nil || doc.Seals == nil || *doc.Seals < 0 {
		return decodedSnapshot{}, ErrBadSnapshot
	}
	if cfg.MaxRegions > 0 && len(doc.Regions) > cfg.MaxRegions {
		return decodedSnapshot{}, ErrBadSnapshot
	}

	regions := make(map[string]*wxRegion, len(doc.Regions))
	var reservedBytes int64
	var executableBytes int64
	seenSealedGenerations := 0
	for _, item := range doc.Regions {
		if item.ID == nil || item.Bytes == nil || item.State == nil || item.Generation == nil {
			return decodedSnapshot{}, ErrBadSnapshot
		}
		id := *item.ID
		size := *item.Bytes
		state := *item.State
		generation := *item.Generation
		if strings.TrimSpace(id) == "" || size <= 0 || size%cfg.PageSize != 0 || generation < 0 {
			return decodedSnapshot{}, ErrBadSnapshot
		}
		if state != RegionWritable && state != RegionExecutable {
			return decodedSnapshot{}, ErrBadSnapshot
		}
		if (generation%2 == 1) != (state == RegionExecutable) {
			return decodedSnapshot{}, ErrBadSnapshot
		}
		if _, exists := regions[id]; exists {
			return decodedSnapshot{}, ErrBadSnapshot
		}
		if size > math.MaxInt64-reservedBytes {
			return decodedSnapshot{}, ErrBadSnapshot
		}
		reservedBytes += size
		if state == RegionExecutable {
			executableBytes += size
			seenSealedGenerations++
		}
		regions[id] = &wxRegion{
			id:         id,
			bytes:      size,
			state:      state,
			generation: generation,
		}
	}

	if cfg.MaxExecutableBytes > 0 && reservedBytes > cfg.MaxExecutableBytes {
		return decodedSnapshot{}, ErrBadSnapshot
	}
	if seenSealedGenerations > *doc.Seals {
		return decodedSnapshot{}, ErrBadSnapshot
	}

	return decodedSnapshot{
		regions:         regions,
		reservedBytes:   reservedBytes,
		executableBytes: executableBytes,
		seals:           *doc.Seals,
	}, nil
}

func regionInfo(region *wxRegion) RegionInfo {
	return RegionInfo{
		ID:         region.id,
		Bytes:      region.bytes,
		State:      region.state,
		Generation: region.generation,
	}
}

func nextLeaseToken() uint64 {
	for {
		token := leaseTokenCounter.Add(1)
		if token != 0 {
			return token
		}
	}
}
