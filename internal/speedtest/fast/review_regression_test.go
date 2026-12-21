package fast

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestTransferWorkerRebasesSequentialRequests(t *testing.T) {
	for _, delays := range [][2]time.Duration{{5 * time.Millisecond, 5 * time.Millisecond}, {5 * time.Millisecond, time.Millisecond}} {
		t.Run(delays[1].String(), func(t *testing.T) {
			var calls atomic.Int64
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path != "/speedtest/range/0-0" {
					t.Errorf("unexpected path %q", request.URL.Path)
				}
				call := calls.Add(1) - 1
				if call < int64(len(delays)) {
					time.Sleep(delays[call])
				}
				_, _ = writer.Write([]byte{1})
			}))
			defer server.Close()

			cfg := defaultOptions()
			cfg.RequestSize = 1
			cfg.MaxDownloadBytes = 2
			transport := testTransport(t, server)
			stats := newPhaseStats()
			selector := newTargetSelector([]Target{testTarget(server)})
			intervals := make(chan interval, 8)
			failures := make(chan workerFailure, 1)
			budgetSignal := make(chan struct{}, 1)
			sizer := newRequestSizer(cfg.RequestSize)
			var sizerMu sync.Mutex
			var sequence uint64
			var sequenceMu sync.Mutex
			var active atomic.Int64
			active.Store(1)

			run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), selector: selector}
			run.transferWorker(context.Background(), time.Now(), budgetDownload, "download", 0, stats, sizer, &sizerMu, intervals, failures, budgetSignal, &sequence, &sequenceMu, &active)
			close(intervals)
			var produced []interval
			for value := range intervals {
				produced = append(produced, value)
			}
			if len(produced) != 2 {
				t.Fatalf("got %d intervals, want one for each of two requests", len(produced))
			}
			if produced[0].start < 0 || produced[1].start < produced[0].end || produced[1].end <= produced[1].start {
				t.Fatalf("intervals are not worker-monotonic: %+v", produced)
			}

			builder := newSnapshotBuilder()
			for index, value := range produced {
				builder.publish(value)
				snapshot, ok := builder.snapshot()
				if !ok || snapshot.bytes != 1 {
					t.Fatalf("request %d was dropped by the phase-wide cut: snapshot=%+v ok=%v", index+1, snapshot, ok)
				}
			}
			select {
			case failure := <-failures:
				t.Fatalf("worker failed: %v", failure.err)
			default:
			}
		})
	}
}

func TestStaggeredTransferWorkersPreserveRequestGaps(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if calls.Add(1) == 1 {
			_, _ = writer.Write([]byte{1})
			return
		}
		_, _ = writer.Write([]byte{1, 2})
	}))
	defer server.Close()

	cfg := defaultOptions()
	cfg.RequestSize = 2
	cfg.MaxDownloadBytes = 3
	run := &runner{cfg: cfg, transport: testTransport(t, server), budget: newByteBudget(cfg), selector: newTargetSelector([]Target{testTarget(server)})}
	intervals := make(chan interval, 8)
	failures := make(chan workerFailure, 2)
	budgetSignal := make(chan struct{}, 1)
	var sizerMu, sequenceMu sync.Mutex
	var sequence uint64
	var active atomic.Int64
	active.Store(1)
	stats := newPhaseStats()
	sizer := newRequestSizer(cfg.RequestSize)
	attemptStart := time.Now()
	runWorker := func(id int) {
		run.transferWorker(context.Background(), attemptStart, budgetDownload, "download", id, stats, sizer, &sizerMu, intervals, failures, budgetSignal, &sequence, &sequenceMu, &active)
	}
	runWorker(0)
	cfg.MaxDownloadBytes = 2
	run.budget = newByteBudget(cfg)
	runWorker(1)
	if len(failures) != 0 || len(intervals) != 3 {
		t.Fatalf("got %d failures and %d intervals, want 0 and 3", len(failures), len(intervals))
	}
	first, second, late := <-intervals, <-intervals, <-intervals
	if second.start-first.end < 150*time.Millisecond || late.start < second.end || late.workerID != 1 {
		t.Fatalf("request gap or late worker start lost: %+v %+v %+v", first, second, late)
	}
	builder := newSnapshotBuilder()
	for _, value := range []interval{first, second, late} {
		builder.publish(value)
	}
	snapshot, ok := builder.snapshot()
	tail, tailOK := builder.snapshotThrough(true)
	wantActive := first.end - first.start + second.end - second.start + late.end - late.start
	aggregator := newPeakAggregator()
	aggregator.add(snapshot)
	rate, rateOK := aggregator.add(tail)
	if !ok || !tailOK || !rateOK || snapshot.bytes != 3 || tail.bytes != 2 || snapshot.activeTime+tail.activeTime != wantActive || math.Abs(rate-40/wantActive.Seconds()) > 1e-9*rate {
		t.Fatalf("false overlap or lost progress: snapshot=%+v tail=%+v rate=%v want active=%v", snapshot, tail, rate, wantActive)
	}
}

func TestExtendedSkipsUnloadedLatencyAtTotalByteCap(t *testing.T) {
	var discoveryBody string
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/netflix/speedtest/v2":
			_, _ = io.WriteString(writer, discoveryBody)
		case request.Method == http.MethodPost:
			writer.WriteHeader(http.StatusNoContent)
		default:
			_, _ = io.WriteString(writer, "download")
		}
	}))
	defer server.Close()
	target := fmt.Sprintf(`{"url":%q}`, server.URL+"/speedtest?"+testSignedQuery)
	discoveryBody = `{"client":{},"targets":[` + strings.Join([]string{target, target, target}, ",") + `]}`
	cfg := defaultOptions()
	cfg.Extended, cfg.NoUpload = true, true
	cfg.RequestSize = 8
	cfg.MaxTotalBytes = int64(len(discoveryBody)) + cfg.RequestSize
	cfg.unloadedMaximum = 100 * time.Millisecond
	cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
	writer, _ := output.New("json", io.Discard, io.Discard)
	run := &runner{cfg: cfg, transport: testTransport(t, server), budget: newByteBudget(cfg), writer: writer}
	final, err := run.run(context.Background())
	if err != nil || final.DataUsage.TotalBytes != cfg.MaxTotalBytes || final.Download.StopReason != "byte_budget" || len(final.Phases) != 1 || final.Latency.Unloaded.Reason == nil || *final.Latency.Unloaded.Reason != "byte_budget" {
		t.Fatalf("usage=%+v download stop=%s phases=%+v latency=%+v err=%v", final.DataUsage, final.Download.StopReason, final.Phases, final.Latency.Unloaded, err)
	}
}

