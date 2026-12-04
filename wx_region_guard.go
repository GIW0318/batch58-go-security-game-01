package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// WxRegionGuard owns writable and executable memory regions and the
// execution leases that block protection changes.
type WxRegionGuard struct {
	cfg WxConfig
	mu  sync.Mutex
}

// NewWxRegionGuard builds an empty guard with the given limits.
func NewWxRegionGuard(cfg WxConfig) *WxRegionGuard {
	return &WxRegionGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *WxRegionGuard) Config() WxConfig {
	return g.cfg
}

// Reserve reserves one writable region and charges the byte budget.
func (g *WxRegionGuard) Reserve(id string, size int64) (RegionInfo, error) {
	return RegionInfo{}, errNotImplemented
}

// Write records one write inside a writable region.
func (g *WxRegionGuard) Write(id string, offset, n int64) error {
	return errNotImplemented
}

// Seal moves one region from writable to executable.
func (g *WxRegionGuard) Seal(id string) (RegionInfo, error) {
	return RegionInfo{}, errNotImplemented
}

// Unseal moves one unleased executable region back to writable.
func (g *WxRegionGuard) Unseal(id string) error {
	return errNotImplemented
}

// Acquire pins one executable region for the caller.
func (g *WxRegionGuard) Acquire(id string) (ExecLease, error) {
	return ExecLease{}, errNotImplemented
}

// Release releases one execution lease; releasing twice is harmless.
func (g *WxRegionGuard) Release(lease ExecLease) error {
	return errNotImplemented
}

// Free releases one unleased region and returns its budget.
func (g *WxRegionGuard) Free(id string) error {
	return errNotImplemented
}

// Info returns one region summary.
func (g *WxRegionGuard) Info(id string) (RegionInfo, bool) {
	return RegionInfo{}, false
}

// List returns every region ordered by identifier.
func (g *WxRegionGuard) List() []RegionInfo {
	return nil
}

// ExecutableBytes returns the bytes currently in executable state.
func (g *WxRegionGuard) ExecutableBytes() int64 {
	return 0
}

// Snapshot exports regions and counters, without execution leases.
func (g *WxRegionGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *WxRegionGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports guard counters.
func (g *WxRegionGuard) Stats() WxStats {
	return WxStats{}
}
