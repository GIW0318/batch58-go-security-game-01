package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"sort"
	"sync"
)

const (
	snapshotMagic       = "OITBUD01"
	snapshotVersion     = uint32(1)
	snapshotHeaderSize  = 16
	snapshotTrailerSize = 4
	maxSnapshotPayload  = uint64(1<<32 - 1)
	minStagedSize       = 80
	minExactLayerSize   = 56
)

// Sentinel errors reported by the translucent layer budget.
var (
	ErrBadConfig     = errors.New("invalid layer budget config")
	ErrFrameOpen     = errors.New("frame already open")
	ErrFrameOrder    = errors.New("frame id is not increasing")
	ErrNoOpenFrame   = errors.New("no open frame")
	ErrFrameMismatch = errors.New("fragment frame mismatch")
	ErrFrameAborted  = errors.New("frame is aborted")
	ErrFrameBudget   = errors.New("frame fragment budget exceeded")
	ErrOutOfBounds   = errors.New("fragment is out of bounds")
	ErrBadFragment   = errors.New("invalid fragment")
	ErrBadSnapshot   = errors.New("malformed layer budget snapshot")
)

// OitConfig carries the pixel grid and the two hard budgets.
type OitConfig struct {
	MaxLayersPerPixel    int
	MaxFragmentsPerFrame int
	Width                int
	Height               int
}

// Fragment is one translucent sample submitted for the open frame.
type Fragment struct {
	FrameID uint64
	Seq     uint64
	X       int
	Y       int
	Depth   float64
	Color   [4]float64
}

// PixelLayer is one retained translucent layer of a pixel.
type PixelLayer struct {
	Depth  float64
	Seq    uint64
	Color  [4]float64
	Merged bool
}

// PixelResult is the resolved layer stack of one pixel.
type PixelResult struct {
	X        int
	Y        int
	Layers   []PixelLayer
	Overflow int
}

// FrameStats reports the outcome of one sealed frame.
type FrameStats struct {
	FrameID        uint64
	Accepted       int
	Aborted        bool
	OverflowPixels int
}

// OitStats reports cumulative counters of the budget.
type OitStats struct {
	FramesSealed      int
	FramesAborted     int
	FragmentsAccepted int
	FragmentsMerged   int
}

type pixelKey struct {
	x int
	y int
}

type stagingKey struct {
	x   int
	y   int
	seq uint64
}

// layerRecord carries the extra frame id needed for a deterministic tie-break
// when two frames contain layers with the same depth and sequence number.
type layerRecord struct {
	depth   float64
	seq     uint64
	color   [4]float64
	frameID uint64
}

type mergedRecord struct {
	count      int
	sumAlpha   float64
	sumColor   [4]float64
	maxDepth   float64
	maxSeq     uint64
	maxFrameID uint64
}

type pixelState struct {
	exact  []layerRecord
	merged mergedRecord
}

type frameState struct {
	id        uint64
	aborted   bool
	fragments []Fragment
	seen      map[stagingKey]struct{}
}

type snapshotState struct {
	cfg      OitConfig
	lastSeal uint64
	stats    OitStats
	frame    *frameState
	pixels   map[pixelKey]pixelState
}

// OitLayerBudget owns the per-pixel translucent layer stacks.
type OitLayerBudget struct {
	cfg OitConfig
	mu  sync.Mutex

	lastSealedFrameID uint64
	pixels            map[pixelKey]pixelState
	frame             *frameState
	stats             OitStats
}

// NewOitLayerBudget builds an empty budget with the given limits.
func NewOitLayerBudget(cfg OitConfig) *OitLayerBudget {
	return &OitLayerBudget{
		cfg:    cfg,
		pixels: make(map[pixelKey]pixelState),
	}
}

// Config returns the limits the budget was built with.
func (b *OitLayerBudget) Config() OitConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// BeginFrame opens a new staging frame.
func (b *OitLayerBudget) BeginFrame(frameID uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validConfig(b.cfg) {
		return ErrBadConfig
	}
	if b.frame != nil {
		return ErrFrameOpen
	}
	if frameID <= b.lastSealedFrameID {
		return ErrFrameOrder
	}

	b.frame = &frameState{
		id:   frameID,
		seen: make(map[stagingKey]struct{}),
	}
	return nil
}

