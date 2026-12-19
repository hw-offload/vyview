package cloudflare

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
	"golang.org/x/net/http2"
)

func TestHTTP2AdvertisesMultiGigabitReceiveCredit(t *testing.T) {
	window := make(chan uint32, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.EnableHTTP2 = true
	server.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(_ *http.Server, c *tls.Conn, _ http.Handler) {
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			preface := make([]byte, len(http2.ClientPreface))
			if _, err := io.ReadFull(c, preface); err != nil {
				t.Error(err)
				return
			}
			framer := http2.NewFramer(c, c)
			for {
				frame, err := framer.ReadFrame()
				if err != nil {
					return
				}
				switch f := frame.(type) {
				case *http2.SettingsFrame:
					if !f.IsAck() {
						if size, ok := f.Value(http2.SettingInitialWindowSize); ok {
							window <- size
						}
						framer.WriteSettings()
						framer.WriteSettingsAck()
					}
				case *http2.HeadersFrame:
					framer.WriteHeaders(http2.HeadersFrameParam{
						StreamID: f.StreamID, EndHeaders: true, EndStream: true,
						BlockFragment: []byte{0x88}, // HPACK :status 200.
					})
					return
				}
			}
		},
	}
	server.StartTLS()
	defer server.Close()
	cfg := DefaultConfig()
	client, err := newHTTPClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	defer client.CloseIdleConnections()
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// A 5 Gb/s stream at 50 ms RTT needs at least this bandwidth-delay product.
	const bdp = 5_000_000_000 / 8 / 20
	select {
	case size := <-window:
		if size < bdp {
			t.Fatalf("HTTP/2 stream credit = %d bytes; need >= %d for 5 Gb/s at 50 ms RTT", size, bdp)
		}
	default:
		t.Fatal("client did not advertise stream receive credit")
	}
}

type observedRequest struct {
	Method        string
	Path          string
	Bytes         string
	During        string
	Request       string
	Authorization string
	ContentType   string
	ContentLength int64
	Body          []byte
	Encoding      string
}

func testConfig(server *httptest.Server) Config {
	cfg := DefaultConfig()
	cfg.Targets = []string{server.URL}
	cfg.Client = server.Client()
	cfg.MaxTotalBytes = 10_000_000
	cfg.RequestTimeout = time.Second
	return cfg
}

func newRunningRunner(t *testing.T, cfg Config) *Runner {
	t.Helper()
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	runner.result = &Result{RunID: "test", Samples: make([]Sample, 0), Errors: make([]Error, 0), Stop: Stop{Directions: map[string]string{}}}
	return runner
}

func TestTransportExactDownloadAndUpload(t *testing.T) {
	requests := make(chan observedRequest, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- observedRequest{r.Method, r.URL.Path, r.URL.Query().Get("bytes"), r.URL.Query().Get("during"), r.URL.Query().Get("req"), r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.ContentLength, body, r.Header.Get("Accept-Encoding")}
		if r.URL.Path == "/__down" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Server-Timing", "cfReqDur;dur=2.5")
			size, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
			_, _ = w.Write(make([]byte, size))
			return
		}
		_, _ = w.Write([]byte("accepted"))
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.Mode = "provisioned"
	cfg.Token = "opaque-canary"
	transport, err := newTransport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	download, err := transport.single(context.Background(), Download, 16, "")
	if err != nil || download.ObservedBytes != 16 || download.ServerTimeMS != 2.5 {
		t.Fatalf("download = %+v, %v", download, err)
	}
	request := <-requests
	if request.Method != http.MethodGet || request.Path != "/__down" || request.Bytes != "16" || len(request.Body) != 0 {
		t.Fatalf("download request = %+v", request)
	}
	if request.Authorization != "Bearer opaque-canary" || request.Encoding != "identity" {
		t.Fatalf("download headers = %+v", request)
	}
	upload, err := transport.single(context.Background(), Upload, 12, "")
	if err != nil || upload.ObservedBytes != 12 {
		t.Fatalf("upload = %+v, %v", upload, err)
	}
	request = <-requests
	if request.Method != http.MethodPost || request.Path != "/__up" || request.Bytes != "12" || request.ContentType != "application/octet-stream" || request.ContentLength != 12 || !bytes.Equal(request.Body, make([]byte, 12)) {
		t.Fatalf("upload request = %+v", request)
	}
	if request.Request != "" {
		t.Fatal("sequential request unexpectedly has req annotation")
	}
}

