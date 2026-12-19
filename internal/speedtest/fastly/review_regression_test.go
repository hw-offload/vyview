package fastly

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestMeasurementRefusalsTerminateRun(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests} {
		for _, route := range []string{"/ping", "/down", "/up"} {
			t.Run(fmt.Sprintf("%d_%s", status, route), func(t *testing.T) {
				var mu sync.Mutex
				var calls []string
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					calls = append(calls, r.URL.Path)
					mu.Unlock()
					switch r.URL.Path {
					case "/meta":
						_, _ = w.Write(validMetadataJSON(t))
					case "/start":
						w.WriteHeader(http.StatusNoContent)
					case "/finish", "/share":
						w.WriteHeader(http.StatusNoContent)
					case "/ping":
						if route == "/ping" {
							w.WriteHeader(status)
						} else {
							w.WriteHeader(http.StatusNoContent)
						}
					case "/down":
						if route == "/down" {
							w.WriteHeader(status)
							return
						}
						_, _ = w.Write(make([]byte, 100_000))
					case "/up":
						_, _ = io.Copy(io.Discard, r.Body)
						if route == "/up" {
							w.WriteHeader(status)
							return
						}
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
				cfg.LatencySamples = 25
				cfg.MaxPayloadSize = 100_000
				derivePlans(&cfg, route == "/down", route == "/up")
				cfg.MaxTotalBytes = plannedBytes(cfg.Download) + plannedBytes(cfg.Upload) + failureBytePadding
				state := runTestMeasurement(cfg)

				if state.result.Stop.Reason != "refused" || state.result.Status != "failed" || state.result.Error == nil || state.result.Error.Kind != "refused" {
					t.Fatalf("refusal result = status %s stop %#v error %#v", state.result.Status, state.result.Stop, state.result.Error)
				}
				var returnedStatus *httpStatusError
				if !errors.As(state.runErr, &returnedStatus) || returnedStatus.Status != status {
					t.Fatalf("terminal error = %v, want HTTP %d", state.runErr, status)
				}

				mu.Lock()
				defer mu.Unlock()
				var pingCount, refusedCount int
				for _, call := range calls {
					if call == "/ping" {
						pingCount++
					}
					if call == route {
						refusedCount++
					}
					if call == "/finish" || call == "/share" {
						t.Fatalf("request after refusal: %s; calls %#v", call, calls)
					}
					if route == "/ping" && (call == "/down" || call == "/up") {
						t.Fatalf("transfer after ping refusal: %#v", calls)
					}
					if route == "/down" && call == "/up" {
						t.Fatalf("upload after download refusal: %#v", calls)
					}
				}
				if route == "/ping" && pingCount != 1 {
					t.Fatalf("ping attempts after refusal = %d, calls %#v", pingCount, calls)
				}
				if refusedCount != 1 {
					t.Fatalf("refused route attempts = %d, calls %#v", refusedCount, calls)
				}
			})
		}
	}
}

func TestLoadedPingRefusalCancelsActiveDownload(t *testing.T) {
	downloadStarted := make(chan struct{})
	var downloadOnce sync.Once
	var mu sync.Mutex
	var calls []string
	var pingCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/meta":
			_, _ = w.Write(validMetadataJSON(t))
		case "/start":
			w.WriteHeader(http.StatusNoContent)
		case "/ping":
			count := int(pingCount.Add(1))
			if count == 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			select {
			case <-downloadStarted:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusTooManyRequests)
		case "/down":
			w.Header().Set("Content-Length", "100000")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			downloadOnce.Do(func() { close(downloadStarted) })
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

	started := time.Now()
	state := runTestMeasurement(cfg)
	if time.Since(started) > 2*time.Second {
		t.Fatal("loaded refusal did not promptly cancel active download")
	}
	if state.result.Stop.Reason != "refused" || state.result.Stop.Direction != "download" {
		t.Fatalf("loaded refusal stop = %#v", state.result.Stop)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, call := range calls {
		if call == "/up" || call == "/finish" || call == "/share" {
			t.Fatalf("request after loaded refusal: %s; calls %#v", call, calls)
		}
	}
	if got := countCalls(calls, "/ping"); got != 2 {
		t.Fatalf("loaded refusal was retried or followed by pings: %d, calls %#v", got, calls)
	}
}

func TestMetadataRefusalHasNoFollowUpRequests(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	cfg := defaultConfig()
	cfg.BaseURL = server.URL
	cfg.AllowHTTP = true
	cfg.Client = server.Client()
	derivePlans(&cfg, false, false)
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + plannedBytes(cfg.Upload) + failureBytePadding
	state := runTestMeasurement(cfg)
	if state.result.Stop.Reason != "refused" || calls.Load() != 1 {
		t.Fatalf("metadata refusal stop=%#v calls=%d", state.result.Stop, calls.Load())
	}
}

func TestRedirectsNeverChangeTarget(t *testing.T) {
	tests := []struct {
		name       string
		targetTLS  bool
		sameOrigin bool
	}{
		{name: "https to http"},
		{name: "cross origin https", targetTLS: true},
		{name: "same origin", sameOrigin: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var targetHits atomic.Int32
			var target *httptest.Server
			if !test.sameOrigin {
				handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					targetHits.Add(1)
				})
				if test.targetTLS {
					target = httptest.NewTLSServer(handler)
				} else {
					target = httptest.NewServer(handler)
				}
				defer target.Close()
			}
			origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.sameOrigin && r.URL.Path == "/actual" {
					targetHits.Add(1)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				location := "/actual"
				if !test.sameOrigin {
					location = target.URL + "/stolen"
				}
				w.Header().Set("Location", location)
				w.WriteHeader(http.StatusTemporaryRedirect)
			}))
			defer origin.Close()
			client, err := newProtocolClient(Config{BaseURL: origin.URL, Timeout: time.Second, Client: origin.Client()}, "test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.meta(context.Background()); err == nil {
				t.Fatal("redirect response was accepted as metadata")
			}
			if targetHits.Load() != 0 {
				t.Fatalf("redirect target was contacted %d times", targetHits.Load())
			}
		})
	}
}

func TestDeadlineErrorsRemainIdentifiable(t *testing.T) {
	service := newMockService(t)
	cfg := serviceConfig(service)
	client, _ := newProtocolClient(cfg, "test")
	writer, _ := shared.New("json", io.Discard, io.Discard)
	run := newRunner(cfg, client, newEventOutput(writer), "test", "native", time.Now())
	phase, direction := "transfer", "download"
	if !run.contextStopped(context.Background(), context.Background(), context.DeadlineExceeded, phase, direction, 100_000, 0) {
		t.Fatal("deadline was not recognized")
	}
	if !errors.Is(run.state.runErr, context.DeadlineExceeded) {
		t.Fatalf("deadline error = %v", run.state.runErr)
	}
	if run.state.result.Stop.Reason != "request_timeout" {
		t.Fatalf("deadline stop = %#v", run.state.result.Stop)
	}
}

func countCalls(calls []string, path string) int {
	count := 0
	for _, call := range calls {
		if call == path {
			count++
		}
	}
	return count
}
