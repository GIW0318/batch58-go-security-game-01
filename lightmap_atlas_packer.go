package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the atlas packer.
var (
	ErrInvalidConfig = errors.New("invalid atlas config")
	ErrInvalidChart  = errors.New("invalid chart request")
	ErrChartExists   = errors.New("chart already packed")
	ErrChartTooLarge = errors.New("chart does not fit an atlas page")
	ErrPageBudget    = errors.New("atlas page budget exhausted")
	ErrUnknownPage   = errors.New("atlas page not found")
	ErrAtlasCorrupt  = errors.New("atlas placement is corrupt")
	ErrBadSnapshot   = errors.New("malformed atlas snapshot")
)

// AtlasConfig carries the page size, the padding and the page budget.
type AtlasConfig struct {
	PageSize int
	Padding  int
	MaxPages int
}

// ChartRequest is one lightmap chart waiting for a page slot.
type ChartRequest struct {
	ID       string
	Width    int
	Height   int
	Priority int
	Revision int
}

// Placement is the content rectangle of one chart inside one page.
type Placement struct {
	ChartID  string
	Page     int
	X        int
	Y        int
	Width    int
	Height   int
	Revision int
}

// PageUsage is a per-page summary.
type PageUsage struct {
	Page         int
	ChartCount   int
	ReservedArea int
}

// PackStats is a whole-atlas summary.
type PackStats struct {
	Pages        int
	Charts       int
	ReservedArea int
}

type atlasShelf struct {
	Y       int
	Height  int
	CursorX int
}

type atlasPage struct {
	shelves []atlasShelf
}

// LightmapAtlasPacker packs charts into fixed-size atlas pages.
type LightmapAtlasPacker struct {
	cfg        AtlasConfig
	pages      []atlasPage
	placements map[string]Placement
	order      []string
	mu         sync.Mutex
}

// NewLightmapAtlasPacker validates the configuration and builds an empty packer.
func NewLightmapAtlasPacker(cfg AtlasConfig) (*LightmapAtlasPacker, error) {
	if !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &LightmapAtlasPacker{
		cfg:        cfg,
		pages:      make([]atlasPage, 0),
		placements: make(map[string]Placement),
		order:      make([]string, 0),
	}, nil
}

// Config returns the configuration the packer was built with.
func (p *LightmapAtlasPacker) Config() AtlasConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// PackAll atomically repacks the whole chart set and returns its placements.
func (p *LightmapAtlasPacker) PackAll(charts []ChartRequest) ([]Placement, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(charts) == 0 {
		p.pages = make([]atlasPage, 0)
		p.placements = make(map[string]Placement)
		p.order = make([]string, 0)
		return []Placement{}, nil
	}

	padded := 2 * p.cfg.Padding
	for _, chart := range charts {
		if strings.TrimSpace(chart.ID) == "" || chart.Width <= 0 || chart.Height <= 0 || chart.Revision < 0 {
			return nil, ErrInvalidChart
		}
	}

	seen := make(map[string]struct{}, len(charts))
	for _, chart := range charts {
		if _, exists := seen[chart.ID]; exists {
			return nil, ErrChartExists
		}
		seen[chart.ID] = struct{}{}
	}

	maxContent := p.cfg.PageSize - padded
	for _, chart := range charts {
		if chart.Width > maxContent || chart.Height > maxContent {
			return nil, ErrChartTooLarge
		}
	}

	ordered := append([]ChartRequest(nil), charts...)
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if a.Height != b.Height {
			return a.Height > b.Height
		}
		if a.Width != b.Width {
			return a.Width > b.Width
		}
		return a.ID < b.ID
	})

	nextPages := make([]atlasPage, 0)
	nextPlacements := make(map[string]Placement, len(ordered))
	nextOrder := make([]string, 0, len(ordered))
	placements := make([]Placement, 0, len(ordered))

	for _, chart := range ordered {
		width := chart.Width + padded
		height := chart.Height + padded
		placement := Placement{
			ChartID:  chart.ID,
			Width:    chart.Width,
			Height:   chart.Height,
			Revision: chart.Revision,
		}

		placed := false
		for pageIndex := range nextPages {
			page := &nextPages[pageIndex]
			for shelfIndex := range page.shelves {
				shelf := &page.shelves[shelfIndex]
				if width <= p.cfg.PageSize-shelf.CursorX && height <= shelf.Height {
					placement.Page = pageIndex
					placement.X = shelf.CursorX + p.cfg.Padding
					placement.Y = shelf.Y + p.cfg.Padding
					shelf.CursorX += width
					placed = true
					break
				}
			}
			if placed {
				break
			}

			bottom := 0
			if len(page.shelves) > 0 {
				last := page.shelves[len(page.shelves)-1]
				bottom = last.Y + last.Height
			}
			if height <= p.cfg.PageSize-bottom {
				page.shelves = append(page.shelves, atlasShelf{Y: bottom, Height: height, CursorX: width})
				placement.Page = pageIndex
				placement.X = p.cfg.Padding
				placement.Y = bottom + p.cfg.Padding
				placed = true
				break
			}
		}

		if !placed {
			if len(nextPages) >= p.cfg.MaxPages {
				return nil, ErrPageBudget
			}
			pageIndex := len(nextPages)
			nextPages = append(nextPages, atlasPage{shelves: []atlasShelf{{Y: 0, Height: height, CursorX: width}}})
			placement.Page = pageIndex
			placement.X = p.cfg.Padding
			placement.Y = p.cfg.Padding
		}

		nextPlacements[chart.ID] = placement
		nextOrder = append(nextOrder, chart.ID)
		placements = append(placements, placement)
	}

	p.pages = nextPages
	p.placements = nextPlacements
	p.order = nextOrder
	return placements, nil
}

