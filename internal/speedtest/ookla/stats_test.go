package ookla

import (
	"math"
	"testing"
)

func closeEnough(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestLatencyReducersAndInterpolatedIQM(t *testing.T) {
	samples := []float64{1.970, 1.981, 1.956, 1.957, 1.952}
	stats := summarizeLatency(samples)
	if !closeEnough(stats.IQM, 1.9606) || !closeEnough(stats.Mean, 1.9632) ||
		!closeEnough(stats.Median, 1.957) || !closeEnough(stats.Low, 1.952) || !closeEnough(stats.High, 1.981) {
		t.Fatalf("unexpected latency stats: %+v", stats)
	}
	wantJitter := (math.Abs(1.981-1.970) + math.Abs(1.956-1.981) + math.Abs(1.957-1.956) + math.Abs(1.952-1.957)) / 4
	if !closeEnough(stats.Jitter, wantJitter) {
		t.Fatalf("jitter = %v, want %v", stats.Jitter, wantJitter)
	}
	for _, test := range []struct {
		values []float64
		want   float64
	}{{nil, 0}, {[]float64{2}, 2}, {[]float64{1, 3}, 2}, {[]float64{1, 2, 100}, 18.166666666666668}, {[]float64{1, 2, 3, 100}, 2.5}} {
		ordered := append([]float64(nil), test.values...)
		for i := 0; i < len(ordered); i++ {
			for j := i + 1; j < len(ordered); j++ {
				if ordered[j] < ordered[i] {
					ordered[i], ordered[j] = ordered[j], ordered[i]
				}
			}
		}
		if got := interpolatedIQM(ordered); !closeEnough(got, test.want) {
			t.Errorf("IQM(%v) = %v, want %v", ordered, got, test.want)
		}
	}
	if value, err := selectLatency(samples, "TrImMeDmEaN"); err != nil || !closeEnough(value, stats.IQM) {
		t.Fatalf("case-insensitive trimmed mean = %v, %v", value, err)
	}
}

func TestThroughputEstimatorAndHistoricalChoice(t *testing.T) {
	var samples []throughputSample
	for i, point := range []struct {
		bytes    int64
		elapsed  int64
		progress float64
	}{{100, 100000, 0.1}, {300, 200000, 0.2}, {700, 300000, 0.3}, {1500, 400000, 0.4}, {6300, 600000, 0.6}} {
		samples = appendThroughputSample(samples, point.bytes, point.elapsed, point.progress)
		if len(samples) != i+1 {
			t.Fatal("sample was not retained")
		}
	}
	if trimmedMeanRate(samples) == 0 || maxWindowRate(samples) == 0 {
		t.Fatal("historical estimators did not produce candidates")
	}
	overall := estimateThroughput(nil, 1000, 1000000, 1, true)
	if overall != 1000 {
		t.Fatalf("overall = %d", overall)
	}
	early := estimateThroughput(nil, 1000, 1000000, 0.25, true)
	if early != 1000 {
		t.Fatalf("single-rate early blend = %d", early)
	}
	final := estimateThroughput(samples, 10, 500000, 1, true)
	if final != trimmedMeanRate(samples) {
		t.Fatalf("final progress did not select historical choice: %d vs %d", final, trimmedMeanRate(samples))
	}
}

func TestLoadedAggregatorRetainsBatchesAndUsesAllSamples(t *testing.T) {
	var aggregate loadedAggregator
	aggregate.add(loadedSample{ID: 1, SendTimeMs: 0, RTTMs: 1})
	aggregate.add(loadedSample{ID: 2, SendTimeMs: 499, RTTMs: 3})
	aggregate.add(loadedSample{ID: 3, SendTimeMs: 500, RTTMs: 100})
	stats := aggregate.finalStats()
	if len(aggregate.raw) != 3 || len(aggregate.batches) != 2 || stats.Count != 3 {
		t.Fatalf("loaded aggregation lost samples/batches: raw=%d batches=%d stats=%+v", len(aggregate.raw), len(aggregate.batches), stats)
	}
	if stats.Low != 1 || stats.High != 100 {
		t.Fatalf("final reduction did not include all samples: %+v", stats)
	}
}

func TestLoadedAggregatorCeilingsAndCaching(t *testing.T) {
	var aggregate loadedAggregator
	for i := 0; i < maxLoadedSamples+500; i++ {
		accepted := aggregate.add(loadedSample{
			ID:         int64(i + 1),
			SendTimeMs: float64(i),
			RTTMs:      float64(i%10 + 1),
		})
		if i < maxLoadedSamples && !accepted {
			t.Fatalf("sample %d unexpectedly rejected before ceiling", i)
		}
		if i >= maxLoadedSamples && accepted {
			t.Fatalf("sample %d accepted past sample ceiling %d", i, maxLoadedSamples)
		}
	}
	if len(aggregate.raw) != maxLoadedSamples {
		t.Fatalf("raw samples=%d, want %d", len(aggregate.raw), maxLoadedSamples)
	}
	first := aggregate.currentStats()
	second := aggregate.currentStats()
	final := aggregate.finalStats()
	if first.Count != maxLoadedSamples || second != first || final != first {
		t.Fatalf("cached stats mismatch: first=%+v second=%+v final=%+v", first, second, final)
	}
	if aggregate.recomputes != 1 {
		t.Fatalf("recomputes=%d, want 1 (dirty-flag cache miss on unchanged samples)", aggregate.recomputes)
	}

	var batchAggregate loadedAggregator
	for i := 0; i < maxLoadedBatches+50; i++ {
		batchAggregate.add(loadedSample{
			ID:         int64(i + 1),
			SendTimeMs: float64(i * 500),
			RTTMs:      5,
		})
	}
	batchStats := batchAggregate.finalStats()
	if len(batchAggregate.batches) != maxLoadedBatches {
		t.Fatalf("batches=%d, want %d ceiling", len(batchAggregate.batches), maxLoadedBatches)
	}
	if batchStats.Count != maxLoadedBatches+50 || batchAggregate.recomputes != 1 {
		t.Fatalf("batch stats=%+v recomputes=%d", batchStats, batchAggregate.recomputes)
	}
	_ = batchAggregate.currentStats()
	if batchAggregate.recomputes != 1 {
		t.Fatalf("recomputes=%d after finalStats, want 1", batchAggregate.recomputes)
	}
}

func TestStableStopSeedStrictThresholdAndConsecutiveStop(t *testing.T) {
	if _, err := newStableStop(stableStopConfig{FastPeriod: math.MaxInt, SlowPeriod: 1}); err == nil {
		t.Fatal("accepted a stable period whose increment overflows")
	}
	stable, err := newStableStop(stableStopConfig{Enabled: true, FastPeriod: 1, SlowPeriod: 1, StopCount: 2, StopDelta: 420})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{false, false, false, true} {
		if got := stable.add(1_000_000); got != want {
			t.Fatalf("sample %d stop = %v, want %v", i+1, got, want)
		}
	}
	zero, _ := newStableStop(stableStopConfig{Enabled: true, FastPeriod: 1, SlowPeriod: 1, StopCount: 0, StopDelta: 420})
	zero.add(100)
	if !zero.add(100) {
		t.Fatal("stopCount=0 did not stop on first eligible evaluation")
	}
	equality, _ := newStableStop(stableStopConfig{Enabled: true, FastPeriod: 1, SlowPeriod: 1, StopCount: 9, StopDelta: 0})
	equality.fast, equality.slow, equality.sampleCount, equality.stableCount = 100, 100, 2, 4
	equality.add(100)
	if equality.stableCount != 0 {
		t.Fatal("threshold equality must reset the consecutive counter")
	}
	reportOnly, _ := newStableStop(stableStopConfig{ReportEnabled: true, FastPeriod: 1, SlowPeriod: 1, StopCount: 0, StopDelta: 1})
	reportOnly.add(1)
	if !reportOnly.add(1) || reportOnly.config.Enabled {
		t.Fatal("report-only analysis did not calculate separately from enablement")
	}
}
