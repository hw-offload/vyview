package mlab

import (
	"context"
	"errors"
	"fmt"

	"github.com/m-lab/ndt7-client-go/spec"
)

type latestSamples struct {
	client        *spec.Measurement
	clientPrimary *spec.Measurement
	server        *spec.Measurement
	serverPrimary *spec.Measurement
	connection    *spec.ConnectionInfo
	seen          bool
}

func (s *latestSamples) add(measurement spec.Measurement) {
	s.seen = true
	copyOfMeasurement := measurement
	switch measurement.Origin {
	case spec.OriginClient:
		if measurement.AppInfo != nil {
			s.client = &copyOfMeasurement
			if measurement.AppInfo.NumBytes >= 0 && measurement.AppInfo.ElapsedTime > 0 {
				s.clientPrimary = &copyOfMeasurement
			}
		}
	case spec.OriginServer:
		if measurement.TCPInfo != nil {
			s.server = &copyOfMeasurement
			if measurement.TCPInfo.BytesReceived >= 0 && measurement.TCPInfo.ElapsedTime > 0 {
				s.serverPrimary = &copyOfMeasurement
			}
		}
	}
	if measurement.ConnectionInfo != nil {
		connection := *measurement.ConnectionInfo
		connection.UUID = cleanMetadata(connection.UUID)
		if connection.UUID == "" && s.connection != nil {
			connection.UUID = s.connection.UUID
		}
		s.connection = &connection
	}
}

func rateMbps(bytes, elapsedUS int64) *float64 {
	if bytes < 0 || elapsedUS <= 0 {
		return nil
	}
	value := 8 * float64(bytes) / float64(elapsedUS)
	return &value
}

func int64Pointer(value int64) *int64 {
	if value < 0 {
		return nil
	}
	return &value
}

func microsecondsToMilliseconds(value uint32) *float64 {
	if value == 0 {
		return nil
	}
	converted := float64(value) / 1000
	return &converted
}

func newDirectionSkeleton(name string) *Direction {
	result := &Direction{
		Status:               "failed",
		ThroughputUnit:       "Mbit/s",
		UUID:                 nil,
		ThroughputMbps:       nil,
		ElapsedUS:            nil,
		Bytes:                nil,
		MinRTTMs:             nil,
		SmoothedRTTMs:        nil,
		ServerBytesAcked:     nil,
		ServerDiagnosticMbps: nil,
		BytesSent:            nil,
		BytesRetrans:         nil,
	}
	if name == "download" {
		result.ThroughputSource = "client_app_info"
		result.MeasurementPlane = "application"
	} else {
		result.ThroughputSource = "server_tcp_info_bytes_received"
		result.MeasurementPlane = "tcp"
	}
	return result
}

func summarizeUnstartedDirection(name string, ctxErr error) (*Direction, []Issue) {
	result := newDirectionSkeleton(name)
	code := "direction_interrupted"
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		code = "deadline_exceeded"
		result.Status = "failed"
	} else if errors.Is(ctxErr, context.Canceled) {
		code = "canceled"
		result.Status = "canceled"
	}
	issues := []Issue{{Code: code, Direction: name, Message: Redact(ctxErr.Error())}}
	return result, issues
}

