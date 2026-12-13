package wan

import (
	"context"
	"errors"
	"math"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihakralj/vyview/internal/speedtest"
	"github.com/mihakralj/vyview/internal/speedtest/output"
)

func f64(v float64) *float64 { return &v }
func u64(v uint64) *uint64   { return &v }

// fastlyComplete reports the snapshots of a finished fastly measurement.
func fastlyComplete(_ context.Context, sink output.Sink) error {
	sink.Snapshot(output.Instrumentation{Phase: output.PhaseDownload, Status: output.StatusRunning, DownloadBPS: f64(1)})
	sink.Snapshot(output.Instrumentation{Phase: output.PhaseComplete, Status: output.StatusComplete,
		DownloadBPS: f64(717691200.0408337), UploadBPS: f64(1168348722.7448194), LatencyMS: f64(2.898374),
		DownloadBytes: u64(168800000), UploadBytes: u64(168800000)})
	return nil
}

// waveformFailed reports measured values but ends in error.
func waveformFailed(_ context.Context, sink output.Sink) error {
	sink.Snapshot(output.Instrumentation{Phase: output.PhaseError, Status: output.StatusError, StopReason: "measurement_error",
		DownloadBPS: f64(80773790.6), UploadBPS: f64(3138867659.3), DownloadBytes: u64(312309457)})
	return errors.New("uplink phase: maximum total payload bytes reached")
}

