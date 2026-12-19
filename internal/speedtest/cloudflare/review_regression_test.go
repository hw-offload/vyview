package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestRedirectsNeverFollowedOrForwarded(t *testing.T) {
	t.Run("cross-origin plaintext", func(t *testing.T) {
		const token = "redirect-canary"
		var redirectedRequests atomic.Int32
		plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirectedRequests.Add(1)
			if authorization := r.Header.Get("Authorization"); authorization != "" {
				t.Errorf("redirect leaked authorization %q", authorization)
			}
		}))
		defer plain.Close()
		tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, plain.URL+"/__down?bytes=0", http.StatusFound)
		}))
		defer tlsServer.Close()
		cfg := testConfig(tlsServer)
		cfg.Mode, cfg.Token = "provisioned", token
		transport, err := newTransport(cfg)
		if err != nil {
			t.Fatal(err)
		}
		sample, err := transport.single(context.Background(), Latency, 0, "")
		var httpError *HTTPError
		if !errors.As(err, &httpError) || httpError.Status != http.StatusFound || sample.DiscardReason != "http_status" {
			t.Fatalf("sample = %+v, error = %v", sample, err)
		}
		if redirectedRequests.Load() != 0 {
			t.Fatal("plaintext redirect target was contacted")
		}
	})

	t.Run("same-origin HTTPS", func(t *testing.T) {
		var redirectedRequests atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/redirected" {
				redirectedRequests.Add(1)
				return
			}
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		transport, err := newTransport(testConfig(server))
		if err != nil {
			t.Fatal(err)
		}
		_, err = transport.single(context.Background(), Latency, 0, "")
		var httpError *HTTPError
		if !errors.As(err, &httpError) || httpError.Status != http.StatusTemporaryRedirect {
			t.Fatalf("redirect error = %v", err)
		}
		if redirectedRequests.Load() != 0 {
			t.Fatal("same-origin redirect was unexpectedly followed")
		}
	})
}

func TestUploadRequiresActualBodyConsumption(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Targets = []string{"https://speed.cloudflare.com"}
	cfg.MaxTotalBytes = 100
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		_, err := io.CopyN(io.Discard, request.Body, 4)
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    request,
		}, nil
	})}
	runner := newRunningRunner(t, cfg)
	sample := runner.runSample(context.Background(), 1, Upload, 10, 1, 0, false, 0, 0)
	if sample.DiscardReason == "" || sample.ObservedBytes != 4 {
		t.Fatalf("early 200 sample = %+v", sample)
	}
	if len(runner.result.Errors) != 1 || !strings.Contains(runner.result.Errors[0].Message, "observed 4") {
		t.Fatalf("upload error = %+v", runner.result.Errors)
	}
	if sample.PayloadBPS != nil || sample.BrowserLikeAdjustedBPS != nil {
		t.Fatal("incomplete upload produced a speed")
	}
	if runner.result.Budgets.ObservedUploadPayloadBytes != 4 {
		t.Fatalf("observed upload budget = %d", runner.result.Budgets.ObservedUploadPayloadBytes)
	}
	// The final reservation snapshot is populated by Run, not this focused
	// sample helper; the ledger itself must still reserve the full request.
	attempted, _ := runner.transport.ledger.snapshot()
	if attempted != 10 {
		t.Fatalf("reserved upload bytes = %d", attempted)
	}
}

func TestUploadShortBodyRetainsTypedError(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Targets = []string{"https://speed.cloudflare.com"}
	cfg.MaxTotalBytes = 100
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody, Request: request}, nil
	})}
	transport, err := newTransport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sample, err := transport.single(context.Background(), Upload, 10, "")
	var bodyError *BodyError
	if !errors.As(err, &bodyError) || !bodyError.Upload || bodyError.Expected != 10 || bodyError.Observed != 0 {
		t.Fatalf("sample = %+v, error = %v", sample, err)
	}
	if sample.ObservedBytes != 0 || sample.DiscardReason != "body_length" {
		t.Fatalf("short upload sample = %+v", sample)
	}
}

