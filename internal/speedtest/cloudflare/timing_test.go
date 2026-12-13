package cloudflare

import (
	"math"
	"testing"
	"time"
)

func syntheticSample(direction Direction, bytes uint64, ttfb, body time.Duration, serverTime float64) Sample {
	start := time.Date(2026, 12, 9, 1, 2, 3, 0, time.UTC)
	first := start.Add(time.Duration(float64(ttfb) * 0.6))
	final := start.Add(ttfb)
	end := final.Add(body)
	return Sample{
		Direction:     direction,
		Bytes:         bytes,
		ObservedBytes: bytes,
		Parallel:      1,
		MeasTime:      start,
		RequestStart:  timePointer(start),
		ResponseStart: timePointer(first),
		FinalHeaders:  timePointer(final),
		ResponseEnd:   timePointer(end),
		ServerTimeMS:  serverTime,
	}
}

func TestServerTimingParser(t *testing.T) {
	tests := []struct {
		header string
		want   float64
	}{
		{"cfReqDur;dur=45.5", 45.5},
		{"cfReqDur;DUR=45.5", 45.5},
		{"cfReqDur;Dur=12.25", 12.25},
		{"cfRequestDur;dur=2", 2},
		{"CFREQUESTDUR;DUR=3.5", 3.5},
		{"cfReqDuration;dur=3", 3},
		{"CFREQUESTDURATION;dur=4", 4},
		{"cfSpeedEdge;dur=10, cfSpeedWorker;dur=20", 30},
		{"cfSpeedEdge;DUR=10, cfSpeedWorker;Dur=20", 30},
		{"cfSpeedEdge;dur=10, cfReqDur;dur=45.5, cfSpeedWorker;dur=20", 45.5},
		{"cfReqDur;dur=0.01, cfSpeedEdge;dur=0.02", 0.02},
		{"cfReqDur;dur=0.010001", 0.010001},
		{"cfReqDur;dur=0.01", -1},
		{"cfReqDur;dur=bad", -1},
		{"other;dur=20", -1},
		{"cfSpeed;dur=0.01", -1},
		{"x-cfSpeedEdge;dur=20", -1},
		{"cfReqDur;dur=1e2", -1},
	}
	for _, test := range tests {
		if got := parseServerTiming([]string{test.header}); got != test.want {
			t.Errorf("parseServerTiming(%q) = %v, want %v", test.header, got, test.want)
		}
	}
	if got := parseServerTiming([]string{"cfSpeedEdge;dur=1", "cfSpeedWorker;dur=2"}); got != 3 {
		t.Fatalf("multiple header values = %v", got)
	}
}

func TestTimingFormulas(t *testing.T) {
	download := syntheticSample(Download, 1000, 12*time.Millisecond, 20*time.Millisecond, 2)
	if err := finalizeSample(&download, 0, 0); err != nil {
		t.Fatal(err)
	}
	assertNear(t, *download.PingMS, 10)
	assertNear(t, *download.DurationMS, 30)
	assertNear(t, *download.PayloadDownloadTimeMS, 20)
	assertNear(t, *download.PayloadBPS, 8*1000/0.03)
	assertNear(t, *download.BrowserLikeAdjustedBPS, 8*1000*1.005/0.03)

	upload := syntheticSample(Upload, 1000, 12*time.Millisecond, 20*time.Millisecond, 2)
	if err := finalizeSample(&upload, 0, 0); err != nil {
		t.Fatal(err)
	}
	assertNear(t, *upload.DurationMS, 12, "upload must end at final headers without server subtraction")
	assertNear(t, *upload.PayloadDownloadTimeMS, 20)
	assertNear(t, *upload.PingMS, 10)

	latency := syntheticSample(Latency, 0, 12*time.Millisecond, 0, 2)
	if err := finalizeSample(&latency, 0, 0); err != nil {
		t.Fatal(err)
	}
	assertNear(t, *latency.PingMS, 10)
	if latency.DurationMS != nil {
		t.Fatal("zero-byte latency acquired a bandwidth duration")
	}

	loadedUpload := syntheticSample(Upload, 0, 12*time.Millisecond, 0, 2)
	if err := finalizeSample(&loadedUpload, 0, 0); err != nil || loadedUpload.PingMS == nil {
		t.Fatalf("loaded zero GET: %+v, %v", loadedUpload, err)
	}
}

