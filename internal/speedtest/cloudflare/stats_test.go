package cloudflare

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestPercentileInterpolation(t *testing.T) {
	tests := []struct {
		values []float64
		p      float64
		want   float64
	}{
		{[]float64{4}, 0.9, 4},
		{[]float64{10, 20}, 0.5, 15},
		{[]float64{30, 10, 20}, 0.5, 20},
		{[]float64{0, 10, 20, 30}, 0.9, 27},
		{[]float64{1, 2, 100}, 0, 1},
		{[]float64{1, 2, 100}, 1, 100},
	}
	for _, test := range tests {
		got, ok := percentile(test.values, test.p)
		if !ok {
			t.Fatalf("percentile(%v) unavailable", test.values)
		}
		assertNear(t, got, test.want)
	}
	if _, ok := percentile(nil, 0.5); ok {
		t.Fatal("empty percentile must be unavailable, not zero")
	}
}

func TestJitterUsesConsecutiveDeltas(t *testing.T) {
	got, ok := jitter([]float64{10, 14, 8, 20})
	if !ok {
		t.Fatal("jitter unavailable")
	}
	assertNear(t, got, 22.0/3.0) // (4+6+12)/3; this is not MAD about the median.
	if _, ok := jitter([]float64{10}); ok {
		t.Fatal("one sample produced jitter")
	}
}

func transferForStats(bytes uint64, duration, payload, adjusted float64) Sample {
	return Sample{Direction: Download, Bytes: bytes, Parallel: 1, DurationMS: floatPointer(duration), PayloadBPS: floatPointer(payload), BrowserLikeAdjustedBPS: floatPointer(adjusted)}
}

func TestBandwidthCombinedP90AndFilters(t *testing.T) {
	samples := []Sample{
		transferForStats(100, 9.999, 1, 10),
		transferForStats(100, 10, 2, 20),
		transferForStats(1000, 20, 3, 30),
		transferForStats(10000, 30, 4, 40),
		transferForStats(100000, 40, 5, 50),
	}
	summary := directionSummary(samples)
	if summary.SampleCount != 4 {
		t.Fatalf("eligible sample count = %d", summary.SampleCount)
	}
	// Sorted adjusted values 20,30,40,50; p90=47.
	assertNear(t, *summary.BrowserLikeAdjustedP90BPS, 47)
	assertNear(t, *summary.PayloadP90BPS, 4.7)
	invalid := transferForStats(1, 20, 5, math.NaN())
	if summary := directionSummary([]Sample{invalid}); summary.BrowserLikeAdjustedP90BPS != nil || summary.SampleCount != 0 {
		t.Fatalf("non-finite speed accepted: %+v", summary)
	}
}

func TestRampBoundaries(t *testing.T) {
	if roundShouldStop([]Sample{transferForStats(1, 1000, 1, 1)}) {
		t.Fatal("exactly 1000ms must continue")
	}
	if !roundShouldStop([]Sample{transferForStats(1, math.Nextafter(1000, math.Inf(1)), 1, 1)}) {
		t.Fatal("next duration above 1000ms must stop")
	}
	if !roundShouldStop([]Sample{transferForStats(1, 1200, 1, 1), transferForStats(1, 1001, 1, 1)}) {
		t.Fatal("minimum usable round duration must stop")
	}
	if roundShouldStop([]Sample{transferForStats(1, 1200, 1, 1), transferForStats(1, 1000, 1, 1)}) {
		t.Fatal("round minimum at 1000ms must continue")
	}
	discarded := transferForStats(1, 1200, 1, 1)
	discarded.DiscardReason = "request_failed"
	if roundShouldStop([]Sample{discarded}) {
		t.Fatal("all-discarded round stopped")
	}
}

func loadedProbe(direction Direction, bytes uint64, parallel int, ping float64) Sample {
	return Sample{Direction: direction, Loaded: true, BucketBytes: bytes, BucketParallel: parallel, PingMS: floatPointer(ping)}
}

func TestLoadedBucketsAndLatest20(t *testing.T) {
	short := transferForStats(100, 249.999, 1, 1)
	qualified := transferForStats(1000, 250, 1, 1)
	samples := []Sample{short, qualified, loadedProbe(Download, 100, 1, 999)}
	for index := 0; index < 25; index++ {
		samples = append(samples, loadedProbe(Download, 1000, 1, float64(index)))
	}
	pings := loadedLatency(samples, Download)
	if len(pings) != 20 || pings[0] != 5 || pings[19] != 24 {
		t.Fatalf("latest loaded pings = %v", pings)
	}
}

func TestLoadedBucketOrderingAndDirections(t *testing.T) {
	samples := []Sample{
		transferForStats(2000, 300, 1, 1),
		transferForStats(1000, 300, 1, 1),
		loadedProbe(Download, 2000, 1, 30),
		loadedProbe(Download, 1000, 1, 10),
		loadedProbe(Download, 1000, 1, 20),
		loadedProbe(Upload, 1000, 1, 100),
	}
	pings := loadedLatency(samples, Download)
	if len(pings) != 3 || pings[0] != 10 || pings[1] != 20 || pings[2] != 30 {
		t.Fatalf("bucket order = %v", pings)
	}
	if pings := loadedLatency(samples, Upload); len(pings) != 0 {
		t.Fatalf("unqualified upload bucket contributed %v", pings)
	}
}

