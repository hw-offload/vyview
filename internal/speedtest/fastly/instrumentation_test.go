package fastly

import (
	"context"
	"io"
	"math"
	"sync"
	"testing"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestRunTerminalInstrumentationUsesComputedSummaries(t *testing.T) {
	for _, limited := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "partial byte budget"}[limited], func(t *testing.T) {
			service := newMockService(t)
			cfg := smallServiceConfig(service)
			cfg.Download[0].Iterations = 3
			cfg.Upload[0].Iterations = 3
			cfg.LatencySamples = 3
			cfg.MaxTotalBytes = 600_000
			if limited {
				cfg.MaxTotalBytes = 400_000
				cfg.LatencySamples = 1
			}
			recorder := &recordingFastlyInstrumenter{}
			writer, err := shared.New("human", io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			run := newRunner(cfg, testProtocolClient(service), newEventOutput(writer), "test", "native", time.Now())
			run.instrumentation = newRunInstrumentation(cfg, recorder)
			state := run.run(context.Background())
			if limited && state.result.Stop.Reason != "byte_budget" {
				t.Fatalf("stop = %#v", state.result.Stop)
			}
			if !limited && state.runErr != nil {
				t.Fatal(state.runErr)
			}
			snapshots, _, _, _ := recorder.state()
			last := snapshots[len(snapshots)-1]
			assertRate := func(name string, got *float64, summary *DirectionSummary) {
				t.Helper()
				if summary == nil || summary.P90 == nil || got == nil || *got != *summary.P90*1_000_000 {
					t.Fatalf("%s terminal rate %v does not match summary %#v", name, got, summary)
				}
			}
			assertRate("download", last.DownloadBPS, state.result.Download)
			assertRate("upload", last.UploadBPS, state.result.Upload)
			latency := state.result.Latency
			if latency == nil || last.LatencyMS == nil || *last.LatencyMS != latency.Median ||
				last.JitterMS == nil || *last.JitterMS != latency.Jitter {
				t.Fatalf("terminal latency/jitter %v/%v does not match idle summary %#v", last.LatencyMS, last.JitterMS, latency)
			}
		})
	}
}

type recordingFastlyInstrumenter struct {
	mu                 sync.Mutex
	snapshots          []shared.Instrumentation
	closeCount         int
	human              bool
	snapshotAfterClose bool
}

func (r *recordingFastlyInstrumenter) Snapshot(snapshot shared.Instrumentation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closeCount > 0 {
		r.snapshotAfterClose = true
	}
	r.snapshots = append(r.snapshots, snapshot)
}

func (r *recordingFastlyInstrumenter) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeCount++
	return nil
}

func (r *recordingFastlyInstrumenter) state() ([]shared.Instrumentation, int, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]shared.Instrumentation(nil), r.snapshots...), r.closeCount, r.human, r.snapshotAfterClose
}

func TestRunInstrumentationRejectsNonFiniteMeasurements(t *testing.T) {
	recorder := &recordingFastlyInstrumenter{}
	dashboard := newRunInstrumentation(defaultConfig(), recorder)
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		dashboard.ping(LatencySample{LatencyMS: &value}, true)
		dashboard.transfer(TransferSample{Direction: "download", Mbps: &value})
		dashboard.transfer(TransferSample{Direction: "upload", Mbps: &value})
	}
	dashboard.transfer(TransferSample{Direction: "download", Mbps: floatPointer(math.MaxFloat64)})
	snapshots, _, _, _ := recorder.state()
	for _, snapshot := range snapshots {
		if snapshot.LatencyMS != nil || snapshot.DownloadBPS != nil || snapshot.UploadBPS != nil {
			t.Fatalf("non-finite measurement in snapshot: %+v", snapshot)
		}
	}
}

