package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"strings"
	"sync"
)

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

// entryOverhead is the HPACK dynamic-table per-entry overhead (32 octets).
const entryOverhead = 32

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

// dynEntry is one live dynamic-table entry. The slice is kept newest-first:
// index 0 is the most recently inserted entry and the last element is oldest.
type dynEntry struct {
	id    int64
	name  string
	value string
	size  int
}

// openBlock accumulates one stream's header block. All counters only reflect
// fields that passed every budget and validation check.
type openBlock struct {
	streamID       int
	fields         int
	decodedBytes   int
	wireBytes      int
	indexedRefs    int
	evictions      int
	sizeUpdateSeen bool
	reuse          map[int64]int
}

// H2HeaderBlockGuard owns the dynamic table and per-stream header blocks.
//
// Every mutable operation runs under a single mutex so dynamic-table
// insertion/eviction, block accounting and budget decisions form one atomic
// critical section. A header-processing error permanently flips failed to
// true; the connection then fails closed until an explicit snapshot restore.
type H2HeaderBlockGuard struct {
	cfg HeaderGuardConfig

	mu sync.Mutex

	failed bool

	// table is newest-first dynamic entries.
	table    []*dynEntry
	usedSize int // sum of dynEntry.size across table
	tableCap int // current dynamic table capacity (starts at MaxTableSize)
	nextID   int64

	// static is the resolved static table from the config; ids are negative
	// so they never collide with positive dynamic entry ids.
	static []dynEntry

	blocks          map[int]*openBlock
	completedBlocks int
}

// NewH2HeaderBlockGuard builds an empty guard with the given config.
func NewH2HeaderBlockGuard(cfg HeaderGuardConfig) *H2HeaderBlockGuard {
	g := &H2HeaderBlockGuard{
		cfg:      cfg,
		tableCap: cfg.MaxTableSize,
		blocks:   make(map[int]*openBlock),
	}
	for i, entry := range cfg.StaticEntries {
		g.static = append(g.static, dynEntry{
			id:    -int64(i + 1),
			name:  entry.Name,
			value: entry.Value,
			size:  entrySize(entry.Name, entry.Value),
		})
	}
	return g
}

// Config returns the limits the guard was built with.
func (g *H2HeaderBlockGuard) Config() HeaderGuardConfig {
	return g.cfg
}

func entrySize(name, value string) int {
	return len(name) + len(value) + entryOverhead
}

// fail marks the connection failed closed and returns err so callers can
// return it directly. The caller must hold g.mu.
func (g *H2HeaderBlockGuard) fail(err error) error {
	g.failed = true
	return err
}

// BeginBlock opens one header block for a stream.
func (g *H2HeaderBlockGuard) BeginBlock(streamID int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.failed {
		return ErrConnectionFailed
	}
	if streamID <= 0 {
		return ErrInvalidStream
	}
	if _, exists := g.blocks[streamID]; exists {
		return ErrBlockOpen
	}
	if len(g.blocks) >= g.cfg.MaxConcurrentBlocks {
		return ErrBlockBudget
	}

	// All checks passed; publish the block as the single atomic commit.
	g.blocks[streamID] = &openBlock{
		streamID: streamID,
		reuse:    make(map[int64]int),
	}
	return nil
}

// AppendField appends one decoded field to an open block.
func (g *H2HeaderBlockGuard) AppendField(streamID int, field HeaderField) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.failed {
		return ErrConnectionFailed
	}
	block, ok := g.blocks[streamID]
	if !ok {
		// Caller usage error: no block was opened for this stream. It must
		// not poison the connection.
		return ErrNoBlock
	}

	switch field.Mode {
	case ModeSizeUpdate:
		return g.applySizeUpdate(block, field)
	case ModeIndexed:
		return g.appendIndexed(block, field)
	case ModeIncremental, ModeNever:
		return g.appendLiteral(block, field, field.Mode == ModeIncremental)
	default:
		return g.fail(ErrInvalidField)
	}
}