func TestMissingServerTimeUsesEstimateEverywhere(t *testing.T) {
	ping, adjustment := correctedPing(10, -1, 3, 0)
	assertNear(t, ping, 7)
	assertNear(t, adjustment, 3)
	ping, adjustment = correctedPing(10, 0, 3, 0)
	assertNear(t, ping, 7)
	assertNear(t, adjustment, 3)

	sample := syntheticSample(Download, 1000, 12*time.Millisecond, 20*time.Millisecond, -1)
	if err := finalizeSample(&sample, 2, 0); err != nil {
		t.Fatal(err)
	}
	assertNear(t, *sample.PingMS, 10)
	assertNear(t, *sample.DurationMS, 30)
	if sample.ServerTimeMS != -1 {
		t.Fatal("raw unavailable server time was overwritten")
	}

	first := syntheticSample(Download, 100, 10*time.Millisecond, 20*time.Millisecond, -1)
	second := syntheticSample(Download, 100, 14*time.Millisecond, 30*time.Millisecond, 0)
	aggregate, err := aggregateBatch(Download, 100, []Sample{first, second}, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertNear(t, *aggregate.PingMS, 8)
	assertNear(t, *aggregate.ServerAdjustmentMS, 2)
	if aggregate.ServerTimeMS != -1 {
		t.Fatalf("aggregate unavailable server time = %v", aggregate.ServerTimeMS)
	}
}

func TestRetryAfterIsRedacted(t *testing.T) {
	const token = "retry-header-canary"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", token)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.Mode, cfg.Token = "provisioned", token
	runner := newRunningRunner(t, cfg)
	runner.runSample(context.Background(), 1, Latency, 0, 1, 0, false, 0, 0)
	if len(runner.result.Errors) != 1 || runner.result.Errors[0].RetryAfter != "[REDACTED]" {
		t.Fatalf("retry-after error = %+v", runner.result.Errors)
	}
	encoded, err := json.Marshal(runner.result)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(token)) {
		t.Fatalf("Retry-After leaked token: %s", encoded)
	}
}

func TestRetryDelayRangeAndContextBound(t *testing.T) {
	now := time.Now()
	for _, value := range []string{"9223372037", "1e100", "1e309", "NaN", "Inf"} {
		if got := retryDelay(value, now); got != 5*time.Second {
			t.Errorf("retryDelay(%q) = %v, want safe fallback", value, got)
		}
	}
	if got := retryDelay("9223372036", now); got <= 0 {
		t.Fatalf("large in-range delay = %v", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepContext(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled zero retry delay = %v", err)
	}
	bounded, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	started := time.Now()
	if err := sleepContext(bounded, time.Duration(math.MaxInt64)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("context-bounded retry delay = %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("context did not bound retry sleep: %v", elapsed)
	}
}

func TestObservedBudgetIndependentOfEligibility(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	runner := newRunningRunner(t, testConfig(server))
	runner.appendSample(Sample{Direction: Download, Bytes: 100, ObservedBytes: 40, DiscardReason: "body_length"})
	runner.appendSample(Sample{Direction: Upload, Bytes: 100, ObservedBytes: 30, DiscardReason: "request_failed"})
	runner.appendSample(Sample{Direction: Download, Bytes: 100, ObservedBytes: 60, DurationMS: floatPointer(1)})
	if runner.result.Budgets.ObservedDownloadPayloadBytes != 100 || runner.result.Budgets.ObservedUploadPayloadBytes != 30 {
		t.Fatalf("observed budget = %+v", runner.result.Budgets)
	}
}

func TestFailedParallelBatchRetainsObservedBytes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Targets = []string{"https://speed.cloudflare.com"}
	cfg.MaxTotalBytes = 100
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		amount := int64(2)
		if request.URL.Query().Get("req") == "0" {
			amount = 3
		}
		if _, err := io.CopyN(io.Discard, request.Body, amount); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusInternalServerError, Header: make(http.Header), Body: http.NoBody, Request: request}, nil
	})}
	runner := newRunningRunner(t, cfg)
	sample := runner.runSample(context.Background(), 1, Upload, 10, 2, 0, false, 0, 0)
	if sample.DiscardReason != "parallel_member_failed" || sample.ObservedBytes != 5 {
		t.Fatalf("failed batch sample = %+v", sample)
	}
	if runner.result.Budgets.ObservedUploadPayloadBytes != 5 {
		t.Fatalf("failed batch observed budget = %+v", runner.result.Budgets)
	}
	attempted, _ := runner.transport.ledger.snapshot()
	if attempted != 20 {
		t.Fatalf("failed batch reservation = %d", attempted)
	}
}