// Placement returns the placement of one chart.
func (p *LightmapAtlasPacker) Placement(chartID string) (Placement, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	placement, ok := p.placements[chartID]
	return placement, ok
}

// PageCount returns the number of pages in use.
func (p *LightmapAtlasPacker) PageCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pages)
}

// PageUsage returns the per-page summary for one page index.
func (p *LightmapAtlasPacker) PageUsage(page int) (PageUsage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if page < 0 || page >= len(p.pages) {
		return PageUsage{}, ErrUnknownPage
	}
	usage := PageUsage{Page: page}
	padded := 2 * p.cfg.Padding
	for _, placement := range p.placements {
		if placement.Page != page {
			continue
		}
		usage.ChartCount++
		usage.ReservedArea += (placement.Width + padded) * (placement.Height + padded)
	}
	return usage, nil
}

// ChartCount returns the number of packed charts.
func (p *LightmapAtlasPacker) ChartCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.placements)
}

// Verify checks bounds and overlap of every packed placement.
func (p *LightmapAtlasPacker) Verify() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	placements := make([]Placement, 0, len(p.placements))
	for chartID, placement := range p.placements {
		if placement.ChartID != chartID || !placementWithinPage(placement, p.cfg) || placement.Page >= len(p.pages) {
			return ErrAtlasCorrupt
		}
		placements = append(placements, placement)
	}

	for i := 0; i < len(placements); i++ {
		a := placements[i]
		ax0, ay0, ax1, ay1 := reservedRect(a, p.cfg.Padding)
		for j := i + 1; j < len(placements); j++ {
			b := placements[j]
			if a.Page != b.Page {
				continue
			}
			bx0, by0, bx1, by1 := reservedRect(b, p.cfg.Padding)
			if ax0 < bx1 && bx0 < ax1 && ay0 < by1 && by0 < ay1 {
				return ErrAtlasCorrupt
			}
		}
	}
	return nil
}

// DirtyPages lists pages holding charts newer than the given revision.
func (p *LightmapAtlasPacker) DirtyPages(sinceRevision int) []int {
	p.mu.Lock()
	defer p.mu.Unlock()

	pages := make([]int, 0)
	for page := 0; page < len(p.pages); page++ {
		for _, placement := range p.placements {
			if placement.Page == page && placement.Revision > sinceRevision {
				pages = append(pages, page)
				break
			}
		}
	}
	return pages
}

// Clear drops every page and placement.
func (p *LightmapAtlasPacker) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pages = make([]atlasPage, 0)
	p.placements = make(map[string]Placement)
	p.order = make([]string, 0)
}

// Stats returns the whole-atlas summary.
func (p *LightmapAtlasPacker) Stats() PackStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PackStats{Pages: len(p.pages), Charts: len(p.placements)}
	padded := 2 * p.cfg.Padding
	for _, placement := range p.placements {
		stats.ReservedArea += (placement.Width + padded) * (placement.Height + padded)
	}
	return stats
}