// applySizeUpdate handles a dynamic table size update. It must be the first
// accepted operation of the block and the requested capacity must lie in
// [0, MaxTableSize]. A shrink evicts oldest entries until the table fits.
func (g *H2HeaderBlockGuard) applySizeUpdate(block *openBlock, field HeaderField) error {
	if block.sizeUpdateSeen || block.fields > 0 {
		return g.fail(ErrTableUpdateOrder)
	}

	size := field.Size
	if size < 0 || size > g.cfg.MaxTableSize {
		return g.fail(ErrTableSize)
	}

	g.tableCap = size
	block.evictions += g.evictToCap()
	block.sizeUpdateSeen = true
	return nil
}

// appendLiteral accounts for a literal field and, for literal_incremental,
// inserts the entry at the newest position after making room under the cap.
func (g *H2HeaderBlockGuard) appendLiteral(block *openBlock, field HeaderField, incremental bool) error {
	if strings.TrimSpace(field.Name) == "" {
		return g.fail(ErrInvalidField)
	}
	if block.fields >= g.cfg.MaxFieldCount {
		return g.fail(ErrFieldBudget)
	}

	decoded := len(field.Name) + len(field.Value)
	if block.decodedBytes+decoded > g.cfg.MaxHeaderListSize {
		return g.fail(ErrHeaderListBudget)
	}

	insertEntry := false
	entryBytes := 0
	if incremental {
		entryBytes = entrySize(field.Name, field.Value)
		if entryBytes > g.tableCap {
			// The entry is larger than the whole current capacity. HPACK
			// semantics clear every existing entry and the oversized entry
			// itself is never inserted, preserving the hard cap invariant.
			g.table = nil
			g.usedSize = 0
		} else {
			block.evictions += g.evictForInsert(entryBytes)
			insertEntry = true
		}
	}

	// Commit the block accounting only after every check has passed.
	block.fields++
	block.decodedBytes += decoded
	block.wireBytes += decoded + 2 // literal wire encoding carries two extra octets per field

	if insertEntry {
		g.nextID++
		entry := &dynEntry{
			id:    g.nextID,
			name:  field.Name,
			value: field.Value,
			size:  entryBytes,
		}
		g.table = append([]*dynEntry{entry}, g.table...)
		g.usedSize += entryBytes
	}
	return nil
}

// appendIndexed resolves an indexed field against the dynamic table first and
// then the static table, and enforces the per-block reuse amplification cap.
func (g *H2HeaderBlockGuard) appendIndexed(block *openBlock, field HeaderField) error {
	if block.fields >= g.cfg.MaxFieldCount {
		return g.fail(ErrFieldBudget)
	}

	entry, found := g.lookup(field.Name, field.Value)
	if !found {
		return g.fail(ErrIndexMissing)
	}

	decoded := len(entry.name) + len(entry.value)
	if block.decodedBytes+decoded > g.cfg.MaxHeaderListSize {
		return g.fail(ErrHeaderListBudget)
	}

	nextReuse := block.reuse[entry.id] + 1
	if nextReuse > g.cfg.MaxIndexReuse {
		return g.fail(ErrCompressionBomb)
	}

	block.fields++
	block.decodedBytes += decoded
	block.wireBytes += 1 // an indexed reference is a single wire octet
	block.indexedRefs++
	block.reuse[entry.id] = nextReuse
	return nil
}

// lookup returns the exact name+value entry, preferring the newest dynamic
// match and falling back to the static table.
func (g *H2HeaderBlockGuard) lookup(name, value string) (*dynEntry, bool) {
	for _, entry := range g.table {
		if entry.name == name && entry.value == value {
			return entry, true
		}
	}
	for i := range g.static {
		if g.static[i].name == name && g.static[i].value == value {
			return &g.static[i], true
		}
	}
	return nil, false
}

// evictToCap removes oldest entries until usedSize <= tableCap and returns
// the number of evicted entries. The caller holds g.mu.
func (g *H2HeaderBlockGuard) evictToCap() int {
	evicted := 0
	for g.usedSize > g.tableCap && len(g.table) > 0 {
		oldest := g.table[len(g.table)-1]
		g.table = g.table[:len(g.table)-1]
		g.usedSize -= oldest.size
		evicted++
	}
	return evicted
}

