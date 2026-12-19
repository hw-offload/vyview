package fastly

import (
	"math"
	"sync"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

type instrumentationSink interface {
	Snapshot(shared.Instrumentation)
}

type runInstrumentation struct {
	sink instrumentationSink

	mu            sync.Mutex
	planned       int
	samples       int
	phase         string
	status        string
	stopReason    string
	requests      uint64
	downloadBPS   *float64
	uploadBPS     *float64
	latencyMS     *float64
	jitterMS      *float64
	downloadBytes uint64
	uploadBytes   uint64

	// Jitter accumulates over the consecutive pings that feed latencyMS: it
	// restarts when the ping source changes between idle and a loaded direction.
	latencySource string
	latencyCount  int
	jitterSum     float64
}

func newRunInstrumentation(cfg Config, sink instrumentationSink) *runInstrumentation {
	return &runInstrumentation{
		sink:    sink,
		planned: cfg.LatencySamples + plannedTransfers(cfg.Download) + plannedTransfers(cfg.Upload),
		status:  shared.StatusRunning,
	}
}

func (r *runInstrumentation) setPhase(phase string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.phase = phase
	r.status = shared.StatusRunning
	r.snapshotLocked()
}

func (r *runInstrumentation) request() {
	r.controlRequest(false)
}

func (r *runInstrumentation) controlRequest(planned bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests++
	if planned {
		r.samples++
	}
	r.snapshotLocked()
}

func (r *runInstrumentation) ping(sample LatencySample, planned bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests++
	if planned {
		r.samples++
	}
	if latency := copyFloat(sample.LatencyMS); latency != nil {
		if r.latencyCount == 0 || sample.Direction != r.latencySource {
			r.latencySource = sample.Direction
			r.latencyCount = 0
			r.jitterSum = 0
			r.jitterMS = nil
		} else {
			r.jitterSum += math.Abs(*latency - *r.latencyMS)
		}
		r.latencyCount++
		r.latencyMS = latency
		if r.latencyCount > 1 {
			r.jitterMS = floatPointer(r.jitterSum / float64(r.latencyCount-1))
		}
	}
	r.snapshotLocked()
}

func (r *runInstrumentation) transfer(sample TransferSample) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests++
	r.samples++
	rate := throughputBPS(sample.Mbps)
	if sample.Direction == "download" {
		r.downloadBytes += sample.ActualBytes
		if rate != nil {
			r.downloadBPS = rate
		}
	} else {
		r.uploadBytes += sample.ActualBytes
		if rate != nil {
			r.uploadBPS = rate
		}
	}
	r.snapshotLocked()
}

func (r *runInstrumentation) finish(status, stopReason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finishLocked(status, stopReason)
}

func (r *runInstrumentation) finishResult(result *Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if result.Download != nil {
		if rate := throughputBPS(result.Download.P90); rate != nil {
			r.downloadBPS = rate
		}
	}
	if result.Upload != nil {
		if rate := throughputBPS(result.Upload.P90); rate != nil {
			r.uploadBPS = rate
		}
	}
	if result.Latency != nil {
		if latency := copyFloat(&result.Latency.Median); latency != nil {
			r.latencyMS = latency
		}
		if jitter := copyFloat(&result.Latency.Jitter); jitter != nil {
			r.jitterMS = jitter
		}
	}
	r.finishLocked(result.Status, result.Stop.Reason)
}

func (r *runInstrumentation) finishLocked(status, stopReason string) {
	r.status = instrumentationStatus(status)
	r.stopReason = instrumentationStopReason(stopReason)
	if r.status == shared.StatusComplete {
		r.phase = shared.PhaseComplete
	} else {
		r.phase = shared.PhaseError
	}
	r.snapshotLocked()
}

func (r *runInstrumentation) stop(stopReason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopReason = instrumentationStopReason(stopReason)
	r.snapshotLocked()
}

func (r *runInstrumentation) fail(stopReason string) {
	r.finish(shared.StatusError, stopReason)
}

func instrumentationStatus(status string) string {
	switch status {
	case "", shared.StatusRunning:
		return shared.StatusRunning
	case shared.StatusComplete, "completed":
		return shared.StatusComplete
	case shared.StatusPartial:
		return shared.StatusPartial
	default:
		return shared.StatusError
	}
}

func instrumentationStopReason(reason string) string {
	switch reason {
	case "", "running", "completed":
		return ""
	case "cancelled", "interrupted", shared.StopReasonCanceled:
		return shared.StopReasonCanceled
	case "max_duration", "request_timeout", shared.StopReasonTimeout:
		return shared.StopReasonTimeout
	case "output", shared.StopReasonOutputError:
		return shared.StopReasonOutputError
	case shared.StopReasonRenderFailed:
		return shared.StopReasonRenderFailed
	case "error", "failed", shared.StopReasonMeasurementError:
		return shared.StopReasonMeasurementError
	default:
		return reason
	}
}

func (r *runInstrumentation) snapshotLocked() {
	if r.sink == nil {
		return
	}
	snapshot := shared.Instrumentation{
		Phase:         r.phase,
		Status:        r.status,
		StopReason:    r.stopReason,
		DownloadBPS:   copyFloat(r.downloadBPS),
		UploadBPS:     copyFloat(r.uploadBPS),
		LatencyMS:     copyFloat(r.latencyMS),
		JitterMS:      copyFloat(r.jitterMS),
		DownloadBytes: uint64Pointer(r.downloadBytes),
		UploadBytes:   uint64Pointer(r.uploadBytes),
		Requests:      uint64Pointer(r.requests),
	}
	if r.planned > 0 {
		progress := float64(r.samples) / float64(r.planned)
		if progress > 1 {
			progress = 1
		}
		snapshot.Progress = &progress
	}
	if r.phase == shared.PhaseDownload || r.phase == shared.PhaseUpload {
		snapshot.Workers = intPointer(1)
	}
	r.sink.Snapshot(snapshot)
}

func copyFloat(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	return floatPointer(*value)
}

func throughputBPS(mbps *float64) *float64 {
	if mbps == nil {
		return nil
	}
	bps := *mbps * 1_000_000
	return copyFloat(&bps)
}

func uint64Pointer(value uint64) *uint64 {
	return &value
}

func intPointer(value int) *int {
	return &value
}