func TestPublicModeSendsNoAuthorization(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, exists := r.Header["Authorization"]; exists {
			t.Error("public request contained Authorization")
		}
		w.Header().Set("Content-Type", "application/octet-stream")
	}))
	defer server.Close()
	transport, err := newTransport(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.single(context.Background(), Latency, 0, "idle"); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadBodyValidation(t *testing.T) {
	tests := []struct {
		name        string
		body        []byte
		contentType string
		want        string
	}{
		{name: "short", body: make([]byte, 3), contentType: "application/octet-stream", want: "short"},
		{name: "overlong", body: make([]byte, 5), contentType: "application/octet-stream", want: "overlong"},
		{name: "content type", body: make([]byte, 4), contentType: "text/plain", want: "Content-Type"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				_, _ = w.Write(test.body)
			}))
			defer server.Close()
			transport, err := newTransport(testConfig(server))
			if err != nil {
				t.Fatal(err)
			}
			_, err = transport.single(context.Background(), Download, 4, "")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestZeroProbeRejectsBody(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("x"))
	}))
	defer server.Close()
	transport, err := newTransport(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	_, err = transport.single(context.Background(), Latency, 0, "")
	var bodyError *BodyError
	if !errors.As(err, &bodyError) || bodyError.Kind != "overlong" {
		t.Fatalf("error = %v", err)
	}
}

func TestProvisionedStatusPolicy(t *testing.T) {
	for _, status := range []int{400, 401, 403, 408, 413, 429} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(status)
			}))
			defer server.Close()
			cfg := testConfig(server)
			cfg.Mode, cfg.Token = "provisioned", "secret"
			runner := newRunningRunner(t, cfg)
			sample := runner.runSample(context.Background(), 1, Latency, 0, 1, 0, false, 0, 0)
			if sample.DiscardReason != "http_status" || requests.Load() != 1 {
				t.Fatalf("sample = %+v, requests = %d", sample, requests.Load())
			}
			if runner.stopReason != errorCode(&HTTPError{Status: status}, "provisioned") || len(runner.result.Errors) != 1 || !runner.result.Errors[0].Terminal || runner.result.Errors[0].Code != errorCode(&HTTPError{Status: status}, "provisioned") {
				t.Fatalf("stop = %q, errors = %+v", runner.stopReason, runner.result.Errors)
			}
		})
	}
}

func TestPublic429RetriesThreeTimes(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := requests.Add(1)
		if attempt <= 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(make([]byte, 16))
	}))
	defer server.Close()
	runner := newRunningRunner(t, testConfig(server))
	sample := runner.runSample(context.Background(), 2, Download, 16, 1, 0, false, 0, 0)
	if sample.DiscardReason != "" || requests.Load() != 4 {
		t.Fatalf("sample = %+v, requests = %d", sample, requests.Load())
	}
	attempted, _ := runner.transport.ledger.snapshot()
	if attempted != 64 || len(runner.result.Errors) != 3 {
		t.Fatalf("reservation = %d, errors = %d", attempted, len(runner.result.Errors))
	}
	for index, entry := range runner.result.Errors {
		if entry.Code != "rate_limited" {
			t.Fatalf("public 429 error[%d].Code = %q, want rate_limited", index, entry.Code)
		}
	}
}

type triggerWriter struct {
	needle string
	once   sync.Once
	hit    chan struct{}
}

