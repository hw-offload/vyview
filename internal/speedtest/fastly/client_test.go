package fastly

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMockRouteAndDownloadConformance(t *testing.T) {
	service := newMockService(t)
	client := service.server.Client()

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		request, _ := http.NewRequest(method, service.server.URL+"/ping", nil)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNoContent || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Timing-Allow-Origin") != "*" {
			t.Fatalf("ping response = %s, headers %#v", response.Status, response.Header)
		}
	}

	for _, path := range []string{"/down", "/down?bytes=0"} {
		request, _ := http.NewRequest(http.MethodHead, service.server.URL+path, nil)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK || response.ContentLength != 0 {
			t.Fatalf("HEAD %s = %s length %d", path, response.Status, response.ContentLength)
		}
	}
	for _, query := range []string{"bytes=", "bytes=-1", "bytes=1k", "bytes=+1", "bytes=1.5", "bytes=18446744073709551616"} {
		response, err := client.Get(service.server.URL + "/down?" + query)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", query, response.StatusCode)
		}
	}
	request, _ := http.NewRequest(http.MethodHead, service.server.URL+"/down?bytes=1073741825", nil)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.ContentLength != 1<<30 {
		t.Fatalf("clamped content length = %d, want %d", response.ContentLength, 1<<30)
	}

	response, err = client.Get(service.server.URL + "/down?bytes=100001")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || len(body) != 100001 {
		t.Fatalf("download body length = %d, err %v", len(body), err)
	}
	if !bytes.Equal(body, bytes.Repeat([]byte{0x55}, len(body))) {
		t.Fatal("download fixture is not entirely 0x55")
	}
	if response.Header.Get("Content-Type") != "application/octet-stream" || response.Header.Get("Access-Control-Expose-Headers") != "server-timing" {
		t.Fatalf("download headers = %#v", response.Header)
	}

	response, err = client.Post(service.server.URL+"/ping", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed || response.Header.Get("Allow") == "" {
		t.Fatalf("wrong method = %d Allow %q", response.StatusCode, response.Header.Get("Allow"))
	}
	response, err = client.Get(service.server.URL + "/unknown")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown route status = %d", response.StatusCode)
	}
}

func TestClientPingDownloadAndUpload(t *testing.T) {
	service := newMockService(t)
	client := testProtocolClient(service)

	elapsed, appMS, latency, err := client.ping(context.Background())
	if err != nil || elapsed < 0 || appMS != 0.01 || latency < 0 {
		t.Fatalf("ping = elapsed %v app %v latency %v err %v", elapsed, appMS, latency, err)
	}
	for _, size := range []uint64{0, 1, 100_000} {
		sample := client.download(context.Background(), size)
		if sample.Status != "succeeded" || sample.ActualBytes != size || sample.Mbps == nil {
			t.Fatalf("download %d = %#v", size, sample)
		}
	}
	for _, size := range []uint64{0, 1, 100_000} {
		sample := client.upload(context.Background(), size)
		if sample.Status != "succeeded" || sample.ActualBytes != size || sample.Mbps == nil {
			t.Fatalf("upload %d = %#v", size, sample)
		}
	}
}

func TestUploadWireFramingAndZeros(t *testing.T) {
	var contentLength atomic.Int64
	var contentType atomic.Value
	var chunked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		contentLength.Store(request.ContentLength)
		contentType.Store(request.Header.Get("Content-Type"))
		chunked.Store(len(request.TransferEncoding) > 0)
		body, err := io.ReadAll(request.Body)
		if err != nil || len(body) != 100_000 || !bytes.Equal(body, make([]byte, 100_000)) {
			t.Errorf("invalid upload body: length %d err %v", len(body), err)
		}
		fmt.Fprint(writer, "100000")
	}))
	defer server.Close()
	client, err := newProtocolClient(Config{BaseURL: server.URL, Timeout: 2 * time.Second, Client: server.Client(), AllowHTTP: true}, "test")
	if err != nil {
		t.Fatal(err)
	}
	sample := client.upload(context.Background(), 100_000)
	if sample.Status != "succeeded" {
		t.Fatalf("upload = %#v", sample)
	}
	if contentLength.Load() != 100_000 || chunked.Load() || contentType.Load() != "" {
		t.Fatalf("ContentLength=%d chunked=%v Content-Type=%q", contentLength.Load(), chunked.Load(), contentType.Load())
	}
}

