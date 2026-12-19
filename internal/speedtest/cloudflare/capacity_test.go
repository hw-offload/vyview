package cloudflare

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

// Each request is paced to streamRate bytes/s, like a single TCP flow held
// back by RTT and congestion control, so only separate connections can add up.
const streamRate = 4 << 20

var acceptedDownloadSizes = map[int]bool{0: true, 100_000: true, 1_000_000: true, 10_000_000: true, 25_000_000: true}

func pacedServer(t *testing.T, conns *sync.Map) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conns.Store(r.RemoteAddr, true)
		chunk := make([]byte, 32<<10)
		pause := time.Duration(float64(len(chunk)) / streamRate * float64(time.Second))
		switch r.URL.Path {
		case "/__down":
			size, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
			// The live service answers sizes off its own schedule with 403.
			if !acceptedDownloadSizes[size] {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(size))
			for sent := 0; sent < size; sent += len(chunk) {
				n := min(len(chunk), size-sent)
				if _, err := w.Write(chunk[:n]); err != nil {
					return
				}
				if size > 0 {
					time.Sleep(pause)
				}
			}
		case "/__up":
			for {
				if _, err := io.ReadFull(r.Body, chunk); err != nil {
					break
				}
				time.Sleep(pause)
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func capacityTransport(t *testing.T, server *httptest.Server) *transport {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Targets = []string{server.URL}
	cfg.MaxTotalBytes = 1 << 30
	cfg.Client = server.Client()
	tr, err := newTransport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestCapacityAggregatesSeparateConnections(t *testing.T) {
	var conns sync.Map
	server := pacedServer(t, &conns)
	defer server.Close()
	recorder := &recordingInstrumentation{}
	if err := measureCapacity(context.Background(), capacityTransport(t, server), recorder, time.Second); err != nil {
		t.Fatal(err)
	}
	final := recorder.snapshots[len(recorder.snapshots)-1]
	if final.Status != output.StatusComplete || final.DownloadBPS == nil || final.UploadBPS == nil || final.LatencyMS == nil || final.JitterMS == nil {
		t.Fatalf("final snapshot = %+v", final)
	}
	perStream := float64(streamRate * 8)
	for name, rate := range map[string]float64{"download": *final.DownloadBPS, "upload": *final.UploadBPS} {
		// One serial stream cannot exceed perStream; eight must add up.
		if rate < 4*perStream || rate > 8.5*perStream {
			t.Errorf("%s = %.0f bit/s, want about %d separate streams of %.0f", name, rate, capacityConnections, perStream)
		}
	}
	count := 0
	conns.Range(func(_, _ any) bool { count++; return true })
	if count < capacityConnections {
		t.Fatalf("used %d connections, want at least %d", count, capacityConnections)
	}
}

func TestCapacityRefusalPublishesNoBandwidth(t *testing.T) {
	for _, tc := range []struct {
		status int
		reason string
	}{
		{http.StatusTooManyRequests, "rate_limited"},
		{http.StatusForbidden, "refused"},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("bytes") == "0" {
					w.Header().Set("Content-Type", "application/octet-stream")
					return
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			recorder := &recordingInstrumentation{}
			err := measureCapacity(context.Background(), capacityTransport(t, server), recorder, time.Second)
			var httpError *HTTPError
			if !errors.As(err, &httpError) || httpError.Status != tc.status {
				t.Fatalf("err = %v, want HTTP %d", err, tc.status)
			}
			final := recorder.snapshots[len(recorder.snapshots)-1]
			if final.Status != output.StatusError || final.StopReason != tc.reason || final.DownloadBPS != nil || final.UploadBPS != nil {
				t.Fatalf("refused run must not report throughput: %+v", final)
			}
		})
	}
}