// evictForInsert removes oldest entries until the prospective entry fits under
// the current cap. It returns the number of evicted entries. If the new entry
// is larger than the whole cap, every existing entry is evicted and the
// caller skips inserting the oversized entry. The caller holds g.mu.
func (g *H2HeaderBlockGuard) evictForInsert(entrySize int) int {
	evicted := 0
	for len(g.table) > 0 && g.usedSize+entrySize > g.tableCap {
		oldest := g.table[len(g.table)-1]
		g.table = g.table[:len(g.table)-1]
		g.usedSize -= oldest.size
		evicted++
	}
	return evicted
}

// EndBlock closes one block and reports its accounting.
func (g *H2HeaderBlockGuard) EndBlock(streamID int) (BlockResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.failed {
		return BlockResult{}, ErrConnectionFailed
	}
	block, ok := g.blocks[streamID]
	if !ok {
		return BlockResult{}, ErrNoBlock
	}

	result := BlockResult{
		StreamID:     streamID,
		Fields:       block.fields,
		DecodedBytes: block.decodedBytes,
		WireBytes:    block.wireBytes,
		IndexedRefs:  block.indexedRefs,
		Evictions:    block.evictions,
		TableSize:    g.usedSize,
	}

	delete(g.blocks, streamID)
	g.completedBlocks++
	return result, nil
}

// TableEntries returns the dynamic table entries, newest first. The returned
// slice is a copy so callers cannot mutate guard state.
func (g *H2HeaderBlockGuard) TableEntries() []HeaderEntry {
	g.mu.Lock()
	defer g.mu.Unlock()

	entries := make([]HeaderEntry, 0, len(g.table))
	for _, entry := range g.table {
		entries = append(entries, HeaderEntry{Name: entry.name, Value: entry.value})
	}
	return entries
}

// TableSize returns the currently occupied dynamic-table size in bytes.
func (g *H2HeaderBlockGuard) TableSize() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.usedSize
}

// Failed reports whether a header error already failed the connection.
func (g *H2HeaderBlockGuard) Failed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.failed
}

// ActiveBlocks returns the number of open header blocks.
func (g *H2HeaderBlockGuard) ActiveBlocks() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.blocks)
}

// Stats returns the table and block counters.
func (g *H2HeaderBlockGuard) Stats() HeaderGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return HeaderGuardStats{
		TableEntries: len(g.table),
		TableSize:    g.usedSize,
		ActiveBlocks: len(g.blocks),
		Blocks:       g.completedBlocks,
		Failed:       g.failed,
	}
}

// ---- snapshot codec -------------------------------------------------------

const (
	snapshotMagic   = "H2GB"
	snapshotVersion = byte(1)
)

// snapshotState is the fully decoded, not-yet-published guard state.
type snapshotState struct {
	failed          bool
	tableCap        int
	nextID          int64
	entries         []*dynEntry
	blocks          map[int]*openBlock
	completedBlocks int
}

// Snapshot exports the table, current table cap, open blocks and failure
// marker as a checksummed, versioned binary blob.
func (g *H2HeaderBlockGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	w := newSnapWriter()
	w.writeBytes([]byte(snapshotMagic))
	w.writeByte(snapshotVersion)
	w.writeBool(g.failed)
	w.writeInt64(int64(g.tableCap))
	w.writeInt64(g.nextID)
	w.writeUvarint(uint64(g.completedBlocks))

	w.writeUvarint(uint64(len(g.table)))
	for _, entry := range g.table { // already newest-first
		w.writeInt64(entry.id)
		w.writeString(entry.name)
		w.writeString(entry.value)
	}

	streamIDs := make([]int, 0, len(g.blocks))
	for streamID := range g.blocks {
		streamIDs = append(streamIDs, streamID)
	}
	sort.Ints(streamIDs)

	w.writeUvarint(uint64(len(streamIDs)))
	for _, streamID := range streamIDs {
		block := g.blocks[streamID]
		w.writeInt64(int64(block.streamID))
		w.writeUvarint(uint64(block.fields))
		w.writeUvarint(uint64(block.decodedBytes))
		w.writeUvarint(uint64(block.wireBytes))
		w.writeUvarint(uint64(block.indexedRefs))
		w.writeUvarint(uint64(block.evictions))
		w.writeBool(block.sizeUpdateSeen)

		reuseIDs := make([]int64, 0, len(block.reuse))
		for entryID := range block.reuse {
			reuseIDs = append(reuseIDs, entryID)
		}
		sort.Slice(reuseIDs, func(i, j int) bool { return reuseIDs[i] < reuseIDs[j] })
		w.writeUvarint(uint64(len(reuseIDs)))
		for _, entryID := range reuseIDs {
			w.writeInt64(entryID)
			w.writeUvarint(uint64(block.reuse[entryID]))
		}
	}

	body := w.bytes()
	checksum := crc32.ChecksumIEEE(body)
	out := make([]byte, 0, len(body)+4)
	out = append(out, body...)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], checksum)
	out = append(out, sum[:]...)
	return out, nil
}