func TestUnloadedProbeClipsBodyAndRefundsUnusedControlBytes(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := "x"
		if calls.Add(1) > 1 {
			body = "over budget"
		}
		_, _ = io.WriteString(writer, body)
	}))
	defer server.Close()

	cfg := defaultOptions()
	cfg.MaxTotalBytes, cfg.MaxConnections = 3, 1
	cfg.unloadedMaximum = time.Second
	run := &runner{cfg: cfg, transport: testTransport(t, server), budget: newByteBudget(cfg), selector: newTargetSelector([]Target{testTarget(server)})}
	latency, _, err := run.runUnloaded(context.Background())
	if usage := run.budget.snapshot(); usage.ControlBytes != 3 || calls.Load() != 2 || latency.Samples != 2 || latency.Reason == nil || *latency.Reason != "byte_budget" || !errors.Is(err, errInsufficientLatency) {
		t.Fatalf("usage=%+v probes=%d latency=%+v err=%v", usage, calls.Load(), latency, err)
	}
}

type trackedDiscoveryBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *trackedDiscoveryBody) Close() error {
	b.closed.Store(true)
	return nil
}

type discoveryRoundTripFunc func(*http.Request) (*http.Response, error)

func (f discoveryRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestCachedDiscovery304ClosesBodyWithoutRecountingBytes(t *testing.T) {
	var bodies []*trackedDiscoveryBody
	var calls atomic.Int64
	transport := &httpTransport{
		clientVersion: "test",
		overall:       time.Second,
		noProgress:    time.Second,
	}
	transport.client = &http.Client{Transport: discoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		call := calls.Add(1)
		var body string
		status := http.StatusOK
		if call == 1 {
			body = `{"client":{},"targets":[{"url":"https://oca.example/speedtest?t=signed"}]}`
		} else {
			status = http.StatusNotModified
			body = "not counted"
		}
		tracked := &trackedDiscoveryBody{Reader: strings.NewReader(body)}
		bodies = append(bodies, tracked)
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: tracked, Request: request}, nil
	})}
	discoverer := &discoverer{transport: transport, endpoint: defaultDiscoveryEndpoint, token: "token"}
	first, err := discoverer.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.ResponseBytes == 0 {
		t.Fatal("initial discovery did not record its response body")
	}
	cachedBytes := first.ResponseBytes
	second, err := discoverer.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second.ResponseBytes != 0 || first.ResponseBytes != cachedBytes {
		t.Fatalf("cached response bytes = %d, original = %d", second.ResponseBytes, first.ResponseBytes)
	}
	if len(second.Targets) != len(first.Targets) || second.Targets[0].URL != first.Targets[0].URL {
		t.Fatalf("cached targets changed: %+v", second.Targets)
	}
	for index, body := range bodies {
		if !body.closed.Load() {
			t.Errorf("response body %d was not closed", index)
		}
	}
}

type failAtWriter struct {
	writes int
	failAt int
	err    error
	failed bool
}

func (w *failAtWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.failed || w.writes == w.failAt {
		w.failed = true
		return 0, w.err
	}
	return len(p), nil
}

func TestPhaseEventOutputErrorsExitSix(t *testing.T) {
	for _, failAt := range []int{3, 4} {
		t.Run(fmt.Sprintf("write_%d", failAt), func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/netflix/speedtest/v2" {
					fmt.Fprintf(writer, `{"client":{},"targets":[{"url":%q,"location":{}}]}`, server.URL+"/speedtest?"+testSignedQuery)
					return
				}
				_, _ = writer.Write(bytes.Repeat([]byte{1}, 8))
			}))
			defer server.Close()
			cfg := defaultOptions()
			cfg.NoLatency = true
			cfg.RequestSize = 8
			cfg.MaxDownloadBytes = 8
			cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
			writeErr := errors.New("output failed")
			out := &failAtWriter{failAt: failAt, err: writeErr}
			writer, _ := output.New("jsonl", out, io.Discard)
			run := &runner{cfg: cfg, transport: testTransport(t, server), budget: newByteBudget(cfg), writer: writer}
			final, err := run.run(context.Background())
			var exit *exitError
			if !errors.As(err, &exit) || exit.code != 6 || !errors.Is(err, writeErr) || final.Status != "failed" {
				t.Fatalf("final status=%s error=%T %v", final.Status, err, err)
			}
		})
	}
}

func TestProgressOutputErrorStopsTransferWithExitSix(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/netflix/speedtest/v2" {
			fmt.Fprintf(writer, `{"client":{},"targets":[{"url":%q,"location":{}}]}`, server.URL+"/speedtest?"+testSignedQuery)
			return
		}
		writer.Header().Set("Content-Length", "16")
		_, _ = writer.Write(bytes.Repeat([]byte{1}, 8))
		writer.(http.Flusher).Flush()
		<-request.Context().Done()
	}))
	defer server.Close()
	cfg := defaultOptions()
	cfg.NoLatency = true
	cfg.RequestSize = 16
	cfg.MaxDownloadBytes = 16
	cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
	writeErr := errors.New("progress output failed")
	out := &failAtWriter{failAt: 4, err: writeErr}
	writer, _ := output.New("jsonl", out, io.Discard)
	run := &runner{cfg: cfg, transport: testTransport(t, server), budget: newByteBudget(cfg), writer: writer, progress: true}
	_, err := run.run(context.Background())
	var exit *exitError
	if !errors.As(err, &exit) || exit.code != 6 || !errors.Is(err, writeErr) {
		t.Fatalf("progress error=%T %v", err, err)
	}
}