func TestPingFallbackAndMissingTiming(t *testing.T) {
	ping, adjustment := correctedPing(10, 7, 0, 2)
	assertNear(t, ping, 3)
	assertNear(t, adjustment, 7)
	ping, _ = correctedPing(10, 2, 0, 1)
	assertNear(t, ping, 7)

	for _, mutate := range []func(*Sample){
		func(sample *Sample) { sample.RequestStart = nil },
		func(sample *Sample) { sample.FinalHeaders = nil; sample.ResponseStart = nil },
		func(sample *Sample) { sample.ResponseEnd = nil },
		func(sample *Sample) { *sample.FinalHeaders = *sample.RequestStart },
		func(sample *Sample) { *sample.ResponseEnd = *sample.RequestStart },
	} {
		sample := syntheticSample(Download, 1000, 12*time.Millisecond, 20*time.Millisecond, 2)
		mutate(&sample)
		if err := finalizeSample(&sample, 0, 0); err == nil || sample.DiscardReason == "" {
			t.Fatalf("invalid sample accepted: %+v", sample)
		}
	}

	// ResponseStart fallback when FinalHeaders is nil or zero.
	for _, mutate := range []func(*Sample){
		func(sample *Sample) { sample.FinalHeaders = nil },
		func(sample *Sample) { zero := time.Time{}; sample.FinalHeaders = &zero },
	} {
		sample := syntheticSample(Download, 1000, 10*time.Millisecond, 20*time.Millisecond, 2)
		mutate(&sample)
		if err := finalizeSample(&sample, 0, 0); err != nil {
			t.Fatalf("ResponseStart fallback failed: %v", err)
		}
		// syntheticSample puts ResponseStart at 0.6 * 10ms = 6ms; server time is 2ms => ping 4ms.
		assertNear(t, *sample.TTFBMS, 6)
		assertNear(t, *sample.PingMS, 4)
	}
}

