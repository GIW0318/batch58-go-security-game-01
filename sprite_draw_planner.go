package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

	residentPages map[string]struct{}
	sprites       []Sprite
	plan          []DrawRun
	planned       bool
}

// NewSpriteDrawPlanner builds an empty planner with the given limits.
func NewSpriteDrawPlanner(cfg RunConfig) *SpriteDrawPlanner {
	return &SpriteDrawPlanner{
		cfg:           cfg,
		residentPages: make(map[string]struct{}),
	}
}

// Config returns the limits the planner was built with.
func (p *SpriteDrawPlanner) Config() RunConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// AcquirePage makes one texture page resident, idempotently.
func (p *SpriteDrawPlanner) AcquirePage(page string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if isBlank(page) {
		return ErrInvalidSprite
	}
	if p.residentPages == nil {
		p.residentPages = make(map[string]struct{})
	}
	if _, ok := p.residentPages[page]; ok {
		return nil
	}
	if len(p.residentPages) >= p.cfg.MaxResidentPages {
		return ErrPageBudget
	}
	p.residentPages[page] = struct{}{}
	return nil
}

// ReleasePage drops one resident page that the current frame does not reference.
func (p *SpriteDrawPlanner) ReleasePage(page string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.residentPages[page]; !ok {
		return ErrPageMissing
	}
	for _, s := range p.sprites {
		if s.Page == page {
			return ErrPageInUse
		}
	}
	delete(p.residentPages, page)
	return nil
}

// ResidentPages returns the resident page names in ascending order.
func (p *SpriteDrawPlanner) ResidentPages() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.residentPagesLocked()
}

// Submit appends one sprite to the current frame.
func (p *SpriteDrawPlanner) Submit(s Sprite) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateSprite(s); err != nil {
		return err
	}
	if _, ok := p.residentPages[s.Page]; !ok {
		return ErrPageMissing
	}
	for _, existing := range p.sprites {
		if existing.ID == s.ID {
			return ErrSpriteExists
		}
	}
	if len(p.sprites) >= p.cfg.MaxSpritesPerFrame {
		return ErrSpriteBudget
	}
	p.sprites = append(p.sprites, s)
	return nil
}

// ResetFrame clears the submitted sprites and the last plan, keeping page residency.
func (p *SpriteDrawPlanner) ResetFrame() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.sprites = nil
	p.plan = nil
	p.planned = false
}

// Plan builds the frame runs in draw order without mutating them on failure.
func (p *SpriteDrawPlanner) Plan() ([]DrawRun, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.sprites) == 0 {
		p.plan = nil
		p.planned = true
		return nil, nil
	}
	if p.cfg.MaxSpritesPerRun <= 0 || p.cfg.MaxRunsPerFrame <= 0 {
		return nil, ErrRunBudget
	}

	ordered := append([]Sprite(nil), p.sprites...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Layer != ordered[j].Layer {
			return ordered[i].Layer < ordered[j].Layer
		}
		return ordered[i].Depth < ordered[j].Depth
	})

	next := make([]DrawRun, 0, p.cfg.MaxRunsPerFrame)
	for _, s := range ordered {
		last := len(next) - 1
		needsRun := last < 0 ||
			next[last].Page != s.Page ||
			next[last].Blend != s.Blend ||
			len(next[last].Sprites) >= p.cfg.MaxSpritesPerRun
		if needsRun {
			if len(next) >= p.cfg.MaxRunsPerFrame {
				return nil, ErrRunBudget
			}
			next = append(next, DrawRun{
				Index: len(next),
				Page:  s.Page,
				Blend: s.Blend,
			})
		}
		next[len(next)-1].Sprites = append(next[len(next)-1].Sprites, s.ID)
	}

	p.plan = copyRuns(next)
	p.planned = true
	return copyRuns(next), nil
}

// Runs returns the last successful plan.
func (p *SpriteDrawPlanner) Runs() ([]DrawRun, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.planned {
		return nil, false
	}
	return copyRuns(p.plan), true
}

// Stats returns the counters of the current frame and the last plan.
func (p *SpriteDrawPlanner) Stats() RunStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	return RunStats{
		Sprites:       len(p.sprites),
		Runs:          len(p.plan),
		ResidentPages: len(p.residentPages),
		Planned:       p.planned,
	}
}