func TestUnloadedRefusalBlacklistsAndTerminates(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			var calls atomic.Int64
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				writer.WriteHeader(status)
			}))
			defer server.Close()
			cfg := defaultOptions()
			cfg.unloadedMaximum = 2 * time.Second
			transport := testTransport(t, server)
			writer, _ := output.New("json", io.Discard, io.Discard)
			selector := newTargetSelector([]Target{testTarget(server)})
			run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), writer: writer, selector: selector}
			started := time.Now()
			latency, _, err := run.runUnloaded(context.Background())
			var statusErr *httpStatusError
			if !errors.As(err, &statusErr) || statusErr.Status != status {
				t.Fatalf("error=%v, want HTTP %d", err, status)
			}
			if time.Since(started) > 500*time.Millisecond {
				t.Fatalf("refusal took %v instead of terminating promptly", time.Since(started))
			}
			if calls.Load() < 1 || calls.Load() > int64(minInt(5, cfg.MaxConnections)) {
				t.Fatalf("requests=%d, want bounded worker fan-out", calls.Load())
			}
			if latency.ValueMS != nil || latency.Reason == nil || *latency.Reason != errorCode(statusErr) {
				t.Fatalf("latency=%+v", latency)
			}
			if _, acquireErr := selector.acquire(context.Background()); !errors.As(acquireErr, &statusErr) {
				t.Fatalf("refused target was reused: %v", acquireErr)
			}
		})
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestDownloadRejectsChunkedOverlongAtExpectedPlusOne(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusOK)
		writer.(http.Flusher).Flush() // Force a chunked HTTP/1.1 response.
		_, _ = writer.Write([]byte{1, 2, 3, 4, 5, 6})
	}))
	defer server.Close()
	requester := &requester{transport: testTransport(t, server)}
	observation, err := requester.download(context.Background(), testTarget(server), requestPlan{size: 5, upper: 4}, nil)
	if !errors.Is(err, errOverlongResponse) || observation.bytes != 6 {
		t.Fatalf("observation=%+v err=%v, want exactly one excess byte counted", observation, err)
	}
}

func TestWholeDownloadUsesFullObjectAndCapsOverlongBody(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/speedtest" {
			t.Errorf("whole request path=%q", request.URL.Path)
		}
		writer.WriteHeader(http.StatusOK)
		writer.(http.Flusher).Flush()
		remaining := maxObjectSize + 1
		buffer := bytes.Repeat([]byte{7}, 64*1024)
		for remaining > 0 {
			count := int64(len(buffer))
			if count > remaining {
				count = remaining
			}
			_, _ = writer.Write(buffer[:count])
			remaining -= count
		}
	}))
	defer server.Close()
	requester := &requester{transport: testTransport(t, server)}
	observation, err := requester.download(context.Background(), testTarget(server), requestPlan{size: maxObjectSize, upper: maxObjectSize - 1, whole: true}, nil)
	if !errors.Is(err, errOverlongResponse) || observation.bytes != maxObjectSize+1 {
		t.Fatalf("observation=%+v err=%v, want full object plus one", observation, err)
	}

	sizer := newRequestSizer(0)
	target := testTarget(server)
	for i := 0; i < 7; i++ {
		sizer.complete(target)
	}
	sizer.attempt = 3
	plan := sizer.next(target, 1, 8, true)
	if !plan.whole || plan.size != maxObjectSize || plan.upper != maxObjectSize-1 {
		t.Fatalf("whole plan=%+v, want full 25 MiB reservation", plan)
	}
}

func TestTargetRefreshSingleflightAndNoExpiredReuse(t *testing.T) {
	initial := []Target{
		{ID: 0, URL: "https://a0.example/speedtest?t=0", Host: "a0.example"},
		{ID: 1, URL: "https://a1.example/speedtest?t=1", Host: "a1.example"},
		{ID: 2, URL: "https://a2.example/speedtest?t=2", Host: "a2.example"},
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var calls atomic.Int64
	refreshed := []Target{
		{ID: 0, URL: "https://b0.example/speedtest?t=0", Host: "b0.example"},
		{ID: 1, URL: "https://b1.example/speedtest?t=1", Host: "b1.example"},
		{ID: 2, URL: "https://b2.example/speedtest?t=2", Host: "b2.example"},
	}
	selector := newTargetSelector(initial, func(context.Context) ([]Target, error) {
		calls.Add(1)
		once.Do(func() { close(started) })
		<-release
		return refreshed, nil
	})
	selector.fail(initial[0], errors.New("synthetic transient failure"))

	const workers = 8
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			_, err := selector.acquire(context.Background())
			results <- err
		}()
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start")
	}
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 || len(results) != 0 {
		t.Fatalf("refresh calls=%d completed waiters=%d; want one blocked request", calls.Load(), len(results))
	}
	close(release)
	for i := 0; i < workers; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("waiter did not finish")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("refresh calls=%d, want singleflight", calls.Load())
	}

	failedCalls := 0
	failed := newTargetSelector(initial[:1], func(context.Context) ([]Target, error) {
		failedCalls++
		return nil, errors.New("authorized refresh failed")
	})
	for i := 0; i < 2; i++ {
		if _, err := failed.acquire(context.Background()); err == nil || !strings.Contains(err.Error(), "target refresh failed") {
			t.Fatalf("refresh failure %d = %v", i, err)
		}
	}
	if failedCalls != 1 {
		t.Fatalf("old signed target was retried/reused after refresh failure; calls=%d", failedCalls)
	}
}

func TestTargetRefreshWaitHonorsContext(t *testing.T) {
	initial := []Target{{ID: 0, URL: "https://a.example/speedtest?t=0", Host: "a.example"}}
	started := make(chan struct{})
	release := make(chan struct{})
	selector := newTargetSelector(initial, func(context.Context) ([]Target, error) {
		close(started)
		<-release
		return initial, nil
	})
	ownerDone := make(chan error, 1)
	go func() {
		_, err := selector.acquire(context.Background())
		ownerDone <- err
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := selector.acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiter error=%v, want deadline", err)
	}
	close(release)
	if err := <-ownerDone; err != nil {
		t.Fatal(err)
	}
}

