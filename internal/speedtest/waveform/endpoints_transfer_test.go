package waveform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAllTwelveEndpointMappings(t *testing.T) {
	endpoints := DefaultEndpoints()
	for stream := 0; stream < 12; stream++ {
		downloadURL, n, err := endpoints.TransferURL(download, stream, 10000.6, uint64(stream+1))
		if err != nil {
			t.Fatal(err)
		}
		if n != 10001 {
			t.Fatalf("stream %d N=%d, want rounded 10001", stream, n)
		}
		host := "speed.cloudflare.com"
		path := "/__down"
		if stream >= 6 {
			host = fmt.Sprintf("ping-cf-%d.waveform.com", stream-6)
			path = "/down"
		}
		want := fmt.Sprintf("https://%s%s?bytes=10001&uuid=%d", host, path, stream+1)
		if downloadURL != want {
			t.Errorf("stream %d download=%q, want %q", stream, downloadURL, want)
		}
		uploadURL, _, err := endpoints.TransferURL(upload, stream, 10000.6, 0)
		if err != nil {
			t.Fatal(err)
		}
		upPath := "/__up"
		if stream >= 6 {
			upPath = "/up"
		}
		want = fmt.Sprintf("https://%s%s", host, upPath)
		if uploadURL != want {
			t.Errorf("stream %d upload=%q, want %q", stream, uploadURL, want)
		}
	}
	for host := 0; host < 6; host++ {
		cf, _ := endpoints.LatencyURL(sourceCloudflare, host)
		fastly, _ := endpoints.LatencyURL(sourceFastly, host)
		if cf != fmt.Sprintf("https://latency-c%d.waveform.com/down?bytes=0", host) || strings.Contains(cf, "uuid") {
			t.Errorf("Cloudflare latency route %q", cf)
		}
		if fastly != fmt.Sprintf("https://waveform-speedtest-%d.global.ssl.fastly.net/", host) || strings.Contains(fastly, "uuid") {
			t.Errorf("Fastly latency route %q", fastly)
		}
	}
}

func TestRequestCounterConcurrentMonotonicFromOne(t *testing.T) {
	var counter requestCounter
	const count = 100
	values := make(chan uint64, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); values <- counter.Next() }()
	}
	wg.Wait()
	close(values)
	seen := make(map[uint64]bool)
	for value := range values {
		if value < 1 || value > count || seen[value] {
			t.Fatalf("invalid or duplicate request ID %d", value)
		}
		seen[value] = true
	}
}

func localEndpoints(raw string) EndpointMap {
	endpoints := DefaultEndpoints()
	endpoints.WebBase = raw + "/tools/bufferbloat"
	endpoints.CloudflareTransfer = raw
	for i := 0; i < 6; i++ {
		endpoints.WaveformTransfer[i] = raw
		endpoints.CloudflareLatency[i] = raw
		endpoints.FastlyLatency[i] = raw
	}
	return endpoints
}

func TestUploadSnapshotsCanceledAndEarlyResponses(t *testing.T) {
	for _, early := range []bool{false, true} {
		t.Run(fmt.Sprintf("early_response=%t", early), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			const block = 1 << 20
			done := make(chan struct{})
			client := &http.Client{Transport: waveformRoundTripper(func(req *http.Request) (*http.Response, error) {
				var prefix [32]byte
				if _, err := io.ReadFull(req.Body, prefix[:]); err != nil {
					t.Errorf("reading upload prefix: %v", err)
				}
				go func() {
					defer close(done)
					defer req.Body.Close()
					_, _ = io.CopyN(io.Discard, req.Body, block/2)
				}()
				if !early {
					cancel()
					return nil, req.Context().Err()
				}
				return &http.Response{StatusCode: http.StatusRequestEntityTooLarge, Body: http.NoBody}, nil
			})}
			engine := &transferEngine{client: client, endpoints: localEndpoints("http://example.test"), budget: newByteBudget(0), requestTimeout: time.Second}
			record, err := engine.Transfer(ctx, upload, 0, block, "uplink", "active")
			<-done
			if early && (err != nil || record.Status != http.StatusRequestEntityTooLarge) || !early && classifyError(err) != "cancelled" {
				t.Fatalf("unexpected upload outcome: record=%+v err=%v", record, err)
			}
			if got := record.ActualUploadBytes; got < 32 || got >= block || got != engine.budget.upload.Load() {
				t.Fatalf("invalid upload snapshot: bytes=%d ledger=%d", got, engine.budget.upload.Load())
			}
		})
	}
}