// Restore replaces the whole guard state from a snapshot. The blob is fully
// decoded and verified before any live state is touched, so a corrupt or
// empty snapshot leaves the existing state unchanged.
func (g *H2HeaderBlockGuard) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.failed = state.failed
	g.tableCap = state.tableCap
	g.nextID = state.nextID
	g.table = state.entries
	g.blocks = state.blocks
	g.completedBlocks = state.completedBlocks

	used := 0
	for _, entry := range g.table {
		used += entry.size
	}
	g.usedSize = used
	return nil
}

type snapWriter struct {
	buf []byte
}

func newSnapWriter() *snapWriter {
	return &snapWriter{buf: make([]byte, 0, 256)}
}

func (w *snapWriter) bytes() []byte { return w.buf }

func (w *snapWriter) writeByte(v byte) { w.buf = append(w.buf, v) }

func (w *snapWriter) writeBool(v bool) {
	if v {
		w.writeByte(1)
	} else {
		w.writeByte(0)
	}
}

func (w *snapWriter) writeBytes(v []byte) { w.buf = append(w.buf, v...) }

func (w *snapWriter) writeUvarint(v uint64) {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	w.buf = append(w.buf, buf[:n]...)
}

func (w *snapWriter) writeInt64(v int64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(v))
	w.buf = append(w.buf, buf[:]...)
}

func (w *snapWriter) writeString(v string) {
	w.writeUvarint(uint64(len(v)))
	w.buf = append(w.buf, v...)
}

type snapReader struct {
	data []byte
	pos  int
}

func (r *snapReader) remaining() int { return len(r.data) - r.pos }

func (r *snapReader) readByte() (byte, bool) {
	if r.pos >= len(r.data) {
		return 0, false
	}
	v := r.data[r.pos]
	r.pos++
	return v, true
}

func (r *snapReader) readBool() (bool, bool) {
	v, ok := r.readByte()
	if !ok || (v != 0 && v != 1) {
		return false, false
	}
	return v == 1, true
}

func (r *snapReader) readUvarint() (uint64, bool) {
	v, n := binary.Uvarint(r.data[r.pos:])
	if n <= 0 {
		return 0, false
	}
	r.pos += n
	return v, true
}

func (r *snapReader) readInt64() (int64, bool) {
	if r.remaining() < 8 {
		return 0, false
	}
	v := int64(binary.BigEndian.Uint64(r.data[r.pos:]))
	r.pos += 8
	return v, true
}

