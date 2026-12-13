package mlab

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/m-lab/ndt7-client-go/spec"
)

func TestDownloadSummaryUsesLatestSamplesAndExactSources(t *testing.T) {
	samples := latestSamples{}
	samples.add(spec.Measurement{Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: 1, ElapsedTime: 1}})
	samples.add(spec.Measurement{Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: 125_000_000, ElapsedTime: 10_000_000}})
	samples.add(spec.Measurement{Origin: spec.OriginServer, TCPInfo: makeTCPInfo(1, 1, 0, 0, 0, 1, 0)})
	samples.add(spec.Measurement{Origin: spec.OriginServer, TCPInfo: makeTCPInfo(10_000_000, 120_000_000, 0, 125_000_000, 125_000, 24_000, 28_000)})
	uuid := "11111111-1111-4111-8111-111111111111"
	samples.add(spec.Measurement{Origin: spec.OriginServer, ConnectionInfo: &spec.ConnectionInfo{
		UUID: uuid, Client: "192.0.2.10:1234", Server: "192.0.2.20:443",
	}})

	direction, warnings, issues, primary := summarizeDirection("download", samples, nil, nil)
	if !primary || len(issues) != 0 {
		t.Fatalf("primary=%v issues=%v", primary, issues)
	}
	assertFloat(t, direction.ThroughputMbps, 100)
	assertFloat(t, direction.ServerDiagnosticMbps, 96)
	assertFloat(t, direction.MinRTTMs, 24)
	assertFloat(t, direction.SmoothedRTTMs, 28)
	assertFloat(t, direction.RetransmissionPercent, 0.1)
	assertInt(t, direction.Bytes, 125_000_000)
	assertInt(t, direction.ElapsedUS, 10_000_000)
	assertInt(t, direction.ServerBytesAcked, 120_000_000)
	assertInt(t, direction.BytesSent, 125_000_000)
	assertInt(t, direction.BytesRetrans, 125_000)
	if direction.UUID == nil || *direction.UUID != uuid {
		t.Fatalf("UUID = %v", direction.UUID)
	}
	if direction.ThroughputSource != "client_app_info" || direction.MeasurementPlane != "application" {
		t.Fatalf("unexpected provenance: %+v", direction)
	}
	if direction.Status != "complete" {
		t.Fatalf("status = %q", direction.Status)
	}
	// A separate ConnectionInfo event must not replace the latest TCPInfo sample.
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	encoded, err := json.Marshal(direction)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "192.0.2.10") || strings.Contains(string(encoded), "192.0.2.20") {
		t.Fatalf("connection addresses leaked: %s", encoded)
	}
}

func TestUploadSummaryUsesServerReceiverAndNeverSubstitutesClientRate(t *testing.T) {
	samples := latestSamples{}
	samples.add(spec.Measurement{Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: 100_000_000, ElapsedTime: 10_000_000}})
	samples.add(spec.Measurement{Origin: spec.OriginServer, TCPInfo: makeTCPInfo(10_000_000, 0, 62_500_000, 999, 999, 26_000, 31_000)})
	direction, _, issues, primary := summarizeDirection("upload", samples, nil, nil)
	if !primary || len(issues) != 0 {
		t.Fatalf("primary=%v issues=%v", primary, issues)
	}
	assertFloat(t, direction.ThroughputMbps, 50)
	assertFloat(t, direction.ClientApplicationMbps, 80)
	assertFloat(t, direction.MinRTTMs, 26)
	assertFloat(t, direction.SmoothedRTTMs, 31)
	assertInt(t, direction.Bytes, 62_500_000)
	if direction.RetransmissionPercent != nil {
		t.Fatalf("upload retransmission fabricated: %v", *direction.RetransmissionPercent)
	}
	if direction.ThroughputSource != "server_tcp_info_bytes_received" || direction.MeasurementPlane != "tcp" {
		t.Fatalf("unexpected provenance: %+v", direction)
	}
	if direction.ClientApplicationSource != "client_app_info_diagnostic" {
		t.Fatalf("client diagnostic source = %q", direction.ClientApplicationSource)
	}
}