func TestTransfersDrainAndSeparateActualBytes(t *testing.T) {
	var mu sync.Mutex
	uploadBodies := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/__down", "/down":
			n, _ := strconv.Atoi(req.URL.Query().Get("bytes"))
			if req.Method != http.MethodGet || req.ContentLength != 0 {
				t.Errorf("download method/body mismatch: %s length=%d", req.Method, req.ContentLength)
			}
			_, _ = w.Write(make([]byte, n))
		case "/__up", "/up":
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Error(err)
			}
			for _, value := range body {
				if value != '0' {
					t.Fatal("upload body contains nonzero byte")
				}
			}
			mu.Lock()
			uploadBodies[req.URL.Path] += len(body)
			mu.Unlock()
			if got := req.Header.Get("Content-Type"); got != "" {
				t.Errorf("application Content-Type=%q, want omitted", got)
			}
			_, _ = w.Write([]byte("ok"))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	budget := newByteBudget(1 << 20)
	engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: budget, requestTimeout: time.Second}
	for stream := 0; stream < 12; stream++ {
		record, err := engine.Transfer(context.Background(), download, stream, 128, "downlink", "active")
		if err != nil || record.ActualDownloadBytes != 128 || record.RequestedBytes != 128 {
			t.Fatalf("download stream %d record=%+v err=%v", stream, record, err)
		}
		if record.RequestUUID == nil || *record.RequestUUID != uint64(stream+1) {
			t.Fatalf("request ID=%v", record.RequestUUID)
		}
		record, err = engine.Transfer(context.Background(), upload, stream, 96, "uplink", "active")
		if err != nil || record.ActualUploadBytes != 96 || record.ActualDownloadBytes != 2 {
			t.Fatalf("upload stream %d record=%+v err=%v", stream, record, err)
		}
	}
	if budget.download.Load() != 12*128+12*2 || budget.upload.Load() != 12*96 || budget.total.Load() != 12*(128+96+2) {
		t.Fatalf("dual ledger mismatch: %+v", budget.snapshot())
	}
	if uploadBodies["/__up"] != 6*96 || uploadBodies["/up"] != 6*96 {
		t.Fatalf("upload bodies=%v", uploadBodies)
	}
}

func TestShortResponseRetainsRequestedCompatibilityBytes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte("short"))
	}))
	defer server.Close()
	budget := newByteBudget(1000)
	engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: budget, requestTimeout: time.Second}
	record, err := engine.Transfer(context.Background(), download, 0, 100, "downlink", "active")
	if err != nil {
		t.Fatal(err)
	}
	if record.RequestedBytes != 100 || record.ActualDownloadBytes != 5 {
		t.Fatalf("record=%+v", record)
	}
	collector := newLoadedCollector(newPhase("downlink"), 0, newEventSink(mustTestWriter(t, "json"), false), newErrorLog(newEventSink(mustTestWriter(t, "json"), false)))
	collector.Add(record)
	if collector.cumulativeRequested != 100 || collector.cumulativeActual != 5 {
		t.Fatalf("collector requested=%d actual=%d", collector.cumulativeRequested, collector.cumulativeActual)
	}
}

func TestHTTPErrorStatusStillProducesDrainedTransfer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("1234567"))
	}))
	defer server.Close()
	engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: newByteBudget(1000), requestTimeout: time.Second}
	record, err := engine.Transfer(context.Background(), download, 0, 7, "downlink", "active")
	if err != nil || record.Status != 503 || record.ActualDownloadBytes != 7 {
		t.Fatalf("non-success status was incorrectly filtered: record=%+v err=%v", record, err)
	}
}

func TestActualByteOverrunStopsRun(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write(make([]byte, 100))
	}))
	defer server.Close()
	budget := newByteBudget(50)
	engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: budget, requestTimeout: time.Second}
	record, err := engine.Transfer(context.Background(), download, 0, 10, "downlink", "active")
	if !errorsIsMaxBytes(err) || record.ActualDownloadBytes != 50 || budget.total.Load() != 50 {
		t.Fatalf("actual cap not enforced without overshoot: record=%+v err=%v", record, err)
	}
	select {
	case <-budget.stop:
	default:
		t.Fatal("budget stop was not signaled")
	}
	if err := budget.Reserve(0); !errorsIsMaxBytes(err) {
		t.Fatalf("new zero-byte work allowed after actual cap: %v", err)
	}
}

