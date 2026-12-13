package waveform

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// failAfterThroughputServer permits adaptive estimation and four active
// downloads, then terminates every active stream once throughput can be emitted.
func failAfterThroughputServer(t *testing.T) *httptest.Server {
	t.Helper()
	var estimationCalls atomic.Int64
	var activeCalls atomic.Int64
	var successfulActive atomic.Int64
	closeConnection := func(w http.ResponseWriter) {
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack synthetic active connection: %v", err)
			return
		}
		_ = connection.Close()
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n, _ := strconv.ParseInt(req.URL.Query().Get("bytes"), 10, 64)
		switch {
		case n == 0:
			return
		case n == 18000 && estimationCalls.Add(1) <= 6:
			time.Sleep(30 * time.Millisecond)
			_, _ = w.Write(make([]byte, n))
		default:
			call := activeCalls.Add(1)
			if call <= 4 {
				time.Sleep(time.Duration(call) * 10 * time.Millisecond)
				successfulActive.Add(1)
				_, _ = w.Write(make([]byte, n))
				return
			}
			for successfulActive.Load() < 4 {
				time.Sleep(time.Millisecond)
			}
			closeConnection(w)
		}
	}))
}

func TestByteBudgetStopAfterValidLoadedDataKeepsExactReason(t *testing.T) {
	const limit = int64(2 << 20)
	base := newMeasurementServer(t)
	defer base.Close()
	var activeCalls atomic.Int64
	var hasThroughput, hasLatency, sentLimit atomic.Bool
	workerHeld := make(chan struct{})
	var heldOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			n, _ := strconv.ParseInt(req.URL.Query().Get("bytes"), 10, 64)
			if n != 0 && n != 18000 {
				// Deterministically hold the first active worker in-flight before
				// response headers (so it holds no drainResponse read allowance)
				// until cancelWorkers() cancels its request after StopSnapshot.
				if activeCalls.Add(1) == 1 {
					heldOnce.Do(func() { close(workerHeld) })
					<-req.Context().Done()
					return
				}
				if hasThroughput.Load() && hasLatency.Load() && sentLimit.CompareAndSwap(false, true) {
					_, _ = w.Write(make([]byte, limit))
					return
				}
				time.Sleep(15 * time.Millisecond)
				_, _ = w.Write(make([]byte, n))
				return
			}
		}
		base.Config.Handler.ServeHTTP(w, req)
	}))
	defer server.Close()

	cfg := localMeasurementConfig(server.URL)
	cfg.maxTotalBytes = limit
	cfg.requestTimeout = 2 * time.Second
	cfg.timings.loaded = 2 * time.Second
	writer := mustTestWriter(t, "jsonl")
	writer.Out = measurementEventWriter(func(p []byte) (int, error) {
		var event struct{ Type, Phase string }
		if err := json.Unmarshal(p, &event); err != nil {
			return 0, err
		}
		if event.Phase == "downlink" {
			if event.Type == "throughput" {
				hasThroughput.Store(true)
			}
			if event.Type == "latency" {
				hasLatency.Store(true)
			}
		}
		return len(p), nil
	})
	runner, err := newRunner(cfg, newEventSink(writer, false))
	if err != nil {
		t.Fatal(err)
	}
	runner.configuredSource = sourceFastly
	runner.prober = newScriptedProber(func(latencySource, int, int) probeResult {
		return probeResult{Valid: true, ValueMS: 10}
	})

	type outcome struct{ phase *PhaseResult }
	done := make(chan outcome, 1)
	go func() { done <- outcome{phase: runner.runLoadedPhase(context.Background(), download)} }()

	select {
	case <-workerHeld:
	case <-time.After(2 * time.Second):
		t.Fatal("held active worker did not start")
	}

	var phase *PhaseResult
	select {
	case result := <-done:
		phase = result.phase
	case <-time.After(3 * time.Second):
		t.Fatal("byte-capped loaded phase did not settle")
	}
	if phase.StopReason != "max_total_bytes" || phase.Status != "partial" || phase.Valid {
		t.Fatalf("budget-stopped phase=%+v", phase)
	}
	if phase.LastEmittedBitsPerSecond == nil || phase.Statistics == nil || len(phase.LatencyPairs) == 0 {
		t.Fatalf("cap occurred before valid data: %+v", phase)
	}
	if phase.Stop.ActiveWorkers == 0 || phase.Stop.InFlightRequests == 0 {
		t.Fatalf("stop state was captured after joins instead of at cancellation: %+v", phase.Stop)
	}
	if runner.budget.total.Load() != runner.budget.max.Load() {
		t.Fatalf("actual payload=%d cap=%d", runner.budget.total.Load(), runner.budget.max.Load())
	}
}

