package cloudflare

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestRateLimitedRunDoesNotPublishWarmupAsBandwidth(t *testing.T) {
	recorder := &recordingInstrumentation{}
	runner := &Runner{
		instrumentation: recorder,
		result: &Result{
			Status: output.StatusPartial,
			Stop:   Stop{Reason: "rate_limited"},
			Samples: []Sample{{
				Direction: Download, Bytes: 1_000_000, ObservedBytes: 1_000_000,
				DurationMS: floatPointer(20), PayloadBPS: floatPointer(400_000_000),
			}},
		},
	}
	runner.snapshotInstrumentation(output.PhaseError)
	final := recorder.snapshots[len(recorder.snapshots)-1]
	if final.Status != output.StatusError || final.DownloadBPS != nil || final.UploadBPS != nil || final.StopReason != "rate_limited" {
		t.Fatalf("rate-limited warmup must not be a bandwidth result: %+v", final)
	}
	if err := terminalResultError(*runner.result); err == nil {
		t.Fatal("rate limiting must return an explicit error")
	}
}

func TestTerminalInstrumentationUsesSummaryNotLastTransfer(t *testing.T) {
	recorder := &recordingInstrumentation{}
	runner := &Runner{
		instrumentation: recorder,
		result:          &Result{Status: output.StatusComplete, Stop: Stop{Reason: "schedule_complete"}},
	}
	for i, bps := range []float64{1e9, 2e9, 3e9, 1e8} {
		runner.result.Samples = append(runner.result.Samples, Sample{
			Direction: Download, Bytes: 25_000_000, ObservedBytes: 25_000_000,
			DurationMS: floatPointer(200), PayloadBPS: floatPointer(bps),
			BrowserLikeAdjustedBPS: floatPointer(bps * 1.005),
		})
		runner.result.Samples = append(runner.result.Samples, Sample{
			Direction: Latency, PingMS: floatPointer(float64(10 + i)),
		})
	}
	runner.result.Samples = append(runner.result.Samples,
		Sample{Direction: Download, Loaded: true, PingMS: floatPointer(500)},
		Sample{Direction: Upload, DurationMS: floatPointer(0.1), PayloadBPS: floatPointer(99e9)},
	)
	runner.snapshotInstrumentation(output.PhaseComplete)
	final := recorder.snapshots[len(recorder.snapshots)-1]
	assertMetric(t, "payload download p90", final.DownloadBPS, 2.7e9)
	assertMetric(t, "idle median latency", final.LatencyMS, 11.5)
	if final.UploadBPS != nil {
		t.Fatal("sub-10ms transfer must not become the terminal upload rate")
	}
}

type recordingInstrumentation struct {
	snapshots []output.Instrumentation
}

func (r *recordingInstrumentation) Snapshot(snapshot output.Instrumentation) {
	r.snapshots = append(r.snapshots, snapshot)
}

func TestInstrumentationSnapshotUsesLiveObservedCounters(t *testing.T) {
	recorder := &recordingInstrumentation{}
	runner := &Runner{
		transport:              &transport{},
		instrumentation:        recorder,
		instrumentationWorkers: 2,
		plannedSamples:         4,
		result: &Result{
			Status: "running",
			Schedule: ScheduleResult{Selected: []Measurement{
				{Type: Latency, Count: 1},
				{Type: Download, Count: 2},
				{Type: Upload, Count: 1},
			}},
			Budgets: BudgetResult{AttemptedReservationBytes: 999_999},
			Samples: make([]Sample, 0),
			Errors:  make([]Error, 0),
			Stop:    Stop{Reason: "schedule_complete"},
		},
	}
	runner.instrumentationRequestCount.Store(5)
	samples := []Sample{
		{Phase: 1, Direction: Latency, Parallel: 1, PingMS: floatPointer(12.5)},
		{Phase: 2, Direction: Download, Bytes: 1_000, ObservedBytes: 40, Parallel: 2, PingMS: floatPointer(10), PayloadBPS: floatPointer(8_000_000)},
		{Phase: 3, Direction: Upload, Bytes: 1_000, ObservedBytes: 30, Parallel: 1, PayloadBPS: floatPointer(4_000_000)},
		{Phase: 2, Direction: Download, ObservedBytes: 999, Parallel: 1, Loaded: true, PingMS: floatPointer(7.5)},
	}
	for _, sample := range samples {
		runner.appendSample(sample)
	}
	if len(recorder.snapshots) != len(samples) {
		t.Fatalf("snapshots = %d, want %d", len(recorder.snapshots), len(samples))
	}
	snapshot := recorder.snapshots[len(recorder.snapshots)-1]
	if snapshot.Phase != "download" || snapshot.Status != "running" || snapshot.StopReason != "" {
		t.Fatalf("phase/status/stop = %q/%q/%q", snapshot.Phase, snapshot.Status, snapshot.StopReason)
	}
	assertMetric(t, "download_bps", snapshot.DownloadBPS, 8_000_000)
	assertMetric(t, "upload_bps", snapshot.UploadBPS, 4_000_000)
	assertMetric(t, "latency_ms", snapshot.LatencyMS, 7.5)
	assertMetric(t, "progress", snapshot.Progress, 0.75)
	if snapshot.DownloadBytes == nil || *snapshot.DownloadBytes != 40 || snapshot.UploadBytes == nil || *snapshot.UploadBytes != 30 {
		t.Fatalf("observed bytes = %v/%v, want 40/30", snapshot.DownloadBytes, snapshot.UploadBytes)
	}
	if snapshot.Workers == nil || *snapshot.Workers != 2 {
		t.Fatalf("workers = %v, want 2", snapshot.Workers)
	}
	if snapshot.Requests == nil || *snapshot.Requests != 5 {
		t.Fatalf("requests = %v, want 5 (including parallel members and loaded probe)", snapshot.Requests)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("999999")) || bytes.Contains(encoded, []byte("metadata")) || bytes.Contains(encoded, []byte("token")) {
		t.Fatalf("snapshot contains reservation or provider-private data: %s", encoded)
	}

	runner.result.Status = "complete"
	runner.result.Stop.Reason = "schedule_complete"
	runner.instrumentationWorkers = 0
	runner.snapshotInstrumentation("complete")
	final := recorder.snapshots[len(recorder.snapshots)-1]
	assertMetric(t, "final progress", final.Progress, 1)
	if final.Workers != nil || final.StopReason != "schedule_complete" {
		t.Fatalf("final workers/stop = %v/%q", final.Workers, final.StopReason)
	}
}