func TestDownloadIntegrityFailures(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"short", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write(make([]byte, 99))
		}},
		{"long", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, 101))
		}},
		{"status", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }},
		{"read error", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write(make([]byte, 10))
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				t.Error("hijacking unsupported")
				return
			}
			connection, _, err := hijacker.Hijack()
			if err == nil {
				connection.Close()
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(test.handler)
			defer server.Close()
			client, _ := newProtocolClient(Config{BaseURL: server.URL, Timeout: 2 * time.Second, Client: server.Client(), AllowHTTP: true}, "test")
			sample := client.download(context.Background(), 100)
			if sample.Status == "succeeded" || sample.Mbps != nil || sample.Error == nil {
				t.Fatalf("invalid body admitted: %#v", sample)
			}
		})
	}
}

func TestUploadAcknowledgmentFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		ack    string
	}{
		{"wrong", 200, "99"}, {"negative", 200, "-100"}, {"decimal", 200, "1e2"},
		{"trailing", 200, "100junk"}, {"oversized", 200, strings.Repeat("1", 129)},
		{"status", 503, "100"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				_, _ = io.Copy(io.Discard, request.Body)
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.ack)
			}))
			defer server.Close()
			client, _ := newProtocolClient(Config{BaseURL: server.URL, Timeout: 2 * time.Second, Client: server.Client(), AllowHTTP: true}, "test")
			sample := client.upload(context.Background(), 100)
			if sample.Status == "succeeded" || sample.Mbps != nil || sample.Error == nil {
				t.Fatalf("invalid acknowledgment admitted: %#v", sample)
			}
		})
	}
}

func TestUploadAcknowledgmentTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client, _ := newProtocolClient(Config{BaseURL: server.URL, Timeout: 50 * time.Millisecond, Client: server.Client(), AllowHTTP: true}, "test")
	sample := client.upload(context.Background(), 100)
	if sample.Error == nil || sample.Error.Kind != "timeout" {
		t.Fatalf("acknowledgment timeout = %#v", sample)
	}
}

func TestMetadataDecodeAndBounds(t *testing.T) {
	valid := validMetadataJSON(t)
	var object map[string]any
	if err := json.Unmarshal(valid, &object); err != nil {
		t.Fatal(err)
	}
	object["unknown"] = "ignored"
	withUnknown, _ := json.Marshal(object)
	meta, err := decodeMeta(withUnknown)
	if err != nil || meta.POP.Code != "SYN" || meta.Store == "" {
		t.Fatalf("valid metadata = %#v, %v", meta, err)
	}

	for _, field := range []string{"ip", "asn", "org", "city", "country", "coordinates", "pop", "protocol", "version", "cargo"} {
		copyObject := cloneJSONObject(t, object)
		delete(copyObject, field)
		body, _ := json.Marshal(copyObject)
		if _, err := decodeMeta(body); err == nil {
			t.Errorf("missing %s accepted", field)
		}
	}
	for _, field := range []string{"ip", "org", "city", "country", "protocol", "version", "cargo"} {
		copyObject := cloneJSONObject(t, object)
		copyObject[field] = 42
		body, _ := json.Marshal(copyObject)
		if _, err := decodeMeta(body); err == nil {
			t.Errorf("wrong type %s accepted", field)
		}
	}
	copyObject := cloneJSONObject(t, object)
	copyObject["coordinates"] = map[string]any{"latitude": 91, "longitude": 0}
	body, _ := json.Marshal(copyObject)
	if _, err := decodeMeta(body); err == nil {
		t.Fatal("out-of-range coordinates accepted")
	}
	if _, err := decodeMeta(append(valid, []byte(` {}`)...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	if _, err := readBounded(strings.NewReader(strings.Repeat(" ", maxMetadataBytes+1)), maxMetadataBytes); err == nil {
		t.Fatal("oversized metadata accepted")
	}

	service := newMockService(t)
	meta, err = testProtocolClient(service).meta(context.Background())
	if err != nil || meta.Cargo != UpstreamRelease {
		t.Fatalf("client metadata = %#v, %v", meta, err)
	}
}

func TestTLSServerWithInjectedSystemRootEquivalent(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(validMetadataJSON(t))
	}))
	defer server.Close()
	client, err := newProtocolClient(Config{BaseURL: server.URL, Timeout: 2 * time.Second, Client: server.Client()}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.meta(context.Background()); err != nil {
		t.Fatalf("TLS metadata with test root failed: %v", err)
	}
}

func TestServerTimingMultipleHeaderLines(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Server-Timing", "other;dur=1000")
		w.Header().Add("Server-Timing", "app;dur=0")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, _ := newProtocolClient(Config{BaseURL: server.URL, Timeout: 2 * time.Second, Client: server.Client(), AllowHTTP: true}, "test")
	_, app, _, err := client.ping(context.Background())
	if err != nil || app != 0 {
		t.Fatalf("multiple Server-Timing lines: app=%v err=%v", app, err)
	}
}

