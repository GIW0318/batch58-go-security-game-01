package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

// queryState is one live query occupying a slot.
type queryState struct {
	Slot       int
	Generation uint64
	Frame      int64
	Kind       string
	Label      string
	Value      uint64
	Sequence   uint64
	Surfaced   bool
}

// slotState is one pool slot with its reuse generation.
type slotState struct {
	Generation uint64
	Query      *queryState
}

// frameState tracks readiness and surfacing progress of one frame.
type frameState struct {
	Completed bool
	Disjoint  bool
	Resolved  bool
	Surfaced  int
	Queries   []*queryState
}

// QueryPoolReader owns query slots, frame readiness and result surfacing.
type QueryPoolReader struct {
	cfg          QueryPoolConfig
	mu           sync.Mutex
	slots        []slotState
	frames       map[int64]*frameState
	inFlight     int
	lastFrame    int64
	hasFrame     bool
	nextSequence uint64
	stats        QueryStats
}

// NewQueryPoolReader builds an empty reader with the given budgets.
func NewQueryPoolReader(cfg QueryPoolConfig) *QueryPoolReader {
	if cfg.MaxSlots < 0 {
		cfg.MaxSlots = 0
	}
	return &QueryPoolReader{
		cfg:          cfg,
		slots:        make([]slotState, cfg.MaxSlots),
		frames:       make(map[int64]*frameState),
		nextSequence: 1,
	}
}

// Config returns the budgets the reader was built with.
func (p *QueryPoolReader) Config() QueryPoolConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// BeginFrame opens one frame for query submission.
func (p *QueryPoolReader) BeginFrame(frame int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hasFrame && frame <= p.lastFrame {
		return ErrFrameOrder
	}
	if p.inFlight >= p.cfg.MaxFramesInFlight {
		return ErrFrameLimit
	}
	p.frames[frame] = &frameState{}
	p.inFlight++
	p.lastFrame = frame
	p.hasFrame = true
	return nil
}

// Submit records one query into a begun frame and returns its handle.
func (p *QueryPoolReader) Submit(frame int64, kind, label string, value uint64) (QueryHandle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.frames[frame]
	if !ok {
		return QueryHandle{}, ErrFrameNotFound
	}
	if f.Completed {
		return QueryHandle{}, ErrFrameCompleted
	}
	if (kind != QueryOcclusion && kind != QueryTimestamp) || label == "" {
		return QueryHandle{}, ErrInvalidQuery
	}
	slot := -1
	for i := range p.slots {
		if p.slots[i].Query == nil {
			slot = i
			break
		}
	}
	if slot < 0 {
		return QueryHandle{}, ErrPoolFull
	}
	s := &p.slots[slot]
	if s.Generation == 0 {
		s.Generation = 1
	}
	q := &queryState{
		Slot:       slot,
		Generation: s.Generation,
		Frame:      frame,
		Kind:       kind,
		Label:      label,
		Value:      value,
		Sequence:   p.nextSequence,
	}
	p.nextSequence++
	s.Query = q
	f.Queries = append(f.Queries, q)
	p.stats.Submitted++
	p.stats.Pending++
	return QueryHandle{Slot: slot, Generation: q.Generation}, nil
}

// CompleteFrame marks one frame as finished on the device.
func (p *QueryPoolReader) CompleteFrame(frame int64) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.frames[frame]
	if !ok {
		return 0, ErrFrameNotFound
	}
	if f.Completed {
		return 0, ErrFrameCompleted
	}
	f.Completed = true
	p.inFlight--
	p.stats.Completed += len(f.Queries)
	return len(f.Queries), nil
}

// MarkDisjoint invalidates every result of one completed frame.
func (p *QueryPoolReader) MarkDisjoint(frame int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.frames[frame]
	if !ok {
		return ErrFrameNotFound
	}
	if !f.Completed {
		return ErrQueryInFlight
	}
	if f.Disjoint {
		return nil
	}
	f.Disjoint = true
	p.stats.Disjoint++
	return nil
}

// Resolve surfaces the next batch of results of one completed frame.
func (p *QueryPoolReader) Resolve(frame int64) ([]QueryResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.frames[frame]
	if !ok {
		return nil, ErrFrameNotFound
	}
	if !f.Completed {
		return nil, ErrQueryInFlight
	}
	if f.Disjoint {
		return nil, ErrDisjoint
	}
	if f.Resolved {
		return nil, ErrFrameResolved
	}
	budget := p.cfg.MaxReadPerFrame
	if budget < 0 {
		budget = 0
	}
	out := make([]QueryResult, 0, budget)
	for _, q := range f.Queries {
		if len(out) >= budget {
			break
		}
		if q.Surfaced {
			continue
		}
		q.Surfaced = true
		f.Surfaced++
		out = append(out, resultOf(q))
	}
	if f.Surfaced == len(f.Queries) {
		f.Resolved = true
	}
	p.stats.Surfaced += len(out)
	return out, nil
}

// Read returns one surfaced result by handle.
func (p *QueryPoolReader) Read(handle QueryHandle) (QueryResult, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q := p.liveQuery(handle)
	if q == nil {
		return QueryResult{}, false
	}
	f := p.frames[q.Frame]
	if f == nil || f.Disjoint || !q.Surfaced {
		return QueryResult{}, false
	}
	return resultOf(q), true
}

