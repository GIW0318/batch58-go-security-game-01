package task

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"sort"
	"sync"
)

// Sentinel errors reported by the waveform envelope builder.
var (
	ErrInvalidConfig   = errors.New("invalid config")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidBlock    = errors.New("invalid audio block")
	ErrInvalidSample   = errors.New("non-finite sample")
	ErrBucketLimit     = errors.New("bucket limit reached")
	ErrStreamSealed    = errors.New("stream already sealed")
	ErrChannelNotFound = errors.New("channel not found")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

const (
	snapshotMagic   = "WENV"
	snapshotVersion = byte(1)
)

// EnvelopeConfig carries the stream shape and hard limits.
type EnvelopeConfig struct {
	MaxChannels        int
	MaxSamplesPerBlock int
	SamplesPerBucket   int
	MaxBuckets         int
}

// AudioBlock is one block of samples grouped by channel.
type AudioBlock struct {
	Frames  int
	Samples [][]float64
}

// EnvelopeBucket is one completed statistics bucket of one channel.
type EnvelopeBucket struct {
	Index   int
	Channel int
	Min     float64
	Max     float64
	RMS     float64
	Samples int
}

// PushResult is the outcome of one push or completion call.
type PushResult struct {
	Buckets        []EnvelopeBucket
	Completed      int
	PartialSamples int
}

type partialAccumulator struct {
	samples    int
	min        float64
	max        float64
	sumSquares float64
}

// WaveformEnvelopeBuilder owns per-channel partial buckets and finished ones.
type WaveformEnvelopeBuilder struct {
	cfg      EnvelopeConfig
	mu       sync.Mutex
	channels int
	sealed   bool
	buckets  [][]EnvelopeBucket
	partial  []partialAccumulator
}

type snapshotDecoder struct {
	data   []byte
	offset int
}

// NewWaveformEnvelopeBuilder validates the config and builds an empty builder.
func NewWaveformEnvelopeBuilder(cfg EnvelopeConfig) (*WaveformEnvelopeBuilder, error) {
	if cfg.MaxChannels <= 0 || cfg.MaxSamplesPerBlock <= 0 ||
		cfg.SamplesPerBucket <= 0 || cfg.MaxBuckets <= 0 {
		return nil, fmt.Errorf("%w: all configuration limits must be positive: %+v", ErrInvalidConfig, cfg)
	}

	return &WaveformEnvelopeBuilder{cfg: cfg}, nil
}

// Config returns the validated configuration.
func (b *WaveformEnvelopeBuilder) Config() EnvelopeConfig {
	return b.cfg
}

// Reset clears all buckets and partial state for the given channel count.
func (b *WaveformEnvelopeBuilder) Reset(channels int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if channels < 1 || channels > b.cfg.MaxChannels {
		return fmt.Errorf("%w: channels must be between 1 and %d, got %d",
			ErrInvalidRequest, b.cfg.MaxChannels, channels)
	}

	b.channels = channels
	b.sealed = false
	b.buckets = make([][]EnvelopeBucket, channels)
	b.partial = make([]partialAccumulator, channels)
	return nil
}

// PushBlock folds one audio block into the per-channel envelopes.
func (b *WaveformEnvelopeBuilder) PushBlock(block AudioBlock) (PushResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.sealed {
		return PushResult{}, fmt.Errorf("%w: reset the builder before pushing", ErrStreamSealed)
	}
	if err := validateAudioBlock(block, b.channels, b.cfg.MaxSamplesPerBlock); err != nil {
		return PushResult{}, err
	}

	for channel := 0; channel < b.channels; channel++ {
		completedInPush := (b.partial[channel].samples + block.Frames) / b.cfg.SamplesPerBucket
		projectedCount := len(b.buckets[channel]) + completedInPush
		if projectedCount > b.cfg.MaxBuckets {
			return PushResult{}, fmt.Errorf("%w: channel=%d existing=%d projected=%d limit=%d",
				ErrBucketLimit, channel, len(b.buckets[channel]), projectedCount, b.cfg.MaxBuckets)
		}
	}

	var produced []EnvelopeBucket
	for channel := 0; channel < b.channels; channel++ {
		accumulator := &b.partial[channel]
		samples := block.Samples[channel]

		for frame := 0; frame < block.Frames; frame++ {
			value := samples[frame]
			if accumulator.samples == 0 {
				accumulator.min = value
				accumulator.max = value
			} else {
				if value < accumulator.min {
					accumulator.min = value
				}
				if value > accumulator.max {
					accumulator.max = value
				}
			}

			accumulator.sumSquares += value * value
			accumulator.samples++

			if accumulator.samples != b.cfg.SamplesPerBucket {
				continue
			}

			bucket := EnvelopeBucket{
				Index:   len(b.buckets[channel]),
				Channel: channel,
				Min:     accumulator.min,
				Max:     accumulator.max,
				RMS:     math.Sqrt(accumulator.sumSquares / float64(accumulator.samples)),
				Samples: accumulator.samples,
			}
			b.buckets[channel] = append(b.buckets[channel], bucket)
			produced = append(produced, bucket)
			*accumulator = partialAccumulator{}
		}
	}

	sortBuckets(produced)
	return PushResult{
		Buckets:        produced,
		Completed:      len(produced),
		PartialSamples: b.partialSamplesLocked(),
	}, nil
}

// Complete flushes the remaining partial buckets and seals the stream.
func (b *WaveformEnvelopeBuilder) Complete() (PushResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.sealed {
		return PushResult{Buckets: []EnvelopeBucket{}, Completed: 0, PartialSamples: 0}, nil
	}

	var produced []EnvelopeBucket
	for channel := 0; channel < b.channels; channel++ {
		accumulator := &b.partial[channel]
		if accumulator.samples == 0 {
			continue
		}

		bucket := EnvelopeBucket{
			Index:   len(b.buckets[channel]),
			Channel: channel,
			Min:     accumulator.min,
			Max:     accumulator.max,
			RMS:     math.Sqrt(accumulator.sumSquares / float64(accumulator.samples)),
			Samples: accumulator.samples,
		}
		b.buckets[channel] = append(b.buckets[channel], bucket)
		produced = append(produced, bucket)
		*accumulator = partialAccumulator{}
	}

	b.sealed = true
	sortBuckets(produced)
	return PushResult{
		Buckets:        produced,
		Completed:      len(produced),
		PartialSamples: 0,
	}, nil
}

// Buckets returns a copy of one channel's finished buckets.
func (b *WaveformEnvelopeBuilder) Buckets(channel int) ([]EnvelopeBucket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if channel < 0 || channel >= b.channels {
		return nil, fmt.Errorf("%w: channel=%d currentChannels=%d",
			ErrChannelNotFound, channel, b.channels)
	}

	buckets := make([]EnvelopeBucket, len(b.buckets[channel]))
	copy(buckets, b.buckets[channel])
	return buckets, nil
}

// BucketCount returns the total number of finished buckets across all channels.
func (b *WaveformEnvelopeBuilder) BucketCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	total := 0
	for _, channelBuckets := range b.buckets {
		total += len(channelBuckets)
	}
	return total
}