// Snapshot exports page residency, submitted sprites and the last plan.
func (p *SpriteDrawPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	state := snapshotState{
		Version: snapshotVersion,
		Pages:   p.residentPagesLocked(),
		Sprites: append([]Sprite(nil), p.sprites...),
		Plan:    copyRuns(p.plan),
		Planned: p.planned,
	}
	return json.Marshal(state)
}

// Restore replaces the whole planner state from a snapshot.
func (p *SpriteDrawPlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	if err := p.validateSnapshotLocked(state); err != nil {
		return err
	}

	pages := make(map[string]struct{}, len(state.Pages))
	for _, page := range state.Pages {
		pages[page] = struct{}{}
	}
	p.residentPages = pages
	p.sprites = append([]Sprite(nil), state.Sprites...)
	p.plan = copyRuns(state.Plan)
	p.planned = state.Planned
	return nil
}

const snapshotVersion = 1

type snapshotState struct {
	Version int       `json:"version"`
	Pages   []string  `json:"pages"`
	Sprites []Sprite  `json:"sprites"`
	Plan    []DrawRun `json:"plan"`
	Planned bool      `json:"planned"`
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func isBlend(s string) bool {
	return s == BlendOpaque || s == BlendAlpha
}

func validateSprite(s Sprite) error {
	if isBlank(s.ID) || isBlank(s.Page) || !isBlend(s.Blend) || s.Layer < 0 || s.Depth < 0 {
		return ErrInvalidSprite
	}
	return nil
}

func (p *SpriteDrawPlanner) residentPagesLocked() []string {
	pages := make([]string, 0, len(p.residentPages))
	for page := range p.residentPages {
		pages = append(pages, page)
	}
	sort.Strings(pages)
	return pages
}

func copyRuns(runs []DrawRun) []DrawRun {
	if runs == nil {
		return nil
	}
	out := make([]DrawRun, len(runs))
	for i, run := range runs {
		out[i] = DrawRun{
			Index:   run.Index,
			Page:    run.Page,
			Blend:   run.Blend,
			Sprites: append([]string(nil), run.Sprites...),
		}
	}
	return out
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var state snapshotState
	if len(data) == 0 {
		return state, ErrBadSnapshot
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&state); err != nil {
		return snapshotState{}, ErrBadSnapshot
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return snapshotState{}, ErrBadSnapshot
	}
	if state.Version != snapshotVersion {
		return snapshotState{}, ErrBadSnapshot
	}
	return state, nil
}

func (p *SpriteDrawPlanner) validateSnapshotLocked(state snapshotState) error {
	if len(state.Pages) > p.cfg.MaxResidentPages {
		return ErrBadSnapshot
	}
	pages := make(map[string]struct{}, len(state.Pages))
	for _, page := range state.Pages {
		if isBlank(page) {
			return ErrBadSnapshot
		}
		if _, ok := pages[page]; ok {
			return ErrBadSnapshot
		}
		pages[page] = struct{}{}
	}

	if len(state.Sprites) > p.cfg.MaxSpritesPerFrame {
		return ErrBadSnapshot
	}
	ids := make(map[string]struct{}, len(state.Sprites))
	for _, s := range state.Sprites {
		if validateSprite(s) != nil {
			return ErrBadSnapshot
		}
		if _, ok := pages[s.Page]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := ids[s.ID]; ok {
			return ErrBadSnapshot
		}
		ids[s.ID] = struct{}{}
	}

	if !state.Planned && len(state.Plan) != 0 {
		return ErrBadSnapshot
	}
	if len(state.Plan) > p.cfg.MaxRunsPerFrame {
		return ErrBadSnapshot
	}
	plannedIDs := make(map[string]struct{}, len(state.Sprites))
	for i, run := range state.Plan {
		if run.Index != i || isBlank(run.Page) || !isBlend(run.Blend) {
			return ErrBadSnapshot
		}
		if _, ok := pages[run.Page]; !ok {
			return ErrBadSnapshot
		}
		if len(run.Sprites) == 0 || len(run.Sprites) > p.cfg.MaxSpritesPerRun {
			return ErrBadSnapshot
		}
		for _, id := range run.Sprites {
			if _, ok := ids[id]; !ok {
				return ErrBadSnapshot
			}
			if _, ok := plannedIDs[id]; ok {
				return ErrBadSnapshot
			}
			plannedIDs[id] = struct{}{}
		}
	}
	return nil
}