func TestRequestsInFlightAtPhaseStopAreNotFailures(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/netflix/speedtest/v2" {
			fmt.Fprintf(writer, `{"client":{},"targets":[{"url":%q,"location":{}}]}`, server.URL+"/speedtest?"+testSignedQuery)
			return
		}
		var first, last int64
		if _, err := fmt.Sscanf(request.URL.Path, "/speedtest/range/%d-%d", &first, &last); err != nil {
			t.Errorf("range path=%q", request.URL.Path)
			return
		}
		writer.Header().Set("Content-Length", fmt.Sprint(last-first+1))
		chunk := make([]byte, 1024)
		for left := last - first + 1; left > 0 && request.Context().Err() == nil; left -= int64(len(chunk)) {
			if _, err := writer.Write(chunk[:min(left, int64(len(chunk)))]); err != nil {
				return
			}
			writer.(http.Flusher).Flush()
			time.Sleep(2 * time.Millisecond)
		}
	}))
	defer server.Close()
	cfg := defaultOptions()
	cfg.NoLatency = true
	cfg.MinDuration, cfg.MaxDuration = time.Second, time.Second
	cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
	writer, _ := output.New("json", io.Discard, io.Discard)
	transport := testTransport(t, server)
	transport.overall = time.Minute
	run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), writer: writer}
	final, err := run.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if final.Download.StopReason != "max_duration" || final.Download.Requests.Failed != 0 || len(final.Download.PartialErrors) != 0 {
		t.Fatalf("stop=%s requests=%+v errors=%+v", final.Download.StopReason, final.Download.Requests, final.Download.PartialErrors)
	}
	if final.Status != "complete" {
		t.Fatalf("a phase that reached its own stop rule is complete, got %s", final.Status)
	}
}

func TestBudgetTruncationAndNestedErrorsArePartial(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/netflix/speedtest/v2" {
			fmt.Fprintf(writer, `{"client":{},"targets":[{"url":%q,"location":{}}]}`, server.URL+"/speedtest?"+testSignedQuery)
			return
		}
		if request.URL.Path != "/speedtest/range/0-0" {
			t.Errorf("clipped range path=%q", request.URL.Path)
		}
		_, _ = writer.Write([]byte{1})
	}))
	defer server.Close()
	cfg := defaultOptions()
	cfg.NoLatency = true
	cfg.RequestSize = 64
	cfg.MaxDownloadBytes = 1
	cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
	transport := testTransport(t, server)
	writer, _ := output.New("json", io.Discard, io.Discard)
	run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), writer: writer}
	final, err := run.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if final.Status != "partial" || final.Download.StopReason != "byte_budget" || len(final.Phases) != 1 || final.Phases[0].Status != "partial" {
		t.Fatalf("status=%s stop=%s", final.Status, final.Download.StopReason)
	}
	found := false
	for _, record := range final.Download.PartialErrors {
		if record.Code == "byte_budget_truncated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing truncation error: %+v", final.Download.PartialErrors)
	}

	nested := newResult(defaultOptions(), time.Now())
	nested.Download.PartialErrors = append(nested.Download.PartialErrors, errorRecord{Code: "synthetic"})
	finished, err := run.finish(nested, nil)
	if err != nil || finished.Status != "partial" {
		t.Fatalf("nested error status=%s err=%v", finished.Status, err)
	}
}

func TestRunnerPreservesContextCancellationAndDeadline(t *testing.T) {
	for _, test := range []struct {
		name     string
		ctx      func() (context.Context, context.CancelFunc)
		want     error
		wantCode int
	}{
		{"cancel", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled, 130},
		{"deadline", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			return ctx, cancel
		}, context.DeadlineExceeded, 124},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				t.Error("canceled discovery reached network handler")
			}))
			defer server.Close()
			cfg := defaultOptions()
			cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
			transport := testTransport(t, server)
			writer, _ := output.New("json", io.Discard, io.Discard)
			run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), writer: writer}
			ctx, cancel := test.ctx()
			defer cancel()
			final, err := run.run(ctx)
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v, want errors.Is(%v)", err, test.want)
			}
			var exit *exitError
			if !errors.As(err, &exit) || exit.code != test.wantCode || !errors.Is(exit.Unwrap(), test.want) || final.Status != "cancelled" {
				t.Fatalf("exit=%v status=%s", exit, final.Status)
			}
		})
	}
}

func TestTransportDisablesCompression(t *testing.T) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(bytes.Repeat([]byte("a"), 128)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	wirePayload := compressed.Bytes()
	if len(wirePayload) >= 128 {
		t.Fatalf("expected compressed payload < 128 bytes, got %d", len(wirePayload))
	}

	var gotAcceptEncoding string
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		gotAcceptEncoding = request.Header.Get("Accept-Encoding")
		writer.Header().Set("Content-Encoding", "gzip")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write(wirePayload)
	}))
	defer server.Close()

	transport := testTransport(t, server)
	httpTr := transport.client.Transport.(*http.Transport)
	if !httpTr.DisableCompression {
		t.Fatal("http.Transport.DisableCompression must be true")
	}

	requester := &requester{transport: transport}
	plan := requestPlan{size: int64(len(wirePayload)), upper: int64(len(wirePayload) - 1)}
	observation, err := requester.download(context.Background(), testTarget(server), plan, nil)
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	if gotAcceptEncoding != "" {
		t.Fatalf("Accept-Encoding=%q, want empty", gotAcceptEncoding)
	}
	if observation.bytes != int64(len(wirePayload)) {
		t.Fatalf("observation.bytes=%d, want wire compressed length %d", observation.bytes, len(wirePayload))
	}
}

func TestDialContextPreservesContextErrorsOnLookup(t *testing.T) {
	transport, err := newHTTPTransport(defaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer transport.client.CloseIdleConnections()
	dial := transport.client.Transport.(*http.Transport).DialContext

	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := dial(ctx, "tcp", "fast-dial-context-cancel.invalid:443")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DialContext error=%v, want context.Canceled", err)
		}
	})

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		_, err := dial(ctx, "tcp", "fast-dial-context-deadline.invalid:443")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("DialContext error=%v, want context.DeadlineExceeded", err)
		}
	})
}

