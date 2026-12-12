package wan

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fastlyStderr = `{"schema_version":"netspeed.instrumentation.v1","type":"instrumentation","provider":"fastly","phase":"download","elapsed_ms":1000,"download_bps":1,"status":"running"}
{"schema_version":"netspeed.instrumentation.v1","type":"instrumentation","timestamp":"2026-12-12T19:48:52.690259738Z","provider":"fastly","phase":"complete","elapsed_ms":15132,"sequence":16,"progress":1,"download_bps":717691200.0408337,"upload_bps":1168348722.7448194,"latency_ms":2.898374,"download_bytes":168800000,"upload_bytes":168800000,"requests":95,"status":"complete"}
`

const waveformStderr = `{"schema_version":"netspeed.instrumentation.v1","type":"instrumentation","provider":"waveform","phase":"upload","download_bps":80773790,"status":"running"}
{"schema_version":"netspeed.instrumentation.v1","type":"instrumentation","provider":"waveform","phase":"error","elapsed_ms":36332,"download_bps":80773790.60052547,"upload_bps":3138867659.302395,"latency_ms":1.459553,"download_bytes":312309457,"upload_bytes":1187690543,"status":"error","stop_reason":"measurement_error"}
uplink phase: maximum total payload bytes reached
`

const cloudflarePartial = `{"schema_version":"netspeed.instrumentation.v1","type":"instrumentation","provider":"cloudflare","phase":"error","elapsed_ms":5660,"download_bps":2239086173.403297,"upload_bps":601759748.9005804,"latency_ms":11.03,"download_bytes":169000000,"upload_bytes":146800000,"status":"partial","stop_reason":"local_byte_budget"}
local byte reservation budget exhausted
`

func TestParseInstrumentation(t *testing.T) {
	ok := ParseInstrumentation("fastly", []byte(fastlyStderr))
	if ok.Status != "complete" || !ok.Usable() || math.Abs(ok.DownBps-717691200.04) > 1 || ok.UpBytes != 168800000 || ok.LatencyMs != 2.898374 {
		t.Fatalf("fastly = %+v", ok)
	}
	bad := ParseInstrumentation("waveform", []byte(waveformStderr))
	if bad.Status != "error" || bad.Usable() || bad.Detail != "uplink phase: maximum total payload bytes reached" || bad.StopReason != "measurement_error" {
		t.Fatalf("waveform = %+v", bad)
	}
	partial := ParseInstrumentation("cloudflare", []byte(cloudflarePartial))
	if partial.Status != "partial" || !partial.Usable() || partial.StopReason != "local_byte_budget" {
		t.Fatalf("cloudflare partial = %+v", partial)
	}
	cut := ParseInstrumentation("ookla", []byte(`{"schema_version":"netspeed.instrumentation.v1","provider":"ookla","phase":"download","download_bps":5,"status":"running"}`))
	if cut.Status != "error" || cut.Usable() {
		t.Fatalf("run without a final event must be an error: %+v", cut)
	}
	if none := ParseInstrumentation("mlab", []byte("garbage\n")); none.Status != "error" || none.Detail != "garbage" {
		t.Fatalf("no events = %+v", none)
	}
}

func TestSpeedRunMedians(t *testing.T) {
	run := SpeedRun{Results: []SpeedResult{
		{Provider: "a", Status: "complete", DownBps: 100, UpBps: 10, LatencyMs: 5},
		{Provider: "b", Status: "partial", DownBps: 300},
		{Provider: "c", Status: "complete", DownBps: 200, UpBps: 30, LatencyMs: 9},
		{Provider: "d", Status: "error", DownBps: 9000, UpBps: 9000},
	}}
	down, up, lat := run.Medians()
	if down != 200 || up != 20 || lat != 7 {
		t.Fatalf("medians = %v/%v/%v, want 200/20/7", down, up, lat)
	}
	down, up, _ = SpeedRun{Results: []SpeedResult{{Status: "complete", DownBps: 5}}}.Medians()
	if down != 5 || !math.IsNaN(up) {
		t.Fatalf("download-only medians = %v/%v", down, up)
	}
}

func TestSelectSpeedProviders(t *testing.T) {
	all, err := SelectSpeedProviders("")
	if err != nil || len(all) != 6 {
		t.Fatalf("default providers = %d (%v)", len(all), err)
	}
	two, err := SelectSpeedProviders("fastly, ookla")
	if err != nil || len(two) != 2 || two[0].Name != "fastly" || two[1].Name != "ookla" {
		t.Fatalf("selection = %+v (%v)", two, err)
	}
	if _, err := SelectSpeedProviders("ookla,--help"); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestNewSpeedTesterRequiresAbsoluteExecutable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "netspeed")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSpeedTester("netspeed", nil, time.Hour); err == nil {
		t.Fatal("relative path accepted")
	}
	if _, err := NewSpeedTester(dir, nil, time.Hour); err == nil {
		t.Fatal("directory accepted")
	}
	if err := os.Chmod(bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSpeedTester(bin, nil, time.Hour); err == nil {
		t.Fatal("non-executable file accepted")
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSpeedTester(bin, nil, time.Hour); err != nil {
		t.Fatalf("valid binary rejected: %v", err)
	}
}

func TestSpeedTesterRunOnce(t *testing.T) {
	tester := &SpeedTester{
		Bin: "/opt/netspeed",
		Providers: []SpeedProvider{
			{Name: "fastly", Args: []string{"fastly", "--format", "json"}, Timeout: time.Minute},
			{Name: "waveform", Args: []string{"waveform", "--format", "json"}, Timeout: time.Minute},
		},
	}
	var argvs [][]string
	tester.exec = func(_ context.Context, bin string, args []string, stderr io.Writer) error {
		if bin != "/opt/netspeed" {
			t.Fatalf("bin = %q", bin)
		}
		argvs = append(argvs, args)
		if args[0] == "fastly" {
			_, _ = io.WriteString(stderr, fastlyStderr)
			return nil
		}
		_, _ = io.WriteString(stderr, waveformStderr)
		return errors.New("exit status 1")
	}
	var recorded []SpeedRun
	tester.OnRun = func(r SpeedRun) { recorded = append(recorded, r) }
	run := tester.RunOnce(context.Background())
	if len(argvs) != 2 || strings.Join(argvs[1], " ") != "waveform --format json" {
		t.Fatalf("argv = %v", argvs)
	}
	if len(run.Results) != 2 || !run.Results[0].Usable() || run.Results[1].Usable() || run.At.IsZero() || run.Results[0].At.IsZero() {
		t.Fatalf("run = %+v", run)
	}
	if len(recorded) != 1 {
		t.Fatalf("OnRun calls = %d", len(recorded))
	}
	st := tester.Status()
	if !st.HasRun || st.Running != "" || len(st.Latest.Results) != 2 {
		t.Fatalf("status = %+v", st)
	}
}
