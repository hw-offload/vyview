package waveform

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

type instrumentationRecorder struct {
	mu     sync.Mutex
	events []shared.Instrumentation
}

func (r *instrumentationRecorder) Snapshot(event shared.Instrumentation) {
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
}

func (r *instrumentationRecorder) snapshot() []shared.Instrumentation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]shared.Instrumentation(nil), r.events...)
}

func TestDashboardSnapshotUsesActualCountersAndBoundedPhaseProgress(t *testing.T) {
	budget := newByteBudget(0)
	if err := budget.Reserve(1 << 30); err != nil {
		t.Fatal(err)
	}
	if err := commitTestBytes(budget, download, 120); err != nil {
		t.Fatal(err)
	}
	if err := commitTestBytes(budget, upload, 30); err != nil {
		t.Fatal(err)
	}
	engine := &transferEngine{budget: budget}
	engine.inFlight.Store(4)
	engine.requests.Store(9)
	recorder := &instrumentationRecorder{}
	dashboard := newDashboardInstrumentation(recorder, budget, engine)
	now := time.Unix(1000, 0)
	dashboard.now = func() time.Time { return now }

	dashboard.begin(shared.PhaseDownload, 10*time.Second)
	now = now.Add(20 * time.Second)
	dashboard.observeLatency(12.5)
	// Non-active estimation transfer must not report single-stream rate.
	dashboard.observeTransfer(TransferRecord{Operation: "estimation", Direction: download, ActualDownloadBytes: 5000, DurationMS: 100})
	events := recorder.snapshot()
	if got := events[len(events)-1]; got.DownloadBPS != nil || got.UploadBPS != nil {
		t.Fatalf("non-active transfer reported single-stream rate: %+v", got)
	}

	// Active multi-stream download: two 1000-byte transfers completing 500ms
	// after active start report aggregate 8*(2000)/0.5 = 32000 bps (not 16000).
	dashboard.active(5 * time.Second)
	now = now.Add(500 * time.Millisecond)
	dashboard.observeTransfer(TransferRecord{Operation: "active", Direction: download, ActualDownloadBytes: 1000, DurationMS: 500})
	dashboard.observeTransfer(TransferRecord{Operation: "active", Direction: download, ActualDownloadBytes: 1000, DurationMS: 500})

	// Active multi-stream upload: two 500-byte transfers completing 500ms after
	// upload active start report aggregate 8*(1000)/0.5 = 16000 bps while
	// retaining the completed download aggregate rate.
	dashboard.begin(shared.PhaseUpload, 10*time.Second)
	dashboard.active(5 * time.Second)
	now = now.Add(500 * time.Millisecond)
	dashboard.observeTransfer(TransferRecord{Operation: "active", Direction: upload, ActualUploadBytes: 500, DurationMS: 500})
	dashboard.observeTransfer(TransferRecord{Operation: "active", Direction: upload, ActualUploadBytes: 500, DurationMS: 500})

	events = recorder.snapshot()
	last := events[len(events)-1]
	if last.Phase != shared.PhaseUpload || last.Status != "running" || last.Progress == nil || *last.Progress <= 0 || *last.Progress > 1 {
		t.Fatalf("phase/status/progress=%+v", last)
	}
	if last.DownloadBytes == nil || *last.DownloadBytes != 120 || last.UploadBytes == nil || *last.UploadBytes != 30 {
		t.Fatalf("actual payload counters=%+v", last)
	}
	if last.Workers == nil || *last.Workers != 4 || last.Requests == nil || *last.Requests != 9 {
		t.Fatalf("worker/request counters=%+v", last)
	}
	if last.LatencyMS == nil || *last.LatencyMS != 12.5 {
		t.Fatalf("latency=%v", last.LatencyMS)
	}
	if last.DownloadBPS == nil || *last.DownloadBPS != 32000 || last.UploadBPS == nil || *last.UploadBPS != 16000 {
		t.Fatalf("aggregate active rates download=%v upload=%v, want 32000 and 16000", last.DownloadBPS, last.UploadBPS)
	}
	for _, event := range events {
		if event.Progress == nil || *event.Progress < 0 || *event.Progress > 1 {
			t.Fatalf("unbounded progress in %+v", event)
		}
	}

	now = now.Add(-time.Hour)
	dashboard.observeLatency(11)
	events = recorder.snapshot()
	if progress := events[len(events)-1].Progress; progress == nil || *progress != 0 {
		t.Fatalf("negative elapsed progress=%v", progress)
	}
	dashboard.failure(shared.StopReasonMeasurementError)
	dashboard.complete(shared.StatusComplete)
	events = recorder.snapshot()
	if got := events[len(events)-2]; got.Phase != shared.PhaseError || got.Status != shared.StatusError || got.StopReason != shared.StopReasonMeasurementError {
		t.Fatalf("error snapshot=%+v", got)
	}
	if got := events[len(events)-1]; got.Phase != "complete" || got.Status != "complete" {
		t.Fatalf("complete snapshot=%+v", got)
	}
}

