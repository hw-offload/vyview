package mlab

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hw-offload/vyview/internal/speedtest/output"
	v2 "github.com/m-lab/locate/api/v2"
	"github.com/m-lab/ndt7-client-go"
	"github.com/m-lab/ndt7-client-go/spec"
)

func TestOfficialClientSecureDefaultsAndCustomURLPreservation(t *testing.T) {
	service, err := url.Parse("wss://private.example:444/ndt/v7/download?access_token=custom-secret&keep=yes")
	if err != nil {
		t.Fatal(err)
	}
	clientInterface, err := newOfficialClient(clientOptions{
		download: true, upload: true, serviceURL: service, ipVersion: "6", sourceIP: netip.MustParseAddr("2001:db8::1"), version: "test-build",
	})
	if err != nil {
		t.Fatal(err)
	}
	client := clientInterface.(*officialClient)
	if client.client.Scheme != "wss" {
		t.Fatalf("scheme = %q", client.client.Scheme)
	}
	if client.client.ClientVersion != "test-build" {
		t.Fatalf("client version = %q", client.client.ClientVersion)
	}
	if ndt7.DefaultWebSocketHandshakeTimeout != 7*time.Second {
		t.Fatalf("official handshake timeout = %v", ndt7.DefaultWebSocketHandshakeTimeout)
	}
	if client.client.Dialer.HandshakeTimeout != ndt7.DefaultWebSocketHandshakeTimeout {
		t.Fatalf("handshake timeout = %v", client.client.Dialer.HandshakeTimeout)
	}
	if client.client.Dialer.TLSClientConfig != nil || client.client.Dialer.NetDialTLSContext != nil {
		t.Fatal("custom TLS configuration could bypass normal verification")
	}
	if client.client.Dialer.NetDialContext == nil {
		t.Fatal("IP family/source-IP dialer not installed")
	}
	if client.serviceURL == service {
		t.Fatal("custom URL was not defensively copied")
	}
	if client.serviceURL.RawQuery != "access_token=custom-secret&keep=yes" || client.serviceURL.Path != "/ndt/v7/download" || client.serviceURL.Port() != "444" {
		t.Fatalf("custom URL changed: %s", client.serviceURL)
	}

	// NetDialContext must also be installed unconditionally for default auto / no-source-IP options.
	defaultClientInterface, err := newOfficialClient(clientOptions{download: true, ipVersion: "auto", version: "test-build"})
	if err != nil {
		t.Fatal(err)
	}
	if defaultClientInterface.(*officialClient).client.Dialer.NetDialContext == nil {
		t.Fatal("NetDialContext not installed unconditionally")
	}
}

func TestCancellationDrainJoinIsBounded(t *testing.T) {
	channel := make(chan spec.Measurement)
	defer close(channel)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		done <- drainDirection(ctx, channel, "download", &latestSamples{}, nil, &runInstrumentation{})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("drain error = %v", err)
		}
	case <-time.After(5 * cancellationDrainLimit):
		t.Fatal("cancellation drain did not return within its bound")
	}
	if elapsed := time.Since(start); elapsed < cancellationDrainLimit {
		t.Fatalf("cleanup returned before bounded join: %v", elapsed)
	}
}

type gateWriter struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	buffer  bytes.Buffer
}

func (w *gateWriter) Write(data []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return w.buffer.Write(data)
}

func TestSlowJSONLWriterCannotBackpressureMeasurementDrain(t *testing.T) {
	gate := &gateWriter{started: make(chan struct{}), release: make(chan struct{})}
	writer, _ := output.New("jsonl", gate, &bytes.Buffer{})
	emitter := newEventEmitter(writer, true)
	emitter.event("run_started", "", nil)
	<-gate.started // The writer is now blocked in its first write.
	for index := 0; index < 1000; index++ {
		emitter.measurement("measurement", "download", map[string]any{"index": index})
		emitter.progressf("sample %d", index)
	}
	emitter.event("direction_completed", "download", map[string]any{"status": "complete"})
	closed := make(chan error, 1)
	go func() { closed <- emitter.close() }()
	close(gate.release)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event writer deadlocked")
	}
	if !strings.Contains(gate.buffer.String(), "direction_completed") || !strings.Contains(gate.buffer.String(), "run_started") {
		t.Fatalf("lifecycle events lost: %s", gate.buffer.String())
	}
}