type measurementEventWriter func([]byte) (int, error)

func (w measurementEventWriter) Write(p []byte) (int, error) { return w(p) }

func TestAllWorkersFailedAfterFirstThroughputIsPartialAndUngraded(t *testing.T) {
	server := failAfterThroughputServer(t)
	defer server.Close()
	config := localMeasurementConfig(server.URL)
	config.timings.loaded = time.Second // the worker-failure path must not wait for this
	runner, err := newRunner(config, newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	runner.configuredSource = sourceFastly
	runner.prober = newScriptedProber(func(latencySource, int, int) probeResult {
		return probeResult{Valid: true, ValueMS: 10}
	})
	phase := runner.runLoadedPhase(context.Background(), download)
	if phase.LastEmittedBitsPerSecond == nil || len(phase.ThroughputEmissions) == 0 {
		t.Fatalf("fault did not occur after first throughput: %+v", phase)
	}
	if phase.StopReason != "all_workers_failed" || phase.Status != "partial" || phase.Valid {
		t.Fatalf("post-throughput worker failure phase=%+v", phase)
	}
	if phase.ElapsedMS >= 900 {
		t.Fatalf("worker failure waited for loaded timer: %.3fms", phase.ElapsedMS)
	}

	result := syntheticResult()
	result.Status = "partial"
	result.Phases.Downlink = phase
	assessBufferbloat(result, defaultConfig())
	if result.Bufferbloat.Grade != nil || result.Bufferbloat.GradeUnavailableReason == nil {
		t.Fatalf("partial worker-failed run received a normal grade: %+v", result.Bufferbloat)
	}
}

func TestParentCancellationSurvivesPhaseCleanup(t *testing.T) {
	server := newMeasurementServer(t)
	defer server.Close()
	runner, err := newRunner(localMeasurementConfig(server.URL), newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	runner.prober = newScriptedProber(func(latencySource, int, int) probeResult {
		return probeResult{Valid: true, ValueMS: 10}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var result *RunResult
	var runErr error
	go func() {
		defer close(done)
		result, runErr = runner.Run(ctx)
	}()
	time.Sleep(30 * time.Millisecond) // unloaded has completed or estimation is active
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled run did not settle")
	}
	if !errors.Is(runErr, context.Canceled) {
		t.Fatalf("run error %T %v does not preserve context.Canceled", runErr, runErr)
	}
	if result == nil || result.Status != "partial" || result.Bufferbloat.Grade != nil || result.Bufferbloat.SelectedIncreaseMS != nil || result.Bufferbloat.SelectedDirection != "" {
		t.Fatalf("cancelled result=%+v", result)
	}
}

func TestLoadedPhaseCancellationDuringLatencyDrainKeepsRootStopReason(t *testing.T) {
	server := newMeasurementServer(t)
	defer server.Close()
	cfg := localMeasurementConfig(server.URL)
	cfg.timings.loaded = 25 * time.Millisecond
	cfg.timings.latencyInterval = 5 * time.Millisecond

	r, err := newRunner(cfg, newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	r.configuredSource = sourceFastly
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var probeCount atomic.Int64
	prober := newScriptedProber(func(latencySource, int, int) probeResult {
		return probeResult{Valid: true, ValueMS: 10}
	})
	prober.hook = func(probeCtx context.Context, _ latencySource, _ int, _ int) {
		// Allow probe #1 to complete so phase.Statistics is valid, then hold
		// probe #2 until sampleLatency's phaseTimer cancels probeCtx; cancel
		// the parent ctx right before returning while runLoadedPhase waits on
		// <-latencyDone.
		if probeCount.Add(1) == 2 {
			<-probeCtx.Done()
			cancel()
		}
	}
	r.prober = prober

	phase := r.runLoadedPhase(ctx, download)
	if phase.StopReason != "cancelled" || phase.Status != "partial" || phase.Valid {
		t.Fatalf("cancellation during latency drain lost root stop reason: %+v", phase)
	}
}

func TestEstimateDirectionCancelsImmediatelyOnBudgetStop(t *testing.T) {
	probeEntered := make(chan struct{})
	var enteredOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n, _ := strconv.ParseInt(req.URL.Query().Get("bytes"), 10, 64)
		if n == 0 {
			_, _ = w.Write(nil)
			return
		}
		enteredOnce.Do(func() { close(probeEntered) })
		select {
		case <-req.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()

	cfg := localMeasurementConfig(server.URL)
	cfg.requestTimeout = 5 * time.Second
	cfg.maxDuration = 5 * time.Second
	r, err := newRunner(cfg, newEventSink(mustTestWriter(t, "json"), false))
	if err != nil {
		t.Fatal(err)
	}
	phase := newPhase("downlink")
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := r.estimateDirection(context.Background(), phase, download)
		done <- err
	}()
	select {
	case <-probeEntered:
	case <-time.After(time.Second):
		t.Fatal("estimation probe did not start")
	}
	r.budget.stopOnce.Do(func() { close(r.budget.stop) })
	select {
	case err := <-done:
		if !errors.Is(err, errMaxTotalBytes) {
			t.Fatalf("estimateDirection err=%v, want errMaxTotalBytes", err)
		}
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Fatalf("estimateDirection did not cancel promptly on budget stop: %v", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatal("estimateDirection hung after budget.stop closed")
	}
}

func TestLoadedCollectorStampsMonotonicBytePairsUnderLock(t *testing.T) {
	phase := newPhase("downlink")
	sink := newEventSink(mustTestWriter(t, "json"), false)
	collector := newLoadedCollector(phase, 0, sink, newErrorLog(sink))
	base := time.Unix(1_700_000_000, 0).UTC()
	step := 0
	collector.now = func() time.Time {
		step++
		return base.Add(time.Duration(step) * 10 * time.Millisecond)
	}
	// Pass out-of-order TransferRecord.CompletedAt timestamps; Add must ignore
	// them and stamp monotonically inside c.mu.
	collector.Add(TransferRecord{Direction: download, RequestedBytes: 100, ActualDownloadBytes: 90, CompletedAt: base.Add(time.Hour)})
	collector.Add(TransferRecord{Direction: download, RequestedBytes: 100, ActualDownloadBytes: 95, CompletedAt: base.Add(-time.Hour)})
	collector.Add(TransferRecord{Direction: download, RequestedBytes: 100, ActualDownloadBytes: 100, CompletedAt: base.Add(-2 * time.Hour)})

	if len(phase.RequestedBytePairs) != 3 || len(phase.ActualBytePairs) != 3 {
		t.Fatalf("pairs=%v actual=%v", phase.RequestedBytePairs, phase.ActualBytePairs)
	}
	for i := 0; i < 3; i++ {
		wantMS := base.Add(time.Duration(i+1) * 10 * time.Millisecond).UnixMilli()
		if phase.RequestedBytePairs[i][0] != wantMS || phase.ActualBytePairs[i][0] != wantMS {
			t.Fatalf("pair %d timestamp req=%d actual=%d, want %d", i, phase.RequestedBytePairs[i][0], phase.ActualBytePairs[i][0], wantMS)
		}
	}
	if phase.LastEmittedBitsPerSecond == nil || *phase.LastEmittedBitsPerSecond <= 0 {
		t.Fatalf("expected valid throughput emission from monotonic lock timestamps, got %v", phase.LastEmittedBitsPerSecond)
	}
}

func TestJSONLEmitsPhaseEventsOnEstimationFailureAndSkippedPhases(t *testing.T) {
	decodePhaseEvents := func(t *testing.T, buf *bytes.Buffer) map[string]PhaseResult {
		t.Helper()
		phases := make(map[string]PhaseResult)
		scanner := bufio.NewScanner(buf)
		scanner.Buffer(make([]byte, 1024), 4<<20)
		for scanner.Scan() {
			var env struct {
				Type  string          `json:"type"`
				Phase string          `json:"phase"`
				Data  json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
				t.Fatalf("invalid jsonl event %q: %v", scanner.Text(), err)
			}
			if env.Type == "phase" {
				var phase PhaseResult
				if err := json.Unmarshal(env.Data, &phase); err != nil {
					t.Fatalf("invalid phase payload: %v", err)
				}
				phases[env.Phase] = phase
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		return phases
	}

	t.Run("source selection failure skips all phases", func(t *testing.T) {
		var out bytes.Buffer
		writer := mustTestWriter(t, "jsonl")
		writer.Out = &out
		cfg := defaultConfig()
		cfg.latencySource = sourceAuto
		r, err := newRunner(cfg, newEventSink(writer, false))
		if err != nil {
			t.Fatal(err)
		}
		failingProber := newScriptedProber(func(latencySource, int, int) probeResult {
			return probeResult{Err: errors.New("synthetic warmup failure")}
		})
		r.prober = failingProber
		r.selector = &selector{prober: failingProber}
		if _, err := r.Run(context.Background()); err == nil {
			t.Fatal("expected selection error")
		}
		phases := decodePhaseEvents(t, &out)
		for _, name := range []string{"unloaded", "downlink", "uplink"} {
			p, ok := phases[name]
			if !ok || p.Status != "skipped" || p.StopReason != "source_selection_failed" {
				t.Fatalf("missing/invalid skipped phase event for %s: found=%v phase=%+v", name, ok, p)
			}
		}
	})

	t.Run("estimation failure emits phase event", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodGet {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = conn.Close()
				}
				return
			}
			_, _ = io.Copy(io.Discard, req.Body)
			_, _ = w.Write([]byte("ok"))
		}))
		defer server.Close()

		var out bytes.Buffer
		writer := mustTestWriter(t, "jsonl")
		writer.Out = &out
		cfg := localMeasurementConfig(server.URL)
		cfg.downloadOnly = true
		r, err := newRunner(cfg, newEventSink(writer, false))
		if err != nil {
			t.Fatal(err)
		}
		r.prober = newScriptedProber(func(latencySource, int, int) probeResult {
			return probeResult{Valid: true, ValueMS: 10}
		})
		if _, err := r.Run(context.Background()); err == nil {
			t.Fatal("expected estimation failure")
		}
		phases := decodePhaseEvents(t, &out)
		p, ok := phases["downlink"]
		if !ok || p.Status != "partial" || p.StopReason != "all_workers_failed" {
			t.Fatalf("missing/invalid estimation failure phase event: found=%v phase=%+v", ok, p)
		}
	})

	t.Run("byte budget failure emits estimation and skipped uplink phase events", func(t *testing.T) {
		server := newMeasurementServer(t)
		defer server.Close()
		var out bytes.Buffer
		writer := mustTestWriter(t, "jsonl")
		writer.Out = &out
		cfg := localMeasurementConfig(server.URL)
		cfg.maxTotalBytes = 1000
		r, err := newRunner(cfg, newEventSink(writer, false))
		if err != nil {
			t.Fatal(err)
		}
		r.prober = newScriptedProber(func(latencySource, int, int) probeResult {
			return probeResult{Valid: true, ValueMS: 10}
		})
		if _, err := r.Run(context.Background()); !errors.Is(err, errMaxTotalBytes) {
			t.Fatalf("err=%v, want errMaxTotalBytes", err)
		}
		phases := decodePhaseEvents(t, &out)
		if p, ok := phases["downlink"]; !ok || p.StopReason != "max_total_bytes" {
			t.Fatalf("missing/invalid downlink budget phase event: found=%v phase=%+v", ok, p)
		}
		if p, ok := phases["uplink"]; !ok || p.Status != "skipped" || p.StopReason != "max_total_bytes" {
			t.Fatalf("missing/invalid skipped uplink phase event: found=%v phase=%+v", ok, p)
		}
	})

	t.Run("cancelled context emits skipped loaded phase events", func(t *testing.T) {
		var out bytes.Buffer
		writer := mustTestWriter(t, "jsonl")
		writer.Out = &out
		cfg := localMeasurementConfig("http://127.0.0.1")
		r, err := newRunner(cfg, newEventSink(writer, false))
		if err != nil {
			t.Fatal(err)
		}
		r.prober = newScriptedProber(func(latencySource, int, int) probeResult {
			return probeResult{Valid: true, ValueMS: 10}
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := r.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v, want context.Canceled", err)
		}
		phases := decodePhaseEvents(t, &out)
		for _, name := range []string{"downlink", "uplink"} {
			if p, ok := phases[name]; !ok || p.Status != "skipped" || p.StopReason != "cancelled" {
				t.Fatalf("missing/invalid cancelled skipped phase %s: found=%v phase=%+v", name, ok, p)
			}
		}
	})
}

func TestRunnerUplinkPayloadLimitAfterValidMeasurements(t *testing.T) {
	const limit = 8 << 20
	base := newMeasurementServer(t)
	defer base.Close()
	var uplinkSampled, sentLimit, shareAttempted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/test-results" {
			shareAttempted.Store(true)
			return
		}
		if req.Method == http.MethodPost && uplinkSampled.Load() && sentLimit.CompareAndSwap(false, true) {
			_, _ = io.Copy(io.Discard, req.Body)
			_, _ = w.Write(make([]byte, limit))
			return
		}
		base.Config.Handler.ServeHTTP(w, req)
	}))
	defer server.Close()

	c := localMeasurementConfig(server.URL)
	c.maxTotalBytes = limit
	c.timings.loaded = 300 * time.Millisecond
	writer := mustTestWriter(t, "jsonl")
	writer.Out = measurementEventWriter(func(p []byte) (int, error) {
		var event struct{ Type, Phase string }
		if err := json.Unmarshal(p, &event); err != nil {
			return 0, err
		}
		if event.Type == "latency" && event.Phase == "uplink" {
			uplinkSampled.Store(true)
		}
		return len(p), nil
	})
	runner, err := newRunner(c, newEventSink(writer, false))
	if err != nil {
		t.Fatal(err)
	}
	result, err := runner.Run(context.Background())
	if !errors.Is(err, errMaxTotalBytes) || result.Status != "partial" || result.Bufferbloat.Grade != nil {
		t.Fatalf("budget-limited run status=%q grade=%v err=%v", result.Status, result.Bufferbloat.Grade, err)
	}
	if !phaseCompleted(result.Phases.Unloaded) || !phaseCompleted(result.Phases.Downlink) {
		t.Fatal("unloaded and downlink phases did not complete")
	}
	up := result.Phases.Uplink
	if up == nil || up.Valid || up.Status != "partial" || up.StopReason != "max_total_bytes" || up.Statistics == nil || up.LastEmittedBitsPerSecond == nil || result.Bufferbloat.UploadIncreaseMS == nil || result.Budgets.ActualPayloadBytes != limit {
		t.Fatalf("incomplete uplink diagnostics: uplink=%+v budget=%+v", up, result.Budgets)
	}
	if result.Share.Status != "disabled" || shareAttempted.Load() {
		t.Fatalf("run published its result: %+v", result.Share)
	}
}

