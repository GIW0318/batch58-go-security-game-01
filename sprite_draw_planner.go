package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the sprite run planner.
var (
	ErrInvalidSprite = errors.New("invalid sprite")
	ErrSpriteExists  = errors.New("sprite already submitted")
	ErrSpriteBudget  = errors.New("frame sprite budget exhausted")
	ErrPageMissing   = errors.New("texture page not resident")
	ErrPageBudget    = errors.New("resident page budget exhausted")
	ErrPageInUse     = errors.New("texture page still referenced")
	ErrRunBudget     = errors.New("frame run budget exhausted")
	ErrBadSnapshot   = errors.New("malformed run planner snapshot")
)

// Blend modes understood by the planner.
const (
	BlendOpaque = "opaque"
	BlendAlpha  = "alpha"
)

// RunConfig carries the hard limits of one frame plan.
type RunConfig struct {
	MaxRunsPerFrame    int
	MaxSpritesPerRun   int
	MaxSpritesPerFrame int
	MaxResidentPages   int
}

// Sprite is one drawable submitted for the current frame.
type Sprite struct {
	ID    string
	Layer int
	Depth int
	Page  string
	Blend string
}

// DrawRun is one contiguous draw run of the planned frame.
type DrawRun struct {
	Index   int
	Page    string
	Blend   string
	Sprites []string
}

// RunStats summarizes the current frame and the last plan.
type RunStats struct {
	Sprites       int
	Runs          int
	ResidentPages int
	Planned       bool
}

// SpriteDrawPlanner owns page residency, the submitted sprite list and the plan.
type SpriteDrawPlanner struct {
	cfg RunConfig
	mu  sync.Mutex
}

// NewSpriteDrawPlanner builds an empty planner with the given limits.
func NewSpriteDrawPlanner(cfg RunConfig) *SpriteDrawPlanner {
	return &SpriteDrawPlanner{cfg: cfg}
}

// Config returns the limits the planner was built with.
func (p *SpriteDrawPlanner) Config() RunConfig {
	return p.cfg
}

// AcquirePage makes one texture page resident, idempotently.
func (p *SpriteDrawPlanner) AcquirePage(page string) error {
	return errNotImplemented
}

// ReleasePage drops one resident page that the current frame does not reference.
func (p *SpriteDrawPlanner) ReleasePage(page string) error {
	return errNotImplemented
}

// ResidentPages returns the resident page names in ascending order.
func (p *SpriteDrawPlanner) ResidentPages() []string {
	return nil
}

// Submit appends one sprite to the current frame.
func (p *SpriteDrawPlanner) Submit(s Sprite) error {
	return errNotImplemented
}

// ResetFrame clears the submitted sprites and the last plan, keeping page residency.
func (p *SpriteDrawPlanner) ResetFrame() {
}

// Plan builds the frame runs in draw order without mutating them on failure.
func (p *SpriteDrawPlanner) Plan() ([]DrawRun, error) {
	return nil, errNotImplemented
}

// Runs returns the last successful plan.
func (p *SpriteDrawPlanner) Runs() ([]DrawRun, bool) {
	return nil, false
}

// Stats returns the counters of the current frame and the last plan.
func (p *SpriteDrawPlanner) Stats() RunStats {
	return RunStats{}
}

// Snapshot exports page residency, submitted sprites and the last plan.
func (p *SpriteDrawPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *SpriteDrawPlanner) Restore(data []byte) error {
	return errNotImplemented
}