func TestInstrumentationFinalSnapshotCarriesIdleJitter(t *testing.T) {
	recorder := &recordingInstrumentation{}
	runner := &Runner{
		transport:       &transport{},
		instrumentation: recorder,
		result:          &Result{Status: output.StatusRunning, Samples: make([]Sample, 0)},
	}
	runner.appendSample(Sample{Phase: 1, Direction: Latency, PingMS: floatPointer(10)})
	if got := recorder.snapshots[len(recorder.snapshots)-1].JitterMS; got != nil {
		t.Fatalf("jitter with one idle ping = %v, want nil", *got)
	}
	for _, sample := range []Sample{
		{Phase: 1, SampleIndex: 1, Direction: Latency, PingMS: floatPointer(14)},
		{Phase: 1, SampleIndex: 2, Direction: Latency, PingMS: floatPointer(11)},
		{Phase: 1, SampleIndex: 3, Direction: Latency, PingMS: floatPointer(500), DiscardReason: "request_failed"},
		{Phase: 2, Direction: Download, Loaded: true, PingMS: floatPointer(80)},
		{Phase: 2, Direction: Download, PingMS: floatPointer(90), PayloadBPS: floatPointer(8_000_000)},
	} {
		runner.appendSample(sample)
	}
	runner.result.Status = output.StatusComplete
	runner.snapshotInstrumentation(output.PhaseComplete)
	final := recorder.snapshots[len(recorder.snapshots)-1]
	if final.Status != output.StatusComplete {
		t.Fatalf("final status = %q", final.Status)
	}
	assertMetric(t, "jitter_ms", final.JitterMS, 3.5)

	empty := &recordingInstrumentation{}
	runner = &Runner{
		transport:       &transport{},
		instrumentation: empty,
		result:          &Result{Status: output.StatusComplete, Samples: make([]Sample, 0)},
	}
	runner.snapshotInstrumentation(output.PhaseComplete)
	if got := empty.snapshots[len(empty.snapshots)-1].JitterMS; got != nil {
		t.Fatalf("jitter without samples = %v, want nil", *got)
	}
}

func TestInstrumentationProgressDeduplicatesAndSkipsLoadedSamples(t *testing.T) {
	recorder := &recordingInstrumentation{}
	runner := &Runner{
		transport:       &transport{},
		instrumentation: recorder,
		plannedSamples:  4,
		result:          &Result{Status: output.StatusRunning, Samples: make([]Sample, 0)},
	}
	samples := []Sample{
		{Phase: 1, SampleIndex: 0, Direction: Latency},
		{Phase: 1, SampleIndex: 0, Direction: Latency, Attempt: 1},
		{Phase: 2, SampleIndex: 0, Direction: Download, Loaded: true},
		{Phase: 2, SampleIndex: 0, Direction: Download, DiscardReason: "request_failed"},
	}
	wantProgress := []float64{0.25, 0.25, 0.25, 0.5}
	for index, sample := range samples {
		runner.appendSample(sample)
		snapshot := recorder.snapshots[len(recorder.snapshots)-1]
		assertMetric(t, "progress", snapshot.Progress, wantProgress[index])
	}
	if allocations := testing.AllocsPerRun(100, func() {
		_, _ = runner.instrumentationProgress()
	}); allocations != 0 {
		t.Fatalf("instrumentationProgress allocations = %v, want 0", allocations)
	}
}

func assertMetric(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}