func TestContextErrorsRemainCanonical(t *testing.T) {
	for _, test := range []struct {
		name           string
		parentTimeout  time.Duration
		requestTimeout time.Duration
	}{
		{name: "parent deadline", parentTimeout: 20 * time.Millisecond, requestTimeout: time.Second},
		{name: "request deadline", requestTimeout: 20 * time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Targets = []string{"https://speed.cloudflare.com"}
			cfg.MaxTotalBytes = 100
			cfg.RequestTimeout = test.requestTimeout
			cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				<-request.Context().Done()
				return nil, fmt.Errorf("wrapped transport error: %w", request.Context().Err())
			})}
			transport, err := newTransport(cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			cancel := func() {}
			if test.parentTimeout > 0 {
				ctx, cancel = context.WithTimeout(ctx, test.parentTimeout)
			}
			defer cancel()
			_, err = transport.single(ctx, Latency, 0, "")
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("error = %T %v", err, err)
			}
		})
	}

	cfg := DefaultConfig()
	cfg.Targets = []string{"https://speed.cloudflare.com"}
	cfg.MaxTotalBytes = 100
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	transport, err := newTransport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = transport.single(ctx, Latency, 0, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request error = %v", err)
	}
}

func TestParallelLimitBeforeWork(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxTotalBytes = 1
	cfg.Parallel = MaxParallel + 1
	if err := validateConfig(cfg); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("1 and %d", MaxParallel)) {
		t.Fatalf("parallel limit error = %v", err)
	}
	cfg.Parallel = MaxParallel
	if err := validateConfig(cfg); err != nil {
		t.Fatalf("maximum parallel value rejected: %v", err)
	}

	var calls atomic.Int32
	cfg.Parallel = 1
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("unexpected request")
	})}
	transport, err := newTransport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sample, err := transport.batch(context.Background(), Download, 1, MaxParallel+1)
	if err == nil || sample.DiscardReason != "invalid_parallelism" || calls.Load() != 0 {
		t.Fatalf("excess parallel batch = %+v, error = %v, calls = %d", sample, err, calls.Load())
	}
}

func TestRunUsesUTCTimestampsAndMonotonicDuration(t *testing.T) {
	server, _, _ := compactServer(t, http.StatusOK)
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.DownloadOnly = true
	cfg.MaxTotalBytes = 2_300_000
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if result.StartedAt.Location() != time.UTC || result.FinishedAt.Location() != time.UTC {
		t.Fatalf("timestamps are not UTC: %s, %s", result.StartedAt.Location(), result.FinishedAt.Location())
	}
	if result.Summary.TotalDurationMS < 0 || result.FinishedAt.Before(result.StartedAt) {
		t.Fatalf("invalid run duration: %v ms, %s to %s", result.Summary.TotalDurationMS, result.StartedAt, result.FinishedAt)
	}
	wallDuration := milliseconds(result.FinishedAt.Sub(result.StartedAt))
	if difference := math.Abs(result.Summary.TotalDurationMS - wallDuration); difference > 1 {
		t.Fatalf("monotonic duration %v differs unexpectedly from timestamps %v", result.Summary.TotalDurationMS, wallDuration)
	}
}

type contextBlockingBody struct {
	ctx context.Context
}

func (b *contextBlockingBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (*contextBlockingBody) Close() error { return nil }

func TestMetadataTimeoutBoundsBodyRead(t *testing.T) {
	var requestCtx context.Context
	client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		requestCtx = request.Context()
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: &contextBlockingBody{ctx: request.Context()}, Request: request}, nil
	})}
	cfg := DefaultConfig()
	cfg.RequestTimeout = 20 * time.Millisecond
	cfg.MetadataURL = "https://speed.cloudflare.com/meta"
	started := time.Now()
	_, err := fetchMetadata(context.Background(), cfg, client)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("metadata body timeout = %T %v", err, err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("metadata timeout took %v", elapsed)
	}
	deadline, ok := requestCtx.Deadline()
	if !ok || time.Until(deadline) > cfg.RequestTimeout {
		t.Fatalf("metadata request deadline = %v, present=%v", deadline, ok)
	}
}

func TestMetadataBoundAndTrailingJSON(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
	}{
		{name: "trailing value", body: `{"hostname":"first"} {"hostname":"second"}`},
		{name: "valid prefix beyond limit", body: `{}` + strings.Repeat(" ", maxMetadataBytes)},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(test.body)), Request: request}, nil
			})}
			cfg := DefaultConfig()
			cfg.MetadataURL = "https://speed.cloudflare.com/meta"
			_, err := fetchMetadata(context.Background(), cfg, client)
			if err == nil {
				t.Fatal("invalid bounded metadata was accepted")
			}
		})
	}
}

