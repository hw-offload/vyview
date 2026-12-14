package wan

import (
	"context"
	"errors"
	"math"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mihakralj/vyview/internal/speedtest"
	"github.com/mihakralj/vyview/internal/speedtest/output"
)

func TestSpeedTesterInitialSweepCooldownAndRotation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		names := []string{"ookla", "fast", "mlab", "cloudflare", "fastly", "apple"}
		providers := speedtest.Defaults()
		var mu sync.Mutex
		var starts []string
		var completed []SpeedRun
		snapshot := func() ([]string, []SpeedRun) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(starts), slices.Clone(completed)
		}
		for i := range providers {
			name := providers[i].Name
			providers[i].Run = func(ctx context.Context, sink output.Sink) error {
				mu.Lock()
				starts = append(starts, name)
				mu.Unlock()
				time.Sleep(10 * time.Second)
				if name == "fast" {
					return errors.New("provider unavailable")
				}
				return fastlyComplete(ctx, sink)
			}
		}
		tester := NewSpeedTester(providers, time.Hour)
		tester.FirstDelay, tester.InitialSweep, tester.Online = 0, true, nil
		tester.OnRun = func(r SpeedRun) {
			mu.Lock()
			completed = append(completed, r)
			mu.Unlock()
		}
		start := time.Now()
		go tester.Run(ctx)
		for i, name := range names {
			synctest.Wait()
			started, _ := snapshot()
			if len(started) != i+1 || started[i] != name || tester.Status().Running != name {
				t.Fatalf("initial run %d: started %v, state %+v", i, started, tester.Status())
			}
			time.Sleep(10 * time.Second)
			synctest.Wait()
			_, runs := snapshot()
			if len(runs) != i+1 {
				t.Fatalf("completed %d runs, want %d", len(runs), i+1)
			}
			if i == 0 && !runs[0].At.Equal(start) {
				t.Fatalf("first run started at %s, want immediately at %s", runs[0].At, start)
			}
			if i > 0 && runs[i].At.Sub(runs[i-1].Done) != 2*time.Minute {
				t.Fatalf("cooldown = %s, want 2m", runs[i].At.Sub(runs[i-1].Done))
			}
			gap, nextName := 2*time.Minute, "ookla"
			if i < len(names)-1 {
				nextName = names[i+1]
			} else {
				gap = time.Hour
			}
			st := tester.Status()
			wantNext := runs[i].Done.Add(gap)
			if !st.Next.Equal(wantNext) || !st.Upcoming[nextName].Equal(wantNext) || st.Initializing != (i < len(names)-1) {
				t.Fatalf("next run after %s: %+v, want %s at %s", name, st, nextName, wantNext)
			}
			if tester.KickFirstRun() {
				t.Fatal("opening Vitals must not bypass the cooldown")
			}
			time.Sleep(gap - time.Second)
			synctest.Wait()
			started, _ = snapshot()
			if len(started) != i+1 {
				t.Fatalf("provider started before cooldown elapsed: %v", started)
			}
			time.Sleep(time.Second)
		}
		synctest.Wait()
		started, runs := snapshot()
		if len(started) != len(names)+1 || started[len(names)] != "ookla" || runs[1].Results[0].Status != "error" {
			t.Fatalf("failed provider must advance and normal rotation resume: started %v, runs %+v", started, runs)
		}
		if due := tester.Status().Due["mlab"]; due.Before(runs[2].At.Add(6 * time.Hour)) {
			t.Fatalf("initial sweep bypassed M-Lab's minimum interval: %s", due)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		_, runs = snapshot()
		if next := tester.Status().Next; !next.Equal(runs[len(names)].At.Add(time.Hour)) {
			t.Fatalf("normal cadence changed: next %s after run %+v", next, runs[len(names)])
		}
	})
}

func TestSpeedTesterSeedsNewAppleWithRetainedHistory(t *testing.T) {
	providers := speedtest.Defaults()
	for i := range providers {
		providers[i].Run = fastlyComplete
	}
	tester := NewSpeedTester(providers, time.Hour)
	for _, p := range providers {
		if p.Name != "apple" {
			tester.RanAt(p.Name, time.Now().Add(-time.Hour))
		}
	}
	run := tester.RunOnce(context.Background())
	if len(run.Results) != 1 || run.Results[0].Provider != "apple" {
		t.Fatalf("new provider must get the first slot without resetting history: %+v", run)
	}
	if next := tester.RunOnce(context.Background()); len(next.Results) != 1 || next.Results[0].Provider != "ookla" {
		t.Fatalf("rotation must resume after seeding Apple: %+v", next)
	}
}

