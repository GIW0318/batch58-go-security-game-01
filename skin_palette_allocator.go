package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sentinel errors reported by the palette allocator.
var (
	ErrFrameOrder     = errors.New("frame number is not the next one")
	ErrFrameActive    = errors.New("frame already active")
	ErrFrameNotActive = errors.New("frame not active")
	ErrInvalidDraw    = errors.New("invalid draw request")
	ErrDrawExists     = errors.New("draw id already allocated")
	ErrDrawTooLarge   = errors.New("draw exceeds per-draw bone limit")
	ErrPaletteFull    = errors.New("palette slots exhausted")
	ErrWriteBudget    = errors.New("bone upload budget exhausted")
	ErrBadSnapshot    = errors.New("malformed palette snapshot")
)

// PaletteConfig carries the per-frame limits.
type PaletteConfig struct {
	SlotCount         int
	MaxWritesPerFrame int
	MaxBonesPerDraw   int
}

// DrawRequest asks for a contiguous bone block for one skinned draw.
type DrawRequest struct {
	DrawID string
	Bones  []string
}

// PaletteAllocation is the contiguous block granted to one draw.
type PaletteAllocation struct {
	DrawID string
	Base   int
	Count  int
	Shared bool
	Writes int
}

// FrameStats is the closed summary of one frame.
type FrameStats struct {
	Frame       int
	UsedSlots   int
	Writes      int
	Allocations int
	Shared      int
}

// paletteBlock is one unique bone sequence's contiguous slot range.
type paletteBlock struct {
	base  int
	count int
	bones []string // canonical sequence: de-duplicated, first-seen order
}

const (
	snapshotMagic   = "gsb-batch58-go-game-render-04/palette-snapshot"
	snapshotVersion = 1
)

// snapshotBlockRecord is the serializable form of a paletteBlock.
type snapshotBlockRecord struct {
	Sequence []string `json:"sequence"`
	Base     int      `json:"base"`
	Count    int      `json:"count"`
}

// snapshotState is the full per-frame state exported by Snapshot.
type snapshotState struct {
	Magic   string                `json:"magic"`
	Version int                   `json:"version"`
	Frame   int                   `json:"frame"`
	Active  bool                  `json:"active"`
	Used    int                   `json:"used"`
	Writes  int                   `json:"writes"`
	Blocks  []snapshotBlockRecord `json:"blocks"`
	Draws   []PaletteAllocation   `json:"draws"`
}

// snapshotEnvelope wraps the state with a checksum so torn or tampered
// payloads are rejected as ErrBadSnapshot.
type snapshotEnvelope struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum uint32          `json:"crc32"`
}

// SkinPaletteAllocator owns the per-frame bone slots and upload budget.
type SkinPaletteAllocator struct {
	cfg PaletteConfig
	mu  sync.Mutex

	// frame is the number of the active frame, or the most recently closed
	// frame. It is 0 before the first BeginFrame.
	frame  int
	active bool

	used   int
	writes int

	draws  map[string]PaletteAllocation
	blocks map[string]paletteBlock
}

// NewSkinPaletteAllocator builds an allocator with the given limits.
func NewSkinPaletteAllocator(cfg PaletteConfig) *SkinPaletteAllocator {
	return &SkinPaletteAllocator{
		cfg:    cfg,
		draws:  make(map[string]PaletteAllocation),
		blocks: make(map[string]paletteBlock),
	}
}

// Config returns the limits the allocator was built with.
func (a *SkinPaletteAllocator) Config() PaletteConfig {
	return a.cfg
}

// BeginFrame opens one frame; frame numbers start at one and increase by one.
func (a *SkinPaletteAllocator) BeginFrame(frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.active {
		return ErrFrameActive
	}
	if frame != a.frame+1 {
		return ErrFrameOrder
	}

	a.frame = frame
	a.active = true
	a.used = 0
	a.writes = 0
	a.draws = make(map[string]PaletteAllocation)
	a.blocks = make(map[string]paletteBlock)
	return nil
}

// Allocate grants a contiguous bone block or shares an identical one.
// The whole check-and-commit runs under one lock so concurrent draws with the
// same sequence observe a single owning block and identical bases.
func (a *SkinPaletteAllocator) Allocate(req DrawRequest) (PaletteAllocation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.active {
		return PaletteAllocation{}, ErrFrameNotActive
	}
	if req.DrawID == "" || len(req.Bones) == 0 {
		return PaletteAllocation{}, ErrInvalidDraw
	}
	if _, exists := a.draws[req.DrawID]; exists {
		return PaletteAllocation{}, ErrDrawExists
	}

	sequence := dedupBones(req.Bones)
	count := len(sequence)
	if count > a.cfg.MaxBonesPerDraw {
		return PaletteAllocation{}, ErrDrawTooLarge
	}

	key := sequenceKey(sequence)
	if block, ok := a.blocks[key]; ok {
		alloc := PaletteAllocation{
			DrawID: req.DrawID,
			Base:   block.base,
			Count:  block.count,
			Shared: true,
			Writes: 0,
		}
		a.draws[req.DrawID] = alloc
		return alloc, nil
	}

	if a.used+count > a.cfg.SlotCount {
		return PaletteAllocation{}, ErrPaletteFull
	}
	if a.writes+count > a.cfg.MaxWritesPerFrame {
		return PaletteAllocation{}, ErrWriteBudget
	}

	base := a.used
	a.used += count
	a.writes += count
	a.blocks[key] = paletteBlock{base: base, count: count, bones: sequence}

	alloc := PaletteAllocation{
		DrawID: req.DrawID,
		Base:   base,
		Count:  count,
		Shared: false,
		Writes: count,
	}
	a.draws[req.DrawID] = alloc
	return alloc, nil
}