func TestParallelAggregation(t *testing.T) {
	first := syntheticSample(Download, 100, 10*time.Millisecond, 20*time.Millisecond, 2)
	second := syntheticSample(Download, 100, 14*time.Millisecond, 30*time.Millisecond, 3)
	secondStart := first.RequestStart.Add(2 * time.Millisecond)
	delta := secondStart.Sub(*second.RequestStart)
	*second.RequestStart = second.RequestStart.Add(delta)
	*second.ResponseStart = second.ResponseStart.Add(delta)
	*second.FinalHeaders = second.FinalHeaders.Add(delta)
	*second.ResponseEnd = second.ResponseEnd.Add(delta)
	aggregate, err := aggregateBatch(Download, 100, []Sample{first, second}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if aggregate.Bytes != 200 || aggregate.ObservedBytes != 200 || aggregate.Parallel != 2 {
		t.Fatalf("aggregate = %+v", aggregate)
	}
	assertNear(t, *aggregate.PingMS, 8)
	// min adjustment is 2ms; last response is start+46ms, hence 44ms.
	assertNear(t, *aggregate.DurationMS, 44)
	assertNear(t, aggregate.ServerTimeMS, 2)
	assertNear(t, *aggregate.PayloadBPS, 8*200/0.044)
	if aggregate.Protocol != "" || len(aggregate.MemberProtocols) != 0 {
		t.Fatalf("empty member protocols produced protocol=%q members=%v", aggregate.Protocol, aggregate.MemberProtocols)
	}
}

func TestAggregateBatchTimingErrorPreservesAccountingAndProtocols(t *testing.T) {
	earlier := time.Date(2026, 12, 9, 1, 2, 3, 0, time.UTC)
	later := earlier.Add(5 * time.Millisecond)

	t.Run("missing timing preserves all members", func(t *testing.T) {
		first := syntheticSample(Download, 120, 10*time.Millisecond, 20*time.Millisecond, 2)
		first.RequestStart = nil
		first.MeasTime = time.Time{}
		first.TargetIndex = 0
		first.Protocol = "HTTP/2.0"

		second := syntheticSample(Download, 80, 12*time.Millisecond, 20*time.Millisecond, 2)
		second.MeasTime = later
		second.TargetIndex = 1
		second.Protocol = "HTTP/2.0"

		third := syntheticSample(Download, 50, 14*time.Millisecond, 20*time.Millisecond, 2)
		third.MeasTime = earlier
		third.TargetIndex = 2
		third.Protocol = ""

		aggregate, err := aggregateBatch(Download, 100, []Sample{first, second, third}, 0, 0)
		if err == nil || aggregate.DiscardReason != "missing_timing" {
			t.Fatalf("aggregate = %+v, err = %v", aggregate, err)
		}
		if aggregate.ObservedBytes != 250 {
			t.Fatalf("ObservedBytes = %d, want 250", aggregate.ObservedBytes)
		}
		if len(aggregate.TargetIndices) != 3 || aggregate.TargetIndices[0] != 0 || aggregate.TargetIndices[1] != 1 || aggregate.TargetIndices[2] != 2 {
			t.Fatalf("TargetIndices = %v, want [0 1 2]", aggregate.TargetIndices)
		}
		if !aggregate.MeasTime.Equal(earlier) {
			t.Fatalf("MeasTime = %v, want earliest non-zero %v", aggregate.MeasTime, earlier)
		}
		if aggregate.Protocol != "HTTP/2.0" || len(aggregate.MemberProtocols) != 1 || aggregate.MemberProtocols[0] != "HTTP/2.0" {
			t.Fatalf("protocols = %q / %v, want HTTP/2.0", aggregate.Protocol, aggregate.MemberProtocols)
		}
	})

	t.Run("invalid member timing preserves all members", func(t *testing.T) {
		first := syntheticSample(Download, 120, 10*time.Millisecond, 20*time.Millisecond, 2)
		first.MeasTime = later
		first.TargetIndex = 0
		first.Protocol = "HTTP/1.1"

		second := syntheticSample(Download, 80, 12*time.Millisecond, 20*time.Millisecond, 2)
		*second.FinalHeaders = *second.RequestStart
		second.MeasTime = earlier
		second.TargetIndex = 1
		second.Protocol = "HTTP/2.0"

		third := syntheticSample(Download, 50, 14*time.Millisecond, 20*time.Millisecond, 2)
		third.MeasTime = time.Time{}
		third.TargetIndex = 2

		aggregate, err := aggregateBatch(Download, 100, []Sample{first, second, third}, 0, 0)
		if err == nil || aggregate.DiscardReason != "invalid_member_timing" {
			t.Fatalf("aggregate = %+v, err = %v", aggregate, err)
		}
		if aggregate.ObservedBytes != 250 {
			t.Fatalf("ObservedBytes = %d, want 250", aggregate.ObservedBytes)
		}
		if len(aggregate.TargetIndices) != 3 || aggregate.TargetIndices[0] != 0 || aggregate.TargetIndices[1] != 1 || aggregate.TargetIndices[2] != 2 {
			t.Fatalf("TargetIndices = %v, want [0 1 2]", aggregate.TargetIndices)
		}
		if !aggregate.MeasTime.Equal(earlier) {
			t.Fatalf("MeasTime = %v, want earliest non-zero %v", aggregate.MeasTime, earlier)
		}
		if aggregate.Protocol != "mixed" || len(aggregate.MemberProtocols) != 2 || aggregate.MemberProtocols[0] != "HTTP/1.1" || aggregate.MemberProtocols[1] != "HTTP/2.0" {
			t.Fatalf("protocols = %q / %v, want mixed [HTTP/1.1 HTTP/2.0]", aggregate.Protocol, aggregate.MemberProtocols)
		}
	})

	t.Run("batch ResponseStart fallback", func(t *testing.T) {
		first := syntheticSample(Download, 100, 10*time.Millisecond, 20*time.Millisecond, 2)
		first.FinalHeaders = nil
		first.Protocol = "HTTP/2.0"
		second := syntheticSample(Download, 100, 10*time.Millisecond, 25*time.Millisecond, 2)
		second.FinalHeaders = nil
		second.Protocol = "HTTP/2.0"

		aggregate, err := aggregateBatch(Download, 100, []Sample{first, second}, 0, 0)
		if err != nil {
			t.Fatalf("batch ResponseStart fallback failed: %v", err)
		}
		assertNear(t, *aggregate.TTFBMS, 6)
		assertNear(t, *aggregate.PingMS, 4)
		if aggregate.Protocol != "HTTP/2.0" {
			t.Fatalf("Protocol = %q, want HTTP/2.0", aggregate.Protocol)
		}
	})
}

func assertNear(t *testing.T, got, want float64, message ...string) {
	t.Helper()
	if math.Abs(got-want) > 1e-7*math.Max(1, math.Abs(want)) {
		if len(message) > 0 {
			t.Fatalf("%s: got %v, want %v", message[0], got, want)
		}
		t.Fatalf("got %v, want %v", got, want)
	}
}