func (r *snapReader) readString() (string, bool) {
	n, ok := r.readUvarint()
	if !ok || n > uint64(r.remaining()) {
		return "", false
	}
	s := string(r.data[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return s, true
}

func decodeSnapshot(data []byte) (*snapshotState, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}
	if len(data) < len(snapshotMagic)+1+4 {
		return nil, ErrBadSnapshot
	}

	checksumAt := len(data) - 4
	body := data[:checksumAt]
	wantSum := binary.BigEndian.Uint32(data[checksumAt:])
	if crc32.ChecksumIEEE(body) != wantSum {
		return nil, ErrBadSnapshot
	}

	r := &snapReader{data: body}
	magic, ok := r.readBytes(len(snapshotMagic))
	if !ok || string(magic) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	version, ok := r.readByte()
	if !ok || version != snapshotVersion {
		return nil, ErrBadSnapshot
	}

	state := &snapshotState{blocks: make(map[int]*openBlock)}

	state.failed, ok = r.readBool()
	if !ok {
		return nil, ErrBadSnapshot
	}
	capValue, ok := r.readInt64()
	if !ok || capValue < 0 {
		return nil, ErrBadSnapshot
	}
	state.tableCap = int(capValue)

	nextID, ok := r.readInt64()
	if !ok || nextID < 0 {
		return nil, ErrBadSnapshot
	}
	state.nextID = nextID

	completed, ok := r.readUvarint()
	if !ok {
		return nil, ErrBadSnapshot
	}
	state.completedBlocks = int(completed)

	entryCount, ok := r.readUvarint()
	if !ok || entryCount > uint64(len(body)) {
		return nil, ErrBadSnapshot
	}
	state.entries = make([]*dynEntry, 0, int(entryCount))
	seenEntryIDs := make(map[int64]bool, int(entryCount))
	for i := uint64(0); i < entryCount; i++ {
		id, ok := r.readInt64()
		if !ok || id <= 0 || seenEntryIDs[id] {
			return nil, ErrBadSnapshot
		}
		seenEntryIDs[id] = true
		name, ok := r.readString()
		if !ok {
			return nil, ErrBadSnapshot
		}
		value, ok := r.readString()
		if !ok {
			return nil, ErrBadSnapshot
		}
		state.entries = append(state.entries, &dynEntry{
			id:    id,
			name:  name,
			value: value,
			size:  entrySize(name, value),
		})
	}

	blockCount, ok := r.readUvarint()
	if !ok || blockCount > uint64(len(body)) {
		return nil, ErrBadSnapshot
	}
	for i := uint64(0); i < blockCount; i++ {
		streamID64, ok := r.readInt64()
		if !ok || streamID64 <= 0 {
			return nil, ErrBadSnapshot
		}
		streamID := int(streamID64)
		if _, exists := state.blocks[streamID]; exists {
			return nil, ErrBadSnapshot
		}
		block := &openBlock{streamID: streamID, reuse: make(map[int64]int)}

		fields, ok := r.readUvarint()
		if !ok {
			return nil, ErrBadSnapshot
		}
		block.fields = int(fields)
		decoded, ok := r.readUvarint()
		if !ok {
			return nil, ErrBadSnapshot
		}
		block.decodedBytes = int(decoded)
		wire, ok := r.readUvarint()
		if !ok {
			return nil, ErrBadSnapshot
		}
		block.wireBytes = int(wire)
		indexedRefs, ok := r.readUvarint()
		if !ok {
			return nil, ErrBadSnapshot
		}
		block.indexedRefs = int(indexedRefs)
		evictions, ok := r.readUvarint()
		if !ok {
			return nil, ErrBadSnapshot
		}
		block.evictions = int(evictions)
		block.sizeUpdateSeen, ok = r.readBool()
		if !ok {
			return nil, ErrBadSnapshot
		}

		reuseCount, ok := r.readUvarint()
		if !ok || reuseCount > uint64(len(body)) {
			return nil, ErrBadSnapshot
		}
		for j := uint64(0); j < reuseCount; j++ {
			entryID, ok := r.readInt64()
			if !ok {
				return nil, ErrBadSnapshot
			}
			count, ok := r.readUvarint()
			if !ok || count == 0 {
				return nil, ErrBadSnapshot
			}
			block.reuse[entryID] = int(count)
		}

		state.blocks[streamID] = block
	}

	if r.pos != len(body) {
		return nil, ErrBadSnapshot
	}
	return state, nil
}

// readBytes reads exactly n bytes from the snapshot reader.
func (r *snapReader) readBytes(n int) ([]byte, bool) {
	if r.remaining() < n {
		return nil, false
	}
	v := r.data[r.pos : r.pos+n]
	r.pos += n
	return v, true
}