func TestEventEmitterHeadCompactionAndReuse(t *testing.T) {
	writer, err := output.New("jsonl", io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	emitter := newEventEmitter(writer, false)
	for round := 0; round < 200; round++ {
		emitter.event("tick", "", map[string]any{"round": round})
		// Wait for consumer to drain queue between rounds.
		deadline := time.Now().Add(time.Second)
		for {
			emitter.mu.Lock()
			empty := emitter.pendingLen() == 0
			emitter.mu.Unlock()
			if empty {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("emitter did not drain in time")
			}
			time.Sleep(time.Millisecond)
		}
	}
	emitter.mu.Lock()
	head, length, capacity := emitter.head, len(emitter.queue), cap(emitter.queue)
	emitter.mu.Unlock()
	if err := emitter.close(); err != nil {
		t.Fatal(err)
	}
	if head != 0 || length != 0 {
		t.Fatalf("drained queue not reset: head=%d len=%d", head, length)
	}
	if capacity > 32 {
		t.Fatalf("queue backing array grew unexpectedly across drain cycles: cap=%d", capacity)
	}
}

func testOfficialClientWithRoots(roots *x509.CertPool) func(clientOptions) (measurementClient, error) {
	return func(options clientOptions) (measurementClient, error) {
		clientInterface, err := newOfficialClient(options)
		if err != nil {
			return nil, err
		}
		client := clientInterface.(*officialClient)
		// Trust only the loopback test CA while keeping hostname verification enabled.
		client.client.Dialer.TLSClientConfig = &tls.Config{RootCAs: roots}
		return client, nil
	}
}

func TestOfficialClientMockWSSBlockedIOCancellation(t *testing.T) {
	for _, direction := range []string{"download", "upload"} {
		t.Run(direction, func(t *testing.T) {
			upgraded := make(chan struct{})
			release := make(chan struct{})
			var serverDone sync.WaitGroup
			serverDone.Add(1)

			upgrader := websocket.Upgrader{
				Subprotocols: []string{"net.measurementlab.ndt.v7"},
				CheckOrigin:  func(*http.Request) bool { return true },
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer serverDone.Done()
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				close(upgraded)
				// Stall indefinitely without sending, reading, or closing so the client
				// blocks inside NextReader / ReadMessage / WritePreparedMessage.
				<-release
			}))
			defer func() {
				close(release)
				serverDone.Wait()
				server.Close()
			}()

			pool := x509.NewCertPool()
			pool.AddCert(server.Certificate())
			service, err := url.Parse("wss://" + strings.TrimPrefix(server.URL, "https://") + "/ndt/v7/" + direction + "?access_token=cancel-secret")
			if err != nil {
				t.Fatal(err)
			}
			client, err := testOfficialClientWithRoots(pool)(clientOptions{
				download:   direction == "download",
				upload:     direction == "upload",
				serviceURL: service,
				ipVersion:  "auto",
				version:    "test-cancel",
			})
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var ch <-chan spec.Measurement
			if direction == "download" {
				ch, err = client.StartDownload(ctx)
			} else {
				ch, err = client.StartUpload(ctx)
			}
			if err != nil {
				t.Fatalf("Start %s failed (handshake ctx may have killed conn prematurely): %v", direction, err)
			}
			select {
			case <-upgraded:
			case <-time.After(2 * time.Second):
				t.Fatal("server never observed WebSocket upgrade")
			}

			// Verify connection stays alive after Gorilla's handshake context returns.
			select {
			case _, ok := <-ch:
				if !ok {
					t.Fatal("measurement channel closed immediately after 101 handshake")
				}
			case <-time.After(30 * time.Millisecond):
			}

			drainDone := make(chan error, 1)
			go func() {
				drainDone <- drainDirection(ctx, ch, direction, &latestSamples{}, nil, &runInstrumentation{})
			}()

			startCancel := time.Now()
			cancel()

			select {
			case drainErr := <-drainDone:
				if !errors.Is(drainErr, context.Canceled) {
					t.Fatalf("drainDirection error = %v, want context.Canceled", drainErr)
				}
			case <-time.After(time.Second):
				t.Fatalf("blocked %s I/O did not unblock promptly on direction cancellation", direction)
			}
			if elapsed := time.Since(startCancel); elapsed > 500*time.Millisecond {
				t.Fatalf("cancellation took %v, expected prompt socket close", elapsed)
			}

			// Producer must have closed ch cleanly rather than leaking a drain goroutine.
			select {
			case _, ok := <-ch:
				if ok {
					t.Fatal("measurement channel still open after cancellation")
				}
			case <-time.After(500 * time.Millisecond):
				t.Fatal("measurement channel was not closed after cancellation")
			}
		})
	}
}

// loopbackNDT7 serves one NDT7 download and upload over TLS WebSockets and
// records each request's path, subprotocol, User-Agent and query.
type loopbackNDT7 struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
}

func newLoopbackNDT7(t *testing.T) *loopbackNDT7 {
	t.Helper()
	upgrader := websocket.Upgrader{Subprotocols: []string{"net.measurementlab.ndt.v7"}, CheckOrigin: func(*http.Request) bool { return true }}
	server := &loopbackNDT7{}
	server.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.requests = append(server.requests, r.Clone(context.Background()))
		server.mu.Unlock()
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		switch r.URL.Path {
		case "/ndt/v7/download":
			_ = conn.WriteJSON(spec.Measurement{
				ConnectionInfo: &spec.ConnectionInfo{UUID: "11111111-1111-4111-8111-111111111111"},
				TCPInfo:        makeTCPInfo(1_000_000, 120_000, 0, 125_000, 125, 12_000, 15_000),
			})
			time.Sleep(2 * time.Millisecond)
			_ = conn.WriteMessage(websocket.BinaryMessage, bytes.Repeat([]byte("a"), 32*1024))
		case "/ndt/v7/upload":
			_, _, _ = conn.ReadMessage()
			_ = conn.WriteJSON(spec.Measurement{
				ConnectionInfo: &spec.ConnectionInfo{UUID: "22222222-2222-4222-8222-222222222222"},
				TCPInfo:        makeTCPInfo(1_000_000, 0, 625_000, 0, 0, 14_000, 18_000),
			})
		}
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))
	}))
	t.Cleanup(server.Close)
	return server
}

