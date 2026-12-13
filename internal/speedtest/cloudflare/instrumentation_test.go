package cloudflare

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/mihakralj/vyview/internal/speedtest/output"
)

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