func TestLoadedLatencyMixedSub10msAndQualifyingSamples(t *testing.T) {
	samples := []Sample{
		transferForStats(100_000, 5, 1, 1),
		transferForStats(100_000, 300, 1, 1),
		loadedProbe(Download, 100_000, 1, 15),
		loadedProbe(Download, 100_000, 1, 20),
	}
	pings := loadedLatency(samples, Download)
	if pings == nil || len(pings) != 0 {
		t.Fatalf("sub-10ms sample failed to disqualify bucket or returned nil slice: %#v", pings)
	}
	encoded, err := json.Marshal(pings)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "[]" {
		t.Fatalf("empty loadedLatency marshaled as %s, want []", encoded)
	}

	_, raw := summarize(samples, true, true, 500)
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawJSON), `"loaded_download_ping_ms":[]`) || !strings.Contains(string(rawJSON), `"loaded_upload_ping_ms":[]`) {
		t.Fatalf("raw summary empty loaded ping slices must serialize as []: %s", rawJSON)
	}
}

func TestLoadedProbeBeforeTransferDoesNotPoisonBucketMinimum(t *testing.T) {
	// Real networks almost always complete the first 20ms zero-byte side probe
	// before a >=250ms transfer finishes. The bucket minimum must start at +Inf,
	// never Go's zero value 0.
	samples := []Sample{
		loadedProbe(Download, 1_000_000, 1, 18),
		loadedProbe(Download, 1_000_000, 1, 22),
		transferForStats(1_000_000, 320, 1, 1),
		loadedProbe(Upload, 1_000_000, 1, 26),
		{Direction: Upload, Bytes: 1_000_000, Parallel: 1, BucketBytes: 1_000_000, BucketParallel: 1, DurationMS: floatPointer(280), PayloadBPS: floatPointer(10_000_000), BrowserLikeAdjustedBPS: floatPointer(10_000_000)},
	}
	dlPings := loadedLatency(samples, Download)
	if len(dlPings) != 2 || dlPings[0] != 18 || dlPings[1] != 22 {
		t.Fatalf("download loaded pings poisoned when probe arrived first: %v", dlPings)
	}
	ulPings := loadedLatency(samples, Upload)
	if len(ulPings) != 1 || ulPings[0] != 26 {
		t.Fatalf("upload loaded pings poisoned when probe arrived first: %v", ulPings)
	}
}

func TestSummaryNullableAndLoadedIncrease(t *testing.T) {
	summary, raw := summarize(nil, true, true, 0)
	if summary.Latency.P50MS != nil || summary.Latency.JitterMS != nil || summary.Download.PayloadP90BPS != nil || raw.IdlePingMS == nil {
		t.Fatalf("missing metrics were not nullable: %+v", summary)
	}
	if summary.LoadedLatencyIncreaseMS != nil {
		t.Fatal("loaded increase invented with missing inputs")
	}
}

func TestAIMThresholdsAndExperiences(t *testing.T) {
	if packetLossPoints(0) != 10 || packetLossPoints(0.01) != 5 || packetLossPoints(0.05) != 0 || packetLossPoints(0.25) != -10 || packetLossPoints(0.5) != -20 {
		t.Fatal("packet loss threshold mismatch")
	}
	if latencyPoints(9.99) != 20 || latencyPoints(10) != 10 || latencyPoints(500) != -20 {
		t.Fatal("latency threshold mismatch")
	}
	if jitterPoints(10) != 5 || jitterPoints(100) != -10 {
		t.Fatal("jitter threshold mismatch")
	}
	if downloadPoints(999_999) != 0 || downloadPoints(1e6) != 5 || downloadPoints(100e6) != 30 {
		t.Fatal("download threshold mismatch")
	}

	summary := Summary{
		Latency:                 LatencySummary{P50MS: floatPointer(5), JitterMS: floatPointer(5)},
		Download:                &DirectionSummary{BrowserLikeAdjustedP90BPS: floatPointer(100e6)},
		LoadedLatencyIncreaseMS: floatPointer(5),
	}
	aim := calculateAIM(summary, nil, false)
	if aim.Experiences["streaming"].Points != 70 || aim.Experiences["streaming"].ClassificationName != "great" {
		t.Fatalf("streaming = %+v", aim.Experiences["streaming"])
	}
	if aim.Experiences["gaming"].Points != 40 || aim.Experiences["rtc"].Points != 50 {
		t.Fatalf("gaming/rtc = %+v", aim.Experiences)
	}
	loss := 0.0
	withLoss := calculateAIM(summary, &loss, true)
	if withLoss.Experiences["streaming"].Points != 80 {
		t.Fatalf("configured successful packet loss = %+v", withLoss.Experiences["streaming"])
	}
	failedLoss := calculateAIM(summary, nil, true)
	if failedLoss.Experiences["streaming"].Points != 70 {
		t.Fatalf("configured failed packet loss must contribute zero points: %+v", failedLoss.Experiences["streaming"])
	}
}

func TestAIMMissingAndClamp(t *testing.T) {
	if aim := calculateAIM(Summary{}, nil, false); len(aim.Experiences) != 0 {
		t.Fatalf("missing metrics produced scores: %+v", aim.Experiences)
	}
	summary := Summary{
		Latency:                 LatencySummary{P50MS: floatPointer(1000), JitterMS: floatPointer(1000)},
		LoadedLatencyIncreaseMS: floatPointer(1000),
	}
	aim := calculateAIM(summary, nil, false)
	for name, score := range aim.Experiences {
		if score.Points != 0 || score.ClassificationName != "bad" {
			t.Fatalf("%s negative sum was not clamped: %+v", name, score)
		}
	}
	if _, exists := aim.Experiences["streaming"]; exists {
		t.Fatal("streaming must be omitted without download")
	}
}
