package mlab

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/speedtest/output"
	"github.com/m-lab/ndt7-client-go/spec"
)

func TestInstrumentationSnapshotUsesLatestSafeSamples(t *testing.T) {
	state := &runInstrumentation{}
	state.discoveryStarted()
	discovery := state.snapshot("discovery", "running", "")
	if discovery.Requests == nil || *discovery.Requests != 0 || discovery.Progress != nil {
		t.Fatalf("initial discovery snapshot = %+v", discovery)
	}

	state.directionStarted("download")
	state.discoveryStarted()
	state.discoveryCompleted()
	if state.active != "download" {
		t.Fatalf("discovery cleared active direction %q", state.active)
	}
	state.measurement("download", spec.Measurement{
		Origin: spec.OriginClient, Test: spec.TestDownload,
		AppInfo: &spec.AppInfo{NumBytes: 100, ElapsedTime: 1_000_000},
	})
	state.measurement("download", spec.Measurement{
		Origin: spec.OriginClient, Test: spec.TestDownload,
		AppInfo: &spec.AppInfo{NumBytes: 1_250_000, ElapsedTime: 2_500_000},
	})
	state.measurement("download", spec.Measurement{
		Origin: spec.OriginServer, Test: spec.TestDownload,
		ConnectionInfo: &spec.ConnectionInfo{
			UUID: "11111111-1111-4111-8111-111111111111", Client: "192.0.2.10:1234", Server: "192.0.2.20:443",
		},
		TCPInfo: makeTCPInfo(0, 0, 0, 0, 0, 12_345, 0),
	})

	download := state.snapshot("download", "running", "")
	assertInstrumentationFloat(t, "download bps", download.DownloadBPS, 4_000_000)
	assertInstrumentationFloat(t, "download progress", download.Progress, 0.25)
	assertInstrumentationFloat(t, "latency", download.LatencyMS, 12.345)
	if download.DownloadBytes == nil || *download.DownloadBytes != 1_250_000 {
		t.Fatalf("download bytes = %v", download.DownloadBytes)
	}
	if download.UploadBPS != nil || download.UploadBytes != nil {
		t.Fatalf("upload metrics fabricated during download: %+v", download)
	}
	if download.Requests == nil || *download.Requests != 3 {
		t.Fatalf("sample count = %v, want 3", download.Requests)
	}
	encoded, err := json.Marshal(download)
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{"11111111-1111", "192.0.2.10", "192.0.2.20", "access_token", "signed_urls"} {
		if strings.Contains(string(encoded), sensitive) {
			t.Fatalf("instrumentation contains %q: %s", sensitive, encoded)
		}
	}

	state.directionCompleted("download", &Direction{Status: "complete"}, nil)
	state.directionStarted("upload")
	state.measurement("upload", spec.Measurement{
		Origin: spec.OriginClient, Test: spec.TestUpload,
		AppInfo: &spec.AppInfo{NumBytes: 9_000_000, ElapsedTime: 1_000_000},
	})
	state.measurement("upload", spec.Measurement{
		Origin: spec.OriginServer, Test: spec.TestUpload,
		TCPInfo: makeTCPInfo(1_000_000, 0, 625_000, 0, 0, 23_000, 0),
	})
	upload := state.snapshot("upload", "running", "")
	assertInstrumentationFloat(t, "download bps retained", upload.DownloadBPS, 4_000_000)
	assertInstrumentationFloat(t, "upload bps", upload.UploadBPS, 5_000_000)
	assertInstrumentationFloat(t, "upload progress", upload.Progress, 0.1)
	assertInstrumentationFloat(t, "latest latency", upload.LatencyMS, 23)
	if upload.UploadBytes == nil || *upload.UploadBytes != 625_000 {
		t.Fatalf("upload bytes = %v", upload.UploadBytes)
	}
	if upload.Requests == nil || *upload.Requests != 5 {
		t.Fatalf("cumulative sample count = %v, want 5", upload.Requests)
	}

	terminalUpload := state.snapshot(output.PhaseUpload, output.StatusComplete, "")
	assertInstrumentationFloat(t, "terminal upload progress", terminalUpload.Progress, 1)
	state.directionCompleted("upload", &Direction{Status: "complete"}, nil)
	if state.lastStop != "" {
		t.Fatalf("successful direction recorded error stop %q", state.lastStop)
	}
	state.complete("complete")
	complete := state.snapshot(output.PhaseComplete, output.StatusComplete, state.lastStop)
	assertInstrumentationFloat(t, "complete progress", complete.Progress, 1)
	if complete.StopReason != "" {
		t.Fatalf("complete stop reason = %q", complete.StopReason)
	}
}

func TestInstrumentationLifecycleErrorsAndUnavailableMetrics(t *testing.T) {
	state := &runInstrumentation{}
	state.discoveryStarted()
	state.discoveryCompleted()
	state.failed(output.StopReasonMeasurementError)
	failure := state.snapshot(output.PhaseError, output.StatusError, state.lastStop)
	if failure.StopReason != output.StopReasonMeasurementError {
		t.Fatalf("discovery failure snapshot = %+v", failure)
	}
	state.complete("failed")
	terminal := state.snapshot(output.PhaseError, output.StatusError, state.lastStop)
	if terminal.StopReason != output.StopReasonMeasurementError || terminal.Progress != nil {
		t.Fatalf("failed terminal snapshot = %+v", terminal)
	}

	state = &runInstrumentation{}
	state.directionStarted("download")
	state.measurement("download", spec.Measurement{
		Origin: spec.OriginClient, AppInfo: &spec.AppInfo{NumBytes: -1, ElapsedTime: -1},
	})
	invalid := state.snapshot("download", "running", "")
	if invalid.DownloadBPS != nil || invalid.DownloadBytes != nil || invalid.Progress != nil {
		t.Fatalf("invalid sample fabricated metrics: %+v", invalid)
	}

	state.directionCompleted(output.PhaseDownload, &Direction{Status: "canceled"}, context.Canceled)
	if state.lastStop != output.StopReasonCanceled {
		t.Fatalf("direction stop reason = %q", state.lastStop)
	}
}

func TestDirectionProgressUsesNominalDurationAndCapsAtCompletion(t *testing.T) {
	state := &runInstrumentation{active: "upload"}
	state.upload.add(spec.Measurement{
		Origin: spec.OriginServer, TCPInfo: makeTCPInfo(20_000_000, 0, 0, 0, 0, 0, 0),
	})
	assertInstrumentationFloat(t, "capped progress", state.directionProgress("upload"), 1)
}

func assertInstrumentationFloat(t *testing.T, name string, actual *float64, expected float64) {
	t.Helper()
	if actual == nil || *actual != expected {
		t.Fatalf("%s = %v, want %v", name, actual, expected)
	}
}