func (s *loopbackNDT7) target(machine string) v2.Target {
	host := strings.TrimPrefix(s.URL, "https://")
	return v2.Target{Machine: machine, Hostname: "127.0.0.1", Location: &v2.Location{City: "Loopback", Country: "US"},
		URLs: map[string]string{
			downloadURLKey: "wss://" + host + "/ndt/v7/download?access_token=signed-secret&keep=yes",
			uploadURLKey:   "wss://" + host + "/ndt/v7/upload?access_token=signed-secret&keep=yes",
		}}
}

func TestMeasureRunsOfficialClientAgainstLocatedTarget(t *testing.T) {
	server := newLoopbackNDT7(t)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	deps := defaultDependencies()
	deps.newClient = testOfficialClientWithRoots(pool)
	deps.newLocator = func(locatorOptions) (ndt7.Locator, error) {
		return &staticLocator{targets: []v2.Target{server.target("mlab1.loopback")}}, nil
	}
	recorder := output.NewRecorder("mlab")
	if err := measure(context.Background(), Options{ClientVersion: "test-e2e"}, recorder, deps); err != nil {
		t.Fatalf("measure: %v", err)
	}
	final, ok := recorder.Final()
	if !ok || final.Status != output.StatusComplete || final.DownloadBPS == nil || *final.DownloadBPS <= 0 || final.UploadBPS == nil || *final.UploadBPS != 5e6 {
		t.Fatalf("final snapshot = %+v", final)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.requests) != 2 || server.requests[0].URL.Path != "/ndt/v7/download" || server.requests[1].URL.Path != "/ndt/v7/upload" {
		t.Fatalf("requests = %d", len(server.requests))
	}
	for _, req := range server.requests {
		query := req.URL.Query()
		if req.Header.Get("Sec-WebSocket-Protocol") != "net.measurementlab.ndt.v7" || !strings.Contains(req.UserAgent(), "vyview/test-e2e") {
			t.Errorf("%s headers = %v", req.URL.Path, req.Header)
		}
		if query.Get("access_token") != "signed-secret" || query.Get("keep") != "yes" ||
			query.Get("client_arch") != runtime.GOARCH || query.Get("client_os") != runtime.GOOS ||
			query.Get("client_name") != "vyview" || query.Get("client_version") != "test-e2e" ||
			query.Get("client_library_name") != "ndt7-client-go" || query.Get("client_library_version") != ndt7WireLibraryVersion {
			t.Errorf("%s query = %v", req.URL.Path, query)
		}
	}
}

func TestMeasureFailsOverToNextLocatedTarget(t *testing.T) {
	var badHits atomic.Int32
	bad := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		badHits.Add(1)
		http.Error(w, "overloaded", http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	good := newLoopbackNDT7(t)
	pool := x509.NewCertPool()
	pool.AddCert(bad.Certificate())
	pool.AddCert(good.Certificate())
	badHost := strings.TrimPrefix(bad.URL, "https://")
	deps := defaultDependencies()
	deps.newClient = testOfficialClientWithRoots(pool)
	deps.newLocator = func(locatorOptions) (ndt7.Locator, error) {
		return &staticLocator{targets: []v2.Target{
			{Machine: "mlab1.bad", Hostname: "bad.example", URLs: map[string]string{
				downloadURLKey: "wss://" + badHost + "/ndt/v7/download?access_token=bad-token",
				uploadURLKey:   "wss://" + badHost + "/ndt/v7/upload?access_token=bad-token",
			}},
			good.target("mlab2.good"),
		}}, nil
	}
	recorder := output.NewRecorder("mlab")
	if err := measure(context.Background(), Options{}, recorder, deps); err != nil {
		t.Fatalf("failover run: %v", err)
	}
	if badHits.Load() < 1 {
		t.Fatal("first candidate was not attempted before failover")
	}
	if final, ok := recorder.Final(); !ok || final.Status != output.StatusComplete || final.DownloadBPS == nil {
		t.Fatalf("final snapshot = %+v", final)
	}
}

// The WAN page shows only the returned error, so it must carry the first
// recorded issue rather than just the final status.
func TestMeasureErrorNamesTheRecordedIssue(t *testing.T) {
	deps := defaultDependencies()
	deps.newLocator = func(locatorOptions) (ndt7.Locator, error) {
		return &staticLocator{err: errors.New("locate refused: quota exhausted")}, nil
	}
	err := measure(context.Background(), Options{}, output.NewRecorder("mlab"), deps)
	if err == nil || !strings.Contains(err.Error(), "quota exhausted") {
		t.Fatalf("measure error = %v, want the locate failure", err)
	}
}
