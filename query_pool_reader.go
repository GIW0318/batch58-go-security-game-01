package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the query pool reader.
var (
	ErrInvalidFrame     = errors.New("invalid query frame")
	ErrFrameOrder       = errors.New("query frame moved backwards")
	ErrFrameLimit       = errors.New("frames in flight limit reached")
	ErrFrameNotFound    = errors.New("query frame not found")
	ErrFrameCompleted   = errors.New("query frame already completed")
	ErrFrameResolved    = errors.New("query frame already surfaced")
	ErrPoolFull         = errors.New("query slot pool is full")
	ErrInvalidQuery     = errors.New("invalid query submission")
	ErrQueryNotFound    = errors.New("query handle not found")
	ErrQueryStale       = errors.New("query handle is stale")
	ErrQueryInFlight    = errors.New("query result is not ready")
	ErrQueryNotSurfaced = errors.New("query result has not been surfaced")
	ErrDisjoint         = errors.New("query frame marked disjoint")
	ErrBadSnapshot      = errors.New("malformed query snapshot")
)

// Query kind values.
const (
	QueryOcclusion = "occlusion"
	QueryTimestamp = "timestamp"
)

// QueryPoolConfig carries the slot and read budgets.
type QueryPoolConfig struct {
	MaxSlots          int
	MaxFramesInFlight int
	MaxReadPerFrame   int
}

// QueryHandle identifies one slot at one pool generation.
type QueryHandle struct {
	Slot       int
	Generation uint64
}

// QueryResult is one surfaced GPU query result.
type QueryResult struct {
	Slot       int
	Generation uint64
	Frame      int64
	Kind       string
	Label      string
	Value      uint64
	Sequence   uint64
}

// QueryStats summarises the pool counters.
type QueryStats struct {
	Submitted int
	Completed int
	Surfaced  int
	Released  int
	Disjoint  int
	Stale     int
	Pending   int
}

// QueryPoolReader owns query slots, frame readiness and result surfacing.
type QueryPoolReader struct {
	cfg QueryPoolConfig
	mu  sync.Mutex
}

// NewQueryPoolReader builds an empty reader with the given budgets.
func NewQueryPoolReader(cfg QueryPoolConfig) *QueryPoolReader {
	return &QueryPoolReader{cfg: cfg}
}

// Config returns the budgets the reader was built with.
func (p *QueryPoolReader) Config() QueryPoolConfig {
	return p.cfg
}

// BeginFrame opens one frame for query submission.
func (p *QueryPoolReader) BeginFrame(frame int64) error {
	return errNotImplemented
}

// Submit records one query into a begun frame and returns its handle.
func (p *QueryPoolReader) Submit(frame int64, kind, label string, value uint64) (QueryHandle, error) {
	return QueryHandle{}, errNotImplemented
}

// CompleteFrame marks one frame as finished on the device.
func (p *QueryPoolReader) CompleteFrame(frame int64) (int, error) {
	return 0, errNotImplemented
}

// MarkDisjoint invalidates every result of one completed frame.
func (p *QueryPoolReader) MarkDisjoint(frame int64) error {
	return errNotImplemented
}

// Resolve surfaces the next batch of results of one completed frame.
func (p *QueryPoolReader) Resolve(frame int64) ([]QueryResult, error) {
	return nil, errNotImplemented
}

// Read returns one surfaced result by handle.
func (p *QueryPoolReader) Read(handle QueryHandle) (QueryResult, bool) {
	return QueryResult{}, false
}

// Release frees one surfaced slot for reuse.
func (p *QueryPoolReader) Release(handle QueryHandle) error {
	return errNotImplemented
}

// PendingCount returns the number of occupied query slots.
func (p *QueryPoolReader) PendingCount() int {
	return 0
}

// Reset frees every slot and frame, invalidating all outstanding handles.
func (p *QueryPoolReader) Reset() int {
	return 0
}

// Snapshot exports frames, slots and generation counters.
func (p *QueryPoolReader) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole reader state from a snapshot.
func (p *QueryPoolReader) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current reader counters.
func (p *QueryPoolReader) Stats() QueryStats {
	return QueryStats{}
}
