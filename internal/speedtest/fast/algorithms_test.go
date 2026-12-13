package fast

import (
	"math"
	"testing"
	"time"
)

func testSnapshot(bytes float64, milliseconds float64) speedSnapshot {
	return speedSnapshot{bytes: bytes, activeTimeMS: milliseconds, activeTime: time.Duration(milliseconds * float64(time.Millisecond))}
}

func TestSnapshotGoldenProrationAndOverflow(t *testing.T) {
	builder := newSnapshotBuilder()
	builder.publish(interval{workerID: 0, sequence: 0, start: 0, end: 100 * time.Millisecond, bytes: 100})
	builder.publish(interval{workerID: 0, sequence: 1, start: 100 * time.Millisecond, end: 200 * time.Millisecond, bytes: 100})
	builder.publish(interval{workerID: 1, sequence: 0, start: 50 * time.Millisecond, end: 150 * time.Millisecond, bytes: 100})

	snapshot, ok := builder.snapshot()
	if !ok {
		t.Fatal("expected a complete snapshot")
	}
	if snapshot.index != 0 || snapshot.cut != 150*time.Millisecond {
		t.Fatalf("unexpected snapshot index/cut: %+v", snapshot)
	}
	if math.Abs(snapshot.bytes-250) > 1e-9 || snapshot.activeTime != 150*time.Millisecond {
		t.Fatalf("got %.6f bytes and %v active time, want 250 and 150ms", snapshot.bytes, snapshot.activeTime)
	}
	if math.Abs(snapshot.bitsPerSecond-13333.333333333334) > 1e-6 {
		t.Fatalf("unexpected speed %.9f", snapshot.bitsPerSecond)
	}
	if _, ok := builder.snapshot(); ok {
		t.Fatal("worker B has no new interval; a snapshot must not be emitted")
	}
	builder.publish(interval{workerID: 1, sequence: 1, start: 150 * time.Millisecond, end: 200 * time.Millisecond, bytes: 100})
	second, ok := builder.snapshot()
	if !ok {
		t.Fatal("expected retained overflow to participate in second snapshot")
	}
	if second.index != 1 || math.Abs(second.bytes-150) > 1e-9 || second.activeTime != 50*time.Millisecond {
		t.Fatalf("unexpected second snapshot: %+v", second)
	}
}

func TestSnapshotUnionTouchingAndGaps(t *testing.T) {
	intervals := []interval{
		{start: 0, end: 20 * time.Millisecond},
		{start: 20 * time.Millisecond, end: 40 * time.Millisecond},
		{start: 30 * time.Millisecond, end: 50 * time.Millisecond},
		{start: 60 * time.Millisecond, end: 70 * time.Millisecond},
	}
	if got := unionDuration(intervals); got != 60*time.Millisecond {
		t.Fatalf("union = %v, want 60ms", got)
	}
}

func TestPeakAggregatorLockAndCumulativeDrop(t *testing.T) {
	aggregator := newPeakAggregator()
	values := []float64{100, 200, 300, 400, 200, 100}
	var got float64
	for _, value := range values {
		var ok bool
		got, ok = aggregator.add(testSnapshot(value, 100))
		if !ok {
			t.Fatal("aggregator unexpectedly unavailable")
		}
	}
	// At snapshot five the candidate falls from 250 bytes/ms (the four-item
	// window) to 240, locking the preceding peak. The fifth and sixth snapshots
	// are each included once: (100+200+300+400+200+100) bytes / 600ms.
	want := 1000.0 * 8.0 * 1300.0 / 600.0
	if !aggregator.locked || math.Abs(got-want) > 1e-9 {
		t.Fatalf("aggregate = %.12f, locked=%v; want %.12f and locked", got, aggregator.locked, want)
	}
	if aggregator.consumedIndex != len(values) {
		t.Fatalf("consumedIndex=%d, want %d (no double append)", aggregator.consumedIndex, len(values))
	}
}

func TestPeakAggregatorImprovingWindowReplacesPrefix(t *testing.T) {
	aggregator := newPeakAggregator()
	_, _ = aggregator.add(testSnapshot(100, 100))
	got, ok := aggregator.add(testSnapshot(200, 100))
	if !ok {
		t.Fatal("unavailable")
	}
	want := 1000.0 * 8.0 * 300.0 / 200.0
	if got != want {
		t.Fatalf("aggregate=%f, want %f", got, want)
	}
}

