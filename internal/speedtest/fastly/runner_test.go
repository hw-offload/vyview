package fastly

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

func runTestMeasurement(cfg Config) *runState {
	client, err := newProtocolClient(cfg, "test")
	if err != nil {
		panic(err)
	}
	writer, _ := shared.New("human", io.Discard, io.Discard)
	events := newEventOutput(writer)
	run := newRunner(cfg, client, events, "test", "native", time.Now())
	return run.run(context.Background())
}

func TestRunNativeSequenceTotalsAndRedaction(t *testing.T) {
	service := newMockService(t)
	state := runTestMeasurement(smallServiceConfig(service))
	if state.runErr != nil || state.result.Status != "completed" || state.result.Stop.Reason != "completed" {
		t.Fatalf("run = status %s stop %#v err %v", state.result.Status, state.result.Stop, state.runErr)
	}
	if state.result.Download == nil || state.result.Upload == nil || state.result.Download.P90 == nil || state.result.Upload.P90 == nil {
		t.Fatalf("missing native direction paths: %#v", state.result)
	}
	if state.result.Meta == nil || state.result.Meta.IP != "" || state.result.Meta.ASN != 0 || state.result.Meta.Coordinates != nil || state.result.Meta.Store != "" {
		t.Fatalf("caller metadata was not redacted: %#v", state.result.Meta)
	}
	if state.result.Meta.POP.Code != "SYN" || state.result.Privacy.ClientMetadata != "redacted" {
		t.Fatalf("POP/redaction state = %#v %#v", state.result.Meta.POP, state.result.Privacy)
	}
	if state.result.Counters.PlannedBytes.Combined != 200_000 || state.result.Counters.AttemptedBytes.Combined != 200_000 || state.result.Counters.ActualBytes.Combined != 200_000 {
		t.Fatalf("byte counters = %#v", state.result.Counters)
	}
	if state.result.Counters.Transfers.Planned != 2 || state.result.Counters.Transfers.Succeeded != 2 || state.result.Counters.Transfers.Failed != 0 {
		t.Fatalf("transfer counters = %#v", state.result.Counters.Transfers)
	}
	if state.result.PacketLoss != nil || state.result.PacketLossStatus != "unsupported" {
		t.Fatal("packet loss must remain unsupported")
	}

	var transfers []string
	var loadedDirections = map[string]bool{}
	for _, sample := range state.pingSamples {
		if sample.Kind == "loaded" {
			loadedDirections[sample.Direction] = true
		}
	}
	for _, call := range service.callSnapshot() {
		if strings.Contains(call, "/down") || strings.Contains(call, "/up") {
			transfers = append(transfers, call)
		}
		if strings.Contains(call, "/start") || strings.Contains(call, "/finish") || strings.Contains(call, "/share") {
			t.Fatalf("default telemetry/share request occurred: %s", call)
		}
	}
	if len(transfers) != 2 || !strings.Contains(transfers[0], "/down") || !strings.Contains(transfers[1], "/up") {
		t.Fatalf("transfer order = %#v", transfers)
	}
	if !loadedDirections["download"] || !loadedDirections["upload"] {
		t.Fatalf("loaded direction isolation missing: %#v", loadedDirections)
	}
}

func TestByteBudgetStopsBeforeNextTransfer(t *testing.T) {
	service := newMockService(t)
	cfg := smallServiceConfig(service)
	cfg.MaxTotalBytes = 100_000
	state := runTestMeasurement(cfg)
	if state.result.Stop.Reason != "byte_budget" || !state.result.Stop.HardeningTriggered || state.result.Stop.Direction != "upload" {
		t.Fatalf("stop = %#v", state.result.Stop)
	}
	if state.result.Counters.AttemptedBytes.Combined != 100_000 || state.result.Counters.ActualBytes.Download != 100_000 || state.result.Counters.ActualBytes.Upload != 0 {
		t.Fatalf("counters = %#v", state.result.Counters)
	}
	for _, call := range service.callSnapshot() {
		if strings.Contains(call, "/up") {
			t.Fatalf("upload started despite byte budget: %s", call)
		}
	}
}