func (w *triggerWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(w.needle)) {
		w.once.Do(func() { close(w.hit) })
	}
	return len(p), nil
}

func TestRetryDelayCancellation(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	retrying := make(chan struct{})
	writer, err := output.New("human", io.Discard, &triggerWriter{needle: "public_429_retry=", hit: retrying})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner(testConfig(server), writer, true)
	if err != nil {
		t.Fatal(err)
	}
	runner.result = &Result{RunID: "test", Samples: make([]Sample, 0), Errors: make([]Error, 0), Stop: Stop{Directions: map[string]string{}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-retrying
		cancel()
	}()
	started := time.Now()
	sample := runner.runSample(ctx, 1, Latency, 0, 1, 0, false, 0, 0)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("retry cancellation waited %v", elapsed)
	}
	if requests.Load() != 1 || sample.DiscardReason != "http_status" {
		t.Fatalf("requests = %d, sample = %+v", requests.Load(), sample)
	}
	if len(runner.result.Errors) != 2 || runner.result.Errors[0].Code != "rate_limited" || runner.result.Errors[0].Status != http.StatusTooManyRequests || runner.result.Errors[1].Code != "canceled" {
		t.Fatalf("retry cancellation errors = %+v", runner.result.Errors)
	}
}

func TestLocalBudgetRefusesBeforeDial(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.MaxTotalBytes = 15
	runner := newRunningRunner(t, cfg)
	sample := runner.runSample(context.Background(), 1, Download, 16, 1, 0, false, 0, 0)
	if requests.Load() != 0 || sample.DiscardReason != "local_byte_budget" || runner.stopReason != "local_byte_budget" {
		t.Fatalf("requests = %d, sample = %+v, stop = %q", requests.Load(), sample, runner.stopReason)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestTokenRedactionEverywhere(t *testing.T) {
	const token = "token-canary-563267"
	cfg := DefaultConfig()
	cfg.Mode, cfg.Token = "provisioned", token
	cfg.MaxTotalBytes = 100
	cfg.Client = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("backend rejected %s", token)
	})}
	var stdout, stderr bytes.Buffer
	writer, _ := output.New("json", &stdout, &stderr)
	runner, err := NewRunner(cfg, writer, true)
	if err != nil {
		t.Fatal(err)
	}
	runner.result = &Result{RunID: "test", Samples: make([]Sample, 0), Errors: make([]Error, 0)}
	sample := runner.runSample(context.Background(), 1, Latency, 0, 1, 0, false, 0, 0)
	if sample.DiscardReason == "" {
		t.Fatal("request unexpectedly succeeded")
	}
	encoded, err := json.Marshal(runner.result)
	if err != nil {
		t.Fatal(err)
	}
	runner.result.Status = "error"
	termErr := terminalResultError(*runner.result)
	if termErr == nil {
		t.Fatal("expected terminal error")
	}
	combined := string(encoded) + stdout.String() + stderr.String() + termErr.Error()
	if strings.Contains(combined, token) || !strings.Contains(combined, "[REDACTED]") {
		t.Fatalf("redaction failed: %s", combined)
	}
	if strings.Contains(termErr.Error(), token) || !strings.Contains(termErr.Error(), "[REDACTED]") {
		t.Fatalf("terminalResultError leaked token: %q", termErr.Error())
	}
}

func TestUploadOverlongResponseBodyRejected(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("x"), int(maxUploadResponseBytes)+512))
	}))
	defer server.Close()
	transport, err := newTransport(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	sample, err := transport.single(context.Background(), Upload, 32, "")
	var bodyErr *BodyError
	if !errors.As(err, &bodyErr) || bodyErr.Kind != "overlong" || !bodyErr.Upload || !bodyErr.Response {
		t.Fatalf("expected upload response overlong BodyError, got sample=%+v err=%v", sample, err)
	}
}