// EndFrame closes the active frame and returns its summary, then releases all
// per-frame slots, counters and sharing relationships.
func (a *SkinPaletteAllocator) EndFrame() (FrameStats, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.active {
		return FrameStats{}, ErrFrameNotActive
	}

	stats := FrameStats{
		Frame:       a.frame,
		UsedSlots:   a.used,
		Writes:      a.writes,
		Allocations: len(a.draws),
	}
	for _, alloc := range a.draws {
		if alloc.Shared {
			stats.Shared++
		}
	}

	a.active = false
	a.used = 0
	a.writes = 0
	a.draws = make(map[string]PaletteAllocation)
	a.blocks = make(map[string]paletteBlock)
	return stats, nil
}

// FrameNumber returns the active frame or the last closed frame.
func (a *SkinPaletteAllocator) FrameNumber() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// UsedSlots returns how many palette slots the active frame has consumed.
func (a *SkinPaletteAllocator) UsedSlots() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used
}

// Writes returns how many bone uploads the active frame has counted.
func (a *SkinPaletteAllocator) Writes() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writes
}

// Allocation returns the block granted to one draw in the active frame.
func (a *SkinPaletteAllocator) Allocation(drawID string) (PaletteAllocation, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	alloc, ok := a.draws[drawID]
	return alloc, ok
}

// Snapshot exports the frame number, active flag, counters and every draw
// allocation together with the canonical sequence blocks needed to keep
// sharing working after a restore.
func (a *SkinPaletteAllocator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := snapshotState{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Frame:   a.frame,
		Active:  a.active,
		Used:    a.used,
		Writes:  a.writes,
		Blocks:  make([]snapshotBlockRecord, 0, len(a.blocks)),
		Draws:   make([]PaletteAllocation, 0, len(a.draws)),
	}

	for _, block := range a.blocks {
		state.Blocks = append(state.Blocks, snapshotBlockRecord{
			Sequence: append([]string(nil), block.bones...),
			Base:     block.base,
			Count:    block.count,
		})
	}
	sort.Slice(state.Blocks, func(i, j int) bool {
		if state.Blocks[i].Base != state.Blocks[j].Base {
			return state.Blocks[i].Base < state.Blocks[j].Base
		}
		return strings.Join(state.Blocks[i].Sequence, "\x00") < strings.Join(state.Blocks[j].Sequence, "\x00")
	})

	for _, alloc := range a.draws {
		state.Draws = append(state.Draws, alloc)
	}
	sort.Slice(state.Draws, func(i, j int) bool {
		if state.Draws[i].Base != state.Draws[j].Base {
			return state.Draws[i].Base < state.Draws[j].Base
		}
		return state.Draws[i].DrawID < state.Draws[j].DrawID
	})

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("encode palette snapshot: %w", err)
	}
	envelope, err := json.Marshal(snapshotEnvelope{
		Payload:  payload,
		Checksum: crc32.ChecksumIEEE(payload),
	})
	if err != nil {
		return nil, fmt.Errorf("encode palette snapshot envelope: %w", err)
	}
	return envelope, nil
}

// Restore replaces the frame state from a snapshot. Any corrupt or
// out-of-config payload yields ErrBadSnapshot and leaves the current state
// untouched.
func (a *SkinPaletteAllocator) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	if err := a.validateSnapshot(state); err != nil {
		return err
	}

	blocks := make(map[string]paletteBlock, len(state.Blocks))
	for _, record := range state.Blocks {
		sequence := append([]string(nil), record.Sequence...)
		blocks[sequenceKey(sequence)] = paletteBlock{
			base:  record.Base,
			count: record.Count,
			bones: sequence,
		}
	}

	draws := make(map[string]PaletteAllocation, len(state.Draws))
	for _, alloc := range state.Draws {
		draws[alloc.DrawID] = alloc
	}

	a.frame = state.Frame
	a.active = state.Active
	a.used = state.Used
	a.writes = state.Writes
	a.blocks = blocks
	a.draws = draws
	return nil
}