func TestFailureBudgetHasNoRetries(t *testing.T) {
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta":
			_, _ = w.Write(validMetadataJSON(t))
		case "/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			downloads.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := defaultConfig()
	five := 5
	cfg.BaseURL = server.URL
	cfg.AllowHTTP = true
	cfg.Client = server.Client()
	cfg.Iterations = &five
	cfg.LatencySamples = 1
	cfg.MaxPayloadSize = 100_000
	cfg.MaxFailures = 2
	derivePlans(&cfg, true, false)
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + failureBytePadding
	state := runTestMeasurement(cfg)
	if downloads.Load() != 2 || state.result.Stop.Reason != "failure_budget" || state.result.Counters.Transfers.Failed != 2 {
		t.Fatalf("downloads=%d stop=%#v counters=%#v", downloads.Load(), state.result.Stop, state.result.Counters.Transfers)
	}
	if state.result.Download == nil || state.result.Download.P90 != nil || state.result.Download.Sizes[0].Samples != 0 || !state.result.Download.Sizes[0].Skipped {
		t.Fatalf("failed direction summary = %#v", state.result.Download)
	}
}

func TestPerRequestTimeoutStopsActiveIO(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta":
			_, _ = w.Write(validMetadataJSON(t))
		case "/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			w.Header().Set("Content-Length", "100000")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := defaultConfig()
	one := 1
	cfg.BaseURL = server.URL
	cfg.AllowHTTP = true
	cfg.Client = server.Client()
	cfg.Iterations = &one
	cfg.LatencySamples = 1
	cfg.MaxPayloadSize = 100_000
	cfg.Timeout = 50 * time.Millisecond
	cfg.MaxDuration = 5 * time.Second
	derivePlans(&cfg, true, false)
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + failureBytePadding
	started := time.Now()
	state := runTestMeasurement(cfg)
	if state.result.Stop.Reason != "request_timeout" || state.result.Counters.Transfers.Failed != 1 {
		t.Fatalf("timeout stop=%#v counters=%#v", state.result.Stop, state.result.Counters.Transfers)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("request timeout did not interrupt I/O promptly")
	}
}

func TestMaxDurationAbortsMetadata(t *testing.T) {
	var pings atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ping" {
			pings.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	cfg := serviceConfig(&mockService{server: server})
	cfg.Timeout = 5 * time.Second
	cfg.MaxDuration = 50 * time.Millisecond
	state := runTestMeasurement(cfg)
	if state.result.Stop.Reason != "max_duration" || state.result.Meta != nil || pings.Load() != 0 {
		t.Fatalf("max-duration result stop=%#v meta=%#v pings=%d", state.result.Stop, state.result.Meta, pings.Load())
	}
	if !errors.Is(state.runErr, context.DeadlineExceeded) {
		t.Fatalf("max-duration error = %v, want context.DeadlineExceeded", state.runErr)
	}
}

func TestCancellationStopsRequestsAndProducesResult(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	started := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/meta":
			_, _ = w.Write(validMetadataJSON(t))
		case "/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/start":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			w.Header().Set("Content-Length", "100000")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, 1))
			w.(http.Flusher).Flush()
			once.Do(func() { close(started) })
			<-r.Context().Done()
		case "/finish", "/share":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := defaultConfig()
	one := 1
	cfg.BaseURL = server.URL
	cfg.AllowHTTP = true
	cfg.Client = server.Client()
	cfg.Iterations = &one
	cfg.LatencySamples = 1
	cfg.MaxPayloadSize = 100_000
	derivePlans(&cfg, true, false)
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + failureBytePadding
	client, _ := newProtocolClient(cfg, "test")
	writer, _ := shared.New("json", io.Discard, io.Discard)
	run := newRunner(cfg, client, newEventOutput(writer), "test", "native", time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *runState, 1)
	go func() { done <- run.run(ctx) }()
	select {
	case <-started:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("download did not start")
	}
	var state *runState
	select {
	case state = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not abort active download")
	}
	if !state.result.Canceled || state.result.Status != "canceled" || state.result.Stop.Reason != "canceled" {
		t.Fatalf("cancellation result = status %s stop %#v", state.result.Status, state.result.Stop)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, call := range calls {
		if call == "/finish" || call == "/share" {
			t.Fatalf("post-cancellation upstream request %s", call)
		}
	}
}

type callbackWriter struct {
	onWrite func([]byte) error
}