func TestParallelFailureCancelsSibling(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("req") == "0" {
			close(started)
			<-r.Context().Done()
			close(canceled)
			return
		}
		<-started
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	transport, err := newTransport(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	sample, err := transport.batch(context.Background(), Download, 1, 2)
	if err == nil || sample.DiscardReason != "parallel_member_failed" {
		t.Fatalf("sample = %+v, error = %v", sample, err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("sibling was not canceled")
	}
}

func TestRequestCancellationDuringBody(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0})
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	transport, err := newTransport(testConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	_, err = transport.single(ctx, Download, 100, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled body read error = %T %v", err, err)
	}
}

func writeTestCAFile(t *testing.T, server *httptest.Server) string {
	t.Helper()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, certificate, 0o600); err != nil {
		t.Fatal(err)
	}
	return caPath
}

func TestHTTPVersionEnforcement(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
	})

	t.Run("dual protocol server honors 1, 2, and auto", func(t *testing.T) {
		server := httptest.NewUnstartedServer(handler)
		server.EnableHTTP2 = true
		server.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
		server.StartTLS()
		defer server.Close()
		caPath := writeTestCAFile(t, server)

		for _, test := range []struct {
			version   string
			wantProto string
			wantHTTP1 bool
			wantHTTP2 bool
		}{
			{version: "1", wantProto: "HTTP/1.1", wantHTTP1: true, wantHTTP2: false},
			{version: "2", wantProto: "HTTP/2.0", wantHTTP1: false, wantHTTP2: true},
			{version: "auto", wantProto: "HTTP/2.0", wantHTTP1: true, wantHTTP2: true},
		} {
			t.Run(test.version, func(t *testing.T) {
				cfg := DefaultConfig()
				cfg.Targets = []string{server.URL}
				cfg.MaxTotalBytes = 1024
				cfg.RequestTimeout = 2 * time.Second
				cfg.HTTPVersion = test.version
				cfg.CACertificate = caPath
				tr, err := newTransport(cfg)
				if err != nil {
					t.Fatal(err)
				}
				httpTransport := tr.client.Transport.(*http.Transport)
				if httpTransport.Protocols == nil || httpTransport.Protocols.HTTP1() != test.wantHTTP1 || httpTransport.Protocols.HTTP2() != test.wantHTTP2 {
					t.Fatalf("Protocols = %+v, want HTTP1=%v HTTP2=%v", httpTransport.Protocols, test.wantHTTP1, test.wantHTTP2)
				}
				sample, err := tr.single(context.Background(), Latency, 0, "")
				if err != nil {
					t.Fatalf("http-version=%s failed: %v", test.version, err)
				}
				if sample.Protocol != test.wantProto {
					t.Fatalf("http-version=%s negotiated %q, want %q", test.version, sample.Protocol, test.wantProto)
				}
			})
		}
	})

	t.Run("HTTP/1.1-only server rejects http-version 2 without fallback", func(t *testing.T) {
		server := httptest.NewTLSServer(handler)
		defer server.Close()
		caPath := writeTestCAFile(t, server)

		cfg := DefaultConfig()
		cfg.Targets = []string{server.URL}
		cfg.MaxTotalBytes = 1024
		cfg.RequestTimeout = 2 * time.Second
		cfg.HTTPVersion = "2"
		cfg.CACertificate = caPath
		tr, err := newTransport(cfg)
		if err != nil {
			t.Fatal(err)
		}
		sample, err := tr.single(context.Background(), Latency, 0, "")
		if err == nil {
			t.Fatalf("http-version=2 silently fell back to %q on HTTP/1.1-only server", sample.Protocol)
		}
		if sample.Protocol != "" {
			t.Fatalf("failed http-version=2 request recorded protocol %q", sample.Protocol)
		}
	})

	t.Run("no-ALPN TLS server rejects http-version 2 without fallback", func(t *testing.T) {
		server := httptest.NewUnstartedServer(handler)
		server.TLS = &tls.Config{NextProtos: []string{}}
		server.StartTLS()
		defer server.Close()
		caPath := writeTestCAFile(t, server)

		cfg := DefaultConfig()
		cfg.Targets = []string{server.URL}
		cfg.MaxTotalBytes = 1024
		cfg.RequestTimeout = 2 * time.Second
		cfg.HTTPVersion = "2"
		cfg.CACertificate = caPath
		tr, err := newTransport(cfg)
		if err != nil {
			t.Fatal(err)
		}
		sample, err := tr.single(context.Background(), Latency, 0, "")
		if err == nil {
			t.Fatalf("http-version=2 silently fell back to %q on no-ALPN server", sample.Protocol)
		}
	})
}

