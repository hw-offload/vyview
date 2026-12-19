package waveform

import (
	"sync"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

type instrumentationSink interface {
	Snapshot(shared.Instrumentation)
}

// dashboardInstrumentation owns only dashboard state. Result events and their
// stdout encoding remain independent of this compatibility-free telemetry.
type dashboardInstrumentation struct {
	sink   instrumentationSink
	budget *byteBudget
	engine *transferEngine
	now    func() time.Time

	mu            sync.Mutex
	phase         string
	phaseStarted  time.Time
	phaseDuration time.Duration
	activeStarted time.Time
	activeBytes   int64
	status        string
	stopReason    string
	latencyMS     *float64
	jitterMS      *float64
	downloadBPS   *float64
	uploadBPS     *float64

	// Jitter is computed over the latency samples of the phase that produced
	// latencyMS, so the pair always comes from the same stream.
	latencyPhase  string
	latencyValues []float64
}

func newDashboardInstrumentation(sink instrumentationSink, budget *byteBudget, engine *transferEngine) *dashboardInstrumentation {
	return &dashboardInstrumentation{sink: sink, budget: budget, engine: engine, now: time.Now}
}

func dashboardBytes(value int64) *uint64 {
	if value < 0 {
		value = 0
	}
	converted := uint64(value)
	return &converted
}

func (d *dashboardInstrumentation) progressLocked(now time.Time) *float64 {
	progress := 0.0
	if d.phaseDuration > 0 && !d.phaseStarted.IsZero() {
		progress = float64(now.Sub(d.phaseStarted)) / float64(d.phaseDuration)
		if progress < 0 {
			progress = 0
		} else if progress > 1 {
			progress = 1
		}
	}
	return &progress
}

func (d *dashboardInstrumentation) emitLocked(now time.Time, phase, status, stopReason string) {
	workers := int(d.engine.inFlight.Load())
	if workers < 0 {
		workers = 0
	}
	requests := d.engine.requests.Load()
	d.sink.Snapshot(shared.Instrumentation{
		Phase: phase, Progress: d.progressLocked(now),
		DownloadBPS: d.downloadBPS, UploadBPS: d.uploadBPS, LatencyMS: d.latencyMS, JitterMS: d.jitterMS,
		DownloadBytes: dashboardBytes(d.budget.download.Load()),
		UploadBytes:   dashboardBytes(d.budget.upload.Load()),
		Workers:       &workers, Requests: &requests,
		Status: status, StopReason: stopReason,
	})
}

func (d *dashboardInstrumentation) begin(phase string, duration time.Duration) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.phase = phase
	d.phaseStarted = now
	d.phaseDuration = duration
	d.activeStarted = time.Time{}
	d.activeBytes = 0
	d.status = shared.StatusRunning
	d.stopReason = ""
	d.emitLocked(now, phase, d.status, "")
}

// active retains the phase start while extending its useful progress horizon
// by the loaded measurement window that follows adaptive estimation, and
// establishes the aggregate active transfer throughput window.
func (d *dashboardInstrumentation) active(duration time.Duration) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	elapsed := now.Sub(d.phaseStarted)
	if elapsed < 0 {
		elapsed = 0
	}
	d.phaseDuration = elapsed + duration
	d.activeStarted = now
	d.activeBytes = 0
	d.emitLocked(now, d.phase, d.status, d.stopReason)
}

func instrumentationPhase(dir direction) string {
	if dir == upload {
		return shared.PhaseUpload
	}
	return shared.PhaseDownload
}

func instrumentationStatus(resultStatus string) string {
	if resultStatus == "complete" {
		return shared.StatusComplete
	}
	return shared.StatusPartial
}

func (d *dashboardInstrumentation) finishPhase(phase string, result *PhaseResult) {
	status := instrumentationStatus(result.Status)
	reason := ""
	if status != shared.StatusComplete {
		switch result.StopReason {
		case "cancelled":
			reason = shared.StopReasonCanceled
		case "max_duration", "request_timeout":
			reason = shared.StopReasonTimeout
		default:
			reason = shared.StopReasonMeasurementError
		}
	}
	d.finish(phase, status, reason)
}

func (d *dashboardInstrumentation) finish(phase, status, stopReason string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.status = status
	d.stopReason = stopReason
	d.emitLocked(now, phase, status, stopReason)
}

func (d *dashboardInstrumentation) observeLatency(value float64) {
	if d == nil || !finite(value) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.latencyMS = &value
	if d.phase != d.latencyPhase {
		d.latencyPhase = d.phase
		d.latencyValues = nil
	}
	d.latencyValues = append(d.latencyValues, value)
	d.jitterMS = nil
	if stats := calculateStatistics(d.latencyValues); stats != nil && stats.Count > 1 {
		jitter := stats.Jitter
		d.jitterMS = &jitter
	}
	d.emitLocked(d.now(), d.phase, d.status, d.stopReason)
}

func (d *dashboardInstrumentation) observeTransfer(record TransferRecord) {
	if d == nil {
		return
	}
	actual := record.ActualDownloadBytes
	if record.Direction == upload {
		actual = record.ActualUploadBytes
	}
	if actual <= 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if record.Operation == "active" && !d.activeStarted.IsZero() {
		d.activeBytes += actual
		elapsed := now.Sub(d.activeStarted)
		if elapsed > 0 {
			rate := 8 * float64(d.activeBytes) / elapsed.Seconds()
			if finite(rate) {
				if record.Direction == upload {
					d.uploadBPS = &rate
				} else {
					d.downloadBPS = &rate
				}
			}
		}
	}
	d.emitLocked(now, d.phase, d.status, d.stopReason)
}

func (d *dashboardInstrumentation) failure(stopReason string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.emitLocked(d.now(), shared.PhaseError, shared.StatusError, stopReason)
}

func (d *dashboardInstrumentation) complete(status string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.emitLocked(d.now(), shared.PhaseComplete, status, "")
}