func summarizeDirection(name string, samples latestSamples, startErr, drainErr error) (*Direction, []string, []Issue, bool) {
	result := newDirectionSkeleton(name)
	warnings := []string{}
	issues := []Issue{}

	if samples.connection != nil {
		if uuid := cleanMetadata(samples.connection.UUID); uuid != "" {
			result.UUID = &uuid
		}
	}
	if result.UUID == nil {
		warnings = append(warnings, name+": connection UUID unavailable")
	}

	if samples.server != nil && samples.server.TCPInfo != nil {
		tcpInfo := samples.server.TCPInfo
		result.MinRTTMs = microsecondsToMilliseconds(tcpInfo.MinRTT)
		result.SmoothedRTTMs = microsecondsToMilliseconds(tcpInfo.RTT)
		if result.MinRTTMs == nil {
			warnings = append(warnings, name+": latest server TCPInfo MinRTT unavailable")
		}
		if name == "download" {
			result.ServerBytesAcked = int64Pointer(tcpInfo.BytesAcked)
			result.ServerDiagnosticMbps = rateMbps(tcpInfo.BytesAcked, tcpInfo.ElapsedTime)
			result.BytesSent = int64Pointer(tcpInfo.BytesSent)
			result.BytesRetrans = int64Pointer(tcpInfo.BytesRetrans)
			if tcpInfo.BytesSent > 0 && tcpInfo.BytesRetrans >= 0 {
				value := 100 * float64(tcpInfo.BytesRetrans) / float64(tcpInfo.BytesSent)
				result.RetransmissionPercent = &value
			} else {
				warnings = append(warnings, "download: byte retransmission percentage unavailable (BytesSent must be positive)")
			}
		}
	} else {
		warnings = append(warnings, name+": latest server TCPInfo unavailable; MinRTT and TCP diagnostics are unavailable")
		if name == "download" {
			warnings = append(warnings, "download: byte retransmission percentage unavailable")
		}
	}

	if name == "download" && samples.clientPrimary != nil {
		appInfo := samples.clientPrimary.AppInfo
		result.ElapsedUS = int64Pointer(appInfo.ElapsedTime)
		result.Bytes = int64Pointer(appInfo.NumBytes)
		result.ThroughputMbps = rateMbps(appInfo.NumBytes, appInfo.ElapsedTime)
	}
	if name == "upload" {
		if samples.serverPrimary != nil {
			tcpInfo := samples.serverPrimary.TCPInfo
			result.ElapsedUS = int64Pointer(tcpInfo.ElapsedTime)
			result.Bytes = int64Pointer(tcpInfo.BytesReceived)
			result.ThroughputMbps = rateMbps(tcpInfo.BytesReceived, tcpInfo.ElapsedTime)
		}
		// Client AppInfo is diagnostic only and is never substituted for server reception.
		if samples.clientPrimary != nil && samples.clientPrimary.AppInfo != nil {
			appInfo := samples.clientPrimary.AppInfo
			if diagnostic := rateMbps(appInfo.NumBytes, appInfo.ElapsedTime); diagnostic != nil {
				result.ClientApplicationMbps = diagnostic
				result.ClientApplicationSource = "client_app_info_diagnostic"
			}
		}
	}

	primary := result.ThroughputMbps != nil
	if primary {
		result.Status = "complete"
	} else if samples.seen {
		result.Status = "degraded"
	}

	if startErr != nil {
		issues = append(issues, Issue{Code: "start_failed", Direction: name, Message: Redact(startErr.Error())})
	}
	if drainErr != nil {
		code := "direction_interrupted"
		if errors.Is(drainErr, context.DeadlineExceeded) {
			code = "deadline_exceeded"
		} else if errors.Is(drainErr, context.Canceled) {
			code = "canceled"
		}
		issues = append(issues, Issue{Code: code, Direction: name, Message: Redact(drainErr.Error())})
		switch {
		case errors.Is(drainErr, context.Canceled):
			result.Status = "canceled"
		case primary:
			result.Status = "degraded"
		default:
			result.Status = "failed"
		}
	}
	if !primary && startErr == nil && drainErr == nil {
		source := "latest client AppInfo with positive ElapsedTime"
		if name == "upload" {
			source = "latest server TCPInfo.BytesReceived with positive ElapsedTime"
		}
		issues = append(issues, Issue{
			Code:      "primary_metric_unavailable",
			Direction: name,
			Message:   fmt.Sprintf("%s throughput unavailable: %s was not received", name, source),
		})
		warnings = append(warnings, name+": channel closed without a usable primary sample; the official client may have discarded a post-start I/O error")
	}
	return result, warnings, issues, primary
}