// PartialSamples returns the total number of samples buffered in all partial buckets.
func (b *WaveformEnvelopeBuilder) PartialSamples() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.partialSamplesLocked()
}

// ChannelCount returns the current channel count.
func (b *WaveformEnvelopeBuilder) ChannelCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.channels
}

// Snapshot exports buckets, partial statistics and the sealed flag.
func (b *WaveformEnvelopeBuilder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	payload := make([]byte, 0, 128)
	payload = append(payload, snapshotMagic...)
	payload = append(payload, snapshotVersion)
	payload = appendUint32(payload, uint32(b.channels))
	payload = appendBool(payload, b.sealed)

	for channel := 0; channel < b.channels; channel++ {
		payload = appendUint32(payload, uint32(len(b.buckets[channel])))
		for _, bucket := range b.buckets[channel] {
			payload = appendUint32(payload, uint32(bucket.Index))
			payload = appendUint32(payload, uint32(bucket.Channel))
			payload = appendFloat64(payload, bucket.Min)
			payload = appendFloat64(payload, bucket.Max)
			payload = appendFloat64(payload, bucket.RMS)
			payload = appendUint64(payload, uint64(bucket.Samples))
		}

		partial := b.partial[channel]
		payload = appendUint64(payload, uint64(partial.samples))
		payload = appendFloat64(payload, partial.min)
		payload = appendFloat64(payload, partial.max)
		payload = appendFloat64(payload, partial.sumSquares)
	}

	return appendUint32(payload, crc32.ChecksumIEEE(payload)), nil
}