func TestConcurrentTransferReadsNeverOvershootActualCap(t *testing.T) {
	for _, d := range []direction{download, upload} {
		t.Run(string(d), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodGet {
					_, _ = w.Write(make([]byte, 1<<20))
					return
				}
				_, _ = io.Copy(io.Discard, req.Body)
				_, _ = w.Write([]byte("ok"))
			}))
			defer server.Close()
			const cap = int64(100003)
			budget := newByteBudget(cap)
			engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: budget, requestTimeout: time.Second}
			start := make(chan struct{})
			records := make([]TransferRecord, 12)
			var wg sync.WaitGroup
			for stream := range records {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					records[stream], _ = engine.Transfer(context.Background(), d, stream, 1<<20, d.phaseName(), "active")
				}()
			}
			close(start)
			wg.Wait()

			var observed int64
			for _, record := range records {
				observed += record.ActualDownloadBytes + record.ActualUploadBytes
			}
			if budget.total.Load() != cap || observed != cap {
				t.Fatalf("actual bytes overshot or diverged: budget=%d records=%d cap=%d records=%+v", budget.total.Load(), observed, cap, records)
			}
			select {
			case <-budget.stop:
			default:
				t.Fatal("concurrent cap did not signal stop")
			}
		})
	}
}

func errorsIsMaxBytes(err error) bool { return err != nil && classifyError(err) == "max_total_bytes" }

func commitTestBytes(budget *byteBudget, d direction, n int) error {
	buffer := make([]byte, n)
	_, commit, err := budget.prepareRead(context.Background(), d, buffer)
	if err != nil {
		return err
	}
	return commit(n)
}

func TestDefaultZeroBudgetIsUnlimitedAndTracksPlannedBytes(t *testing.T) {
	budget := newByteBudget(0)
	if err := budget.Reserve(8 << 30); err != nil {
		t.Fatal(err)
	}
	if err := commitTestBytes(budget, download, 4096); err != nil {
		t.Fatal(err)
	}
	if err := commitTestBytes(budget, upload, 2048); err != nil {
		t.Fatal(err)
	}
	if err := commitTestBytes(budget, download, 0); err != nil {
		t.Fatal(err)
	}
	if err := budget.Reserve(8 << 30); err != nil {
		t.Fatal(err)
	}
	snapshot := budget.snapshot()
	if snapshot.RequestedBytesReserved != 16<<30 || snapshot.ActualPayloadBytes != 6144 || snapshot.ActualDownloadBytes != 4096 || snapshot.ActualUploadBytes != 2048 {
		t.Fatalf("zero-cap ledger=%+v", snapshot)
	}
	select {
	case <-budget.stop:
		t.Fatal("disabled byte cap signaled stop")
	default:
	}
}

func TestHighReservationsDoNotConsumeActualCap(t *testing.T) {
	budget := newByteBudget(100)
	if err := budget.Reserve(1 << 30); err != nil {
		t.Fatal(err)
	}
	if err := commitTestBytes(budget, download, 40); err != nil {
		t.Fatalf("actual payload was blocked by reservation: %v", err)
	}
	if err := budget.Reserve(1 << 30); err != nil {
		t.Fatalf("second high reservation blocked remaining actual capacity: %v", err)
	}
	if err := commitTestBytes(budget, upload, 60); !errorsIsMaxBytes(err) {
		t.Fatalf("actual cap error=%v", err)
	}
	if budget.total.Load() != 100 || budget.reserved.Load() != 2<<30 {
		t.Fatalf("actual/reserved ledger=%+v", budget.snapshot())
	}
	if err := budget.Reserve(0); !errorsIsMaxBytes(err) {
		t.Fatalf("new work allowed after actual cap: %v", err)
	}
}

func TestReservationRechecksStopBeforeStartingRequest(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		_, _ = w.Write(make([]byte, 10))
	}))
	defer server.Close()
	budget := newByteBudget(100)
	budget.beforeCommit = func() {
		budget.stopOnce.Do(func() { close(budget.stop) })
	}
	engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: budget, requestTimeout: time.Second}
	record, err := engine.Transfer(context.Background(), download, 0, 10, "downlink", "active")
	if !errorsIsMaxBytes(err) || record.Error != "max_total_bytes" || requests.Load() != 0 {
		t.Fatalf("post-CAS stop started a request: record=%+v err=%v requests=%d", record, err, requests.Load())
	}
	if budget.reserved.Load() != 10 {
		t.Fatalf("reservation accounting=%d, want 10", budget.reserved.Load())
	}
}