func TestRampStrictThresholds(t *testing.T) {
	tests := []struct {
		speed   float64
		current int
		max     int
		want    int
	}{
		{0, 1, 8, 1},
		{0.5e6, 1, 8, 1},
		{0.5e6 + 1, 1, 8, 3},
		{1e6, 2, 8, 2},
		{1e6 + 1, 2, 8, 3},
		{10e6, 3, 8, 3},
		{10e6 + 1, 3, 8, 5},
		{50e6, 5, 8, 5},
		{50e6 + 1, 5, 8, 8},
		{100e6, 3, 4, 4},
		{1, 5, 8, 5},
	}
	for _, test := range tests {
		if got := desiredConnections(test.speed, test.current, test.max); got != test.want {
			t.Errorf("desiredConnections(%v,%d,%d)=%d, want %d", test.speed, test.current, test.max, got, test.want)
		}
	}
}

func TestStableStopStrictGatesAndCurrentDenominator(t *testing.T) {
	previous := []float64{100, 102, 100, 100, 100, 100, 100}
	if !stableStop(previous, 100, 8*time.Second, 7*time.Second, 5*time.Second) {
		t.Fatal("2% equality with an old maximum should be stable")
	}
	if stableStop(previous, 100, 5*time.Second, 8*time.Second, 5*time.Second) {
		t.Fatal("outer minimum comparison must be strict")
	}
	if stableStop(previous, 100, 8*time.Second, 7*time.Second-time.Nanosecond, 5*time.Second) {
		t.Fatal("stopper minimum must be at least seven seconds")
	}
	rising := []float64{100, 100, 100, 100, 100, 100, 102}
	if stableStop(rising, 100, 8*time.Second, 8*time.Second, 5*time.Second) {
		t.Fatal("a maximum in the latest three prevents stopping")
	}
	tooDifferent := []float64{100, 102.01, 100, 100, 100, 100, 100}
	if stableStop(tooDifferent, 100, 8*time.Second, 8*time.Second, 5*time.Second) {
		t.Fatal("delta above 2% using current as denominator must fail")
	}
	if stableStop(previous[:5], 100, 8*time.Second, 8*time.Second, 5*time.Second) {
		t.Fatal("six previous measurements are required")
	}
}

func TestPercentileAndLatencyReducers(t *testing.T) {
	samples := []float64{40, 10, 30, 20}
	if got, ok := percentile(samples, 0.10); !ok || got != 13 {
		t.Fatalf("p10=%v,%v; want 13,true", got, ok)
	}
	if got, ok := percentile(samples, 0.75); !ok || got != 32.5 {
		t.Fatalf("p75=%v,%v; want 32.5,true", got, ok)
	}
	if _, ok := percentile(nil, 0.75); ok {
		t.Fatal("empty percentile must be unavailable")
	}
	if got, ok := percentile([]float64{12}, 0.75); !ok || got != 12 {
		t.Fatalf("single percentile=%v,%v", got, ok)
	}

	unloaded, total, ok := reduceUnloaded([][]float64{{10, 20, 30, 40}, {5, 7}, {math.NaN()}})
	if !ok || math.Abs(unloaded-5.2) > 1e-9 || total != 6 {
		t.Fatalf("unloaded reducer=(%v,%d,%v), want (5.2,6,true)", unloaded, total, ok)
	}
	loadedWorkers := [][]float64{{10, 20, 30, 40, 50}, {1, 2, 3, 4}, {100, 100, 100, 100, 100}}
	loaded, total, eligible, ok := reduceLoaded(loadedWorkers)
	if !ok || loaded != 40 || total != 14 || eligible != 2 {
		t.Fatalf("loaded reducer=(%v,%d,%d,%v), want (40,14,2,true)", loaded, total, eligible, ok)
	}
	fallback, _, eligible, ok := reduceLoaded([][]float64{{30, 10}, {50}})
	if !ok || eligible != 0 || fallback != 25 {
		t.Fatalf("fallback=(%v,%d,%v), want 25,0,true", fallback, eligible, ok)
	}
}

func TestSizingProfiles(t *testing.T) {
	target := Target{Host: "oca.example"}
	sizer := newRequestSizer(0)
	first := sizer.next(target, 1, 8, true)
	if first.size != 2049 || first.upper != 2048 || first.whole {
		t.Fatalf("first plan=%+v", first)
	}
	sizer.complete(target)
	second := sizer.next(target, 1, 8, true)
	if second.size != maxObjectSize || second.upper != maxObjectSize-1 {
		t.Fatalf("second plan=%+v", second)
	}
	sizer.attempt = 3
	if !sizer.next(target, 1, 8, true).whole || !sizer.next(target, 2, 8, true).whole {
		t.Fatal("attempt three with one or two workers should permit whole resource")
	}
	if sizer.next(target, 3, 8, true).whole {
		t.Fatal("three workers exceed the 75 MiB in-flight guard")
	}
	fixed := newRequestSizer(2048)
	fixed.attempt = 3
	plan := fixed.next(target, 1, 8, true)
	if plan.size != 2048 || plan.upper != 2047 || plan.whole {
		t.Fatalf("fixed plan=%+v", plan)
	}
}