func TestTransportHTTPVersionEnforcementAndNoCompression(t *testing.T) {
	buildClient := func(t *testing.T, server *httptest.Server, httpVersion string) *http.Client {
		t.Helper()
		cfg := defaultConfig()
		cfg.HTTPVersion = httpVersion
		rt, err := newTransport(cfg)
		if err != nil {
			t.Fatalf("newTransport(%q): %v", httpVersion, err)
		}
		tr, ok := rt.(*http.Transport)
		if !ok {
			t.Fatalf("transport type = %T, want *http.Transport", rt)
		}
		if !tr.DisableCompression {
			t.Fatalf("DisableCompression = false for httpVersion=%q", httpVersion)
		}
		if tr.Protocols == nil {
			t.Fatalf("Protocols is nil for httpVersion=%q", httpVersion)
		}
		switch httpVersion {
		case "1":
			if !tr.Protocols.HTTP1() || tr.Protocols.HTTP2() {
				t.Fatalf("httpVersion=1 protocols = %s, want HTTP1 only", tr.Protocols)
			}
		case "2":
			if tr.Protocols.HTTP1() || !tr.Protocols.HTTP2() {
				t.Fatalf("httpVersion=2 protocols = %s, want HTTP2 only", tr.Protocols)
			}
		default:
			if !tr.Protocols.HTTP1() || !tr.Protocols.HTTP2() {
				t.Fatalf("httpVersion=%q protocols = %s, want HTTP1+HTTP2", httpVersion, tr.Protocols)
			}
		}
		tr.DialContext = (&net.Dialer{Timeout: 2 * time.Second}).DialContext
		tr.TLSClientConfig.RootCAs = server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
		return &http.Client{Transport: tr, Timeout: 2 * time.Second}
	}

	t.Run("http2 fails against http1-only ALPN server without fallback", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()

		client := buildClient(t, server, "2")
		resp, err := client.Get(server.URL + "/ping")
		if err == nil {
			resp.Body.Close()
			t.Fatalf("expected HTTP/2-only client to fail against HTTP/1.1-only server, got %s", resp.Proto)
		}
		if hits.Load() != 0 {
			t.Fatalf("HTTP/1.1-only server handled %d requests despite --http-version 2", hits.Load())
		}
	})

	t.Run("http2 fails against http1-only server without ALPN", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		server.TLS = &tls.Config{NextProtos: []string{}}
		server.StartTLS()
		defer server.Close()

		client := buildClient(t, server, "2")
		resp, err := client.Get(server.URL + "/ping")
		if err == nil {
			resp.Body.Close()
			t.Fatalf("expected HTTP/2-only client to fail when server skips ALPN, got %s", resp.Proto)
		}
		if !strings.Contains(err.Error(), "HTTP/2") {
			t.Fatalf("expected HTTP/2 negotiation error, got: %v", err)
		}
		if hits.Load() != 0 {
			t.Fatalf("no-ALPN server handled %d requests despite --http-version 2", hits.Load())
		}
	})

	t.Run("http2 succeeds on h2 server and injects no Accept-Encoding", func(t *testing.T) {
		var gotProto atomic.Value
		var gotAcceptEncoding atomic.Value
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotProto.Store(r.Proto)
			gotAcceptEncoding.Store(strings.Join(r.Header.Values("Accept-Encoding"), ","))
			w.WriteHeader(http.StatusNoContent)
		}))
		server.EnableHTTP2 = true
		server.StartTLS()
		defer server.Close()

		client := buildClient(t, server, "2")
		resp, err := client.Get(server.URL + "/ping")
		if err != nil {
			t.Fatalf("HTTP/2 request failed: %v", err)
		}
		resp.Body.Close()
		if gotProto.Load() != "HTTP/2.0" {
			t.Fatalf("negotiated proto = %v, want HTTP/2.0", gotProto.Load())
		}
		if gotAcceptEncoding.Load() != "" {
			t.Fatalf("unexpected Accept-Encoding header injected: %q", gotAcceptEncoding.Load())
		}
	})

	t.Run("http1 forces HTTP/1.1 against dual h2+h1 server and injects no Accept-Encoding", func(t *testing.T) {
		var gotProto atomic.Value
		var gotAcceptEncoding atomic.Value
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotProto.Store(r.Proto)
			gotAcceptEncoding.Store(strings.Join(r.Header.Values("Accept-Encoding"), ","))
			w.WriteHeader(http.StatusNoContent)
		}))
		server.EnableHTTP2 = true
		server.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
		server.StartTLS()
		defer server.Close()

		client := buildClient(t, server, "1")
		resp, err := client.Get(server.URL + "/ping")
		if err != nil {
			t.Fatalf("HTTP/1.1 request failed: %v", err)
		}
		resp.Body.Close()
		if gotProto.Load() != "HTTP/1.1" {
			t.Fatalf("negotiated proto = %v, want HTTP/1.1", gotProto.Load())
		}
		if gotAcceptEncoding.Load() != "" {
			t.Fatalf("unexpected Accept-Encoding header injected: %q", gotAcceptEncoding.Load())
		}

		autoClient := buildClient(t, server, "auto")
		resp, err = autoClient.Get(server.URL + "/ping")
		if err != nil {
			t.Fatalf("auto HTTP request failed: %v", err)
		}
		resp.Body.Close()
		if gotProto.Load() != "HTTP/2.0" {
			t.Fatalf("auto negotiated proto = %v, want HTTP/2.0", gotProto.Load())
		}
		if gotAcceptEncoding.Load() != "" {
			t.Fatalf("auto injected Accept-Encoding header: %q", gotAcceptEncoding.Load())
		}
	})
}

