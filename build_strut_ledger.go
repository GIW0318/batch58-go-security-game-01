package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Sentinel errors reported by the build strut ledger.
var (
	ErrInvalidPiece    = errors.New("invalid piece")
	ErrDuplicatePiece  = errors.New("duplicate piece id")
	ErrDuplicateCell   = errors.New("cell already occupied")
	ErrUnsupported     = errors.New("piece would be unsupported")
	ErrPieceNotFound   = errors.New("piece not found")
	ErrPlaceBudget     = errors.New("placement budget exhausted")
	ErrTickNotAdvanced = errors.New("tick must advance")
	ErrBadSnapshot     = errors.New("malformed strut snapshot")
)

// Piece kinds accepted by the ledger.
const (
	KindFoundation = "foundation"
	KindWall       = "wall"
	KindFloor      = "floor"
	KindRamp       = "ramp"
)

const (
	snapshotFormat  = "build-strut-ledger"
	snapshotVersion = 1
)

// StrutConfig carries the structural limits of one base.
type StrutConfig struct {
	MaxSupportDistance   int
	MaxPlacementsPerTick int
	MaxLevel             int
}

// StrutPiece is one building piece placed on the base grid.
type StrutPiece struct {
	ID    string
	Kind  string
	X     int
	Y     int
	Level int
}

// StrutRecord is a piece together with its current support distance.
type StrutRecord struct {
	Piece    StrutPiece
	Distance int
}

// StrutStats summarises the ledger.
type StrutStats struct {
	Pieces       int
	Foundations  int
	MaxDistance  int
	Tick         int64
	UsedThisTick int
}

// BuildStrutLedger owns the building pieces of one base and their support
// distances. All exported methods are safe for concurrent use.
type BuildStrutLedger struct {
	cfg       StrutConfig
	mu        sync.Mutex
	tick      int64
	used      int
	pieces    map[string]StrutPiece
	distances map[string]int
	cells     map[string]string
}

// NewBuildStrutLedger builds an empty ledger with the given limits.
func NewBuildStrutLedger(cfg StrutConfig) *BuildStrutLedger {
	return &BuildStrutLedger{
		cfg:       cfg,
		pieces:    make(map[string]StrutPiece),
		distances: make(map[string]int),
		cells:     make(map[string]string),
	}
}

// Config returns the limits the ledger was built with.
func (l *BuildStrutLedger) Config() StrutConfig {
	return l.cfg
}

func cellKey(x, y, level int) string {
	return fmt.Sprintf("%d:%d:%d", x, y, level)
}

func validKind(kind string) bool {
	switch kind {
	case KindFoundation, KindWall, KindFloor, KindRamp:
		return true
	default:
		return false
	}
}

// validatePiece checks the state-independent admissibility of a piece. It
// never touches ledger state.
func validatePiece(piece StrutPiece, maxLevel int) error {
	if piece.ID == "" {
		return fmt.Errorf("%w: empty piece id", ErrInvalidPiece)
	}
	if !validKind(piece.Kind) {
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidPiece, piece.Kind)
	}
	if piece.X < 0 || piece.Y < 0 {
		return fmt.Errorf("%w: negative grid coordinate", ErrInvalidPiece)
	}
	if piece.Level > maxLevel {
		return fmt.Errorf("%w: level %d exceeds MaxLevel %d", ErrInvalidPiece, piece.Level, maxLevel)
	}
	if piece.Kind == KindFoundation && piece.Level != 0 {
		return fmt.Errorf("%w: foundation must be placed at level 0", ErrInvalidPiece)
	}
	return nil
}

// lookupCell resolves a grid key to its occupant, treating ids in excluded as
// absent.
func lookupCell(cells map[string]string, key string, excluded map[string]bool) (string, bool) {
	id, ok := cells[key]
	if !ok {
		return "", false
	}
	if excluded != nil && excluded[id] {
		return "", false
	}
	return id, true
}