// Release frees one surfaced slot for reuse.
func (p *QueryPoolReader) Release(handle QueryHandle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if handle.Slot < 0 || handle.Slot >= len(p.slots) {
		p.stats.Stale++
		return ErrQueryStale
	}
	s := &p.slots[handle.Slot]
	if s.Query == nil || s.Generation != handle.Generation {
		p.stats.Stale++
		return ErrQueryStale
	}
	q := s.Query
	f := p.frames[q.Frame]
	if f == nil || !f.Completed {
		return ErrQueryInFlight
	}
	if !q.Surfaced {
		return ErrQueryNotSurfaced
	}
	s.Query = nil
	s.Generation++
	p.stats.Released++
	p.stats.Pending--
	return nil
}

// PendingCount returns the number of occupied query slots.
func (p *QueryPoolReader) PendingCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats.Pending
}

// Reset frees every slot and frame, invalidating all outstanding handles.
func (p *QueryPoolReader) Reset() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	freed := p.stats.Pending
	for i := range p.slots {
		p.slots[i].Query = nil
		p.slots[i].Generation++
	}
	p.frames = make(map[int64]*frameState)
	p.inFlight = 0
	p.stats.Released += freed
	p.stats.Pending = 0
	return freed
}

// snapshotState is the serialisable form of the whole reader.
type snapshotState struct {
	LastFrame    int64
	HasFrame     bool
	InFlight     int
	NextSequence uint64
	Slots        []snapshotSlot
	Frames       []snapshotFrame
	Stats        QueryStats
}

type snapshotSlot struct {
	Generation uint64
	Query      *queryState
}

type snapshotFrame struct {
	Frame     int64
	Completed bool
	Disjoint  bool
	Resolved  bool
	Surfaced  int
	Queries   []*queryState
}

// Snapshot exports frames, slots and generation counters.
func (p *QueryPoolReader) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := snapshotState{
		LastFrame:    p.lastFrame,
		HasFrame:     p.hasFrame,
		InFlight:     p.inFlight,
		NextSequence: p.nextSequence,
		Slots:        make([]snapshotSlot, len(p.slots)),
		Frames:       make([]snapshotFrame, 0, len(p.frames)),
		Stats:        p.stats,
	}
	for i, s := range p.slots {
		state.Slots[i] = snapshotSlot{Generation: s.Generation, Query: s.Query}
	}
	for frame, f := range p.frames {
		state.Frames = append(state.Frames, snapshotFrame{
			Frame:     frame,
			Completed: f.Completed,
			Disjoint:  f.Disjoint,
			Resolved:  f.Resolved,
			Surfaced:  f.Surfaced,
			Queries:   f.Queries,
		})
	}
	return json.Marshal(state)
}

// Restore replaces the whole reader state from a snapshot.
func (p *QueryPoolReader) Restore(data []byte) error {
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if len(state.Slots) != len(p.slots) || state.NextSequence == 0 {
		return ErrBadSnapshot
	}
	frames := make(map[int64]*frameState, len(state.Frames))
	seen := make(map[uint64]bool)
	bySequence := make(map[int64]map[uint64]*queryState)
	for _, sf := range state.Frames {
		if _, dup := frames[sf.Frame]; dup {
			return ErrBadSnapshot
		}
		if state.HasFrame && sf.Frame > state.LastFrame {
			return ErrBadSnapshot
		}
		f := &frameState{
			Completed: sf.Completed,
			Disjoint:  sf.Disjoint,
			Resolved:  sf.Resolved,
			Surfaced:  sf.Surfaced,
			Queries:   sf.Queries,
		}
		surfaced := 0
		index := make(map[uint64]*queryState, len(sf.Queries))
		for _, q := range sf.Queries {
			if q == nil || q.Frame != sf.Frame || q.Sequence == 0 || q.Sequence >= state.NextSequence || seen[q.Sequence] {
				return ErrBadSnapshot
			}
			seen[q.Sequence] = true
			index[q.Sequence] = q
			if q.Surfaced {
				surfaced++
			}
		}
		if surfaced != sf.Surfaced {
			return ErrBadSnapshot
		}
		bySequence[sf.Frame] = index
		frames[sf.Frame] = f
	}
	slots := make([]slotState, len(state.Slots))
	pending := 0
	for i, ss := range state.Slots {
		slots[i].Generation = ss.Generation
		if ss.Query == nil {
			continue
		}
		q := ss.Query
		index, ok := bySequence[q.Frame]
		if !ok {
			return ErrBadSnapshot
		}
		shared, ok := index[q.Sequence]
		if !ok || shared.Slot != i || shared.Generation != ss.Generation || shared.Generation != q.Generation {
			return ErrBadSnapshot
		}
		slots[i].Query = shared
		pending++
	}
	if pending != state.Stats.Pending {
		return ErrBadSnapshot
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slots = slots
	p.frames = frames
	p.inFlight = state.InFlight
	p.lastFrame = state.LastFrame
	p.hasFrame = state.HasFrame
	p.nextSequence = state.NextSequence
	p.stats = state.Stats
	return nil
}

// Stats returns the current reader counters.
func (p *QueryPoolReader) Stats() QueryStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// liveQuery resolves a handle to its query if the slot still matches.
func (p *QueryPoolReader) liveQuery(handle QueryHandle) *queryState {
	if handle.Slot < 0 || handle.Slot >= len(p.slots) {
		return nil
	}
	s := &p.slots[handle.Slot]
	if s.Query == nil || s.Generation != handle.Generation {
		return nil
	}
	return s.Query
}

func resultOf(q *queryState) QueryResult {
	return QueryResult{
		Slot:       q.Slot,
		Generation: q.Generation,
		Frame:      q.Frame,
		Kind:       q.Kind,
		Label:      q.Label,
		Value:      q.Value,
		Sequence:   q.Sequence,
	}
}