func TestSafeDialContextPreservesContextErrorsAndSourceIPFamily(t *testing.T) {
	dial := safeDialContext(defaultConfig(), &net.Dialer{})

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dial(canceledCtx, "tcp", "nonexistent.invalid:443"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled dial error = %v, want context.Canceled", err)
	}

	expiredCtx, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expire()
	if _, err := dial(expiredCtx, "tcp", "nonexistent.invalid:443"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired dial error = %v, want context.DeadlineExceeded", err)
	}

	v4Cfg := defaultConfig()
	v4Cfg.IPVersion = "auto"
	v4Cfg.SourceIP = "203.0.113.10"
	if got := effectiveIPVersion(v4Cfg); got != "4" {
		t.Fatalf("effectiveIPVersion(v4 SourceIP) = %q, want 4", got)
	}
	v4Dial := safeDialContext(v4Cfg, &net.Dialer{})
	if _, err := v4Dial(context.Background(), "tcp", "[2606:2800:220:1:248:1893:25c8:1946]:443"); err == nil || !strings.Contains(err.Error(), "no permitted address") {
		t.Fatalf("v4 SourceIP dialing IPv6 literal = %v, want no permitted address", err)
	}

	v6Cfg := defaultConfig()
	v6Cfg.IPVersion = "auto"
	v6Cfg.SourceIP = "2606:2800:220:1::1"
	if got := effectiveIPVersion(v6Cfg); got != "6" {
		t.Fatalf("effectiveIPVersion(v6 SourceIP) = %q, want 6", got)
	}
	v6Dial := safeDialContext(v6Cfg, &net.Dialer{})
	if _, err := v6Dial(context.Background(), "tcp", "93.184.216.34:443"); err == nil || !strings.Contains(err.Error(), "no permitted address") {
		t.Fatalf("v6 SourceIP dialing IPv4 literal = %v, want no permitted address", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransferNetworkErrorChecksRequestContext(t *testing.T) {
	tests := []struct {
		name     string
		makeCtx  func() (context.Context, context.CancelFunc)
		wantKind string
	}{
		{
			name: "canceled",
			makeCtx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			wantKind: "canceled",
		},
		{
			name: "timeout",
			makeCtx: func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			},
			wantKind: "timeout",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			httpClient := &http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return nil, errors.New("opaque transport failure")
				}),
			}
			client, err := newProtocolClient(Config{
				BaseURL:   "https://speed.edgecompute.app",
				Timeout:   time.Second,
				Client:    httpClient,
				AllowHTTP: false,
			}, "test")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := tc.makeCtx()
			defer cancel()

			down := client.download(ctx, 100)
			if down.Error == nil || down.Error.Kind != tc.wantKind {
				t.Fatalf("download error = %#v, want kind %q", down.Error, tc.wantKind)
			}
			up := client.upload(ctx, 100)
			if up.Error == nil || up.Error.Kind != tc.wantKind {
				t.Fatalf("upload error = %#v, want kind %q", up.Error, tc.wantKind)
			}
		})
	}
}

func cloneJSONObject(t *testing.T, input map[string]any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(input)
	var output map[string]any
	if err := json.Unmarshal(body, &output); err != nil {
		t.Fatal(err)
	}
	return output
}
