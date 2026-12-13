package fastly

import (
	"math"
	"testing"
	"time"
)

func TestPercentileAndLatencyVectors(t *testing.T) {
	if got := percentile([]float64{10, 20}, 90); got == nil || *got != 19 {
		t.Fatalf("p90 [10,20] = %v, want 19", got)
	}
	if got := percentile([]float64{1, 2, 3, 4}, 50); got == nil || *got != 2.5 {
		t.Fatalf("median = %v, want 2.5", got)
	}
	values := make([]float64, 28)
	if got := percentile(values, 90); got == nil || *got != 0 {
		t.Fatalf("28-value rank interpolation failed: %v", got)
	}
	// Rank is 24.3; values at indices 24 and 25 are 240 and 250.
	for index := range values {
		values[index] = float64(index * 10)
	}
	if got := percentile(values, 90); got == nil || math.Abs(*got-243) > 1e-9 {
		t.Fatalf("28-value p90 = %v, want 243 (rank 24.3)", got)
	}
	if got := percentile(nil, 90); got != nil {
		t.Fatalf("empty percentile = %v, want nil", got)
	}

	summary := latencySummary([]float64{1, 3, 2})
	if summary == nil || summary.Min != 1 || summary.Avg != 2 || summary.Median != 2 || summary.Jitter != 1.5 {
		t.Fatalf("latency summary = %#v", summary)
	}
	one := latencySummary([]float64{7})
	if one == nil || one.Jitter != 0 {
		t.Fatalf("one-sample jitter = %#v, want zero", one)
	}
	if latencySummary(nil) != nil {
		t.Fatal("empty latency summary must be nil")
	}
}

func TestThroughputCorrectionAndFloor(t *testing.T) {
	got := throughputMbps(1_000_000, 1100*time.Millisecond, 100)
	if math.Abs(got-8) > 1e-9 {
		t.Fatalf("throughput = %v, want 8 Mbps", got)
	}
	floor := throughputMbps(8, time.Millisecond, 1)
	if math.IsInf(floor, 0) || math.IsNaN(floor) || floor <= 0 {
		t.Fatalf("1 ns floor produced invalid rate %v", floor)
	}
	if got := correctedLatency(time.Millisecond, 2); got != 0 {
		t.Fatalf("negative corrected ping = %v, want 0", got)
	}
	for _, huge := range []float64{10, 1e20, 1e30, math.MaxFloat64, math.Inf(1)} {
		if d := correctedDuration(10*time.Millisecond, huge); d != time.Nanosecond {
			t.Fatalf("correctedDuration(10ms, %g) = %v, want 1ns", huge, d)
		}
		rate := throughputMbps(1_000_000, 10*time.Millisecond, huge)
		if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 {
			t.Fatalf("throughputMbps with appMS=%g produced invalid rate %v", huge, rate)
		}
	}
	if d := correctedDuration(10*time.Millisecond, math.NaN()); d != 10*time.Millisecond {
		t.Fatalf("correctedDuration(10ms, NaN) = %v, want 10ms", d)
	}
}

func TestServerTimingSelectsOnlyApp(t *testing.T) {
	tests := []struct {
		header string
		want   float64
	}{
		{"app;dur=12.5", 12.5},
		{"app; dur = 12.5", 12.5},
		{"app;\tdur\t=\t\"3.25\"", 3.25},
		{"app;DUR=4.5", 4.5},
		{"app;Dur=6", 6},
		{`app;desc="edge", app;dur=7.5`, 7.5},
		{`app, app;dur=2.5`, 2.5},
		{`app;desc="edge";dur=3.25`, 3.25},
		{`other;desc="quoted,app;dur=999,other";dur=1, app;dur=4`, 4},
		{`app;desc="quoted;dur=999;still quoted";dur=5`, 5},
		{`other;desc="escaped quote \" then ,app;dur=999,other";dur=1, app;dur=6`, 6},
		{`other;desc="escaped backslash \\", app;dur=7`, 7},
		{`other;desc="unterminated,app;dur=999`, 0},
		{`app;dur="8.5"`, 8.5},
		{"app;dur=1.5e2", 150},
		{"app;dur=1e30", 1e30},
		{"other;dur=100, app;dur=4", 4},
		{"application;dur=100", 0},
		{"app;dur=-1", 0},
		{"app;dur=+5", 0},
		{"app;dur=1_000", 0},
		{"app;dur=1_2.3", 0},
		{`app;dur="1_000"`, 0},
		{"app;dur=0x1p4", 0},
		{"app;dur=0X1.8p+2", 0},
		{`app;dur="0x1p4"`, 0},
		{"app;dur=1e400", 0},
		{"app;dur=NaN", 0},
		{"app;dur=Inf", 0},
		{"app;duration=8", 0},
		{"app;dur=bad", 0},
		{"", 0},
	}
	for _, test := range tests {
		if got := serverTimingAppMS(test.header); got != test.want {
			t.Errorf("serverTimingAppMS(%q) = %v, want %v", test.header, got, test.want)
		}
	}
}
