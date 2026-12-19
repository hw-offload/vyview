package fast

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type instrumentationSnapshotter interface {
	Snapshot(output.Instrumentation)
}

type instrumentationState struct {
	phase       string
	status      string
	progress    *float64
	downloadBPS *float64
	uploadBPS   *float64
	latencyMS   *float64
	workers     int
	stopReason  string
}

// dashboard contains only scalar measurements. Discovery URLs, tokens, targets,
// and client metadata are deliberately neither retained nor snapshotted.
type dashboard struct {
	sink instrumentationSnapshotter

	downloadBytes atomic.Uint64
	uploadBytes   atomic.Uint64
	requests      atomic.Uint64
	latencyBits   atomic.Uint64
	hasLatency    atomic.Bool

	mu             sync.Mutex
	downloadBPS    float64
	uploadBPS      float64
	hasDownloadBPS bool
	hasUploadBPS   bool
}

func newDashboard(sink instrumentationSnapshotter) *dashboard {
	return &dashboard{sink: sink}
}

func (d *dashboard) observeTransfer(direction budgetDirection, count int64) {
	if d == nil || count <= 0 {
		return
	}
	if direction == budgetDownload {
		d.downloadBytes.Add(uint64(count))
	} else {
		d.uploadBytes.Add(uint64(count))
	}
}

func (d *dashboard) startRequest() {
	if d != nil {
		d.requests.Add(1)
	}
}

func (d *dashboard) observeLatency(milliseconds float64) {
	if d == nil || math.IsNaN(milliseconds) || math.IsInf(milliseconds, 0) || milliseconds < 0 {
		return
	}
	d.latencyBits.Store(math.Float64bits(milliseconds))
	d.hasLatency.Store(true)
}

func (d *dashboard) snapshot(state instrumentationState) {
	if d == nil || d.sink == nil {
		return
	}

	d.mu.Lock()
	if validRate(state.downloadBPS) {
		d.downloadBPS = *state.downloadBPS
		d.hasDownloadBPS = true
	}
	if validRate(state.uploadBPS) {
		d.uploadBPS = *state.uploadBPS
		d.hasUploadBPS = true
	}
	event := output.Instrumentation{
		Phase:         state.phase,
		Status:        instrumentationStatus(state.status),
		Progress:      state.progress,
		DownloadBytes: uint64Pointer(d.downloadBytes.Load()),
		UploadBytes:   uint64Pointer(d.uploadBytes.Load()),
		Workers:       intPointer(state.workers),
		Requests:      uint64Pointer(d.requests.Load()),
		StopReason:    instrumentationStopReason(state.stopReason),
	}
	if d.hasDownloadBPS {
		value := d.downloadBPS
		event.DownloadBPS = &value
	}
	if d.hasUploadBPS {
		value := d.uploadBPS
		event.UploadBPS = &value
	}
	d.mu.Unlock()

	if validLatency(state.latencyMS) {
		d.observeLatency(*state.latencyMS)
	}
	if d.hasLatency.Load() {
		value := math.Float64frombits(d.latencyBits.Load())
		event.LatencyMS = &value
	}
	d.sink.Snapshot(event)
}

func validRate(value *float64) bool {
	return value != nil && *value >= 0 && !math.IsNaN(*value) && !math.IsInf(*value, 0)
}

func validLatency(value *float64) bool {
	return validRate(value)
}

func instrumentationStatus(status string) string {
	switch status {
	case "", output.StatusRunning:
		return output.StatusRunning
	case output.StatusComplete, "completed":
		return output.StatusComplete
	case output.StatusPartial:
		return output.StatusPartial
	default:
		return output.StatusError
	}
}

func instrumentationStopReason(reason string) string {
	switch reason {
	case "cancelled", "interrupted", output.StopReasonCanceled:
		return output.StopReasonCanceled
	case "max_duration", "request_timeout", "deadline_exceeded", output.StopReasonTimeout:
		return output.StopReasonTimeout
	case "output", output.StopReasonOutputError:
		return output.StopReasonOutputError
	case output.StopReasonRenderFailed:
		return output.StopReasonRenderFailed
	case "error", "failed", output.StopReasonMeasurementError:
		return output.StopReasonMeasurementError
	default:
		return reason
	}
}

func (r *runner) snapshotTransfer(direction budgetDirection, status string, progress float64, rate, latency *float64, workers int, stopReason string) {
	state := instrumentationState{
		phase:      output.PhaseDownload,
		status:     status,
		progress:   floatPointer(progress),
		latencyMS:  latency,
		workers:    workers,
		stopReason: stopReason,
	}
	if direction == budgetDownload {
		state.downloadBPS = rate
	} else {
		state.phase = output.PhaseUpload
		state.uploadBPS = rate
	}
	r.dashboard.snapshot(state)
}

func (r *runner) snapshotResult(final result, phase string) {
	r.snapshotResultWithStopReason(final, phase, "")
}

func (r *runner) snapshotResultWithStopReason(final result, phase, reason string) {
	stopReason := final.Download.StopReason
	if final.Upload.StopReason != "" && final.Upload.StopReason != "not_requested" {
		stopReason = final.Upload.StopReason
	}
	if phase == output.PhaseError {
		stopReason = output.StopReasonMeasurementError
		if final.Status == "cancelled" {
			stopReason = output.StopReasonCanceled
		}
	}
	if reason != "" {
		stopReason = reason
	}
	var latency *float64
	switch {
	case final.Latency.LoadedUpload.ValueMS != nil:
		latency = final.Latency.LoadedUpload.ValueMS
	case final.Latency.Unloaded.ValueMS != nil:
		latency = final.Latency.Unloaded.ValueMS
	case final.Latency.LoadedDownload.ValueMS != nil:
		latency = final.Latency.LoadedDownload.ValueMS
	}
	r.dashboard.snapshot(instrumentationState{
		phase:       phase,
		status:      final.Status,
		progress:    floatPointer(1),
		downloadBPS: final.Download.BitsPerSecond,
		uploadBPS:   final.Upload.BitsPerSecond,
		latencyMS:   latency,
		workers:     0,
		stopReason:  stopReason,
	})
}

func uint64Pointer(value uint64) *uint64 { return &value }

func intPointer(value int) *int { return &value }