func TestAllowedAddressRejectsSpecialUseAndTransitionPrefixes(t *testing.T) {
	denied := []struct {
		name   string
		ip     net.IP
		family string
	}{
		{"nat64_well_known", net.ParseIP("64:ff9b::127.0.0.1"), "6"},
		{"nat64_local_use", net.ParseIP("64:ff9b:1::10.0.0.1"), "6"},
		{"ipv4_compatible_v6", net.ParseIP("::192.0.2.1"), "6"},
		{"ipv4_compatible_v6_pub", net.ParseIP("::1.1.1.1"), "6"},
		{"siit_ipv4_translated", net.ParseIP("::ffff:0:192.0.2.1"), "6"},
		{"siit_ipv4_translated_low", net.ParseIP("::ffff:0:0:1"), "6"},
		{"site_local_deprecated_start", net.ParseIP("fec0::1"), "6"},
		{"site_local_deprecated_end", net.ParseIP("feff::1"), "6"},
		{"6to4", net.ParseIP("2002:7f00:1::1"), "6"},
		{"teredo", net.ParseIP("2001::1"), "6"},
		{"ipv6_benchmarking", net.ParseIP("2001:2::1"), "6"},
		{"orchid_start", net.ParseIP("2001:10::1"), "6"},
		{"orchid_end", net.ParseIP("2001:1f::1"), "6"},
		{"orchidv2_start", net.ParseIP("2001:20::1"), "6"},
		{"orchidv2_end", net.ParseIP("2001:2f::1"), "6"},
		{"cgnat_start", net.ParseIP("100.64.0.1"), "4"},
		{"cgnat_end", net.ParseIP("100.127.255.254"), "4"},
		{"cgnat_4byte", net.IP{100, 64, 0, 1}, "4"},
		{"cgnat_v4mapped", net.ParseIP("::ffff:100.64.0.1"), "auto"},
		{"ipv4_benchmarking_start", net.ParseIP("198.18.0.1"), "4"},
		{"ipv4_benchmarking_end", net.ParseIP("198.19.255.254"), "4"},
		{"test_net_1", net.ParseIP("192.0.2.1"), "4"},
		{"test_net_1_v4mapped", net.ParseIP("::ffff:192.0.2.1"), "auto"},
		{"test_net_2", net.ParseIP("198.51.100.1"), "4"},
		{"test_net_3", net.ParseIP("203.0.113.1"), "4"},
		{"this_network", net.ParseIP("0.0.0.1"), "4"},
		{"ietf_protocol_assignments", net.ParseIP("192.0.0.1"), "4"},
		{"6to4_relay_anycast", net.ParseIP("192.88.99.1"), "4"},
		{"reserved_class_e", net.ParseIP("240.0.0.1"), "4"},
		{"discard_only_v6", net.ParseIP("100::1"), "6"},
		{"ipv6_documentation", net.ParseIP("2001:db8::1"), "6"},
	}

	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ip == nil {
				t.Fatal("test IP parsed as nil")
			}
			if allowedAddress(tc.ip, "auto", false) {
				t.Errorf("allowedAddress(%s, auto, false) = true, want false", tc.ip)
			}
			if allowedAddress(tc.ip, tc.family, false) {
				t.Errorf("allowedAddress(%s, %s, false) = true, want false", tc.ip, tc.family)
			}
			if !allowedAddress(tc.ip, "auto", true) {
				t.Errorf("allowedAddress(%s, auto, true) = false, want true when allowPrivate=true", tc.ip)
			}
		})
	}

	if allowedAddress(nil, "auto", false) {
		t.Error("allowedAddress(nil) = true, want false")
	}

	allowed := []struct {
		ip     string
		family string
	}{
		{"1.1.1.1", "4"},
		{"93.184.216.34", "4"},
		{"100.128.0.1", "4"},
		{"198.20.0.1", "4"},
		{"2606:4700:4700::1111", "6"},
		{"2001:4860:4860::8888", "6"},
		{"2001:30::1", "6"},
	}
	for _, tc := range allowed {
		ip := net.ParseIP(tc.ip)
		if !allowedAddress(ip, "auto", false) || !allowedAddress(ip, tc.family, false) {
			t.Errorf("public address %s was unexpectedly rejected", tc.ip)
		}
	}
}

type fakeRemoteAddrConn struct {
	net.Conn
	remote net.Addr
}

func (c fakeRemoteAddrConn) RemoteAddr() net.Addr { return c.remote }

func TestTransportDoSynchronizesGotConnRemoteAddr(t *testing.T) {
	conn := fakeRemoteAddrConn{remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 443}}
	var wg sync.WaitGroup
	transport := &httpTransport{
		clientVersion: "test",
		overall:       time.Second,
		noProgress:    time.Second,
	}
	transport.client = &http.Client{Transport: discoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		trace := httptrace.ContextClientTrace(request.Context())
		if trace == nil || trace.GotConn == nil {
			t.Error("missing GotConn trace hook")
		} else {
			trace.GotConn(httptrace.GotConnInfo{Conn: conn})
			started := make(chan struct{})
			wg.Add(1)
			go func() {
				defer wg.Done()
				close(started)
				for i := 0; i < 64; i++ {
					trace.GotConn(httptrace.GotConnInfo{Conn: conn})
				}
			}()
			<-started
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    request,
		}, nil
	})}

	request, err := http.NewRequest(http.MethodGet, "https://oca.example/speedtest", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := transport.do(context.Background(), request)
	wg.Wait()
	if err != nil {
		t.Fatalf("transport.do: %v", err)
	}
	defer response.close()
	defer response.Body.Close()
	if response.remoteAddr != "127.0.0.1:443" {
		t.Fatalf("remoteAddr=%q, want 127.0.0.1:443", response.remoteAddr)
	}
}