func (w *callbackWriter) Write(p []byte) (int, error) {
	if w.onWrite != nil {
		if err := w.onWrite(p); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func TestActiveOvershootAndFailedActiveTimeSemantics(t *testing.T) {
	previousBudget := activeTimeBudget
	activeTimeBudget = 80 * time.Millisecond
	t.Cleanup(func() { activeTimeBudget = previousBudget })

	var mu sync.Mutex
	var requestedBytes []string
	var attempt atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta":
			_, _ = w.Write(validMetadataJSON(t))
		case "/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			mu.Lock()
			requestedBytes = append(requestedBytes, r.URL.Query().Get("bytes"))
			mu.Unlock()
			n := attempt.Add(1)
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-r.Context().Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if n == 1 {
				// Exceeds 80ms budget, but fails -> must contribute 0 active time.
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			// Attempt 2 succeeds and overshoots 80ms budget -> next class must be skipped.
			w.Header().Set("Content-Length", "100000")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte{0x55}, 100_000))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg := defaultConfig()
	cfg.BaseURL = server.URL
	cfg.AllowHTTP = true
	cfg.Client = server.Client()
	cfg.LatencySamples = 1
	cfg.MaxFailures = 8
	cfg.Download = []SizePlan{
		{Bytes: 100_000, Iterations: 2},
		{Bytes: 1_000_000, Iterations: 1},
	}
	cfg.Upload = []SizePlan{}
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + failureBytePadding

	state := runTestMeasurement(cfg)
	if state.runErr != nil || state.result.Status != "completed" {
		t.Fatalf("run = status %s stop %#v err %v", state.result.Status, state.result.Stop, state.runErr)
	}
	if state.result.Counters.Transfers.Failed != 1 || state.result.Counters.Transfers.Succeeded != 1 {
		t.Fatalf("transfer counters = %#v, want 1 failed and 1 succeeded", state.result.Counters.Transfers)
	}
	if state.result.Download == nil || len(state.result.Download.Sizes) != 2 {
		t.Fatalf("download summary = %#v", state.result.Download)
	}
	if state.result.Download.Sizes[0].Samples != 1 || state.result.Download.Sizes[0].Skipped {
		t.Fatalf("first class = %#v, want 1 sample and not skipped", state.result.Download.Sizes[0])
	}
	if state.result.Download.Sizes[1].Samples != 0 || !state.result.Download.Sizes[1].Skipped {
		t.Fatalf("second class = %#v, want 0 samples and skipped after overshoot", state.result.Download.Sizes[1])
	}
	if state.result.Download.ActiveMS <= 80 {
		t.Fatalf("active_ms = %v, want > 80ms from overshooting successful attempt", state.result.Download.ActiveMS)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requestedBytes) != 2 || requestedBytes[0] != "100000" || requestedBytes[1] != "100000" {
		t.Fatalf("requested bytes = %#v, want two 100000 attempts and zero 1000000 attempts", requestedBytes)
	}
}

func TestJSONLWriterConcurrentSamplesAreWholeLines(t *testing.T) {
	var output bytes.Buffer
	writer, _ := shared.New("jsonl", &output, io.Discard)
	events := newEventOutput(writer)
	var group sync.WaitGroup
	for index := 0; index < 20; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			events.event("loaded_ping.sample", "download", map[string]any{"index": index, "padding": strings.Repeat("x", 1000)})
		}(index)
	}
	group.Wait()
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 20 {
		t.Fatalf("JSONL line count = %d", len(lines))
	}
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("interleaved JSONL line: %v", err)
		}
	}
}

