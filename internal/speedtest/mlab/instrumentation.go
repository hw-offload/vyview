package mlab

import (
	"context"
	"errors"

	"github.com/hw-offload/vyview/internal/speedtest/output"
	"github.com/m-lab/ndt7-client-go/spec"
)

// NDT7 normally runs each direction for up to ten seconds. Sample elapsed time
// drives in-flight progress; a successfully closed direction is complete even
// when the server permits early termination.
const ndt7NominalDirectionDurationUS = int64(10_000_000)

// runInstrumentation retains only safe, aggregate dashboard measurements. The
// existing latestSamples values remain authoritative for the provider result.
type runInstrumentation struct {
	instrumenter output.Sink
	active       string
	download     latestSamples
	upload       latestSamples
	latestServer *spec.Measurement
	sampleCount  uint64
	lastStop     string
}

func (r *runInstrumentation) discoveryStarted() {
	r.publish(output.PhaseDiscovery, output.StatusRunning, "")
}

func (r *runInstrumentation) discoveryCompleted() {
	r.publish(output.PhaseDiscovery, output.StatusComplete, "")
}

func (r *runInstrumentation) directionStarted(name string) {
	r.active = name
	r.publish(name, output.StatusRunning, "")
}

func (r *runInstrumentation) measurement(name string, measurement spec.Measurement) {
	switch name {
	case "download":
		r.download.add(measurement)
	case "upload":
		r.upload.add(measurement)
	default:
		return
	}
	r.sampleCount++
	if measurement.Origin == spec.OriginServer && measurement.TCPInfo != nil {
		copyOfMeasurement := measurement
		r.latestServer = &copyOfMeasurement
	}
	r.publish(name, output.StatusRunning, "")
}

func (r *runInstrumentation) directionCompleted(name string, direction *Direction, measurementErr error) {
	status := instrumentationStatus(direction.Status)
	reason := ""
	if status != output.StatusComplete {
		reason = instrumentationStopReason(measurementErr)
		r.lastStop = reason
		r.publish(output.PhaseError, status, reason)
	}
	r.publish(name, status, reason)
	if r.active == name {
		r.active = ""
	}
}

func (r *runInstrumentation) failed(reason string) {
	r.lastStop = reason
	r.publish(output.PhaseError, output.StatusError, reason)
}

func (r *runInstrumentation) complete(resultStatus string) {
	r.active = ""
	status := instrumentationStatus(resultStatus)
	phase := output.PhaseComplete
	reason := ""
	if status != output.StatusComplete {
		reason = r.lastStop
		if reason == "" {
			reason = output.StopReasonMeasurementError
		}
	}
	if status == output.StatusError {
		phase = output.PhaseError
	}
	r.publish(phase, status, reason)
}

func instrumentationStatus(resultStatus string) string {
	switch resultStatus {
	case "complete":
		return output.StatusComplete
	case "partial", "degraded":
		return output.StatusPartial
	default:
		return output.StatusError
	}
}

func instrumentationStopReason(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return output.StopReasonCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return output.StopReasonTimeout
	default:
		return output.StopReasonMeasurementError
	}
}

func (r *runInstrumentation) publish(phase, status, stopReason string) {
	if r == nil || r.instrumenter == nil {
		return
	}
	r.instrumenter.Snapshot(r.snapshot(phase, status, stopReason))
}

func (r *runInstrumentation) snapshot(phase, status, stopReason string) output.Instrumentation {
	snapshot := output.Instrumentation{
		Phase: phase, Status: status, StopReason: stopReason, Requests: uint64Pointer(r.sampleCount),
	}
	if r.download.clientPrimary != nil && r.download.clientPrimary.AppInfo != nil {
		appInfo := r.download.clientPrimary.AppInfo
		snapshot.DownloadBPS = rateBPS(appInfo.NumBytes, appInfo.ElapsedTime)
		snapshot.DownloadBytes = nonNegativeUint64(appInfo.NumBytes)
	}
	if r.upload.serverPrimary != nil && r.upload.serverPrimary.TCPInfo != nil {
		tcpInfo := r.upload.serverPrimary.TCPInfo
		snapshot.UploadBPS = rateBPS(tcpInfo.BytesReceived, tcpInfo.ElapsedTime)
		snapshot.UploadBytes = nonNegativeUint64(tcpInfo.BytesReceived)
	}
	if r.latestServer != nil && r.latestServer.TCPInfo != nil {
		snapshot.LatencyMS = microsecondsToMilliseconds(r.latestServer.TCPInfo.MinRTT)
	}
	if status == output.StatusComplete && (phase == output.PhaseDownload || phase == output.PhaseUpload || phase == output.PhaseComplete) {
		progress := float64(1)
		snapshot.Progress = &progress
	} else if r.active == "download" || r.active == "upload" {
		snapshot.Progress = r.directionProgress(r.active)
	}
	return snapshot
}

func (r *runInstrumentation) directionProgress(name string) *float64 {
	var elapsed int64 = -1
	if name == "download" && r.download.clientPrimary != nil && r.download.clientPrimary.AppInfo != nil {
		elapsed = r.download.clientPrimary.AppInfo.ElapsedTime
	}
	if name == "upload" && r.upload.serverPrimary != nil && r.upload.serverPrimary.TCPInfo != nil {
		elapsed = r.upload.serverPrimary.TCPInfo.ElapsedTime
	}
	if elapsed < 0 {
		return nil
	}
	progress := float64(elapsed) / float64(ndt7NominalDirectionDurationUS)
	if progress > 1 {
		progress = 1
	}
	return &progress
}

func rateBPS(bytes, elapsedUS int64) *float64 {
	rate := rateMbps(bytes, elapsedUS)
	if rate == nil {
		return nil
	}
	converted := *rate * 1e6
	return &converted
}

func nonNegativeUint64(value int64) *uint64 {
	if value < 0 {
		return nil
	}
	converted := uint64(value)
	return &converted
}

func uint64Pointer(value uint64) *uint64 { return &value }