func TestRunInstrumentationSnapshots(t *testing.T) {
	one := 1
	cfg := defaultConfig()
	cfg.Iterations = &one
	cfg.LatencySamples = 2
	cfg.MaxPayloadSize = 100_000
	derivePlans(&cfg, false, false)
	recorder := &recordingFastlyInstrumenter{}
	dashboard := newRunInstrumentation(cfg, recorder)

	dashboard.setPhase("metadata")
	dashboard.request()
	dashboard.setPhase("latency")
	for index := 0; index < 2; index++ {
		dashboard.ping(LatencySample{LatencyMS: floatPointer(3.5 + float64(index))}, true)
	}
	dashboard.setPhase("download")
	dashboard.transfer(TransferSample{Direction: "download", Status: "succeeded", ActualBytes: 100_000, Mbps: floatPointer(12.5)})
	dashboard.setPhase("upload")
	dashboard.transfer(TransferSample{Direction: "upload", Status: "succeeded", ActualBytes: 50_000, Mbps: floatPointer(5)})
	dashboard.finish(shared.StatusComplete, "")
	snapshots, _, _, _ := recorder.state()

	wantPhases := []string{"metadata", "latency", "download", "upload", "complete"}
	phaseIndex := 0
	for _, snapshot := range snapshots {
		if phaseIndex < len(wantPhases) && snapshot.Phase == wantPhases[phaseIndex] {
			phaseIndex++
		}
		if snapshot.Phase == "download" || snapshot.Phase == "upload" {
			if snapshot.Workers == nil || *snapshot.Workers != 1 {
				t.Fatalf("throughput workers = %v", snapshot.Workers)
			}
		}
	}
	if phaseIndex != len(wantPhases) {
		t.Fatalf("observed %d of %d phases; snapshots = %#v", phaseIndex, len(wantPhases), snapshots)
	}

	last := snapshots[len(snapshots)-1]
	if last.Phase != shared.PhaseComplete || last.Status != shared.StatusComplete || last.StopReason != "" {
		t.Fatalf("final snapshot = %#v", last)
	}
	if last.Progress == nil || *last.Progress != 1 || last.Requests == nil || *last.Requests != 5 {
		t.Fatalf("final progress/requests = %v/%v", last.Progress, last.Requests)
	}
	if last.DownloadBytes == nil || *last.DownloadBytes != 100_000 || last.UploadBytes == nil || *last.UploadBytes != 50_000 {
		t.Fatalf("final bytes = %v/%v", last.DownloadBytes, last.UploadBytes)
	}
	if last.DownloadBPS == nil || *last.DownloadBPS != 12_500_000 || last.UploadBPS == nil || *last.UploadBPS != 5_000_000 {
		t.Fatalf("final rates = %v/%v", last.DownloadBPS, last.UploadBPS)
	}
	if last.LatencyMS == nil || *last.LatencyMS != 4.5 || last.Workers != nil {
		t.Fatalf("final latency/workers = %v/%v", last.LatencyMS, last.Workers)
	}
	if last.JitterMS == nil || *last.JitterMS != 1 {
		t.Fatalf("final jitter = %v, want 1", last.JitterMS)
	}

	dashboard.fail("metadata")
	snapshots, _, _, _ = recorder.state()
	last = snapshots[len(snapshots)-1]
	if last.Phase != shared.PhaseError || last.Status != shared.StatusError || last.StopReason != "metadata" {
		t.Fatalf("error snapshot = %#v", last)
	}
}