// Submit stages one translucent fragment for the open frame.
func (b *OitLayerBudget) Submit(f Fragment) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frame == nil {
		return ErrNoOpenFrame
	}
	if f.FrameID != b.frame.id {
		return ErrFrameMismatch
	}
	if b.frame.aborted {
		return ErrFrameAborted
	}
	if f.X < 0 || f.X >= b.cfg.Width || f.Y < 0 || f.Y >= b.cfg.Height {
		return ErrOutOfBounds
	}
	if !validFragment(f) {
		return ErrBadFragment
	}

	key := stagingKey{x: f.X, y: f.Y, seq: f.Seq}
	if _, exists := b.frame.seen[key]; exists {
		return nil
	}
	if len(b.frame.fragments) >= b.cfg.MaxFragmentsPerFrame {
		b.frame.aborted = true
		return ErrFrameBudget
	}

	b.frame.seen[key] = struct{}{}
	b.frame.fragments = append(b.frame.fragments, f)
	return nil
}

// SealFrame commits the open frame and returns its statistics.
func (b *OitLayerBudget) SealFrame() (FrameStats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frame == nil {
		return FrameStats{}, ErrNoOpenFrame
	}

	frame := b.frame
	if frame.aborted {
		stats := FrameStats{
			FrameID:  frame.id,
			Accepted: len(frame.fragments),
			Aborted:  true,
		}
		b.frame = nil
		b.stats.FramesAborted++
		return stats, ErrFrameBudget
	}

	stats := FrameStats{
		FrameID:  frame.id,
		Accepted: len(frame.fragments),
	}
	if len(frame.fragments) == 0 {
		b.frame = nil
		b.lastSealedFrameID = frame.id
		b.stats.FramesSealed++
		return stats, nil
	}

	groups := make(map[pixelKey][]Fragment)
	for _, f := range frame.fragments {
		key := pixelKey{x: f.X, y: f.Y}
		groups[key] = append(groups[key], f)
	}

	// Build the complete next pixel map before publishing any of it. The old
	// committed state stays visible until the final map swap.
	next := make(map[pixelKey]pixelState, len(b.pixels)+len(groups))
	for key, state := range b.pixels {
		next[key] = state
	}

	mergedAdded := 0
	for key, fragments := range groups {
		state := b.pixels[key]
		if len(state.exact) != 0 {
			state.exact = append([]layerRecord(nil), state.exact...)
		}
		beforeOverflow := state.merged.count

		for _, f := range fragments {
			addLayer(&state, layerRecord{
				depth:   f.Depth,
				seq:     f.Seq,
				color:   f.Color,
				frameID: f.FrameID,
			}, b.cfg.MaxLayersPerPixel)
		}

		added := state.merged.count - beforeOverflow
		if added > 0 {
			stats.OverflowPixels++
			mergedAdded += added
		}
		next[key] = state
	}

	b.pixels = next
	b.frame = nil
	b.lastSealedFrameID = frame.id
	b.stats.FramesSealed++
	b.stats.FragmentsAccepted += stats.Accepted
	b.stats.FragmentsMerged += mergedAdded
	return stats, nil
}

// AbortFrame drops the open frame and returns the number of staged fragments.
func (b *OitLayerBudget) AbortFrame() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.frame == nil {
		return 0
	}

	count := len(b.frame.fragments)
	b.frame = nil
	b.stats.FramesAborted++
	return count
}

// Resolve returns the retained layer stack of one pixel.
func (b *OitLayerBudget) Resolve(x, y int) (PixelResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if x < 0 || x >= b.cfg.Width || y < 0 || y >= b.cfg.Height {
		return PixelResult{}, false
	}

	state, ok := b.pixels[pixelKey{x: x, y: y}]
	if !ok || (len(state.exact) == 0 && state.merged.count == 0) {
		return PixelResult{}, false
	}

	layers := make([]PixelLayer, 0, len(state.exact)+1)
	for _, layer := range state.exact {
		layers = append(layers, PixelLayer{
			Depth: layer.depth,
			Seq:   layer.seq,
			Color: layer.color,
		})
	}
	if state.merged.count > 0 {
		layers = append(layers, mergedPixelLayer(state.merged))
	}

	return PixelResult{
		X:        x,
		Y:        y,
		Layers:   layers,
		Overflow: state.merged.count,
	}, true
}

// PixelCount returns the number of pixels that hold at least one layer.
func (b *OitLayerBudget) PixelCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pixels)
}

// FrameOpen reports whether a frame is currently being staged.
func (b *OitLayerBudget) FrameOpen() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.frame != nil
}