func TestSummaryPreservesLatestValidPrimarySamples(t *testing.T) {
	t.Run("download client AppInfo", func(t *testing.T) {
		samples := latestSamples{}
		samples.add(spec.Measurement{Origin: spec.OriginClient, Test: spec.TestDownload,
			AppInfo: &spec.AppInfo{NumBytes: 125_000_000, ElapsedTime: 10_000_000}})
		samples.add(spec.Measurement{Origin: spec.OriginClient, Test: spec.TestDownload,
			AppInfo: &spec.AppInfo{NumBytes: 250_000_000, ElapsedTime: 0}})

		direction, _, issues, primary := summarizeDirection("download", samples, nil, nil)
		if !primary || len(issues) != 0 || direction.Status != "complete" {
			t.Fatalf("valid primary was erased: direction=%+v issues=%+v", direction, issues)
		}
		assertFloat(t, direction.ThroughputMbps, 100)
		assertInt(t, direction.Bytes, 125_000_000)
		assertInt(t, direction.ElapsedUS, 10_000_000)
	})

	t.Run("upload server TCPInfo", func(t *testing.T) {
		samples := latestSamples{}
		samples.add(spec.Measurement{Origin: spec.OriginServer, Test: spec.TestUpload,
			TCPInfo: makeTCPInfo(10_000_000, 0, 62_500_000, 0, 0, 0, 0)})
		samples.add(spec.Measurement{Origin: spec.OriginServer, Test: spec.TestUpload,
			TCPInfo: makeTCPInfo(0, 0, 100_000_000, 0, 0, 0, 0)})

		direction, _, issues, primary := summarizeDirection("upload", samples, nil, nil)
		if !primary || len(issues) != 0 || direction.Status != "complete" {
			t.Fatalf("valid primary was erased: direction=%+v issues=%+v", direction, issues)
		}
		assertFloat(t, direction.ThroughputMbps, 50)
		assertInt(t, direction.Bytes, 62_500_000)
		assertInt(t, direction.ElapsedUS, 10_000_000)
	})
}

func TestMissingAndInvalidMetricsRemainNull(t *testing.T) {
	tests := []struct {
		name    string
		samples latestSamples
	}{
		{name: "no samples"},
		{name: "missing app info", samples: latestSamples{seen: true, client: &spec.Measurement{}}},
		{name: "zero elapsed", samples: latestSamples{seen: true, client: &spec.Measurement{AppInfo: &spec.AppInfo{NumBytes: 100}}}},
		{name: "negative elapsed", samples: latestSamples{seen: true, client: &spec.Measurement{AppInfo: &spec.AppInfo{NumBytes: 100, ElapsedTime: -1}}}},
		{name: "negative bytes", samples: latestSamples{seen: true, client: &spec.Measurement{AppInfo: &spec.AppInfo{NumBytes: -1, ElapsedTime: 10}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			direction, _, issues, primary := summarizeDirection("download", test.samples, nil, nil)
			if primary || direction.ThroughputMbps != nil {
				t.Fatalf("throughput should be unavailable: %+v", direction)
			}
			if len(issues) == 0 {
				t.Fatal("missing primary metric must produce an issue")
			}
			encoded, err := json.Marshal(direction)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"throughput_mbps", "min_rtt_ms", "retransmission_percent", "uuid"} {
				if !strings.Contains(string(encoded), `"`+field+`":null`) {
					t.Errorf("%s was not null: %s", field, encoded)
				}
			}
			if strings.Contains(string(encoded), "NaN") || strings.Contains(string(encoded), "Infinity") {
				t.Fatalf("non-finite metric serialized: %s", encoded)
			}
		})
	}
}

func TestZeroElapsedBytesSentAndMinRTTAreUnavailable(t *testing.T) {
	samples := latestSamples{seen: true, server: &spec.Measurement{TCPInfo: makeTCPInfo(0, 120, 0, 0, 0, 0, 0)}}
	direction, _, _, _ := summarizeDirection("download", samples, nil, nil)
	for name, value := range map[string]*float64{
		"server diagnostic": direction.ServerDiagnosticMbps,
		"retransmission":    direction.RetransmissionPercent,
		"minimum RTT":       direction.MinRTTMs,
		"smoothed RTT":      direction.SmoothedRTTMs,
	} {
		if value != nil {
			t.Errorf("%s = %v, want nil", name, value)
		}
	}
}

func TestPacketLossAndResultURLAreUnsupported(t *testing.T) {
	result := newResult(time.Now(), Discovery{}, defaultBuildVersion)
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if !strings.Contains(text, `"packet_loss":{"supported":false,"value":null}`) {
		t.Fatalf("packet loss contract missing: %s", text)
	}
	if !strings.Contains(text, `"result_url":null,"result_url_status":"unsupported"`) {
		t.Fatalf("result URL contract missing: %s", text)
	}
}