// Restore replaces the whole builder state from a snapshot.
func (b *WaveformEnvelopeBuilder) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(data) < 4 {
		return fmt.Errorf("%w: snapshot is too short", ErrBadSnapshot)
	}

	checksumOffset := len(data) - 4
	expectedChecksum := binary.BigEndian.Uint32(data[checksumOffset:])
	if crc32.ChecksumIEEE(data[:checksumOffset]) != expectedChecksum {
		return fmt.Errorf("%w: checksum mismatch", ErrBadSnapshot)
	}

	decoder := snapshotDecoder{data: data[:checksumOffset]}
	magic, err := decoder.readBytes(len(snapshotMagic))
	if err != nil {
		return err
	}
	if string(magic) != snapshotMagic {
		return fmt.Errorf("%w: unknown magic", ErrBadSnapshot)
	}

	version, err := decoder.readByte()
	if err != nil {
		return err
	}
	if version != snapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrBadSnapshot, version)
	}

	channelCount, err := decoder.readUint32()
	if err != nil {
		return err
	}
	if channelCount == 0 || int(channelCount) > b.cfg.MaxChannels {
		return fmt.Errorf("%w: invalid channel count %d", ErrBadSnapshot, channelCount)
	}

	sealedValue, err := decoder.readByte()
	if err != nil {
		return err
	}
	if sealedValue > 1 {
		return fmt.Errorf("%w: invalid sealed flag", ErrBadSnapshot)
	}

	restoredBuckets := make([][]EnvelopeBucket, channelCount)
	restoredPartial := make([]partialAccumulator, channelCount)

	for channel := uint32(0); channel < channelCount; channel++ {
		bucketCount, err := decoder.readUint32()
		if err != nil {
			return err
		}

		restoredBuckets[channel] = make([]EnvelopeBucket, 0)
		for bucketOrdinal := uint32(0); bucketOrdinal < bucketCount; bucketOrdinal++ {
			index, err := decoder.readUint32()
			if err != nil {
				return err
			}
			if int(index) != len(restoredBuckets[channel]) {
				return fmt.Errorf("%w: non-sequential bucket index", ErrBadSnapshot)
			}

			encodedChannel, err := decoder.readUint32()
			if err != nil {
				return err
			}
			if int(encodedChannel) != int(channel) {
				return fmt.Errorf("%w: bucket channel mismatch", ErrBadSnapshot)
			}

			min, err := decoder.readFloat64()
			if err != nil {
				return err
			}
			max, err := decoder.readFloat64()
			if err != nil {
				return err
			}
			rms, err := decoder.readFloat64()
			if err != nil {
				return err
			}
			sampleCount, err := decoder.readUint64()
			if err != nil {
				return err
			}
			if sampleCount == 0 || sampleCount > uint64(b.cfg.SamplesPerBucket) ||
				sampleCount > uint64(math.MaxInt64) {
				return fmt.Errorf("%w: invalid bucket sample count", ErrBadSnapshot)
			}
			if math.IsNaN(min) || math.IsInf(min, 0) || math.IsNaN(max) || math.IsInf(max, 0) {
				return fmt.Errorf("%w: bucket extrema must be finite", ErrBadSnapshot)
			}

			restoredBuckets[channel] = append(restoredBuckets[channel], EnvelopeBucket{
				Index:   int(index),
				Channel: int(channel),
				Min:     min,
				Max:     max,
				RMS:     rms,
				Samples: int(sampleCount),
			})
		}

		partialCount, err := decoder.readUint64()
		if err != nil {
			return err
		}
		partialMin, err := decoder.readFloat64()
		if err != nil {
			return err
		}
		partialMax, err := decoder.readFloat64()
		if err != nil {
			return err
		}
		partialSumSquares, err := decoder.readFloat64()
		if err != nil {
			return err
		}

		if partialCount >= uint64(b.cfg.SamplesPerBucket) || partialCount > uint64(math.MaxInt64) {
			return fmt.Errorf("%w: invalid partial sample count", ErrBadSnapshot)
		}
		if partialCount > 0 {
			if math.IsNaN(partialMin) || math.IsInf(partialMin, 0) ||
				math.IsNaN(partialMax) || math.IsInf(partialMax, 0) {
				return fmt.Errorf("%w: partial extrema must be finite", ErrBadSnapshot)
			}
			restoredPartial[channel] = partialAccumulator{
				samples:    int(partialCount),
				min:        partialMin,
				max:        partialMax,
				sumSquares: partialSumSquares,
			}
		}
	}

	if decoder.offset != len(decoder.data) {
		return fmt.Errorf("%w: trailing snapshot bytes", ErrBadSnapshot)
	}

	b.channels = int(channelCount)
	b.sealed = sealedValue == 1
	b.buckets = restoredBuckets
	b.partial = restoredPartial
	return nil
}