func TestTransferCancellationAndTimeout(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		started <- struct{}{}
		select {
		case <-req.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer server.Close()
	engine := &transferEngine{client: server.Client(), endpoints: localEndpoints(server.URL), budget: newByteBudget(1000), requestTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := engine.Transfer(ctx, download, 0, 10, "downlink", "active"); done <- err }()
	<-started
	cancel()
	select {
	case err := <-done:
		if classifyError(err) != "cancelled" {
			t.Fatalf("cancellation error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled transfer did not join")
	}

	short := engine
	short.requestTimeout = 20 * time.Millisecond
	_, err := engine.Transfer(context.Background(), download, 0, 10, "downlink", "active")
	if classifyError(err) != "request_timeout" {
		t.Fatalf("request timeout error=%v", err)
	}
}

func TestLatencyAndTransferURLsRemainDistinct(t *testing.T) {
	endpoints := localEndpoints("http://example.invalid")
	raw, _ := endpoints.LatencyURL(sourceCloudflare, 2)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Path != "/down" || parsed.RawQuery != "bytes=0" {
		t.Fatalf("latency URL=%q", raw)
	}
}

func TestTransferBodyStallReachesErrBodyStalledAndProgressingLargeTransferSucceeds(t *testing.T) {
	t.Run("stalled body returns errBodyStalled", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("chunk1"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-req.Context().Done():
			case <-time.After(time.Second):
			}
		}))
		defer server.Close()

		cfg := defaultConfig()
		cfg.requestTimeout = 50 * time.Millisecond
		client, err := cfg.httpClient()
		if err != nil {
			t.Fatal(err)
		}
		engine := &transferEngine{
			client:         client,
			endpoints:      localEndpoints(server.URL),
			budget:         newByteBudget(0),
			requestTimeout: cfg.requestTimeout,
		}
		record, err := engine.Transfer(context.Background(), download, 0, 1024, "downlink", "active")
		if !errors.Is(err, errBodyStalled) {
			t.Fatalf("stalled body err=%v, want errBodyStalled", err)
		}
		if record.Error != "request_timeout" || record.ActualDownloadBytes != 6 {
			t.Fatalf("stalled body record=%+v", record)
		}
	})

	t.Run("progressing download exceeding requestTimeout succeeds", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			chunk := make([]byte, 64)
			for i := 0; i < 6; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				select {
				case <-req.Context().Done():
					return
				case <-time.After(25 * time.Millisecond):
				}
			}
		}))
		defer server.Close()

		cfg := defaultConfig()
		cfg.requestTimeout = 70 * time.Millisecond
		client, err := cfg.httpClient()
		if err != nil {
			t.Fatal(err)
		}
		engine := &transferEngine{
			client:         client,
			endpoints:      localEndpoints(server.URL),
			budget:         newByteBudget(0),
			requestTimeout: cfg.requestTimeout,
		}
		record, err := engine.Transfer(context.Background(), download, 0, 384, "downlink", "active")
		if err != nil {
			t.Fatalf("progressing download failed: err=%v record=%+v", err, record)
		}
		if record.ActualDownloadBytes != 384 || record.DurationMS < 120 {
			t.Fatalf("unexpected progressing download record=%+v", record)
		}
	})

	t.Run("progressing upload exceeding requestTimeout succeeds", func(t *testing.T) {
		client := &http.Client{Transport: waveformRoundTripper(func(req *http.Request) (*http.Response, error) {
			buf := make([]byte, 64)
			for {
				_, err := req.Body.Read(buf)
				if err == io.EOF {
					break
				}
				if err != nil {
					return nil, err
				}
				select {
				case <-req.Context().Done():
					return nil, req.Context().Err()
				case <-time.After(25 * time.Millisecond):
				}
			}
			return &http.Response{StatusCode: http.StatusOK, Proto: "HTTP/1.1", Body: io.NopCloser(strings.NewReader("ok"))}, nil
		})}
		engine := &transferEngine{
			client:         client,
			endpoints:      localEndpoints("http://example.test"),
			budget:         newByteBudget(0),
			requestTimeout: 70 * time.Millisecond,
		}
		const payload = 384 // 6 reads * 25ms = 150ms > 70ms requestTimeout
		record, err := engine.Transfer(context.Background(), upload, 0, payload, "uplink", "active")
		if err != nil {
			t.Fatalf("progressing upload failed: err=%v record=%+v", err, record)
		}
		if record.ActualUploadBytes != payload || record.DurationMS < 120 {
			t.Fatalf("unexpected progressing upload record=%+v", record)
		}
	})
}