func TestNon200BoundedDrainReusesHTTP1Connection(t *testing.T) {
	var requests atomic.Int32
	var mu sync.Mutex
	var remoteAddrs []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		remoteAddrs = append(remoteAddrs, r.RemoteAddr)
		mu.Unlock()
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "rate limited\n")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 16))
	}))
	defer server.Close()

	cfg := DefaultConfig()
	cfg.Targets = []string{server.URL}
	cfg.MaxTotalBytes = 1024
	cfg.RequestTimeout = 2 * time.Second
	cfg.HTTPVersion = "1"
	cfg.CACertificate = writeTestCAFile(t, server)
	runner := newRunningRunner(t, cfg)
	sample := runner.runSample(context.Background(), 1, Download, 16, 1, 0, false, 0, 0)
	if sample.DiscardReason != "" || requests.Load() != 2 {
		t.Fatalf("sample = %+v, requests = %d", sample, requests.Load())
	}
	if !sample.ConnectionReused {
		t.Fatalf("expected HTTP/1.1 connection reuse after bounded 429 body drain; addrs=%v", remoteAddrs)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(remoteAddrs) != 2 || remoteAddrs[0] != remoteAddrs[1] {
		t.Fatalf("remote addresses = %v, want identical reused connection", remoteAddrs)
	}
}

func TestTransportRecordedTimestampsAreUTC(t *testing.T) {
	// In Go, time.Now().Location() is always time.Local (pointer-distinct from
	// time.UTC even on UTC hosts), so checking Location() == time.UTC proves
	// .UTC() was called without mutating process-global time.Local.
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
	if result.Status != "complete" || len(result.Samples) == 0 {
		t.Fatalf("status=%q samples=%d errors=%+v", result.Status, len(result.Samples), result.Errors)
	}
	assertUTC := func(label string, ts time.Time) {
		t.Helper()
		if ts.Location() != time.UTC {
			t.Fatalf("%s location = %v, want UTC", label, ts.Location())
		}
	}
	assertUTC("StartedAt", result.StartedAt)
	assertUTC("FinishedAt", result.FinishedAt)
	for i, sample := range result.Samples {
		assertUTC(fmt.Sprintf("sample[%d].MeasTime", i), sample.MeasTime)
		if sample.RequestStart != nil {
			assertUTC(fmt.Sprintf("sample[%d].RequestStart", i), *sample.RequestStart)
		}
		if sample.ResponseStart != nil {
			assertUTC(fmt.Sprintf("sample[%d].ResponseStart", i), *sample.ResponseStart)
		}
		if sample.FinalHeaders != nil {
			assertUTC(fmt.Sprintf("sample[%d].FinalHeaders", i), *sample.FinalHeaders)
		}
		if sample.ResponseEnd != nil {
			assertUTC(fmt.Sprintf("sample[%d].ResponseEnd", i), *sample.ResponseEnd)
		}
		if len(sample.TraceEvents) == 0 {
			t.Fatalf("sample[%d] had no trace events", i)
		}
		for j, event := range sample.TraceEvents {
			assertUTC(fmt.Sprintf("sample[%d].TraceEvents[%d].At (%s)", i, j, event.Name), event.At)
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("+05:30")) {
		t.Fatalf("serialized result leaked local timezone offset: %s", encoded)
	}
}