func TestSimultaneousOutputErrorAndCancellationNeverCompletes(t *testing.T) {
	service := newMockService(t)
	cfg := smallServiceConfig(service)
	client, err := newProtocolClient(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	writeErr := errors.New("broken pipe")
	ctx, cancel := context.WithCancel(context.Background())
	writer, _ := shared.New("jsonl", &callbackWriter{
		onWrite: func(p []byte) error {
			if bytes.Contains(p, []byte(`"type":"meta"`)) {
				cancel()
				return writeErr
			}
			return nil
		},
	}, io.Discard)
	run := newRunner(cfg, client, newEventOutput(writer), "test", "native", time.Now())
	state := run.run(ctx)
	if state.result.Status != "canceled" || state.result.Stop.Reason != "canceled" || !state.result.Canceled {
		t.Fatalf("simultaneous output error + cancel produced status=%q stop=%+v canceled=%v", state.result.Status, state.result.Stop, state.result.Canceled)
	}
	if !errors.Is(state.runErr, context.Canceled) {
		t.Fatalf("runErr = %v, want context.Canceled", state.runErr)
	}

	// Also verify direct contextStopped when both parent.Err() and events.Error() are set.
	canceledCtx, cancel2 := context.WithCancel(context.Background())
	cancel2()
	failWriter, _ := shared.New("jsonl", &callbackWriter{
		onWrite: func([]byte) error { return writeErr },
	}, io.Discard)
	events := newEventOutput(failWriter)
	_ = events.event("run.start", "", nil)
	direct := newRunner(cfg, client, events, "test", "native", time.Now())
	if !direct.contextStopped(canceledCtx, canceledCtx, nil, "transfer", "download", 100_000, 0) {
		t.Fatal("contextStopped returned false")
	}
	direct.state.finalize(canceledCtx, time.Now())
	if direct.state.result.Status != "canceled" || direct.state.result.Stop.Reason != "canceled" {
		t.Fatalf("direct contextStopped finalized to status=%q stop=%+v", direct.state.result.Status, direct.state.result.Stop)
	}
}

func TestRunnerDiagnosticSanitizesMetaControlRunes(t *testing.T) {
	dirtyMeta, err := json.Marshal(MetaResponse{
		IP: "192.0.2.10", ASN: 64500, Org: "Example ISP", City: "Testville", Country: "TC",
		Coordinates: &Coordinates{Latitude: 12.5, Longitude: -45.25},
		POP:         POP{Code: "SYN\x1b[31m", Name: "Synthetic\r\nPOP\u009b2J", Group: "synthetic"},
		Protocol:    "HTTP/1.1", Version: "service-7", Cargo: "9999.0.0\x1b[2J",
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta":
			_, _ = w.Write(dirtyMeta)
		case "/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			_, _ = w.Write(bytes.Repeat([]byte{0x55}, 100_000))
		case "/up":
			_, _ = io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, "100000")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg := defaultConfig()
	one := 1
	cfg.BaseURL = server.URL
	cfg.AllowHTTP = true
	cfg.Client = server.Client()
	cfg.Iterations = &one
	cfg.LatencySamples = 1
	cfg.MaxPayloadSize = 100_000
	derivePlans(&cfg, true, false)
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + failureBytePadding

	client, err := newProtocolClient(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	writer, _ := shared.New("human", io.Discard, &stderr)
	run := newRunner(cfg, client, newEventOutput(writer), "test", "native", time.Now())
	state := run.run(context.Background())
	if state.runErr != nil || state.result.Status != "completed" {
		t.Fatalf("run = status %s err %v", state.result.Status, state.runErr)
	}
	if !strings.Contains(stderr.String(), "Serving POP: SYN[31m (SyntheticPOP2J)") {
		t.Fatalf("unexpected diagnostic output:\n%s", stderr.String())
	}
	for _, line := range strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n") {
		for _, r := range line {
			if unicode.IsControl(r) {
				t.Fatalf("diagnostic stderr contains control rune %U in %q", r, line)
			}
		}
	}
}

func TestOutputErrorAfterMetadataStopsMeasurement(t *testing.T) {
	service := newMockService(t)
	cfg := smallServiceConfig(service)
	client, err := newProtocolClient(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	writeErr := errors.New("meta write failed")
	writer, _ := shared.New("jsonl", &callbackWriter{
		onWrite: func(p []byte) error {
			if bytes.Contains(p, []byte(`"type":"meta"`)) {
				return writeErr
			}
			return nil
		},
	}, io.Discard)
	run := newRunner(cfg, client, newEventOutput(writer), "test", "native", time.Now())
	state := run.run(context.Background())
	if state.result.Stop.Reason != "output" || !errors.Is(state.runErr, writeErr) {
		t.Fatalf("stop=%+v err=%v", state.result.Stop, state.runErr)
	}
	for _, call := range service.callSnapshot() {
		if strings.Contains(call, "/start") || strings.Contains(call, "/ping") {
			t.Fatalf("request %s sent after meta output error", call)
		}
	}
}
