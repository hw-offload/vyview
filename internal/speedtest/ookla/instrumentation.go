package ookla

import (
	"context"
	"errors"
	"math"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type instrumentationSink interface {
	Snapshot(output.Instrumentation)
}

type stopReasonError struct {
	reason string
	err    error
}

func (e *stopReasonError) Error() string { return e.err.Error() }
func (e *stopReasonError) Unwrap() error { return e.err }

func instrumentationStopReason(err error) string {
	var reasonErr *stopReasonError
	if errors.As(err, &reasonErr) && reasonErr.reason != "" {
		return reasonErr.reason
	}
	switch {
	case errors.Is(err, context.Canceled):
		return output.StopReasonCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return output.StopReasonTimeout
	default:
		return output.StopReasonMeasurementError
	}
}

func instrumentationProgress(progress float64) *float64 {
	if math.IsNaN(progress) {
		return nil
	}
	progress = math.Max(0, math.Min(1, progress))
	return &progress
}

func instrumentationRate(bytesPerSecond int64) *float64 {
	if bytesPerSecond < 0 {
		return nil
	}
	rate := float64(bytesPerSecond) * 8
	return &rate
}

func instrumentationBytes(bytes int64) *uint64 {
	if bytes < 0 {
		return nil
	}
	value := uint64(bytes)
	return &value
}

func instrumentationWorkers(workers int) *int {
	if workers < 0 {
		return nil
	}
	return &workers
}

// instrumentationJitter reports jitter only when the source had at least two
// samples; a single sample cannot measure it.
func instrumentationJitter(jitter float64, samples int) *float64 {
	if samples < 2 {
		return nil
	}
	return &jitter
}

func setTransferInstrumentation(snapshot *output.Instrumentation, direction string, bytes, bandwidth int64, progress float64, workers int, latencyMS, jitterMS *float64) {
	snapshot.Progress = instrumentationProgress(progress)
	snapshot.Workers = instrumentationWorkers(workers)
	snapshot.LatencyMS = latencyMS
	snapshot.JitterMS = jitterMS
	if direction == "upload" {
		snapshot.UploadBPS = instrumentationRate(bandwidth)
		snapshot.UploadBytes = instrumentationBytes(bytes)
		return
	}
	snapshot.DownloadBPS = instrumentationRate(bandwidth)
	snapshot.DownloadBytes = instrumentationBytes(bytes)
}

// instrument publishes a complete replacement of the latest common state. The
// shared instrumenter owns all output and cadence; runner transitions only
// enqueue snapshots and never write dashboard events to provider stdout.
func (r *runner) instrument(phase, status string, update func(*output.Instrumentation)) {
	if r.instrumenter == nil {
		return
	}
	r.instrumentationMu.Lock()
	defer r.instrumentationMu.Unlock()
	if r.instrumentationState.Phase != phase {
		r.instrumentationState.Progress = nil
		r.instrumentationState.Workers = nil
		r.instrumentationState.Requests = nil
	}
	r.instrumentationState.Phase = phase
	r.instrumentationState.Status = status
	r.instrumentationState.StopReason = ""
	if update != nil {
		update(&r.instrumentationState)
	}
	r.instrumenter.Snapshot(r.instrumentationState)
}
