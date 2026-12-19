package fastly

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestCapacityUsesCommonClockAndSharedBottleneck(t *testing.T) {
	const chunk = 8 << 10
	const interval = 4 * time.Millisecond
	const ceiling = float64(chunk) * 8 * float64(time.Second) / float64(interval)
	var mu sync.Mutex
	next := time.Now()
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		time.Sleep(75 * time.Millisecond)
		remaining, err := strconv.Atoi(r.URL.Query().Get("bytes"))
		if err != nil {
			t.Error(err)
			return
		}
		for remaining > 0 {
			mu.Lock()
			next = maxTime(next, time.Now()).Add(interval)
			wait := time.Until(next)
			mu.Unlock()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(wait):
			}
			n := min(remaining, chunk)
			if _, err := w.Write(make([]byte, n)); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			remaining -= n
		}
	}))
	defer server.Close()
	cfg := defaultConfig()
	cfg.BaseURL, cfg.Client = server.URL, server.Client()
	var clients []*protocolClient
	for range capacityConnections {
		c, err := newProtocolClient(cfg, "test")
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, c)
		defer c.client.CloseIdleConnections()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := capacityDirection(ctx, clients, false, 64<<10, 800*time.Millisecond, func(uint64, uint64) {})
	if err != nil {
		t.Fatal(err)
	}
	if peak.Load() != capacityConnections {
		t.Fatalf("concurrency = %d, want %d", peak.Load(), capacityConnections)
	}
	if result.bps < ceiling*0.55 || result.bps > ceiling*1.05 {
		t.Fatalf("goodput %.0f bit/s outside shared-link bound %.0f", result.bps, ceiling)
	}
	actual := float64(result.measuredBytes) * 8 / (800 * time.Millisecond).Seconds()
	if result.bps != actual || result.measuredBytes > result.bytes {
		t.Fatalf("goodput %.0f != in-window acknowledged bytes/wall-clock %.0f", result.bps, actual)
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func TestCapacityDrainsAcknowledgmentsAndRejectsRefusals(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusTooManyRequests} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var uploads atomic.Uint64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/ping" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if status != http.StatusOK {
					w.WriteHeader(status)
					return
				}
				n, err := io.Copy(io.Discard, r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				uploads.Add(uint64(n))
				time.Sleep(80 * time.Millisecond)
				_, _ = fmt.Fprint(w, n)
			}))
			defer server.Close()
			cfg := defaultConfig()
			cfg.BaseURL, cfg.Client = server.URL, server.Client()
			var clients []*protocolClient
			for range capacityConnections {
				c, err := newProtocolClient(cfg, "test")
				if err != nil {
					t.Fatal(err)
				}
				clients = append(clients, c)
				defer c.client.CloseIdleConnections()
			}
			result, err := capacityDirection(context.Background(), clients, true, 64<<10, 200*time.Millisecond, func(uint64, uint64) {})
			if status == http.StatusOK {
				limit := float64(uploads.Load()) * 8 / (80 * time.Millisecond).Seconds()
				if err != nil || result.bytes != uploads.Load() || result.measuredBytes >= result.bytes || result.bps <= 0 || result.bps > limit {
					t.Fatalf("acknowledged result = %+v, limit %.0f, err %v", result, limit, err)
				}
			} else if err == nil || result.bps != 0 || result.requests > capacityConnections {
				t.Fatalf("refusal must stop without publishing or retrying: %+v, err %v", result, err)
			}
		})
	}
}

// One edge connection that stalls past the window must not void what the
// other connections acknowledged inside it.
func TestCapacityToleratesAConnectionStalledPastTheWindow(t *testing.T) {
	var stalled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("bytes"))
		if err != nil {
			t.Error(err)
			return
		}
		if stalled.CompareAndSwap(false, true) {
			_, _ = w.Write(make([]byte, 1024))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		time.Sleep(10 * time.Millisecond)
		_, _ = io.CopyN(w, zeroReader{}, int64(n))
	}))
	defer server.Close()
	cfg := defaultConfig()
	cfg.BaseURL, cfg.Client = server.URL, server.Client()
	cfg.Timeout = 400 * time.Millisecond
	var clients []*protocolClient
	for range capacityConnections {
		c, err := newProtocolClient(cfg, "test")
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, c)
		defer c.client.CloseIdleConnections()
	}
	const window = 300 * time.Millisecond
	started := time.Now()
	result, err := capacityDirection(context.Background(), clients, false, 1_000_000, window, func(uint64, uint64) {})
	if err != nil || result.bps <= 0 || result.measuredBytes == 0 {
		t.Fatalf("a stalled connection voided the run: %+v, %v", result, err)
	}
	if took := time.Since(started); took > 3*window {
		t.Fatalf("stalled connection held the direction open for %v", took)
	}
	if want := float64(result.measuredBytes) * 8 / window.Seconds(); result.bps != want {
		t.Fatalf("goodput %.0f, want in-window acknowledged %.0f", result.bps, want)
	}
}

func TestCapacityTerminalRefusalClearsWarmup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ping" {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	cfg := defaultConfig()
	cfg.BaseURL, cfg.Client = server.URL, server.Client()
	recorder := shared.NewRecorder("fastly")
	if err := measureCapacity(context.Background(), cfg, recorder, 10*time.Millisecond); err == nil {
		t.Fatal("expected explicit refusal error")
	}
	final, ok := recorder.Final()
	if !ok || final.Status != shared.StatusError || final.StopReason != "rate_limited" || final.DownloadBPS != nil || final.UploadBPS != nil {
		t.Fatalf("refusal snapshot = %+v", final)
	}
}

func TestCapacityStartsSmallOnSlowLinks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("bytes"))
		if err != nil {
			t.Error(err)
			return
		}
		select {
		case <-time.After(time.Duration(n) * time.Microsecond):
			_, _ = io.CopyN(w, zeroReader{}, int64(n))
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	cfg := defaultConfig()
	cfg.BaseURL, cfg.Client = server.URL, server.Client()
	cfg.Timeout = 500 * time.Millisecond
	client, err := newProtocolClient(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer client.client.CloseIdleConnections()
	result, err := capacityDirection(context.Background(), []*protocolClient{client}, false, 100_000_000, 150*time.Millisecond, func(uint64, uint64) {})
	if err != nil || result.measuredBytes != 100_000 || result.bps <= 0 {
		t.Fatalf("slow-link startup should complete a small request, not time out on 100 MB: %+v, %v", result, err)
	}
}