func TestTransferPhaseNormalizesInstrumentationStopReason(t *testing.T) {
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			cancel()
			<-request.Context().Done()
		}))
		defer server.Close()

		cfg := defaultOptions()
		cfg.NoLatency = true
		cfg.RequestSize = 16
		recorder := &recordingSnapshotter{}
		writer, _ := output.New("json", io.Discard, io.Discard)
		run := &runner{
			cfg:       cfg,
			transport: testTransport(t, server),
			budget:    newByteBudget(cfg),
			writer:    writer,
			selector:  newTargetSelector([]Target{testTarget(server)}),
			dashboard: newDashboard(recorder),
		}
		transfer, _, err := run.runTransferPhase(ctx, budgetDownload)
		if !errors.Is(err, context.Canceled) || transfer.StopReason != "cancelled" {
			t.Fatalf("transfer stop=%q err=%v", transfer.StopReason, err)
		}
		events, _, _, _ := recorder.state()
		if len(events) == 0 {
			t.Fatal("no instrumentation snapshots recorded")
		}
		last := events[len(events)-1]
		if last.Phase != output.PhaseDownload || last.Status != output.StatusError || last.StopReason != output.StopReasonCanceled {
			t.Fatalf("download canceled snapshot=%+v, want stop_reason=%q", last, output.StopReasonCanceled)
		}
	})

	t.Run("error", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusForbidden)
		}))
		defer server.Close()

		cfg := defaultOptions()
		cfg.NoLatency = true
		cfg.RequestSize = 16
		recorder := &recordingSnapshotter{}
		writer, _ := output.New("json", io.Discard, io.Discard)
		run := &runner{
			cfg:       cfg,
			transport: testTransport(t, server),
			budget:    newByteBudget(cfg),
			writer:    writer,
			selector:  newTargetSelector([]Target{testTarget(server)}),
			dashboard: newDashboard(recorder),
		}
		transfer, _, err := run.runTransferPhase(context.Background(), budgetDownload)
		if err == nil || transfer.StopReason != "error" {
			t.Fatalf("transfer stop=%q err=%v", transfer.StopReason, err)
		}
		events, _, _, _ := recorder.state()
		if len(events) == 0 {
			t.Fatal("no instrumentation snapshots recorded")
		}
		last := events[len(events)-1]
		if last.Phase != output.PhaseDownload || last.Status != output.StatusError || last.StopReason != output.StopReasonMeasurementError {
			t.Fatalf("download error snapshot=%+v, want stop_reason=%q", last, output.StopReasonMeasurementError)
		}
	})
}

func TestTransferWorkerInstantSequentialRequestsAreMonotonic(t *testing.T) {
	for _, tc := range []struct {
		name         string
		attemptStart func() time.Time
	}{
		{"clamped_zero_timestamps", func() time.Time { return time.Now().Add(time.Hour) }},
		{"instant_local_reads", func() time.Time { return time.Now() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const totalRequests = 10
			transport := &httpTransport{
				clientVersion: "test",
				overall:       time.Second,
				noProgress:    time.Second,
			}
			transport.client = &http.Client{Transport: discoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader([]byte{0x42})),
					Request:    request,
				}, nil
			})}

			cfg := defaultOptions()
			cfg.RequestSize = 1
			cfg.MaxDownloadBytes = totalRequests
			stats := newPhaseStats()
			target := Target{ID: 0, URL: "https://oca.example/speedtest?" + testSignedQuery, Host: "oca.example"}
			selector := newTargetSelector([]Target{target, target, target})
			intervals := make(chan interval, totalRequests*2)
			failures := make(chan workerFailure, 1)
			budgetSignal := make(chan struct{}, 1)
			sizer := newRequestSizer(cfg.RequestSize)
			var sizerMu, sequenceMu sync.Mutex
			var sequence uint64
			var active atomic.Int64
			active.Store(1)

			run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), selector: selector}
			run.transferWorker(context.Background(), tc.attemptStart(), budgetDownload, "download", 0, stats, sizer, &sizerMu, intervals, failures, budgetSignal, &sequence, &sequenceMu, &active)
			close(intervals)

			var produced []interval
			for value := range intervals {
				produced = append(produced, value)
			}
			if len(produced) != totalRequests {
				t.Fatalf("got %d intervals, want %d", len(produced), totalRequests)
			}
			builder := newSnapshotBuilder()
			for i, value := range produced {
				if value.start < 0 || value.end <= value.start {
					t.Fatalf("interval %d invalid bounds: %+v", i, value)
				}
				if i > 0 && value.start < produced[i-1].end {
					t.Fatalf("interval %d overlapped previous: prev=%+v cur=%+v", i, produced[i-1], value)
				}
				builder.publish(value)
				snapshot, ok := builder.snapshot()
				if !ok || snapshot.bytes != 1 {
					t.Fatalf("interval %d dropped by snapshotBuilder: snapshot=%+v ok=%v", i, snapshot, ok)
				}
			}
		})
	}
}

type chunkedSliceReader struct {
	chunks [][]byte
	index  int
}

func (r *chunkedSliceReader) Read(p []byte) (int, error) {
	if r.index >= len(r.chunks) {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[r.index])
	r.chunks[r.index] = r.chunks[r.index][n:]
	if len(r.chunks[r.index]) == 0 {
		r.index++
	}
	return n, nil
}

func TestDownloadClampsProgressOnOverlongResponse(t *testing.T) {
	target := Target{ID: 0, URL: "https://oca.example/speedtest?" + testSignedQuery, Host: "oca.example"}

	newMockRequester := func(status int, chunks ...[]byte) *requester {
		transport := &httpTransport{clientVersion: "test", overall: time.Second, noProgress: time.Second}
		transport.client = &http.Client{Transport: discoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			cloned := make([][]byte, len(chunks))
			for i, chunk := range chunks {
				cloned[i] = append([]byte(nil), chunk...)
			}
			return &http.Response{
				StatusCode: status,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       io.NopCloser(&chunkedSliceReader{chunks: cloned}),
				Request:    request,
			}, nil
		})}
		return &requester{transport: transport}
	}

	t.Run("single_read", func(t *testing.T) {
		req := newMockRequester(http.StatusOK, []byte{1, 2, 3, 4, 5, 6})
		var progressBytes int64
		var progressCalls int
		observation, err := req.download(context.Background(), target, requestPlan{size: 5, upper: 4}, func(_, _ time.Time, count int64) {
			progressCalls++
			progressBytes += count
		})
		if !errors.Is(err, errOverlongResponse) || observation.bytes != 6 {
			t.Fatalf("observation=%+v err=%v", observation, err)
		}
		if progressBytes != 5 || progressCalls != 1 {
			t.Fatalf("progressBytes=%d calls=%d, want 5 bytes in 1 call", progressBytes, progressCalls)
		}
	})

	t.Run("split_read", func(t *testing.T) {
		req := newMockRequester(http.StatusOK, []byte{1, 2, 3, 4, 5}, []byte{6})
		var progressBytes int64
		var progressCalls int
		observation, err := req.download(context.Background(), target, requestPlan{size: 5, upper: 4}, func(_, _ time.Time, count int64) {
			progressCalls++
			progressBytes += count
		})
		if !errors.Is(err, errOverlongResponse) || observation.bytes != 6 {
			t.Fatalf("observation=%+v err=%v", observation, err)
		}
		if progressBytes != 5 || progressCalls != 1 {
			t.Fatalf("progressBytes=%d calls=%d, want 5 bytes in 1 call (probe byte skipped)", progressBytes, progressCalls)
		}
	})

	t.Run("not_modified_extra_byte", func(t *testing.T) {
		req := newMockRequester(http.StatusNotModified, []byte{1})
		var progressCalls int
		observation, err := req.download(context.Background(), target, requestPlan{size: 5, upper: 4}, func(_, _ time.Time, count int64) {
			progressCalls++
		})
		if !errors.Is(err, errOverlongResponse) || observation.bytes != 1 || progressCalls != 0 {
			t.Fatalf("observation=%+v err=%v progressCalls=%d", observation, err, progressCalls)
		}
	})

	t.Run("worker_and_dashboard_clamped", func(t *testing.T) {
		req := newMockRequester(http.StatusOK, []byte{1, 2, 3, 4, 5, 6})
		cfg := defaultOptions()
		cfg.RequestSize = 5
		cfg.MaxDownloadBytes = 5
		recorder := &recordingSnapshotter{}
		dash := newDashboard(recorder)
		run := &runner{
			cfg:       cfg,
			transport: req.transport,
			budget:    newByteBudget(cfg),
			selector:  newTargetSelector([]Target{target, target, target}),
			dashboard: dash,
		}
		intervals := make(chan interval, 4)
		failures := make(chan workerFailure, 2)
		budgetSignal := make(chan struct{}, 1)
		sizer := newRequestSizer(cfg.RequestSize)
		var sizerMu, sequenceMu sync.Mutex
		var sequence uint64
		var active atomic.Int64
		active.Store(1)

		run.transferWorker(context.Background(), time.Now(), budgetDownload, "download", 0, newPhaseStats(), sizer, &sizerMu, intervals, failures, budgetSignal, &sequence, &sequenceMu, &active)
		close(intervals)
		var intervalBytes float64
		for value := range intervals {
			intervalBytes += value.bytes
		}
		if intervalBytes != 5 {
			t.Fatalf("interval bytes=%v, want 5 (clamped)", intervalBytes)
		}
		if got := dash.downloadBytes.Load(); got != 5 {
			t.Fatalf("dashboard downloadBytes=%d, want 5 (clamped)", got)
		}
	})
}