// decodeSnapshot parses and checksum-verifies a snapshot payload.
func decodeSnapshot(data []byte) (snapshotState, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return snapshotState{}, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if len(envelope.Payload) == 0 {
		return snapshotState{}, fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}
	if crc32.ChecksumIEEE(envelope.Payload) != envelope.Checksum {
		return snapshotState{}, fmt.Errorf("%w: checksum mismatch", ErrBadSnapshot)
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return snapshotState{}, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if state.Magic != snapshotMagic || state.Version != snapshotVersion {
		return snapshotState{}, fmt.Errorf("%w: unknown snapshot format", ErrBadSnapshot)
	}
	return state, nil
}

// validateSnapshot checks that a decoded snapshot is internally consistent and
// fits the allocator's configured limits. It never mutates receiver state.
func (a *SkinPaletteAllocator) validateSnapshot(state snapshotState) error {
	cfg := a.cfg

	if state.Frame < 0 || state.Used < 0 || state.Writes < 0 {
		return fmt.Errorf("%w: negative counter", ErrBadSnapshot)
	}
	if state.Used > cfg.SlotCount {
		return fmt.Errorf("%w: used slots %d exceed SlotCount %d", ErrBadSnapshot, state.Used, cfg.SlotCount)
	}
	if state.Writes > cfg.MaxWritesPerFrame {
		return fmt.Errorf("%w: writes %d exceed MaxWritesPerFrame %d", ErrBadSnapshot, state.Writes, cfg.MaxWritesPerFrame)
	}
	if !state.Active && (state.Used != 0 || state.Writes != 0 || len(state.Blocks) != 0 || len(state.Draws) != 0) {
		return fmt.Errorf("%w: inactive frame carries allocations", ErrBadSnapshot)
	}

	blocksByBase := make(map[int]snapshotBlockRecord, len(state.Blocks))
	seenKeys := make(map[string]struct{}, len(state.Blocks))
	sumSlots := 0
	for _, block := range state.Blocks {
		if len(block.Sequence) == 0 || block.Count <= 0 || block.Base < 0 {
			return fmt.Errorf("%w: invalid block", ErrBadSnapshot)
		}
		if block.Count != len(dedupBones(block.Sequence)) {
			return fmt.Errorf("%w: block sequence is not canonical", ErrBadSnapshot)
		}
		if block.Count > cfg.MaxBonesPerDraw {
			return fmt.Errorf("%w: block bone count %d exceeds MaxBonesPerDraw %d", ErrBadSnapshot, block.Count, cfg.MaxBonesPerDraw)
		}
		if block.Base+block.Count > state.Used {
			return fmt.Errorf("%w: block range exceeds used slots", ErrBadSnapshot)
		}
		key := sequenceKey(block.Sequence)
		if _, dup := seenKeys[key]; dup {
			return fmt.Errorf("%w: duplicate block sequence", ErrBadSnapshot)
		}
		seenKeys[key] = struct{}{}
		if _, occupied := blocksByBase[block.Base]; occupied {
			return fmt.Errorf("%w: overlapping block base", ErrBadSnapshot)
		}
		blocksByBase[block.Base] = block
		sumSlots += block.Count
	}
	if sumSlots != state.Used || sumSlots != state.Writes {
		return fmt.Errorf("%w: counters do not match block totals", ErrBadSnapshot)
	}

	seenDraws := make(map[string]struct{}, len(state.Draws))
	for _, alloc := range state.Draws {
		if alloc.DrawID == "" || alloc.Count <= 0 || alloc.Base < 0 {
			return fmt.Errorf("%w: invalid draw allocation", ErrBadSnapshot)
		}
		if _, dup := seenDraws[alloc.DrawID]; dup {
			return fmt.Errorf("%w: duplicate draw id", ErrBadSnapshot)
		}
		seenDraws[alloc.DrawID] = struct{}{}
		if alloc.Count > cfg.MaxBonesPerDraw {
			return fmt.Errorf("%w: draw bone count exceeds MaxBonesPerDraw", ErrBadSnapshot)
		}
		if alloc.Base+alloc.Count > state.Used {
			return fmt.Errorf("%w: draw range exceeds used slots", ErrBadSnapshot)
		}
		block, ok := blocksByBase[alloc.Base]
		if !ok || block.Count != alloc.Count {
			return fmt.Errorf("%w: draw has no matching block", ErrBadSnapshot)
		}
		if alloc.Shared {
			if alloc.Writes != 0 {
				return fmt.Errorf("%w: shared draw records writes", ErrBadSnapshot)
			}
		} else if alloc.Writes != alloc.Count {
			return fmt.Errorf("%w: owning draw writes mismatch", ErrBadSnapshot)
		}
	}
	return nil
}

// dedupBones returns the distinct bones in first-seen order.
func dedupBones(bones []string) []string {
	seen := make(map[string]struct{}, len(bones))
	result := make([]string, 0, len(bones))
	for _, bone := range bones {
		if _, ok := seen[bone]; ok {
			continue
		}
		seen[bone] = struct{}{}
		result = append(result, bone)
	}
	return result
}

// sequenceKey builds an unambiguous, order-sensitive key for a bone sequence.
// Each segment is length-prefixed so arbitrary bone names cannot collide.
func sequenceKey(sequence []string) string {
	var builder strings.Builder
	builder.Grow(len(sequence) * 8)
	for _, bone := range sequence {
		builder.WriteString(strconv.Itoa(len(bone)))
		builder.WriteByte(':')
		builder.WriteString(bone)
		builder.WriteByte(';')
	}
	return builder.String()
}
