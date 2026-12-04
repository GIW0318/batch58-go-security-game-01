package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
// distances.
type BuildStrutLedger struct {
	cfg    StrutConfig
	mu     sync.Mutex
	tick   int64
	used   int
	pieces map[string]StrutPiece
	cells  map[string]string
}

// NewBuildStrutLedger builds an empty ledger with the given limits.
func NewBuildStrutLedger(cfg StrutConfig) *BuildStrutLedger {
	return &BuildStrutLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *BuildStrutLedger) Config() StrutConfig {
	return l.cfg
}

// SetTick advances the logical tick and resets the placement quota.
func (l *BuildStrutLedger) SetTick(tick int64) error {
	return errNotImplemented
}

// Place adds one piece when it is supported and within the tick quota.
func (l *BuildStrutLedger) Place(piece StrutPiece) (StrutRecord, error) {
	return StrutRecord{}, errNotImplemented
}

// BatchPlace adds a list of pieces atomically, in submission order.
func (l *BuildStrutLedger) BatchPlace(pieces []StrutPiece) ([]StrutRecord, error) {
	return nil, errNotImplemented
}

// Remove deletes one piece and cascades every piece left unsupported.
func (l *BuildStrutLedger) Remove(id string) ([]string, error) {
	return nil, errNotImplemented
}

// PreviewRemove reports the removal list without changing the ledger.
func (l *BuildStrutLedger) PreviewRemove(id string) ([]string, error) {
	return nil, errNotImplemented
}

// Lookup returns one piece and its support distance.
func (l *BuildStrutLedger) Lookup(id string) (StrutRecord, bool) {
	return StrutRecord{}, false
}

// SupportDistance returns the stored support distance of one piece.
func (l *BuildStrutLedger) SupportDistance(id string) int {
	return 0
}

// Stats returns counts and the current tick quota usage.
func (l *BuildStrutLedger) Stats() StrutStats {
	return StrutStats{}
}

// Snapshot serialises pieces, tick and tick quota usage.
func (l *BuildStrutLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger state from a snapshot.
func (l *BuildStrutLedger) Restore(data []byte) error {
	return errNotImplemented
}