// Stats returns cumulative counters.
func (b *OitLayerBudget) Stats() OitStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Snapshot exports the whole budget, including the open frame staging.
func (b *OitLayerBudget) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	var payload bytes.Buffer
	writeInt64(&payload, int64(b.cfg.MaxLayersPerPixel))
	writeInt64(&payload, int64(b.cfg.MaxFragmentsPerFrame))
	writeInt64(&payload, int64(b.cfg.Width))
	writeInt64(&payload, int64(b.cfg.Height))
	writeUint64(&payload, b.lastSealedFrameID)
	writeUint64(&payload, uint64(b.stats.FramesSealed))
	writeUint64(&payload, uint64(b.stats.FramesAborted))
	writeUint64(&payload, uint64(b.stats.FragmentsAccepted))
	writeUint64(&payload, uint64(b.stats.FragmentsMerged))

	if b.frame == nil {
		writeUint8(&payload, 0)
		writeUint8(&payload, 0)
		writeUint64(&payload, 0)
		writeUint64(&payload, 0)
	} else {
		writeUint8(&payload, 1)
		if b.frame.aborted {
			writeUint8(&payload, 1)
		} else {
			writeUint8(&payload, 0)
		}
		writeUint64(&payload, b.frame.id)
		writeUint64(&payload, uint64(len(b.frame.fragments)))
		for _, f := range b.frame.fragments {
			writeUint64(&payload, f.FrameID)
			writeUint64(&payload, f.Seq)
			writeUint64(&payload, uint64(f.X))
			writeUint64(&payload, uint64(f.Y))
			writeFloat64(&payload, f.Depth)
			for _, component := range f.Color {
				writeFloat64(&payload, component)
			}
		}
	}

	keys := make([]pixelKey, 0, len(b.pixels))
	for key := range b.pixels {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].x != keys[j].x {
			return keys[i].x < keys[j].x
		}
		return keys[i].y < keys[j].y
	})

	writeUint64(&payload, uint64(len(keys)))
	for _, key := range keys {
		state := b.pixels[key]
		writeUint64(&payload, uint64(key.x))
		writeUint64(&payload, uint64(key.y))
		writeUint64(&payload, uint64(len(state.exact)))
		for _, layer := range state.exact {
			writeFloat64(&payload, layer.depth)
			writeUint64(&payload, layer.seq)
			for _, component := range layer.color {
				writeFloat64(&payload, component)
			}
			writeUint64(&payload, layer.frameID)
		}
		writeUint64(&payload, uint64(state.merged.count))
		if state.merged.count > 0 {
			writeFloat64(&payload, state.merged.sumAlpha)
			for _, component := range state.merged.sumColor {
				writeFloat64(&payload, component)
			}
			writeFloat64(&payload, state.merged.maxDepth)
			writeUint64(&payload, state.merged.maxSeq)
			writeUint64(&payload, state.merged.maxFrameID)
		}
	}

	payloadBytes := payload.Bytes()
	if uint64(len(payloadBytes)) > maxSnapshotPayload {
		return nil, ErrBadSnapshot
	}

	out := make([]byte, snapshotHeaderSize)
	copy(out[:8], snapshotMagic)
	binary.LittleEndian.PutUint32(out[8:12], snapshotVersion)
	binary.LittleEndian.PutUint32(out[12:16], uint32(len(payloadBytes)))
	out = append(out, payloadBytes...)
	checksum := crc32.ChecksumIEEE(payloadBytes)
	out = append(out, 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[len(out)-snapshotTrailerSize:], checksum)
	return out, nil
}

// Restore replaces the whole budget from a snapshot.
func (b *OitLayerBudget) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	b.cfg = state.cfg
	b.lastSealedFrameID = state.lastSeal
	b.pixels = state.pixels
	b.frame = state.frame
	b.stats = state.stats
	return nil
}

// Reset clears every frame, pixel and counter while keeping the config.
func (b *OitLayerBudget) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.lastSealedFrameID = 0
	b.pixels = make(map[pixelKey]pixelState)
	b.frame = nil
	b.stats = OitStats{}
}

func validConfig(cfg OitConfig) bool {
	return cfg.MaxLayersPerPixel > 0 &&
		cfg.MaxFragmentsPerFrame > 0 &&
		cfg.Width > 0 &&
		cfg.Height > 0
}

