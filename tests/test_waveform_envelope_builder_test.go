package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-av-01"
)

func envelopeConfig(bucket int) impl.EnvelopeConfig {
	return impl.EnvelopeConfig{
		MaxChannels:        4,
		MaxSamplesPerBlock: 16,
		SamplesPerBucket:   bucket,
		MaxBuckets:         10,
	}
}

func newEnvelope(t *testing.T, channels, bucket int) *impl.WaveformEnvelopeBuilder {
	t.Helper()
	builder, err := impl.NewWaveformEnvelopeBuilder(envelopeConfig(bucket))
	if err != nil {
		t.Fatalf("NewWaveformEnvelopeBuilder failed: %v", err)
	}
	if builder == nil {
		t.Fatal("NewWaveformEnvelopeBuilder returned nil builder")
	}
	if err := builder.Reset(channels); err != nil {
		t.Fatalf("Reset(%d) failed: %v", channels, err)
	}
	return builder
}

func closeEnough(got, want float64) bool {
	return math.Abs(got-want) < 1e-9
}

func rmsOf(values []float64) float64 {
	sum := 0.0
	for _, value := range values {
		sum += value * value
	}
	return math.Sqrt(sum / float64(len(values)))
}

func mustPush(t *testing.T, b *impl.WaveformEnvelopeBuilder, block impl.AudioBlock) impl.PushResult {
	t.Helper()
	result, err := b.PushBlock(block)
	if err != nil {
		t.Fatalf("PushBlock failed: %v", err)
	}
	return result
}