func validateAudioBlock(block AudioBlock, channelCount, maxFrames int) error {
	if block.Frames <= 0 || block.Frames > maxFrames {
		return fmt.Errorf("%w: frames=%d, allowed range 1..%d",
			ErrInvalidBlock, block.Frames, maxFrames)
	}
	if len(block.Samples) != channelCount {
		return fmt.Errorf("%w: sample rows=%d, expected channels=%d",
			ErrInvalidBlock, len(block.Samples), channelCount)
	}

	for channel, samples := range block.Samples {
		if len(samples) != block.Frames {
			return fmt.Errorf("%w: channel=%d row length=%d, frames=%d",
				ErrInvalidBlock, channel, len(samples), block.Frames)
		}
	}

	for channel, samples := range block.Samples {
		for frame, value := range samples {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return fmt.Errorf("%w: channel=%d frame=%d", ErrInvalidSample, channel, frame)
			}
		}
	}
	return nil
}

func sortBuckets(buckets []EnvelopeBucket) {
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].Index != buckets[j].Index {
			return buckets[i].Index < buckets[j].Index
		}
		return buckets[i].Channel < buckets[j].Channel
	})
}

func (b *WaveformEnvelopeBuilder) partialSamplesLocked() int {
	total := 0
	for _, accumulator := range b.partial {
		total += accumulator.samples
	}
	return total
}

func (d *snapshotDecoder) readByte() (byte, error) {
	if d.offset >= len(d.data) {
		return 0, fmt.Errorf("%w: truncated snapshot", ErrBadSnapshot)
	}
	value := d.data[d.offset]
	d.offset++
	return value, nil
}

func (d *snapshotDecoder) readBytes(length int) ([]byte, error) {
	if length < 0 || d.offset+length > len(d.data) {
		return nil, fmt.Errorf("%w: truncated snapshot", ErrBadSnapshot)
	}
	value := d.data[d.offset : d.offset+length]
	d.offset += length
	return value, nil
}

func (d *snapshotDecoder) readUint32() (uint32, error) {
	if d.offset+4 > len(d.data) {
		return 0, fmt.Errorf("%w: truncated snapshot", ErrBadSnapshot)
	}
	value := binary.BigEndian.Uint32(d.data[d.offset:])
	d.offset += 4
	return value, nil
}

func (d *snapshotDecoder) readUint64() (uint64, error) {
	if d.offset+8 > len(d.data) {
		return 0, fmt.Errorf("%w: truncated snapshot", ErrBadSnapshot)
	}
	value := binary.BigEndian.Uint64(d.data[d.offset:])
	d.offset += 8
	return value, nil
}

func (d *snapshotDecoder) readFloat64() (float64, error) {
	bits, err := d.readUint64()
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(bits), nil
}

func appendUint32(dst []byte, value uint32) []byte {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	return append(dst, encoded[:]...)
}

func appendUint64(dst []byte, value uint64) []byte {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	return append(dst, encoded[:]...)
}

func appendFloat64(dst []byte, value float64) []byte {
	return appendUint64(dst, math.Float64bits(value))
}

func appendBool(dst []byte, value bool) []byte {
	if value {
		return append(dst, 1)
	}
	return append(dst, 0)
}