func TestSpeedTesterInitialSweepWaitsOfflineAndCancelsCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var calls atomic.Int32
		run := func(ctx context.Context, sink output.Sink) error {
			calls.Add(1)
			return fastlyComplete(ctx, sink)
		}
		tester := NewSpeedTester([]speedtest.Provider{{Name: "first", Run: run}, {Name: "second", Run: run}}, time.Hour)
		tester.FirstDelay, tester.InitialSweep = 0, true
		var online atomic.Bool
		tester.Online = func(context.Context) error {
			if !online.Load() {
				return errors.New("offline")
			}
			return nil
		}
		go tester.Run(ctx)
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls.Load() != 0 || tester.Status().Offline == "" || tester.KickFirstRun() {
			t.Fatal("initial sweep must wait for internet")
		}
		online.Store(true)
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls.Load() != 1 || tester.Status().Latest.Results[0].Provider != "first" {
			t.Fatal("internet recovery must start the first provider")
		}
		time.Sleep(time.Minute)
		cancel()
		synctest.Wait()
		time.Sleep(time.Hour)
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatal("canceled cooldown started another provider")
		}
	})
}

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
	first := tester.RunOnce(context.Background())
	second := tester.RunOnce(context.Background())
	if strings.Join(ran, ",") != "fastly,waveform" {
		t.Fatalf("each run measures one provider, in turn: ran %v", ran)
	}
	if len(first.Results) != 1 || !first.Results[0].Usable() || first.At.IsZero() || first.Results[0].At.IsZero() {
		t.Fatalf("first run = %+v", first)
	}
	if len(second.Results) != 1 || second.Results[0].Usable() || second.Results[0].Detail != "uplink phase: maximum total payload bytes reached" {
		t.Fatalf("second run = %+v", second)
	}
	if len(recorded) != 2 {
		t.Fatalf("OnRun calls = %d", len(recorded))
	}
	st := tester.Status()
	if !st.HasRun || st.Running != "" || len(st.Recent) != 2 || st.Recent["fastly"].Provider != "fastly" || st.Last["waveform"].IsZero() {
		t.Fatalf("status = %+v", st)
	}
}

func TestSpeedTesterRotatesOneProviderPerSlot(t *testing.T) {
	var ran []string
	record := func(name string) func(context.Context, output.Sink) error {
		return func(ctx context.Context, sink output.Sink) error {
			ran = append(ran, name)
			return fastlyComplete(ctx, sink)
		}
	}
	tester := NewSpeedTester([]speedtest.Provider{
		{Name: "a", Run: record("a")},
		{Name: "b", Run: record("b")},
		{Name: "c", Run: record("c")},
	}, time.Hour)
	tester.RanAt("b", time.Now().Add(-48*time.Hour))
	for range 4 {
		tester.RunOnce(context.Background())
	}
	if strings.Join(ran, ",") != "a,c,b,a" {
		t.Fatalf("never-run providers go first, then the one waiting longest: ran %v", ran)
	}

	next := time.Now().Add(10 * time.Minute)
	tester.mu.Lock()
	tester.status.Next = next
	tester.mu.Unlock()
	up := tester.Status().Upcoming
	want := map[string]time.Time{"c": next, "b": next.Add(time.Hour), "a": next.Add(2 * time.Hour)}
	for name, at := range want {
		if !up[name].Equal(at) {
			t.Fatalf("upcoming %s = %v, want %v (all: %v)", name, up[name], at, up)
		}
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

func TestSpeedTesterSpacesProvidersWithMinInterval(t *testing.T) {
	var ran []string
	record := func(name string) func(context.Context, output.Sink) error {
		return func(ctx context.Context, sink output.Sink) error {
			ran = append(ran, name)
			return fastlyComplete(ctx, sink)
		}
	}
	tester := NewSpeedTester([]speedtest.Provider{
		{Name: "ookla", Run: record("ookla")},
		{Name: "mlab", MinInterval: time.Hour, Run: record("mlab")},
	}, time.Minute)
	var recorded []SpeedRun
	tester.OnRun = func(r SpeedRun) { recorded = append(recorded, r) }

	start := time.Now()
	for range 3 {
		tester.RunOnce(context.Background())
	}
	if strings.Join(ran, ",") != "ookla,mlab,ookla" {
		t.Fatalf("mlab must wait MinInterval between runs: ran %v", ran)
	}
	due := tester.Status().Due["mlab"]
	if due.Before(start.Add(time.Hour)) || due.After(time.Now().Add(3*time.Hour/2)) {
		t.Fatalf("mlab due %v, want MinInterval plus up to half of it after %v", due, start)
	}

	ran = nil
	only := NewSpeedTester([]speedtest.Provider{tester.Providers[1]}, time.Minute)
	only.OnRun = func(r SpeedRun) { recorded = append(recorded, r) }
	only.RanAt("mlab", time.Now().Add(-time.Minute))
	n := len(recorded)
	if run := only.RunOnce(context.Background()); len(run.Results) != 0 || len(recorded) != n || len(ran) != 0 {
		t.Fatalf("a run restored from history must count toward MinInterval: ran %v, run %+v", ran, run)
	}
	only.RanAt("mlab", time.Now().Add(-2*time.Hour))
	only.RunOnce(context.Background())
	if strings.Join(ran, ",") != "mlab" {
		t.Fatalf("mlab past its MinInterval runs: ran %v", ran)
	}
}