func TestRunTerminalContextIdentityAndClassification(t *testing.T) {
	for _, test := range []struct {
		name       string
		parent     func() (context.Context, context.CancelFunc)
		maximum    time.Duration
		wantReason string
		wantError  error
	}{
		{name: "parent cancel", parent: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, maximum: time.Hour, wantReason: "interrupted", wantError: context.Canceled},
		{name: "parent deadline wins", parent: func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}, maximum: time.Hour, wantReason: "interrupted", wantError: context.DeadlineExceeded},
		{name: "local max duration", parent: func() (context.Context, context.CancelFunc) {
			return context.Background(), func() {}
		}, maximum: time.Millisecond, wantReason: "max_duration", wantError: context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Schedule = "compact"
			cfg.MaxTotalBytes = 4_500_000
			cfg.MaxDuration = test.maximum
			cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				<-request.Context().Done()
				return nil, request.Context().Err()
			})}
			runner, err := NewRunner(cfg, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := test.parent()
			defer cancel()
			result := runner.Run(ctx)
			if result.Stop.Reason != test.wantReason {
				t.Fatalf("stop reason = %q, want %q", result.Stop.Reason, test.wantReason)
			}
			if err := terminalResultError(result); !errors.Is(err, test.wantError) {
				t.Fatalf("terminal error = %T %v, want %v", err, err, test.wantError)
			}
		})
	}
}

func TestInstrumentationCountsOnlyTransportedAttempts(t *testing.T) {
	var calls atomic.Int32
	cfg := DefaultConfig()
	cfg.MaxTotalBytes = 10
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		var body io.ReadCloser = http.NoBody
		if request.URL.Query().Get("bytes") != "0" {
			body = io.NopCloser(strings.NewReader("x"))
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/octet-stream"}}, Body: body, Request: request}, nil
	})}
	runner := newRunningRunner(t, cfg)
	recorder := &recordingInstrumentation{}
	runner.instrumentation = recorder

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner.runSample(ctx, 1, Latency, 0, 1, 0, false, 0, 0)
	runner.runSample(context.Background(), 1, Download, 11, 1, 0, false, 0, 0)
	if got := runner.instrumentationRequestCount.Load(); got != 0 || calls.Load() != 0 {
		t.Fatalf("preflight/budget attempts counted: requests=%d calls=%d", got, calls.Load())
	}

	runner.runSample(context.Background(), 1, Latency, 0, 1, 0, false, 0, 0)
	runner.runSample(context.Background(), 2, Download, 1, 2, 0, false, 0, 0)
	if got := runner.instrumentationRequestCount.Load(); got != 3 || calls.Load() != 3 {
		t.Fatalf("transported attempts = %d, HTTP calls = %d", got, calls.Load())
	}
	last := recorder.snapshots[len(recorder.snapshots)-1]
	if last.Requests == nil || *last.Requests != 3 {
		t.Fatalf("instrumentation requests = %v, want 3", last.Requests)
	}
}

type failSampleEventWriter struct {
	err error
}