func TestRunInstrumentationPreservesLastValidMetricsOnFailure(t *testing.T) {
	recorder := &recordingFastlyInstrumenter{}
	dashboard := newRunInstrumentation(defaultConfig(), recorder)
	dashboard.ping(LatencySample{LatencyMS: floatPointer(5.5)}, true)
	dashboard.transfer(TransferSample{Direction: "download", Status: "succeeded", ActualBytes: 100_000, Mbps: floatPointer(12.5)})
	dashboard.transfer(TransferSample{Direction: "upload", Status: "succeeded", ActualBytes: 50_000, Mbps: floatPointer(4.25)})

	// Trailing failed/aborted/non-finite samples must not erase prior valid metrics.
	nan := math.NaN()
	dashboard.ping(LatencySample{LatencyMS: nil}, false)
	dashboard.ping(LatencySample{LatencyMS: &nan}, false)
	dashboard.transfer(TransferSample{Direction: "download", Status: "failed", ActualBytes: 10, Mbps: nil})
	dashboard.transfer(TransferSample{Direction: "upload", Status: "failed", ActualBytes: 20, Mbps: &nan})
	dashboard.finishResult(&Result{Status: "failed", Stop: Stop{Reason: "byte_budget"}})

	snapshots, _, _, _ := recorder.state()
	last := snapshots[len(snapshots)-1]
	if last.LatencyMS == nil || *last.LatencyMS != 5.5 {
		t.Fatalf("latency erased by failed ping: %#v", last.LatencyMS)
	}
	if last.DownloadBPS == nil || *last.DownloadBPS != 12_500_000 {
		t.Fatalf("download_bps erased by failed transfer: %#v", last.DownloadBPS)
	}
	if last.UploadBPS == nil || *last.UploadBPS != 4_250_000 {
		t.Fatalf("upload_bps erased by failed transfer: %#v", last.UploadBPS)
	}
	if last.DownloadBytes == nil || *last.DownloadBytes != 100_010 || last.UploadBytes == nil || *last.UploadBytes != 50_020 {
		t.Fatalf("actual bytes not accumulated: down=%v up=%v", last.DownloadBytes, last.UploadBytes)
	}
}

func TestRunInstrumentationJitterFollowsLatencySource(t *testing.T) {
	recorder := &recordingFastlyInstrumenter{}
	dashboard := newRunInstrumentation(defaultConfig(), recorder)
	last := func() shared.Instrumentation {
		snapshots, _, _, _ := recorder.state()
		return snapshots[len(snapshots)-1]
	}

	dashboard.setPhase(shared.PhaseLatency)
	if last().JitterMS != nil {
		t.Fatalf("jitter without latency samples = %v, want nil", *last().JitterMS)
	}
	dashboard.ping(LatencySample{LatencyMS: floatPointer(10)}, true)
	if last().JitterMS != nil {
		t.Fatalf("jitter with one sample = %v, want nil", *last().JitterMS)
	}
	dashboard.ping(LatencySample{LatencyMS: floatPointer(12)}, true)
	dashboard.ping(LatencySample{LatencyMS: floatPointer(11)}, true)
	if got := last().JitterMS; got == nil || *got != 1.5 {
		t.Fatalf("idle jitter = %v, want 1.5", got)
	}

	nan := math.NaN()
	dashboard.ping(LatencySample{LatencyMS: nil}, false)
	dashboard.ping(LatencySample{LatencyMS: &nan}, false)
	if got := last().JitterMS; got == nil || *got != 1.5 {
		t.Fatalf("jitter after failed pings = %v, want 1.5", got)
	}

	// Loaded pings replace LatencyMS, so jitter restarts from the loaded samples only.
	dashboard.ping(LatencySample{Kind: "loaded", Direction: "download", LatencyMS: floatPointer(40)}, false)
	if last().JitterMS != nil {
		t.Fatalf("jitter after first loaded ping = %v, want nil", *last().JitterMS)
	}
	dashboard.ping(LatencySample{Kind: "loaded", Direction: "download", LatencyMS: floatPointer(46)}, false)
	dashboard.ping(LatencySample{Kind: "loaded", Direction: "download", LatencyMS: floatPointer(44)}, false)
	dashboard.finish(shared.StatusComplete, "")
	final := last()
	if final.LatencyMS == nil || *final.LatencyMS != 44 || final.JitterMS == nil || *final.JitterMS != 4 {
		t.Fatalf("final latency/jitter = %v/%v, want 44/4", final.LatencyMS, final.JitterMS)
	}
}