func TestRefusedTransfersStopThePhaseWithTheirReason(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		refuseAfter  time.Duration // healthy loaded time before every transfer is refused; <0 refuses at once
		reason       string
		wantEmission bool
	}{
		{"rate limited during estimation", http.StatusTooManyRequests, -1, "rate_limited", false},
		{"challenged during estimation", http.StatusForbidden, -1, "http_status", false},
		{"rate limited while loaded", http.StatusTooManyRequests, 200 * time.Millisecond, "rate_limited", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var estimationCalls, refused atomic.Int64
			var activeStart atomic.Pointer[time.Time]
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				n, _ := strconv.ParseInt(req.URL.Query().Get("bytes"), 10, 64)
				switch {
				case n == 0:
					return
				case tc.refuseAfter >= 0 && n == 18000 && estimationCalls.Add(1) <= 6:
					time.Sleep(30 * time.Millisecond)
					_, _ = w.Write(make([]byte, n))
				case tc.refuseAfter >= 0 && healthy(&activeStart, tc.refuseAfter):
					time.Sleep(10 * time.Millisecond)
					_, _ = w.Write(make([]byte, n))
				default:
					refused.Add(1)
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte("refused"))
				}
			}))
			defer server.Close()
			config := localMeasurementConfig(server.URL)
			config.timings.loaded = 5 * time.Second // refusals, not the window, must end the phase
			runner, err := newRunner(config, newEventSink(mustTestWriter(t, "json"), false))
			if err != nil {
				t.Fatal(err)
			}
			runner.configuredSource = sourceFastly
			runner.prober = newScriptedProber(func(latencySource, int, int) probeResult {
				return probeResult{Valid: true, ValueMS: 10}
			})
			phase := runner.runLoadedPhase(context.Background(), download)
			if phase.StopReason != tc.reason || phase.Status != "partial" || phase.Valid {
				t.Fatalf("phase status=%s reason=%s, want partial %s", phase.Status, phase.StopReason, tc.reason)
			}
			if got := phase.LastEmittedBitsPerSecond != nil; got != tc.wantEmission {
				t.Fatalf("throughput emitted=%v, want %v", got, tc.wantEmission)
			}
			if phase.ElapsedMS >= 4000 {
				t.Fatalf("refusals waited for the loaded window: %.0fms", phase.ElapsedMS)
			}
			if n := refused.Load(); n > adaptiveStreams {
				t.Fatalf("%d refused requests; each stream must stop at its first refusal", n)
			}
		})
	}
}

func healthy(start *atomic.Pointer[time.Time], window time.Duration) bool {
	now := time.Now()
	start.CompareAndSwap(nil, &now)
	return time.Since(*start.Load()) < window
}