func TestSpeedResultFromFinalSnapshot(t *testing.T) {
	ok := speedResult("fastly", output.Instrumentation{Status: "complete", DownloadBPS: f64(717691200.04), UploadBytes: u64(168800000), LatencyMS: f64(2.898374), JitterMS: f64(0.42)}, true, nil)
	if ok.Status != "complete" || !ok.Usable() || math.Abs(ok.DownBps-717691200.04) > 1 || ok.UpBytes != 168800000 || ok.LatencyMs != 2.898374 || ok.JitterMs != 0.42 || ok.Detail != "" {
		t.Fatalf("fastly = %+v", ok)
	}
	bad := speedResult("waveform", output.Instrumentation{Status: "error", StopReason: "measurement_error", DownloadBPS: f64(5)}, true, errors.New("uplink phase: maximum total payload bytes reached"))
	if bad.Status != "error" || bad.Usable() || bad.Detail != "uplink phase: maximum total payload bytes reached" || bad.StopReason != "measurement_error" {
		t.Fatalf("waveform = %+v", bad)
	}
	partial := speedResult("cloudflare", output.Instrumentation{Status: "partial", StopReason: "local_byte_budget", DownloadBPS: f64(2239086173.4)}, true, errors.New("local byte reservation budget exhausted"))
	if partial.Status != "partial" || !partial.Usable() || partial.StopReason != "local_byte_budget" {
		t.Fatalf("cloudflare partial = %+v", partial)
	}
	cut := speedResult("ookla", output.Instrumentation{Status: "running", DownloadBPS: f64(5)}, true, errors.New("connection reset"))
	if cut.Status != "error" || cut.Usable() || cut.Detail != "connection reset" {
		t.Fatalf("run without a final snapshot must be an error: %+v", cut)
	}
	if none := speedResult("mlab", output.Instrumentation{}, false, nil); none.Status != "error" || none.Detail != "No result reported" {
		t.Fatalf("no snapshots = %+v", none)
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

func TestSpeedTesterRunsProvidersInProcess(t *testing.T) {
	var ran []string
	record := func(name string, run func(context.Context, output.Sink) error) func(context.Context, output.Sink) error {
		return func(ctx context.Context, sink output.Sink) error {
			ran = append(ran, name)
			return run(ctx, sink)
		}
	}
	tester := NewSpeedTester([]speedtest.Provider{
		{Name: "fastly", Timeout: time.Minute, Run: record("fastly", fastlyComplete)},
		{Name: "waveform", Timeout: time.Minute, Run: record("waveform", waveformFailed)},
	}, time.Hour)
	if st := tester.Status(); !st.Enabled || st.HasRun || strings.Join(st.Providers, ",") != "fastly,waveform" {
		t.Fatalf("configured tester before its first run = %+v", st)
	}
	var recorded []SpeedRun
	tester.OnRun = func(r SpeedRun) { recorded = append(recorded, r) }
	run := tester.RunOnce(context.Background())
	if strings.Join(ran, ",") != "fastly,waveform" {
		t.Fatalf("ran = %v", ran)
	}
	if len(run.Results) != 2 || !run.Results[0].Usable() || run.Results[1].Usable() || run.At.IsZero() || run.Results[0].At.IsZero() {
		t.Fatalf("run = %+v", run)
	}
	if run.Results[0].Provider != "fastly" || run.Results[1].Detail != "uplink phase: maximum total payload bytes reached" {
		t.Fatalf("results = %+v", run.Results)
	}
	if len(recorded) != 1 {
		t.Fatalf("OnRun calls = %d", len(recorded))
	}
	st := tester.Status()
	if !st.HasRun || st.Running != "" || len(st.Latest.Results) != 2 {
		t.Fatalf("status = %+v", st)
	}
}

func TestSpeedTesterWaitsForInternetConnection(t *testing.T) {
	var calls, checks atomic.Int32
	var online atomic.Bool
	ran := make(chan SpeedRun, 1)
	tester := NewSpeedTester([]speedtest.Provider{{Name: "fastly", Timeout: time.Minute,
		Run: func(ctx context.Context, sink output.Sink) error {
			calls.Add(1)
			return fastlyComplete(ctx, sink)
		}}}, time.Hour)
	tester.FirstDelay, tester.Retry = time.Hour, 5*time.Millisecond
	tester.Online = func(context.Context) error {
		checks.Add(1)
		if online.Load() {
			return nil
		}
		return &net.DNSError{Err: "no such host", Name: "cli.speedtest.net", IsNotFound: true}
	}
	tester.OnRun = func(r SpeedRun) { ran <- r }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tester.Run(ctx)
	waitUntil(t, "scheduler start", func() bool { return !tester.Status().Next.IsZero() })

	if !tester.KickFirstRun() {
		t.Fatal("opening vitals before any connectivity check must start the first run")
	}
	waitUntil(t, "repeated offline checks", func() bool { return checks.Load() >= 3 })
	st := tester.Status()
	if st.Offline != "DNS lookup failed" || st.Running != "" || st.HasRun || calls.Load() != 0 {
		t.Fatalf("offline tester = %+v after %d provider runs, want no run and the waiting reason", st, calls.Load())
	}
	if tester.KickFirstRun() || tester.Status().Running != "" {
		t.Fatal("opening vitals while offline must not start a run")
	}

	online.Store(true)
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("no run once the connection returned")
	}
	if st := tester.Status(); st.Offline != "" || !st.HasRun || calls.Load() != 1 {
		t.Fatalf("after the connection returned = %+v, provider runs = %d", st, calls.Load())
	}
}

func TestSpeedTesterChecksProviderEndpoints(t *testing.T) {
	up, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	down, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := down.Addr().String()
	down.Close()

	ctx := context.Background()
	tester := NewSpeedTester([]speedtest.Provider{{Name: "a", Endpoint: refused}, {Name: "b", Endpoint: up.Addr().String()}}, time.Hour)
	if err := tester.Online(ctx); err != nil {
		t.Fatalf("one reachable provider endpoint must count as online: %v", err)
	}
	tester = NewSpeedTester([]speedtest.Provider{{Name: "a", Endpoint: refused}}, time.Hour)
	if err := tester.Online(ctx); err == nil {
		t.Fatal("a refused provider endpoint counted as online")
	}
}

func TestSpeedTesterTimesOutProvider(t *testing.T) {
	tester := NewSpeedTester([]speedtest.Provider{{Name: "mlab", Timeout: 20 * time.Millisecond,
		Run: func(ctx context.Context, sink output.Sink) error {
			sink.Snapshot(output.Instrumentation{Phase: output.PhaseDownload, Status: output.StatusRunning})
			<-ctx.Done()
			return ctx.Err()
		}}}, time.Hour)
	run := tester.RunOnce(context.Background())
	if len(run.Results) != 1 || run.Results[0].Status != "error" || run.Results[0].Detail != "Timed out after 20ms" {
		t.Fatalf("run = %+v", run)
	}
}