// Snapshot exports the configuration and every placement.
func (p *LightmapAtlasPacker) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	placements := make([]Placement, 0, len(p.placements))
	seen := make(map[string]struct{}, len(p.placements))
	for _, chartID := range p.order {
		placement, ok := p.placements[chartID]
		if !ok {
			continue
		}
		placements = append(placements, placement)
		seen[chartID] = struct{}{}
	}
	if len(placements) != len(p.placements) {
		extraIDs := make([]string, 0, len(p.placements)-len(placements))
		for chartID := range p.placements {
			if _, ok := seen[chartID]; !ok {
				extraIDs = append(extraIDs, chartID)
			}
		}
		sort.Strings(extraIDs)
		for _, chartID := range extraIDs {
			placements = append(placements, p.placements[chartID])
		}
	}

	return json.Marshal(atlasSnapshot{Config: p.cfg, Placements: placements})
}

// Restore replaces the atlas state from a snapshot.
func (p *LightmapAtlasPacker) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot atlasSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validConfig(snapshot.Config) {
		return ErrBadSnapshot
	}
	if snapshot.Placements == nil {
		return ErrBadSnapshot
	}

	pageCount, ok := validateSnapshotPlacements(snapshot.Config, snapshot.Placements)
	if !ok {
		return ErrBadSnapshot
	}

	pages := make([]atlasPage, pageCount)
	placements := make(map[string]Placement, len(snapshot.Placements))
	order := make([]string, 0, len(snapshot.Placements))
	for _, placement := range snapshot.Placements {
		placements[placement.ChartID] = placement
		order = append(order, placement.ChartID)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snapshot.Config
	p.pages = pages
	p.placements = placements
	p.order = order
	return nil
}

type atlasSnapshot struct {
	Config     AtlasConfig
	Placements []Placement
}

func validConfig(cfg AtlasConfig) bool {
	if cfg.PageSize <= 0 || cfg.Padding < 0 || cfg.MaxPages <= 0 {
		return false
	}
	return cfg.Padding <= (cfg.PageSize-1)/2
}

func placementWithinPage(placement Placement, cfg AtlasConfig) bool {
	if strings.TrimSpace(placement.ChartID) == "" || placement.Page < 0 || placement.Revision < 0 {
		return false
	}
	if placement.Width <= 0 || placement.Height <= 0 {
		return false
	}
	maxContent := cfg.PageSize - 2*cfg.Padding
	if placement.Width > maxContent || placement.Height > maxContent {
		return false
	}
	return placement.X >= cfg.Padding &&
		placement.Y >= cfg.Padding &&
		placement.X <= cfg.PageSize-cfg.Padding-placement.Width &&
		placement.Y <= cfg.PageSize-cfg.Padding-placement.Height
}

func reservedRect(placement Placement, padding int) (int, int, int, int) {
	left := placement.X - padding
	top := placement.Y - padding
	return left, top, placement.X + placement.Width + padding, placement.Y + placement.Height + padding
}

func validateSnapshotPlacements(cfg AtlasConfig, placements []Placement) (int, bool) {
	if len(placements) == 0 {
		return 0, true
	}

	seenIDs := make(map[string]struct{}, len(placements))
	seenPages := make(map[int]struct{})
	pageCount := 0
	for _, placement := range placements {
		if !placementWithinPage(placement, cfg) || placement.Page >= cfg.MaxPages {
			return 0, false
		}
		if _, exists := seenIDs[placement.ChartID]; exists {
			return 0, false
		}
		seenIDs[placement.ChartID] = struct{}{}
		seenPages[placement.Page] = struct{}{}
		if placement.Page >= pageCount {
			pageCount = placement.Page + 1
		}
	}

	for page := 0; page < pageCount; page++ {
		if _, exists := seenPages[page]; !exists {
			return 0, false
		}
	}

	for i := 0; i < len(placements); i++ {
		a := placements[i]
		ax0, ay0, ax1, ay1 := reservedRect(a, cfg.Padding)
		for j := i + 1; j < len(placements); j++ {
			b := placements[j]
			if a.Page != b.Page {
				continue
			}
			bx0, by0, bx1, by1 := reservedRect(b, cfg.Padding)
			if ax0 < bx1 && bx0 < ax1 && ay0 < by1 && by0 < ay1 {
				return 0, false
			}
		}
	}
	return pageCount, true
}