func validFragment(f Fragment) bool {
	if f.Seq == 0 {
		return false
	}
	if math.IsNaN(f.Depth) || math.IsInf(f.Depth, 0) || f.Depth < 0 {
		return false
	}
	for _, component := range f.Color {
		if math.IsNaN(component) || math.IsInf(component, 0) ||
			component < 0 || component > 1 {
			return false
		}
	}
	return true
}

func layerLess(a, b layerRecord) bool {
	if a.depth != b.depth {
		return a.depth < b.depth
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	return a.frameID < b.frameID
}

func addLayer(state *pixelState, layer layerRecord, maxLayers int) {
	index := sort.Search(len(state.exact), func(i int) bool {
		return !layerLess(state.exact[i], layer)
	})
	state.exact = append(state.exact, layerRecord{})
	copy(state.exact[index+1:], state.exact[index:])
	state.exact[index] = layer

	for len(state.exact) > maxLayers {
		last := len(state.exact) - 1
		mergeLayer(&state.merged, state.exact[last])
		state.exact = state.exact[:last]
	}
}

func mergeLayer(merged *mergedRecord, layer layerRecord) {
	alpha := layer.color[3]
	if merged.count == 0 || layerLess(layerRecord{
		depth:   merged.maxDepth,
		seq:     merged.maxSeq,
		frameID: merged.maxFrameID,
	}, layer) {
		merged.maxDepth = layer.depth
		merged.maxSeq = layer.seq
		merged.maxFrameID = layer.frameID
	}

	merged.count++
	merged.sumAlpha += alpha
	for i := range merged.sumColor {
		merged.sumColor[i] += layer.color[i] * alpha
	}
}

func mergedPixelLayer(merged mergedRecord) PixelLayer {
	var color [4]float64
	if merged.sumAlpha > 0 {
		for i := range color {
			color[i] = merged.sumColor[i] / merged.sumAlpha
		}
	}
	return PixelLayer{
		Depth:  merged.maxDepth,
		Seq:    merged.maxSeq,
		Color:  color,
		Merged: true,
	}
}

func writeUint8(buffer *bytes.Buffer, value uint8) {
	_ = buffer.WriteByte(value)
}

func writeUint64(buffer *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	_, _ = buffer.Write(encoded[:])
}

func writeInt64(buffer *bytes.Buffer, value int64) {
	writeUint64(buffer, uint64(value))
}

func writeFloat64(buffer *bytes.Buffer, value float64) {
	writeUint64(buffer, math.Float64bits(value))
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var zero snapshotState
	if len(data) < snapshotHeaderSize+snapshotTrailerSize {
		return zero, ErrBadSnapshot
	}
	if string(data[:8]) != snapshotMagic {
		return zero, ErrBadSnapshot
	}
	if binary.LittleEndian.Uint32(data[8:12]) != snapshotVersion {
		return zero, ErrBadSnapshot
	}

	payloadLength := uint64(binary.LittleEndian.Uint32(data[12:16]))
	totalLength := uint64(snapshotHeaderSize) + payloadLength + snapshotTrailerSize
	if totalLength != uint64(len(data)) {
		return zero, ErrBadSnapshot
	}

	payloadEnd := snapshotHeaderSize + int(payloadLength)
	payload := data[snapshotHeaderSize:payloadEnd]
	checksum := binary.LittleEndian.Uint32(data[payloadEnd:])
	if crc32.ChecksumIEEE(payload) != checksum {
		return zero, ErrBadSnapshot
	}

	reader := snapshotReader{data: payload}
	maxLayersValue, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}
	maxFragmentsValue, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}
	widthValue, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}
	heightValue, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}

	maxLayers, ok := signedInt(maxLayersValue)
	if !ok {
		return zero, ErrBadSnapshot
	}
	maxFragments, ok := signedInt(maxFragmentsValue)
	if !ok {
		return zero, ErrBadSnapshot
	}
	width, ok := signedInt(widthValue)
	if !ok {
		return zero, ErrBadSnapshot
	}
	height, ok := signedInt(heightValue)
	if !ok {
		return zero, ErrBadSnapshot
	}

	cfg := OitConfig{
		MaxLayersPerPixel:    maxLayers,
		MaxFragmentsPerFrame: maxFragments,
		Width:                width,
		Height:               height,
	}
	configUsable := validConfig(cfg)

	lastSeal, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}
	statsValues := [4]uint64{}
	for i := range statsValues {
		statsValues[i], ok = reader.uint64()
		if !ok {
			return zero, ErrBadSnapshot
		}
	}

	stats := OitStats{}
	statFields := []*int{
		&stats.FramesSealed,
		&stats.FramesAborted,
		&stats.FragmentsAccepted,
		&stats.FragmentsMerged,
	}
	for i, value := range statsValues {
		decoded, valid := nonNegativeInt(value)
		if !valid {
			return zero, ErrBadSnapshot
		}
		*statFields[i] = decoded
	}

	frameOpenValue, ok := reader.uint8()
	if !ok || frameOpenValue > 1 {
		return zero, ErrBadSnapshot
	}
	frameAbortedValue, ok := reader.uint8()
	if !ok || frameAbortedValue > 1 {
		return zero, ErrBadSnapshot
	}
	frameID, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}
	fragmentCountValue, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}

	var frame *frameState
	if frameOpenValue == 0 {
		if frameAbortedValue != 0 || frameID != 0 || fragmentCountValue != 0 {
			return zero, ErrBadSnapshot
		}
	} else {
		if !configUsable {
			return zero, ErrBadSnapshot
		}
		if frameID <= lastSeal {
			return zero, ErrBadSnapshot
		}
		fragmentCount, valid := nonNegativeInt(fragmentCountValue)
		if !valid || fragmentCount > maxFragments ||
			fragmentCount > reader.remaining()/minStagedSize {
			return zero, ErrBadSnapshot
		}

		frame = &frameState{
			id:        frameID,
			aborted:   frameAbortedValue == 1,
			fragments: make([]Fragment, 0, fragmentCount),
			seen:      make(map[stagingKey]struct{}, fragmentCount),
		}
		for i := 0; i < fragmentCount; i++ {
			var f Fragment
			f.FrameID, ok = reader.uint64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			f.Seq, ok = reader.uint64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			xValue, xOK := reader.uint64()
			yValue, yOK := reader.uint64()
			if !xOK || !yOK {
				return zero, ErrBadSnapshot
			}
			f.X, ok = nonNegativeInt(xValue)
			if !ok {
				return zero, ErrBadSnapshot
			}
			f.Y, ok = nonNegativeInt(yValue)
			if !ok {
				return zero, ErrBadSnapshot
			}
			f.Depth, ok = reader.float64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			for component := range f.Color {
				f.Color[component], ok = reader.float64()
				if !ok {
					return zero, ErrBadSnapshot
				}
			}

			if f.FrameID != frameID ||
				f.X < 0 || f.X >= width || f.Y < 0 || f.Y >= height ||
				!validFragment(f) {
				return zero, ErrBadSnapshot
			}
			key := stagingKey{x: f.X, y: f.Y, seq: f.Seq}
			if _, duplicate := frame.seen[key]; duplicate {
				return zero, ErrBadSnapshot
			}
			frame.seen[key] = struct{}{}
			frame.fragments = append(frame.fragments, f)
		}
	}

	pixelCountValue, ok := reader.uint64()
	if !ok {
		return zero, ErrBadSnapshot
	}
	if !configUsable && pixelCountValue != 0 {
		return zero, ErrBadSnapshot
	}
	maxPixels := uint64(width) * uint64(height)
	if width <= 0 || height <= 0 {
		maxPixels = 0
	} else if uint64(width) != 0 && maxPixels/uint64(width) != uint64(height) {
		maxPixels = ^uint64(0)
	}
	if pixelCountValue > maxPixels {
		return zero, ErrBadSnapshot
	}

	pixels := make(map[pixelKey]pixelState)
	for i := uint64(0); i < pixelCountValue; i++ {
		xValue, xOK := reader.uint64()
		yValue, yOK := reader.uint64()
		if !xOK || !yOK {
			return zero, ErrBadSnapshot
		}
		x, valid := nonNegativeInt(xValue)
		if !valid || x >= width {
			return zero, ErrBadSnapshot
		}
		y, valid := nonNegativeInt(yValue)
		if !valid || y >= height {
			return zero, ErrBadSnapshot
		}
		key := pixelKey{x: x, y: y}
		if _, duplicate := pixels[key]; duplicate {
			return zero, ErrBadSnapshot
		}

		exactCountValue, ok := reader.uint64()
		if !ok {
			return zero, ErrBadSnapshot
		}
		exactCount, valid := nonNegativeInt(exactCountValue)
		if !valid || exactCount == 0 || exactCount > maxLayers ||
			exactCount > reader.remaining()/minExactLayerSize {
			return zero, ErrBadSnapshot
		}

		state := pixelState{exact: make([]layerRecord, exactCount)}
		for layerIndex := 0; layerIndex < exactCount; layerIndex++ {
			layer := &state.exact[layerIndex]
			layer.depth, ok = reader.float64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			layer.seq, ok = reader.uint64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			for component := range layer.color {
				layer.color[component], ok = reader.float64()
				if !ok {
					return zero, ErrBadSnapshot
				}
			}
			layer.frameID, ok = reader.uint64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			if !validLayer(*layer) {
				return zero, ErrBadSnapshot
			}
			if layerIndex > 0 && !layerLess(state.exact[layerIndex-1], *layer) {
				return zero, ErrBadSnapshot
			}
		}

		mergedCountValue, ok := reader.uint64()
		if !ok {
			return zero, ErrBadSnapshot
		}
		mergedCount, valid := nonNegativeInt(mergedCountValue)
		if !valid {
			return zero, ErrBadSnapshot
		}
		if mergedCount > 0 {
			state.merged.count = mergedCount
			state.merged.sumAlpha, ok = reader.float64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			for component := range state.merged.sumColor {
				state.merged.sumColor[component], ok = reader.float64()
				if !ok {
					return zero, ErrBadSnapshot
				}
			}
			state.merged.maxDepth, ok = reader.float64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			state.merged.maxSeq, ok = reader.uint64()
			if !ok {
				return zero, ErrBadSnapshot
			}
			state.merged.maxFrameID, ok = reader.uint64()
			if !ok {
				return zero, ErrBadSnapshot
			}

			if math.IsNaN(state.merged.sumAlpha) || math.IsInf(state.merged.sumAlpha, 0) ||
				state.merged.sumAlpha < 0 ||
				math.IsNaN(state.merged.maxDepth) || math.IsInf(state.merged.maxDepth, 0) ||
				state.merged.maxDepth < 0 ||
				state.merged.maxSeq == 0 {
				return zero, ErrBadSnapshot
			}
			for _, component := range state.merged.sumColor {
				if math.IsNaN(component) || math.IsInf(component, 0) || component < 0 {
					return zero, ErrBadSnapshot
				}
			}
			if state.merged.sumAlpha == 0 {
				for _, component := range state.merged.sumColor {
					if component != 0 {
						return zero, ErrBadSnapshot
					}
				}
			}

			mergedLayer := layerRecord{
				depth:   state.merged.maxDepth,
				seq:     state.merged.maxSeq,
				frameID: state.merged.maxFrameID,
			}
			if len(state.exact) > 0 && !layerLess(state.exact[len(state.exact)-1], mergedLayer) {
				return zero, ErrBadSnapshot
			}
		}
		pixels[key] = state
	}

	if reader.remaining() != 0 {
		return zero, ErrBadSnapshot
	}

	return snapshotState{
		cfg:      cfg,
		lastSeal: lastSeal,
		stats:    stats,
		frame:    frame,
		pixels:   pixels,
	}, nil
}