func TestConfigValidation(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	cfg := builder.Config()
	if cfg.MaxChannels != 4 || cfg.MaxSamplesPerBlock != 16 || cfg.SamplesPerBucket != 4 || cfg.MaxBuckets != 10 {
		t.Fatalf("config = %+v, want 4/16/4/10", cfg)
	}
	invalid := []impl.EnvelopeConfig{
		{MaxChannels: 0, MaxSamplesPerBlock: 16, SamplesPerBucket: 4, MaxBuckets: 10},
		{MaxChannels: 4, MaxSamplesPerBlock: 0, SamplesPerBucket: 4, MaxBuckets: 10},
		{MaxChannels: 4, MaxSamplesPerBlock: 16, SamplesPerBucket: 0, MaxBuckets: 10},
		{MaxChannels: 4, MaxSamplesPerBlock: 16, SamplesPerBucket: 4, MaxBuckets: 0},
	}
	for i, cfg := range invalid {
		if _, err := impl.NewWaveformEnvelopeBuilder(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("invalid config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
}

func TestResetValidation(t *testing.T) {
	builder := newEnvelope(t, 2, 4)
	if got := builder.ChannelCount(); got != 2 {
		t.Fatalf("channel count = %d, want 2", got)
	}
	if got := builder.BucketCount(); got != 0 {
		t.Fatalf("bucket count = %d, want 0", got)
	}
	if err := builder.Reset(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Reset(0) error = %v, want ErrInvalidRequest", err)
	}
	if err := builder.Reset(5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Reset(5) error = %v, want ErrInvalidRequest", err)
	}
	if got := builder.ChannelCount(); got != 2 {
		t.Fatalf("channel count after bad reset = %d, want 2", got)
	}
	if err := builder.Reset(1); err != nil {
		t.Fatalf("Reset(1) failed: %v", err)
	}
	if got := builder.ChannelCount(); got != 1 {
		t.Fatalf("channel count after reset = %d, want 1", got)
	}
}

func TestPushExactBucket(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	values := []float64{0.5, -0.5, 0.25, -0.25}
	result := mustPush(t, builder, impl.AudioBlock{Frames: 4, Samples: [][]float64{values}})
	if result.Completed != 1 || len(result.Buckets) != 1 {
		t.Fatalf("push result = %+v, want one bucket", result)
	}
	if result.PartialSamples != 0 {
		t.Fatalf("partial samples = %d, want 0", result.PartialSamples)
	}
	bucket := result.Buckets[0]
	if bucket.Index != 0 || bucket.Channel != 0 || bucket.Samples != 4 {
		t.Fatalf("bucket = %+v, want index 0 channel 0 samples 4", bucket)
	}
	if !closeEnough(bucket.Min, -0.5) || !closeEnough(bucket.Max, 0.5) {
		t.Fatalf("bucket min/max = %v/%v, want -0.5/0.5", bucket.Min, bucket.Max)
	}
	if !closeEnough(bucket.RMS, rmsOf(values)) {
		t.Fatalf("bucket rms = %v, want %v", bucket.RMS, rmsOf(values))
	}
	if got := builder.BucketCount(); got != 1 {
		t.Fatalf("bucket count = %d, want 1", got)
	}
}

func TestPartialCarryAcrossBlocks(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	first := mustPush(t, builder, impl.AudioBlock{Frames: 3, Samples: [][]float64{{0.1, 0.2, 0.3}}})
	if first.Completed != 0 || len(first.Buckets) != 0 {
		t.Fatalf("first push = %+v, want no bucket", first)
	}
	if first.PartialSamples != 3 {
		t.Fatalf("partial after first push = %d, want 3", first.PartialSamples)
	}
	second := mustPush(t, builder, impl.AudioBlock{Frames: 3, Samples: [][]float64{{0.4, 0.5, 0.6}}})
	if second.Completed != 1 || len(second.Buckets) != 1 {
		t.Fatalf("second push = %+v, want one bucket", second)
	}
	if second.PartialSamples != 2 {
		t.Fatalf("partial after second push = %d, want 2", second.PartialSamples)
	}
	bucket := second.Buckets[0]
	if bucket.Samples != 4 || !closeEnough(bucket.Min, 0.1) || !closeEnough(bucket.Max, 0.4) {
		t.Fatalf("carried bucket = %+v, want samples 4 min 0.1 max 0.4", bucket)
	}
	if got := builder.PartialSamples(); got != 2 {
		t.Fatalf("partial samples = %d, want 2", got)
	}
}

func TestMultiBucketOrder(t *testing.T) {
	builder := newEnvelope(t, 2, 2)
	block := impl.AudioBlock{
		Frames:  4,
		Samples: [][]float64{{1, 2, 3, 4}, {10, 20, 30, 40}},
	}
	result := mustPush(t, builder, block)
	if result.Completed != 4 || len(result.Buckets) != 4 {
		t.Fatalf("multi bucket result = %+v, want four buckets", result)
	}
	wantIndex := []int{0, 0, 1, 1}
	wantChannel := []int{0, 1, 0, 1}
	for i, bucket := range result.Buckets {
		if bucket.Index != wantIndex[i] || bucket.Channel != wantChannel[i] {
			t.Fatalf("bucket %d order = index %d channel %d, want %d/%d", i, bucket.Index, bucket.Channel, wantIndex[i], wantChannel[i])
		}
	}
	if !closeEnough(result.Buckets[0].Min, 1) || !closeEnough(result.Buckets[0].Max, 2) {
		t.Fatalf("first bucket = %+v, want 1..2", result.Buckets[0])
	}
	if !closeEnough(result.Buckets[1].Min, 10) || !closeEnough(result.Buckets[1].Max, 20) {
		t.Fatalf("second bucket = %+v, want 10..20", result.Buckets[1])
	}
	if !closeEnough(result.Buckets[2].Min, 3) || !closeEnough(result.Buckets[3].Max, 40) {
		t.Fatalf("later buckets = %+v, want 3..4 and 30..40", result.Buckets[2:])
	}
}

func TestStereoChannelsAndRMS(t *testing.T) {
	builder := newEnvelope(t, 2, 4)
	result := mustPush(t, builder, impl.AudioBlock{
		Frames:  4,
		Samples: [][]float64{{0.5, 0.5, 0.5, 0.5}, {1, -1, 1, -1}},
	})
	if result.Completed != 2 {
		t.Fatalf("completed = %d, want 2", result.Completed)
	}
	left, err := builder.Buckets(0)
	if err != nil || len(left) != 1 {
		t.Fatalf("Buckets(0) = %v, %v; want one bucket", left, err)
	}
	if !closeEnough(left[0].RMS, 0.5) || !closeEnough(left[0].Min, 0.5) || !closeEnough(left[0].Max, 0.5) {
		t.Fatalf("left bucket = %+v, want constant 0.5", left[0])
	}
	right, err := builder.Buckets(1)
	if err != nil || len(right) != 1 {
		t.Fatalf("Buckets(1) = %v, %v; want one bucket", right, err)
	}
	if !closeEnough(right[0].RMS, 1) || !closeEnough(right[0].Min, -1) || !closeEnough(right[0].Max, 1) {
		t.Fatalf("right bucket = %+v, want rms 1 min -1 max 1", right[0])
	}
}

func TestPushBlockValidation(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	cases := []impl.AudioBlock{
		{Frames: 0, Samples: [][]float64{{}}},
		{Frames: -1, Samples: [][]float64{{}}},
		{Frames: 17, Samples: [][]float64{make([]float64, 17)}},
		{Frames: 2, Samples: nil},
		{Frames: 2, Samples: [][]float64{{0.1, 0.2}, {0.3, 0.4}}},
		{Frames: 2, Samples: [][]float64{{0.1}}},
	}
	for i, block := range cases {
		if _, err := builder.PushBlock(block); !errors.Is(err, impl.ErrInvalidBlock) {
			t.Fatalf("invalid block %d error = %v, want ErrInvalidBlock", i, err)
		}
	}
	if got := builder.BucketCount(); got != 0 {
		t.Fatalf("bucket count = %d, want 0", got)
	}
	if got := builder.PartialSamples(); got != 0 {
		t.Fatalf("partial samples = %d, want 0", got)
	}
}

func TestNonFiniteSampleRejectsWholeBlock(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	mustPush(t, builder, impl.AudioBlock{Frames: 3, Samples: [][]float64{{0.1, 0.2, 0.3}}})
	if _, err := builder.PushBlock(impl.AudioBlock{Frames: 2, Samples: [][]float64{{0.4, math.NaN()}}}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("NaN error = %v, want ErrInvalidSample", err)
	}
	if _, err := builder.PushBlock(impl.AudioBlock{Frames: 1, Samples: [][]float64{{math.Inf(1)}}}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("Inf error = %v, want ErrInvalidSample", err)
	}
	if got := builder.PartialSamples(); got != 3 {
		t.Fatalf("partial samples after rejected block = %d, want 3", got)
	}
	if got := builder.BucketCount(); got != 0 {
		t.Fatalf("bucket count = %d, want 0", got)
	}
}

func TestBucketLimitRejectsWholeBlock(t *testing.T) {
	cfg := envelopeConfig(2)
	cfg.MaxBuckets = 2
	builder, err := impl.NewWaveformEnvelopeBuilder(cfg)
	if err != nil {
		t.Fatalf("NewWaveformEnvelopeBuilder failed: %v", err)
	}
	if err := builder.Reset(1); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	mustPush(t, builder, impl.AudioBlock{Frames: 5, Samples: [][]float64{{0.1, 0.2, 0.3, 0.4, 0.5}}})
	if got := builder.BucketCount(); got != 2 {
		t.Fatalf("bucket count = %d, want 2", got)
	}
	if _, err := builder.PushBlock(impl.AudioBlock{Frames: 4, Samples: [][]float64{{0.6, 0.7, 0.8, 0.9}}}); !errors.Is(err, impl.ErrBucketLimit) {
		t.Fatalf("bucket limit error = %v, want ErrBucketLimit", err)
	}
	if got := builder.BucketCount(); got != 2 {
		t.Fatalf("bucket count after rejection = %d, want 2", got)
	}
}

func TestCompleteFlushesPartial(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	mustPush(t, builder, impl.AudioBlock{Frames: 3, Samples: [][]float64{{0.2, 0.4, 0.6}}})
	result, err := builder.Complete()
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if result.Completed != 1 || len(result.Buckets) != 1 {
		t.Fatalf("complete result = %+v, want one bucket", result)
	}
	if result.Buckets[0].Samples != 3 {
		t.Fatalf("flushed samples = %d, want 3", result.Buckets[0].Samples)
	}
	if got := builder.BucketCount(); got != 1 {
		t.Fatalf("bucket count = %d, want 1", got)
	}
	if got := builder.PartialSamples(); got != 0 {
		t.Fatalf("partial samples after complete = %d, want 0", got)
	}
	again, err := builder.Complete()
	if err != nil || again.Completed != 0 {
		t.Fatalf("second complete = %+v, %v; want no bucket", again, err)
	}
}

func TestSealedStreamAndReset(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	mustPush(t, builder, impl.AudioBlock{Frames: 4, Samples: [][]float64{{0.1, 0.2, 0.3, 0.4}}})
	if _, err := builder.Complete(); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if _, err := builder.PushBlock(impl.AudioBlock{Frames: 1, Samples: [][]float64{{0.5}}}); !errors.Is(err, impl.ErrStreamSealed) {
		t.Fatalf("push after complete error = %v, want ErrStreamSealed", err)
	}
	if err := builder.Reset(1); err != nil {
		t.Fatalf("Reset after complete failed: %v", err)
	}
	if got := builder.BucketCount(); got != 0 {
		t.Fatalf("bucket count after reset = %d, want 0", got)
	}
	if _, err := builder.PushBlock(impl.AudioBlock{Frames: 1, Samples: [][]float64{{0.5}}}); err != nil {
		t.Fatalf("push after reset failed: %v", err)
	}
}

func TestConcurrentPushesConserveSamples(t *testing.T) {
	builder := newEnvelope(t, 2, 10)
	const workers = 10
	const framesEach = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := builder.PushBlock(impl.AudioBlock{
				Frames:  framesEach,
				Samples: [][]float64{makeConstant(framesEach, 0.5), makeConstant(framesEach, 0.5)},
			})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent push error = %v, want nil", err)
		}
	}
	if got := builder.BucketCount(); got != 10 {
		t.Fatalf("bucket count = %d, want 10", got)
	}
	if got := builder.PartialSamples(); got != 0 {
		t.Fatalf("partial samples = %d, want 0", got)
	}
	left, err := builder.Buckets(0)
	if err != nil || len(left) != 5 {
		t.Fatalf("Buckets(0) = %v, %v; want five buckets", left, err)
	}
	if !closeEnough(left[0].RMS, 0.5) || !closeEnough(left[0].Min, 0.5) || !closeEnough(left[0].Max, 0.5) {
		t.Fatalf("bucket values = %+v, want constant 0.5", left[0])
	}
}

func makeConstant(frames int, value float64) []float64 {
	out := make([]float64, frames)
	for i := range out {
		out[i] = value
	}
	return out
}

func TestSnapshotRestoreKeepsPartial(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	mustPush(t, builder, impl.AudioBlock{Frames: 5, Samples: [][]float64{{0.1, 0.2, 0.3, 0.4, 0.5}}})
	data, err := builder.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored, err := impl.NewWaveformEnvelopeBuilder(envelopeConfig(4))
	if err != nil {
		t.Fatalf("NewWaveformEnvelopeBuilder failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ChannelCount(); got != 1 {
		t.Fatalf("restored channels = %d, want 1", got)
	}
	if got := restored.BucketCount(); got != 1 {
		t.Fatalf("restored buckets = %d, want 1", got)
	}
	if got := restored.PartialSamples(); got != 1 {
		t.Fatalf("restored partial = %d, want 1", got)
	}
	mustPush(t, restored, impl.AudioBlock{Frames: 3, Samples: [][]float64{{0.6, 0.7, 0.8}}})
	if got := restored.BucketCount(); got != 2 {
		t.Fatalf("buckets after resumed push = %d, want 2", got)
	}
	if got := restored.PartialSamples(); got != 0 {
		t.Fatalf("partial after resumed push = %d, want 0", got)
	}
}

func TestRestoreMalformedAndChannelErrors(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	mustPush(t, builder, impl.AudioBlock{Frames: 3, Samples: [][]float64{{0.1, 0.2, 0.3}}})
	if err := builder.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := builder.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := builder.PartialSamples(); got != 3 {
		t.Fatalf("partial after bad restore = %d, want 3", got)
	}
	if _, err := builder.Buckets(1); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("unknown channel error = %v, want ErrChannelNotFound", err)
	}
	if _, err := builder.Buckets(-1); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("negative channel error = %v, want ErrChannelNotFound", err)
	}
}

func TestCompleteWithoutPartial(t *testing.T) {
	builder := newEnvelope(t, 1, 4)
	mustPush(t, builder, impl.AudioBlock{Frames: 4, Samples: [][]float64{{0.1, 0.2, 0.3, 0.4}}})
	result, err := builder.Complete()
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if result.Completed != 0 || len(result.Buckets) != 0 {
		t.Fatalf("complete without partial = %+v, want empty result", result)
	}
	if got := builder.BucketCount(); got != 1 {
		t.Fatalf("bucket count = %d, want 1", got)
	}
	if _, err := builder.PushBlock(impl.AudioBlock{Frames: 1, Samples: [][]float64{{0.5}}}); !errors.Is(err, impl.ErrStreamSealed) {
		t.Fatalf("push after empty complete error = %v, want ErrStreamSealed", err)
	}
}