type drainRequestBodyOnRead struct {
	reqBody io.ReadCloser
	drained bool
}

func (r *drainRequestBodyOnRead) Read(_ []byte) (int, error) {
	if !r.drained {
		r.drained = true
		_, _ = io.Copy(io.Discard, r.reqBody)
	}
	return 0, io.EOF
}

func (r *drainRequestBodyOnRead) Close() error { return nil }

func TestUploadRefreshesObservedBytesAfterDrain(t *testing.T) {
	target := Target{ID: 0, URL: "https://oca.example/speedtest?" + testSignedQuery, Host: "oca.example"}

	for _, tc := range []struct {
		name    string
		status  int
		wantErr bool
		wantAck int64
	}{
		{"ok_full_duplex", http.StatusOK, false, 64},
		{"error_status_full_duplex", http.StatusInternalServerError, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &httpTransport{clientVersion: "test", overall: time.Second, noProgress: time.Second}
			transport.client = &http.Client{Transport: discoveryRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				// Simulate HTTP/2 response headers arriving while only part of
				// the request body has been read; the rest streams while the
				// response body is drained.
				prefix := make([]byte, 8)
				if _, err := io.ReadFull(request.Body, prefix); err != nil {
					return nil, err
				}
				return &http.Response{
					StatusCode: tc.status,
					Proto:      "HTTP/2.0",
					Header:     make(http.Header),
					Body:       &drainRequestBodyOnRead{reqBody: request.Body},
					Request:    request,
				}, nil
			})}
			req := &requester{transport: transport}
			observation, err := req.upload(context.Background(), target, requestPlan{size: 64, upper: 63}, nil)
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected upload error: %v", err)
			}
			if observation.bytes != 64 {
				t.Fatalf("observation.bytes=%d, want 64 refreshed after drainResponse", observation.bytes)
			}
			if observation.acknowledged != tc.wantAck {
				t.Fatalf("observation.acknowledged=%d, want %d", observation.acknowledged, tc.wantAck)
			}
		})
	}
}

func TestUploadHTTP2FullDuplexRefreshesObservedBytes(t *testing.T) {
	const uploadSize int64 = 256 * 1024
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusOK)
		writer.(http.Flusher).Flush()
		if _, err := io.Copy(io.Discard, request.Body); err != nil {
			t.Errorf("read full-duplex HTTP/2 upload body: %v", err)
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()

	req := &requester{transport: testTransport(t, server)}
	observation, err := req.upload(context.Background(), testTarget(server), requestPlan{size: uploadSize, upper: uploadSize - 1}, nil)
	if err != nil {
		t.Fatalf("HTTP/2 full-duplex upload failed: %v", err)
	}
	if observation.httpVersion != "HTTP/2.0" {
		t.Fatalf("httpVersion=%q, want HTTP/2.0", observation.httpVersion)
	}
	if observation.bytes != uploadSize || observation.acknowledged != uploadSize {
		t.Fatalf("observation=%+v, want bytes=%d acknowledged=%d", observation, uploadSize, uploadSize)
	}
}