func (w failSampleEventWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"type":"sample"`)) {
		return 0, w.err
	}
	return len(p), nil
}

func TestOutputFailureStopsFurtherRequests(t *testing.T) {
	writeErr := errors.New("sample output failed")
	var calls atomic.Int32
	cfg := DefaultConfig()
	cfg.Schedule = "compact"
	cfg.MaxTotalBytes = 4_500_000
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody, Request: request}, nil
	})}
	writer, err := output.New("jsonl", failSampleEventWriter{err: writeErr}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner(cfg, writer, false)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result := runner.Run(context.Background())
	if !errors.Is(runner.writerError(), writeErr) || result.Stop.Reason != "output_error" || result.Status != "error" {
		t.Fatalf("output result = %q/%q, error=%v", result.Status, result.Stop.Reason, runner.writerError())
	}
	if calls.Load() != 1 {
		t.Fatalf("HTTP calls after intermediate output failure = %d", calls.Load())
	}
	if time.Since(started) > time.Second {
		t.Fatal("output failure did not stop the run promptly")
	}
}

func TestAbortedRoundNotMislabeledMinRoundDuration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var download100kCalls atomic.Int32
	payload100k := make([]byte, 100_000)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bytesParam := r.URL.Query().Get("bytes")
		if bytesParam == "0" {
			w.Header().Set("Server-Timing", "cfReqDur;dur=0.1")
			w.WriteHeader(http.StatusOK)
			return
		}
		if bytesParam == "100000" {
			// Compact schedule DownloadOnly:
			// phase 2: 1x 100000 (BypassMinDuration=true) -> call 1
			// phase 4: 2x 100000 (BypassMinDuration=false) -> calls 2 and 3
			call := download100kCalls.Add(1)
			switch call {
			case 2:
				// Sample 0 of phase 4 exceeds 1000ms.
				time.Sleep(1020 * time.Millisecond)
			case 3:
				// Abort during sample 1 of phase 4 so the phase is partial.
				cancel()
				<-r.Context().Done()
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Server-Timing", "cfReqDur;dur=0.1")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload100k)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.DownloadOnly = true
	cfg.MaxTotalBytes = 10_000_000
	cfg.RequestTimeout = 5 * time.Second
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(ctx)
	if result.Stop.Reason != "interrupted" {
		t.Fatalf("stop reason = %q, want interrupted (stop=%+v)", result.Stop.Reason, result.Stop)
	}
	if got := result.Stop.Directions["download"]; got != "interrupted" {
		t.Fatalf("download stop direction = %q, want interrupted (must not be mislabeled min_round_duration)", got)
	}
	var foundPartial bool
	for _, phase := range result.Schedule.Executed {
		if phase.Type == Download && phase.BytesPerRequest == 100_000 && phase.PlannedCount == 2 {
			foundPartial = true
			if phase.Status != "partial" {
				t.Fatalf("aborted phase status = %q, want partial", phase.Status)
			}
			if phase.StopReason == "min_round_duration" {
				t.Fatalf("aborted phase mislabeled with stop_reason = %q", phase.StopReason)
			}
		}
	}
	if !foundPartial {
		t.Fatalf("did not find expected 2x100k download phase in %+v", result.Schedule.Executed)
	}
}

func TestRecordErrorFirstTerminalWinsAndNonTerminalNoPhaseError(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxTotalBytes = 100
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		return nil, errors.New("unused")
	})}
	runner := newRunningRunner(t, cfg)
	recorder := &recordingInstrumentation{}
	runner.instrumentation = recorder

	runner.recordError(errors.New("metadata_unavailable: http 503"), 0, "", false)
	runner.recordError(&HTTPError{Status: http.StatusTooManyRequests}, 1, Latency, false)
	if len(recorder.snapshots) != 0 {
		t.Fatalf("non-terminal errors flashed instrumentation snapshots: %+v", recorder.snapshots)
	}
	if runner.result.terminalErr != nil {
		t.Fatalf("non-terminal error set terminalErr: %v", runner.result.terminalErr)
	}
	if len(runner.result.Errors) != 2 || runner.result.Errors[0].Code != "metadata_unavailable" || runner.result.Errors[1].Code != "rate_limited" {
		t.Fatalf("recorded non-terminal errors = %+v", runner.result.Errors)
	}

	firstErr := errors.New("first terminal failure")
	secondErr := errors.New("second terminal failure")
	runner.recordError(firstErr, 2, Download, true)
	runner.recordError(secondErr, 3, Upload, true)
	if runner.result.terminalErr == nil || runner.result.terminalErr.Error() != firstErr.Error() {
		t.Fatalf("terminalErr = %v, want first terminal error %q", runner.result.terminalErr, firstErr)
	}
	if len(recorder.snapshots) != 2 {
		t.Fatalf("terminal error snapshot count = %d, want 2", len(recorder.snapshots))
	}
	for index, snapshot := range recorder.snapshots {
		if snapshot.Phase != output.PhaseError {
			t.Fatalf("snapshot[%d].Phase = %q, want %q", index, snapshot.Phase, output.PhaseError)
		}
	}
	decodedCopy := *runner.result
	decodedCopy.Status = "error"
	decodedCopy.terminalErr = nil
	if got := terminalResultError(decodedCopy); got == nil || got.Error() != firstErr.Error() {
		t.Fatalf("terminalResultError fallback = %v, want first terminal error %q", got, firstErr)
	}
}