func TestConnectionUUIDSanitizationAndNonEmptyPreservation(t *testing.T) {
	samples := latestSamples{}
	samples.add(spec.Measurement{
		Origin: spec.OriginClient,
		AppInfo: &spec.AppInfo{
			NumBytes:    125_000_000,
			ElapsedTime: 10_000_000,
		},
	})
	samples.add(spec.Measurement{
		Origin: spec.OriginServer,
		ConnectionInfo: &spec.ConnectionInfo{
			UUID: " 11111111-1111-4111-8111-111111111111\x1b[2J\n",
		},
	})
	// Follow-up empty or control-only UUID must not erase the stored valid UUID.
	samples.add(spec.Measurement{
		Origin:         spec.OriginServer,
		ConnectionInfo: &spec.ConnectionInfo{UUID: ""},
	})
	samples.add(spec.Measurement{
		Origin:         spec.OriginServer,
		ConnectionInfo: &spec.ConnectionInfo{UUID: " \x1b\n\t "},
	})

	direction, warnings, issues, primary := summarizeDirection("download", samples, nil, nil)
	if !primary || len(issues) != 0 {
		t.Fatalf("primary=%v issues=%v", primary, issues)
	}
	if direction.UUID == nil || *direction.UUID != "11111111-1111-4111-8111-111111111111[2J" {
		t.Fatalf("UUID = %v", direction.UUID)
	}
	for _, w := range warnings {
		if strings.Contains(w, "connection UUID unavailable") {
			t.Fatalf("unexpected UUID unavailable warning: %v", warnings)
		}
	}
}

func TestUploadDiagnosticUsesClientPrimaryAndConditionalSource(t *testing.T) {
	t.Run("valid client primary survives subsequent zero-elapsed sample", func(t *testing.T) {
		samples := latestSamples{}
		samples.add(spec.Measurement{Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: 100_000_000, ElapsedTime: 10_000_000}})
		samples.add(spec.Measurement{Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: 200_000_000, ElapsedTime: 0}})
		samples.add(spec.Measurement{Origin: spec.OriginServer, TCPInfo: makeTCPInfo(10_000_000, 0, 62_500_000, 0, 0, 26_000, 31_000)})

		direction, _, issues, primary := summarizeDirection("upload", samples, nil, nil)
		if !primary || len(issues) != 0 {
			t.Fatalf("primary=%v issues=%v", primary, issues)
		}
		assertFloat(t, direction.ClientApplicationMbps, 80)
		if direction.ClientApplicationSource != "client_app_info_diagnostic" {
			t.Fatalf("ClientApplicationSource = %q", direction.ClientApplicationSource)
		}
	})

	t.Run("unavailable client diagnostic omits source", func(t *testing.T) {
		samples := latestSamples{}
		samples.add(spec.Measurement{Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: 100_000_000, ElapsedTime: 0}})
		samples.add(spec.Measurement{Origin: spec.OriginServer, TCPInfo: makeTCPInfo(10_000_000, 0, 62_500_000, 0, 0, 26_000, 31_000)})

		direction, _, issues, primary := summarizeDirection("upload", samples, nil, nil)
		if !primary || len(issues) != 0 {
			t.Fatalf("primary=%v issues=%v", primary, issues)
		}
		if direction.ClientApplicationMbps != nil || direction.ClientApplicationSource != "" {
			t.Fatalf("diagnostic should be unset: mbps=%v source=%q", direction.ClientApplicationMbps, direction.ClientApplicationSource)
		}
		encoded, err := json.Marshal(direction)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "client_application_source") {
			t.Fatalf("unexpected client_application_source in JSON: %s", encoded)
		}
	})
}

func TestSummarizeDirectionSkipsPrimaryUnavailableOnDrainError(t *testing.T) {
	direction, warnings, issues, primary := summarizeDirection("download", latestSamples{}, nil, context.Canceled)
	if primary || direction.Status != "canceled" {
		t.Fatalf("primary=%v status=%q", primary, direction.Status)
	}
	if len(issues) != 1 || issues[0].Code != "canceled" {
		t.Fatalf("issues = %+v, want only canceled", issues)
	}
	for _, w := range warnings {
		if strings.Contains(w, "channel closed without a usable primary sample") {
			t.Fatalf("unexpected channel closed warning on drain cancellation: %v", warnings)
		}
	}
}

func makeTCPInfo(elapsed, acked, received, sent, retrans int64, minRTT, rtt uint32) *spec.TCPInfo {
	info := &spec.TCPInfo{ElapsedTime: elapsed}
	info.BytesAcked = acked
	info.BytesReceived = received
	info.BytesSent = sent
	info.BytesRetrans = retrans
	info.MinRTT = minRTT
	info.RTT = rtt
	return info
}

func assertFloat(t *testing.T, actual *float64, expected float64) {
	t.Helper()
	if actual == nil || math.Abs(*actual-expected) > 1e-9 {
		t.Fatalf("got %v, want %v", actual, expected)
	}
}

func assertInt(t *testing.T, actual *int64, expected int64) {
	t.Helper()
	if actual == nil || *actual != expected {
		t.Fatalf("got %v, want %d", actual, expected)
	}
}