func TestLoadedPingerHonorsMaxTotalBytes(t *testing.T) {
	t.Run("clips_to_remaining_total_budget", func(t *testing.T) {
		var probes atomic.Int64
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			probes.Add(1)
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write(bytes.Repeat([]byte("x"), 100))
		}))
		defer server.Close()

		cfg := defaultOptions()
		cfg.MaxTotalBytes = 5
		budget := newByteBudget(cfg)
		budget.addControl(2)

		run := &runner{
			cfg:       cfg,
			transport: testTransport(t, server),
			budget:    budget,
			selector:  newTargetSelector([]Target{testTarget(server), testTarget(server), testTarget(server)}),
		}
		samples := make([][]float64, 1)
		budgetSignal := make(chan struct{}, 1)
		run.loadedPinger(context.Background(), budgetDownload, "download", 0, newPhaseStats(), samples, budgetSignal)

		usage := budget.snapshot()
		if probes.Load() != 1 || usage.ControlBytes != 5 || usage.TotalBytes != 5 {
			t.Fatalf("probes=%d usage=%+v, want 1 probe clipped to 5 total bytes", probes.Load(), usage)
		}
		if budget.reservedTotal != 0 {
			t.Fatalf("leaked reservedTotal=%d", budget.reservedTotal)
		}
		select {
		case <-budgetSignal:
		default:
			t.Fatal("expected budgetSignal after exhausting MaxTotalBytes")
		}
	})

	t.Run("waits_for_inflight_reservation_then_clips", func(t *testing.T) {
		var probes atomic.Int64
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			probes.Add(1)
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write(bytes.Repeat([]byte("y"), 100))
		}))
		defer server.Close()

		cfg := defaultOptions()
		cfg.MaxTotalBytes = 5
		budget := newByteBudget(cfg)
		reservedDownload := budget.reserve(budgetDownload, 5)
		if reservedDownload != 5 {
			t.Fatalf("reservedDownload=%d, want 5", reservedDownload)
		}

		run := &runner{
			cfg:       cfg,
			transport: testTransport(t, server),
			budget:    budget,
			selector:  newTargetSelector([]Target{testTarget(server), testTarget(server), testTarget(server)}),
		}
		samples := make([][]float64, 1)
		budgetSignal := make(chan struct{}, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			run.loadedPinger(context.Background(), budgetDownload, "download", 0, newPhaseStats(), samples, budgetSignal)
		}()

		time.Sleep(30 * time.Millisecond)
		if probes.Load() != 0 {
			t.Fatalf("loadedPinger sent %d probes while full MaxTotalBytes was reserved", probes.Load())
		}
		budget.settle(budgetDownload, reservedDownload, 2, 0)

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("loadedPinger did not finish after budget exhaustion")
		}
		usage := budget.snapshot()
		if probes.Load() != 1 || usage.DownloadBytes != 2 || usage.ControlBytes != 3 || usage.TotalBytes != 5 {
			t.Fatalf("probes=%d usage=%+v, want 1 probe with download=2 control=3 total=5", probes.Load(), usage)
		}
		if budget.reservedTotal != 0 {
			t.Fatalf("leaked reservedTotal=%d", budget.reservedTotal)
		}
	})

	t.Run("http_error_status_settles_reservation", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusForbidden)
			_, _ = writer.Write(bytes.Repeat([]byte("z"), 100))
		}))
		defer server.Close()

		cfg := defaultOptions()
		cfg.MaxTotalBytes = 4
		budget := newByteBudget(cfg)
		run := &runner{
			cfg:       cfg,
			transport: testTransport(t, server),
			budget:    budget,
			selector:  newTargetSelector([]Target{testTarget(server), testTarget(server), testTarget(server)}),
		}
		samples := make([][]float64, 1)
		budgetSignal := make(chan struct{}, 1)
		run.loadedPinger(context.Background(), budgetDownload, "download", 0, newPhaseStats(), samples, budgetSignal)

		usage := budget.snapshot()
		if usage.ControlBytes != 4 || usage.TotalBytes != 4 || budget.reservedTotal != 0 {
			t.Fatalf("usage=%+v reservedTotal=%d, want control=4 total=4 reserved=0", usage, budget.reservedTotal)
		}
	})
}

func TestTransferWorkerFailureSendUnblocksOnContextCancel(t *testing.T) {
	t.Run("acquire_error", func(t *testing.T) {
		cfg := defaultOptions()
		cfg.RequestSize = 8
		run := &runner{
			cfg:      cfg,
			budget:   newByteBudget(cfg),
			selector: newTargetSelector(nil),
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		intervals := make(chan interval, 4)
		failures := make(chan workerFailure) // Unbuffered with no receiver.
		budgetSignal := make(chan struct{}, 1)
		sizer := newRequestSizer(cfg.RequestSize)
		var sizerMu, sequenceMu sync.Mutex
		var sequence uint64
		var active atomic.Int64
		active.Store(1)

		done := make(chan struct{})
		go func() {
			defer close(done)
			run.transferWorker(ctx, time.Now(), budgetDownload, "download", 0, newPhaseStats(), sizer, &sizerMu, intervals, failures, budgetSignal, &sequence, &sequenceMu, &active)
		}()

		time.Sleep(15 * time.Millisecond)
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("transferWorker blocked forever sending acquire error on failures channel")
		}
	})

	t.Run("transfer_error", func(t *testing.T) {
		served := make(chan struct{})
		var once sync.Once
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusForbidden)
			once.Do(func() { close(served) })
		}))
		defer server.Close()

		cfg := defaultOptions()
		cfg.RequestSize = 8
		target := testTarget(server)
		run := &runner{
			cfg:       cfg,
			transport: testTransport(t, server),
			budget:    newByteBudget(cfg),
			selector:  newTargetSelector([]Target{target, target, target}),
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		intervals := make(chan interval, 4)
		failures := make(chan workerFailure) // Unbuffered with no receiver.
		budgetSignal := make(chan struct{}, 1)
		sizer := newRequestSizer(cfg.RequestSize)
		var sizerMu, sequenceMu sync.Mutex
		var sequence uint64
		var active atomic.Int64
		active.Store(1)

		done := make(chan struct{})
		go func() {
			defer close(done)
			run.transferWorker(ctx, time.Now(), budgetDownload, "download", 0, newPhaseStats(), sizer, &sizerMu, intervals, failures, budgetSignal, &sequence, &sequenceMu, &active)
		}()

		select {
		case <-served:
		case <-time.After(time.Second):
			t.Fatal("server never received request")
		}
		time.Sleep(15 * time.Millisecond)
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("transferWorker blocked forever sending transfer failure on failures channel")
		}
	})
}

// A refresh aborted because its caller's attempt ended must not poison the
// selector: the next attempt refreshes again instead of failing the phase.
func TestCancelledTargetRefreshIsRetried(t *testing.T) {
	calls := 0
	selector := newTargetSelector(nil, func(ctx context.Context) ([]Target, error) {
		calls++
		if calls == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return []Target{{ID: 0, URL: "https://a.1.oca.example/x", Host: "a.1.oca.example"}}, nil
	})
	attempt, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := selector.acquire(attempt); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled acquire = %v, want context.Canceled", err)
	}
	target, err := selector.acquire(context.Background())
	if err != nil || target.Host != "a.1.oca.example" {
		t.Fatalf("next acquire = %+v, %v; want the refreshed target", target, err)
	}
}