// supportedNeighbours lists the pieces the given piece can directly support:
// its same-level four neighbours and the piece one level directly above it.
func supportedNeighbours(piece StrutPiece, cells map[string]string, excluded map[string]bool) []string {
	keys := [5]string{
		cellKey(piece.X-1, piece.Y, piece.Level),
		cellKey(piece.X+1, piece.Y, piece.Level),
		cellKey(piece.X, piece.Y-1, piece.Level),
		cellKey(piece.X, piece.Y+1, piece.Level),
		cellKey(piece.X, piece.Y, piece.Level+1),
	}
	ids := make([]string, 0, len(keys))
	for _, key := range keys {
		if id, ok := lookupCell(cells, key, excluded); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// computeDistances propagates support distances over the current graph.
// Foundations are sources at distance zero; every other piece gets the
// shortest adjacency distance to a foundation.
func computeDistances(pieces map[string]StrutPiece, cells map[string]string, excluded map[string]bool) map[string]int {
	distances := make(map[string]int, len(pieces))
	queue := make([]string, 0, len(pieces))
	for id, piece := range pieces {
		if excluded != nil && excluded[id] {
			continue
		}
		if piece.Kind == KindFoundation {
			distances[id] = 0
			queue = append(queue, id)
		}
	}
	for head := 0; head < len(queue); head++ {
		id := queue[head]
		piece := pieces[id]
		nextDistance := distances[id] + 1
		for _, neighbourID := range supportedNeighbours(piece, cells, excluded) {
			if _, reached := distances[neighbourID]; reached {
				continue
			}
			distances[neighbourID] = nextDistance
			queue = append(queue, neighbourID)
		}
	}
	return distances
}

// candidateDistance evaluates the placement formula for a piece that is not
// inserted yet: one plus the minimum distance of its same-level four
// neighbours and its direct-below neighbour. It reports ok=false when no
// adjacent supporting piece exists.
func candidateDistance(piece StrutPiece, cells map[string]string, distances map[string]int) (int, bool) {
	best := -1
	consider := func(key string) {
		id, ok := cells[key]
		if !ok {
			return
		}
		distance, ok := distances[id]
		if !ok {
			return
		}
		if best < 0 || distance < best {
			best = distance
		}
	}
	consider(cellKey(piece.X-1, piece.Y, piece.Level))
	consider(cellKey(piece.X+1, piece.Y, piece.Level))
	consider(cellKey(piece.X, piece.Y-1, piece.Level))
	consider(cellKey(piece.X, piece.Y+1, piece.Level))
	consider(cellKey(piece.X, piece.Y, piece.Level-1))
	if best < 0 {
		return 0, false
	}
	return best + 1, true
}

// ledgerView is a private copy of ledger indexes used to trial a batch on a
// replica so a failed batch leaves the committed ledger untouched.
type ledgerView struct {
	pieces    map[string]StrutPiece
	distances map[string]int
	cells     map[string]string
}

func cloneLedgerView(l *BuildStrutLedger) *ledgerView {
	view := &ledgerView{
		pieces:    make(map[string]StrutPiece, len(l.pieces)),
		distances: make(map[string]int, len(l.distances)),
		cells:     make(map[string]string, len(l.cells)),
	}
	for id, piece := range l.pieces {
		view.pieces[id] = piece
	}
	for id, distance := range l.distances {
		view.distances[id] = distance
	}
	for key, id := range l.cells {
		view.cells[key] = id
	}
	return view
}

// tryAdd trials one piece in submission order. Each successful trial
// re-propagates distances on the replica so earlier batch pieces can support
// later ones with up-to-date distances.
func (v *ledgerView) tryAdd(piece StrutPiece, maxSupportDistance int) (StrutRecord, error) {
	if _, exists := v.pieces[piece.ID]; exists {
		return StrutRecord{}, fmt.Errorf("%w: id %q", ErrDuplicatePiece, piece.ID)
	}
	key := cellKey(piece.X, piece.Y, piece.Level)
	if _, exists := v.cells[key]; exists {
		return StrutRecord{}, fmt.Errorf("%w: cell %s", ErrDuplicateCell, key)
	}
	distance := 0
	if piece.Kind != KindFoundation {
		candidate, supported := candidateDistance(piece, v.cells, v.distances)
		if !supported {
			return StrutRecord{}, fmt.Errorf("%w: %q has no adjacent support", ErrUnsupported, piece.ID)
		}
		if candidate > maxSupportDistance {
			return StrutRecord{}, fmt.Errorf("%w: %q distance %d exceeds limit %d", ErrUnsupported, piece.ID, candidate, maxSupportDistance)
		}
		distance = candidate
	}
	v.pieces[piece.ID] = piece
	v.cells[key] = piece.ID
	v.distances[piece.ID] = distance
	v.distances = computeDistances(v.pieces, v.cells, nil)
	return StrutRecord{Piece: piece, Distance: v.distances[piece.ID]}, nil
}

func (l *BuildStrutLedger) ensureMapsLocked() {
	if l.pieces == nil {
		l.pieces = make(map[string]StrutPiece)
	}
	if l.distances == nil {
		l.distances = make(map[string]int)
	}
	if l.cells == nil {
		l.cells = make(map[string]string)
	}
}

// SetTick advances the logical tick and resets the placement quota. The tick
// must be strictly greater than the current one.
func (l *BuildStrutLedger) SetTick(tick int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if tick <= l.tick {
		return fmt.Errorf("%w: tick %d is not greater than current %d", ErrTickNotAdvanced, tick, l.tick)
	}
	l.tick = tick
	l.used = 0
	return nil
}

// Place adds one piece when it is valid, unique, supported and within the
// tick quota. Every rejected attempt leaves the ledger unchanged.
func (l *BuildStrutLedger) Place(piece StrutPiece) (StrutRecord, error) {
	if err := validatePiece(piece, l.cfg.MaxLevel); err != nil {
		return StrutRecord{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	if _, exists := l.pieces[piece.ID]; exists {
		return StrutRecord{}, fmt.Errorf("%w: id %q", ErrDuplicatePiece, piece.ID)
	}
	key := cellKey(piece.X, piece.Y, piece.Level)
	if _, exists := l.cells[key]; exists {
		return StrutRecord{}, fmt.Errorf("%w: cell (%d,%d,level %d)", ErrDuplicateCell, piece.X, piece.Y, piece.Level)
	}
	if l.used >= l.cfg.MaxPlacementsPerTick {
		return StrutRecord{}, fmt.Errorf("%w: tick %d quota used %d of %d", ErrPlaceBudget, l.tick, l.used, l.cfg.MaxPlacementsPerTick)
	}

	distance := 0
	if piece.Kind != KindFoundation {
		candidate, supported := candidateDistance(piece, l.cells, l.distances)
		if !supported {
			return StrutRecord{}, fmt.Errorf("%w: %q has no adjacent support", ErrUnsupported, piece.ID)
		}
		if candidate > l.cfg.MaxSupportDistance {
			return StrutRecord{}, fmt.Errorf("%w: %q distance %d exceeds MaxSupportDistance %d", ErrUnsupported, piece.ID, candidate, l.cfg.MaxSupportDistance)
		}
		distance = candidate
	}

	l.pieces[piece.ID] = piece
	l.cells[key] = piece.ID
	l.distances[piece.ID] = distance
	l.distances = computeDistances(l.pieces, l.cells, nil)
	l.used++

	return StrutRecord{Piece: piece, Distance: l.distances[piece.ID]}, nil
}

// BatchPlace adds a list of pieces atomically, in submission order. Pieces
// are trialled on a replica where earlier pieces may support later ones; any
// failure rejects the whole batch with zero state change and no quota
// consumption. A successful batch consumes one quota slot per piece.
func (l *BuildStrutLedger) BatchPlace(pieces []StrutPiece) ([]StrutRecord, error) {
	for _, piece := range pieces {
		if err := validatePiece(piece, l.cfg.MaxLevel); err != nil {
			return nil, err
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	if len(pieces) == 0 {
		return []StrutRecord{}, nil
	}
	if l.used+len(pieces) > l.cfg.MaxPlacementsPerTick {
		remaining := l.cfg.MaxPlacementsPerTick - l.used
		return nil, fmt.Errorf("%w: batch of %d exceeds remaining quota %d (used %d, cap %d)", ErrPlaceBudget, len(pieces), remaining, l.used, l.cfg.MaxPlacementsPerTick)
	}

	view := cloneLedgerView(l)
	records := make([]StrutRecord, 0, len(pieces))
	for _, piece := range pieces {
		record, err := view.tryAdd(piece, l.cfg.MaxSupportDistance)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}

	l.pieces = view.pieces
	l.cells = view.cells
	l.distances = view.distances
	l.used += len(pieces)
	return records, nil
}

// orderRemovalSequence builds the deterministic removal order: the requested
// id first, then cascaded ids sorted by descending level and ascending id.
func orderRemovalSequence(requested string, removed map[string]bool, pieces map[string]StrutPiece) []string {
	others := make([]string, 0, len(removed)-1)
	for id := range removed {
		if id != requested {
			others = append(others, id)
		}
	}
	sort.SliceStable(others, func(i, j int) bool {
		left := pieces[others[i]]
		right := pieces[others[j]]
		if left.Level != right.Level {
			return left.Level > right.Level
		}
		return others[i] < others[j]
	})
	sequence := make([]string, 0, len(removed))
	sequence = append(sequence, requested)
	sequence = append(sequence, others...)
	return sequence
}

// planRemovalLocked computes the full deterministic cascade for requested
// against the current state. The caller must hold l.mu. It is pure: it only
// reads the indexes and allocates transient maps.
func (l *BuildStrutLedger) planRemovalLocked(requested string) ([]string, map[string]bool, error) {
	if _, ok := l.pieces[requested]; !ok {
		return nil, nil, fmt.Errorf("%w: %q", ErrPieceNotFound, requested)
	}
	removed := map[string]bool{requested: true}
	for {
		distances := computeDistances(l.pieces, l.cells, removed)
		doomed := make([]string, 0)
		for id, piece := range l.pieces {
			if removed[id] || piece.Kind == KindFoundation {
				continue
			}
			distance, reachable := distances[id]
			if !reachable || distance > l.cfg.MaxSupportDistance {
				doomed = append(doomed, id)
			}
		}
		if len(doomed) == 0 {
			break
		}
		for _, id := range doomed {
			removed[id] = true
		}
	}
	return orderRemovalSequence(requested, removed, l.pieces), removed, nil
}

// Remove deletes one piece and every piece left unsupported by the deletion,
// re-propagating support distances over the survivors. It returns all removed
// ids in the deterministic order.
func (l *BuildStrutLedger) Remove(id string) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	ordered, removed, err := l.planRemovalLocked(id)
	if err != nil {
		return nil, err
	}
	for removedID := range removed {
		piece := l.pieces[removedID]
		delete(l.pieces, removedID)
		delete(l.cells, cellKey(piece.X, piece.Y, piece.Level))
		delete(l.distances, removedID)
	}
	l.distances = computeDistances(l.pieces, l.cells, nil)
	return ordered, nil
}

// PreviewRemove returns the exact sequence Remove would return without
// changing any piece, distance or counter. It can be called repeatedly.
func (l *BuildStrutLedger) PreviewRemove(id string) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ordered, _, err := l.planRemovalLocked(id)
	if err != nil {
		return nil, err
	}
	return ordered, nil
}

// Lookup returns one piece together with its current support distance.
func (l *BuildStrutLedger) Lookup(id string) (StrutRecord, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	piece, ok := l.pieces[id]
	if !ok {
		return StrutRecord{}, false
	}
	return StrutRecord{Piece: piece, Distance: l.distances[id]}, true
}

// SupportDistance returns the current support distance of one piece.
func (l *BuildStrutLedger) SupportDistance(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.distances[id]
}

// Stats returns counts and the current tick quota usage.
func (l *BuildStrutLedger) Stats() StrutStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := StrutStats{Tick: l.tick, UsedThisTick: l.used}
	maxDistance := 0
	for id, piece := range l.pieces {
		stats.Pieces++
		if piece.Kind == KindFoundation {
			stats.Foundations++
		}
		if distance := l.distances[id]; distance > maxDistance {
			maxDistance = distance
		}
	}
	stats.MaxDistance = maxDistance
	return stats
}

// snapshotPayload is the versioned, self-contained ledger serialization.
type snapshotPayload struct {
	Format  string       `json:"format"`
	Version int          `json:"version"`
	Tick    int64        `json:"tick"`
	Used    int          `json:"used"`
	Config  StrutConfig  `json:"config"`
	Pieces  []StrutPiece `json:"pieces"`
}

// Snapshot serialises all pieces, the current tick and the used quota.
func (l *BuildStrutLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	ids := make([]string, 0, len(l.pieces))
	for id := range l.pieces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	pieces := make([]StrutPiece, 0, len(ids))
	for _, id := range ids {
		pieces = append(pieces, l.pieces[id])
	}
	payload := snapshotPayload{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Tick:    l.tick,
		Used:    l.used,
		Config:  l.cfg,
		Pieces:  pieces,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the ledger state from a snapshot. Every structural and
// invariant check runs on temporary indexes first; a malformed snapshot is
// rejected with ErrBadSnapshot and leaves the current state untouched.
func (l *BuildStrutLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot bytes", ErrBadSnapshot)
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot format or version", ErrBadSnapshot)
	}
	if payload.Tick < 0 || payload.Used < 0 {
		return fmt.Errorf("%w: negative tick or quota usage", ErrBadSnapshot)
	}
	if l.cfg.MaxPlacementsPerTick > 0 && payload.Used > l.cfg.MaxPlacementsPerTick {
		return fmt.Errorf("%w: used quota %d exceeds configured cap %d", ErrBadSnapshot, payload.Used, l.cfg.MaxPlacementsPerTick)
	}

	pieces := make(map[string]StrutPiece, len(payload.Pieces))
	cells := make(map[string]string, len(payload.Pieces))
	for _, piece := range payload.Pieces {
		if err := validatePiece(piece, l.cfg.MaxLevel); err != nil {
			return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
		}
		if _, duplicate := pieces[piece.ID]; duplicate {
			return fmt.Errorf("%w: duplicate piece id %q", ErrBadSnapshot, piece.ID)
		}
		key := cellKey(piece.X, piece.Y, piece.Level)
		if _, duplicate := cells[key]; duplicate {
			return fmt.Errorf("%w: duplicate cell %s", ErrBadSnapshot, key)
		}
		pieces[piece.ID] = piece
		cells[key] = piece.ID
	}

	distances := computeDistances(pieces, cells, nil)
	for id, piece := range pieces {
		distance, reachable := distances[id]
		if piece.Kind == KindFoundation {
			if distance != 0 {
				return fmt.Errorf("%w: foundation %q has distance %d", ErrBadSnapshot, id, distance)
			}
			continue
		}
		if !reachable || distance > l.cfg.MaxSupportDistance {
			return fmt.Errorf("%w: piece %q is unsupported under current config", ErrBadSnapshot, id)
		}
	}

	l.pieces = pieces
	l.cells = cells
	l.distances = distances
	l.tick = payload.Tick
	l.used = payload.Used
	return nil
}