func validLayer(layer layerRecord) bool {
	if layer.seq == 0 {
		return false
	}
	if math.IsNaN(layer.depth) || math.IsInf(layer.depth, 0) || layer.depth < 0 {
		return false
	}
	for _, component := range layer.color {
		if math.IsNaN(component) || math.IsInf(component, 0) ||
			component < 0 || component > 1 {
			return false
		}
	}
	return true
}

func signedInt(value uint64) (int, bool) {
	raw := int64(value)
	decoded := int(raw)
	if int64(decoded) != raw {
		return 0, false
	}
	return decoded, true
}

func nonNegativeInt(value uint64) (int, bool) {
	decoded := int(value)
	if decoded < 0 || uint64(decoded) != value {
		return 0, false
	}
	return decoded, true
}

type snapshotReader struct {
	data []byte
	pos  int
}

func (reader *snapshotReader) remaining() int {
	return len(reader.data) - reader.pos
}

func (reader *snapshotReader) uint8() (uint8, bool) {
	if reader.pos >= len(reader.data) {
		return 0, false
	}
	value := reader.data[reader.pos]
	reader.pos++
	return value, true
}

func (reader *snapshotReader) uint64() (uint64, bool) {
	if reader.pos+8 > len(reader.data) {
		return 0, false
	}
	value := binary.LittleEndian.Uint64(reader.data[reader.pos : reader.pos+8])
	reader.pos += 8
	return value, true
}

func (reader *snapshotReader) float64() (float64, bool) {
	value, ok := reader.uint64()
	if !ok {
		return 0, false
	}
	return math.Float64frombits(value), true
}