func TestRunnerInstrumentationCompleteLifecycle(t *testing.T) {
	server := newMeasurementServer(t)
	defer server.Close()
	config := localMeasurementConfig(server.URL)
	config.maxTotalBytes = 0
	runner, err := newRunner(config, newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	runner.prober = newScriptedProber(func(latencySource, int, int) probeResult {
		return probeResult{Valid: true, ValueMS: 10}
	})
	recorder := &instrumentationRecorder{}
	runner.dashboard = newDashboardInstrumentation(recorder, runner.budget, runner.engine)
	result, err := runner.Run(context.Background())
	if err != nil || result.Status != "complete" {
		t.Fatalf("run result=%+v err=%v", result, err)
	}

	if result.Phases.Unloaded.Name != "unloaded" || result.Phases.Downlink.Name != "downlink" || result.Phases.Uplink.Name != "uplink" {
		t.Fatalf("provider result phase names changed: %+v", result.Phases)
	}

	events := recorder.snapshot()
	wantOrder := []string{shared.PhaseSelection, shared.PhaseLatency, shared.PhaseDownload, shared.PhaseUpload, shared.PhaseComplete}
	position := 0
	for _, event := range events {
		if position < len(wantOrder) && event.Phase == wantOrder[position] {
			position++
		}
		if event.Progress == nil || *event.Progress < 0 || *event.Progress > 1 || event.DownloadBytes == nil || event.UploadBytes == nil || event.Workers == nil || event.Requests == nil {
			t.Fatalf("incomplete dashboard snapshot=%+v", event)
		}
	}
	if position != len(wantOrder) {
		t.Fatalf("lifecycle order matched %d/%d phases; events=%+v", position, len(wantOrder), events)
	}
	last := events[len(events)-1]
	if last.Phase != "complete" || last.Status != "complete" || *last.DownloadBytes == 0 || *last.UploadBytes == 0 || *last.Requests == 0 {
		t.Fatalf("terminal snapshot=%+v", last)
	}
	if last.DownloadBPS == nil || last.UploadBPS == nil || last.LatencyMS == nil {
		t.Fatalf("terminal measurements=%+v", last)
	}
	if last.JitterMS == nil || *last.JitterMS != 0 {
		t.Fatalf("terminal jitter=%v, want 0 for constant latency", last.JitterMS)
	}
}

func TestDashboardJitterFollowsLatencyPhase(t *testing.T) {
	budget := newByteBudget(0)
	engine := &transferEngine{budget: budget}
	recorder := &instrumentationRecorder{}
	dashboard := newDashboardInstrumentation(recorder, budget, engine)
	last := func() shared.Instrumentation {
		events := recorder.snapshot()
		return events[len(events)-1]
	}

	dashboard.begin(shared.PhaseLatency, time.Second)
	if last().JitterMS != nil {
		t.Fatalf("jitter without samples=%v, want nil", *last().JitterMS)
	}
	dashboard.observeLatency(10)
	if last().JitterMS != nil {
		t.Fatalf("jitter with one sample=%v, want nil", *last().JitterMS)
	}
	dashboard.observeLatency(12)
	dashboard.observeLatency(14)
	dashboard.observeLatency(math.NaN())
	if got := last().JitterMS; got == nil || math.Abs(*got-4.0/3) > 1e-12 {
		t.Fatalf("unloaded jitter=%v, want mean absolute deviation 4/3", got)
	}

	// A loaded phase starts its own series; the final snapshot pairs jitter with the latest latency.
	dashboard.begin(shared.PhaseDownload, time.Second)
	dashboard.observeLatency(50)
	dashboard.observeLatency(60)
	dashboard.complete(shared.StatusComplete)
	final := last()
	if final.Phase != shared.PhaseComplete || final.LatencyMS == nil || *final.LatencyMS != 60 || final.JitterMS == nil || *final.JitterMS != 5 {
		t.Fatalf("final latency/jitter=%v/%v, want 60/5", final.LatencyMS, final.JitterMS)
	}
}

func TestRecoverableErrorsDoNotEmitTerminalDashboardFailure(t *testing.T) {
	runner, err := newRunner(defaultConfig(), newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	recorder := &instrumentationRecorder{}
	runner.dashboard = newDashboardInstrumentation(recorder, runner.budget, runner.engine)
	runner.errors.Add(ErrorRecord{Operation: "latency", Class: "request_timeout", Severity: "warning"})
	runner.errors.Add(ErrorRecord{Operation: "transfer", Class: "request_failed"})
	if events := recorder.snapshot(); len(events) != 0 {
		t.Fatalf("recoverable records emitted terminal-looking dashboard events: %+v", events)
	}
}

func TestRunnerInstrumentationErrorLifecycle(t *testing.T) {
	config := localMeasurementConfig("http://127.0.0.1")
	config.maxTotalBytes = 0
	runner, err := newRunner(config, newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	runner.prober = newScriptedProber(func(latencySource, int, int) probeResult {
		return probeResult{Valid: true, ValueMS: 10}
	})
	recorder := &instrumentationRecorder{}
	runner.dashboard = newDashboardInstrumentation(recorder, runner.budget, runner.engine)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := runner.Run(ctx)
	if !errors.Is(err, context.Canceled) || result.Status != "partial" {
		t.Fatalf("cancelled result=%+v err=%v", result, err)
	}
	events := recorder.snapshot()
	last := events[len(events)-1]
	if last.Phase != shared.PhaseError || last.Status != shared.StatusError || last.StopReason != shared.StopReasonCanceled {
		t.Fatalf("terminal error snapshot=%+v", last)
	}
}
