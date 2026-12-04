package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the header block guard.
var (
	ErrInvalidStream    = errors.New("invalid stream id")
	ErrBlockOpen        = errors.New("header block already open")
	ErrBlockBudget      = errors.New("concurrent header block budget exhausted")
	ErrNoBlock          = errors.New("no open header block for stream")
	ErrConnectionFailed = errors.New("connection failed on header error")
	ErrInvalidField     = errors.New("invalid header field")
	ErrTableUpdateOrder = errors.New("table size update must be the first field")
	ErrTableSize        = errors.New("header table size out of range")
	ErrIndexMissing     = errors.New("indexed header field missing")
	ErrFieldBudget      = errors.New("header field count budget exhausted")
	ErrHeaderListBudget = errors.New("header list size budget exhausted")
	ErrCompressionBomb  = errors.New("header index reuse budget exhausted")
	ErrBadSnapshot      = errors.New("malformed header guard snapshot")
)

// Header field representation modes understood by the guard.
const (
	ModeIndexed     = "indexed"
	ModeIncremental = "literal_incremental"
	ModeNever       = "literal_never"
	ModeSizeUpdate  = "table_size_update"
)

// HeaderGuardConfig carries the compression and assembly limits.
type HeaderGuardConfig struct {
	MaxTableSize        int
	MaxHeaderListSize   int
	MaxFieldCount       int
	MaxConcurrentBlocks int
	MaxIndexReuse       int
	StaticEntries       []HeaderEntry
}

// HeaderEntry is one header name and value pair.
type HeaderEntry struct {
	Name  string
	Value string
}

// HeaderField is one decoded field of a header block.
type HeaderField struct {
	Name  string
	Value string
	Mode  string
	Size  int
}

// BlockResult summarizes one completed header block.
type BlockResult struct {
	StreamID     int
	Fields       int
	DecodedBytes int
	WireBytes    int
	IndexedRefs  int
	Evictions    int
	TableSize    int
}

// HeaderGuardStats summarizes the connection state.
type HeaderGuardStats struct {
	TableEntries int
	TableSize    int
	ActiveBlocks int
	Blocks       int
	Failed       bool
}

// H2HeaderBlockGuard owns the dynamic table and per-stream header blocks.
type H2HeaderBlockGuard struct {
	cfg HeaderGuardConfig
	mu  sync.Mutex
}

// NewH2HeaderBlockGuard builds an empty guard with the given config.
func NewH2HeaderBlockGuard(cfg HeaderGuardConfig) *H2HeaderBlockGuard {
	return &H2HeaderBlockGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *H2HeaderBlockGuard) Config() HeaderGuardConfig {
	return g.cfg
}

// BeginBlock opens one header block for a stream.
func (g *H2HeaderBlockGuard) BeginBlock(streamID int) error {
	return errNotImplemented
}

// AppendField appends one decoded field to an open block.
func (g *H2HeaderBlockGuard) AppendField(streamID int, field HeaderField) error {
	return errNotImplemented
}

// EndBlock closes one block and reports its accounting.
func (g *H2HeaderBlockGuard) EndBlock(streamID int) (BlockResult, error) {
	return BlockResult{}, errNotImplemented
}

// TableEntries returns the dynamic table entries, newest first.
func (g *H2HeaderBlockGuard) TableEntries() []HeaderEntry {
	return nil
}

// TableSize returns the current dynamic table size in bytes.
func (g *H2HeaderBlockGuard) TableSize() int {
	return 0
}

// Failed reports whether a header error already failed the connection.
func (g *H2HeaderBlockGuard) Failed() bool {
	return false
}

// ActiveBlocks returns the number of open header blocks.
func (g *H2HeaderBlockGuard) ActiveBlocks() int {
	return 0
}

// Stats returns the table and block counters.
func (g *H2HeaderBlockGuard) Stats() HeaderGuardStats {
	return HeaderGuardStats{}
}

// Snapshot exports the table, open blocks and connection state.
func (g *H2HeaderBlockGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *H2HeaderBlockGuard) Restore(data []byte) error {
	return errNotImplemented
}
