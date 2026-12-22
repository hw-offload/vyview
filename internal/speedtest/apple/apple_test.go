package apple

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

// limiter shares one rate across every handler, like a bottleneck link.
type limiter struct {
	mu   sync.Mutex
	rate float64 // bytes per second
	next time.Time
}

func (l *limiter) take(n int) {
	l.mu.Lock()
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	wait := l.next.Sub(now)
	l.next = l.next.Add(time.Duration(float64(n) / l.rate * float64(time.Second)))
	l.mu.Unlock()
	time.Sleep(wait)
}

type fixture struct {
	srv   *httptest.Server
	mu    sync.Mutex
	conns map[string]bool
	bad   []string
}

func newFixture(t *testing.T, rate float64, largeStatus int) *fixture {
	t.Helper()
	f := &fixture{conns: map[string]bool{}}
	lim := &limiter{rate: rate}
	chunk := make([]byte, 64<<10)
	mux := http.NewServeMux()
	check := func(r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "identity" || r.ProtoMajor != 2 {
			f.mu.Lock()
			f.bad = append(f.bad, r.URL.Path+" "+r.Proto+" "+r.Header.Get("Accept-Encoding"))
			f.mu.Unlock()
		}
	}
	mux.HandleFunc("/config", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		u := f.srv.URL
		json.NewEncoder(w).Encode(map[string]any{"urls": map[string]string{
			"small_https_download_url": u + "/small",
			"large_https_download_url": u + "/large",
			"https_upload_url":         u + "/slurp",
		}})
	})
	mux.HandleFunc("/small", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		w.Write([]byte{0})
	})
	mux.HandleFunc("/large", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		f.mu.Lock()
		f.conns[r.RemoteAddr] = true
		f.mu.Unlock()
		if largeStatus != http.StatusOK {
			w.WriteHeader(largeStatus)
			return
		}
		for r.Context().Err() == nil {
			lim.take(len(chunk))
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/slurp", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		buf := make([]byte, 64<<10)
		for {
			n, err := io.ReadFull(r.Body, buf)
			lim.take(n)
			if err != nil {
				return
			}
		}
	})
	f.srv = httptest.NewUnstartedServer(mux)
	f.srv.EnableHTTP2 = true
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) options() Options {
	return Options{
		ConfigURL:    f.srv.URL + "/config",
		MaxDirection: 8 * time.Second,
		TLSConfig:    f.srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),
		interval:     100 * time.Millisecond,
	}
}

func TestMeasureSaturatesSharedBottleneckWithParallelConnections(t *testing.T) {
	const rate = 64 << 20 // bytes per second
	f := newFixture(t, rate, http.StatusOK)
	rec := output.NewRecorder("apple")
	if err := Measure(context.Background(), f.options(), rec); err != nil {
		t.Fatal(err)
	}
	got, _ := rec.Final()
	if got.Status != output.StatusComplete && got.Status != output.StatusPartial {
		t.Fatalf("status = %q (%q)", got.Status, got.StopReason)
	}
	want := float64(rate * 8)
	for name, bps := range map[string]*float64{"download": got.DownloadBPS, "upload": got.UploadBPS} {
		if bps == nil {
			t.Errorf("%s bps missing", name)
		} else if math.Abs(*bps-want) > want/4 {
			t.Errorf("%s bps = %.0f, want %.0f ±25%%", name, *bps, want)
		}
	}
	for name, rpm := range map[string]*float64{"download": got.DownloadRPM, "upload": got.UploadRPM} {
		if rpm == nil || *rpm <= 0 {
			t.Errorf("%s RPM = %v, want > 0", name, rpm)
		}
	}
	if got.LatencyMS == nil || got.Workers == nil || *got.Workers < 2 {
		t.Errorf("latency = %v workers = %v", got.LatencyMS, got.Workers)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.conns) < 2 {
		t.Errorf("large object fetched over %d connections, want separate connections", len(f.conns))
	}
	if len(f.bad) > 0 {
		t.Errorf("requests without HTTP/2 and Accept-Encoding identity: %q", f.bad[:min(3, len(f.bad))])
	}
}

func TestMeasureFailsWhenLoadConnectionErrors(t *testing.T) {
	f := newFixture(t, 64<<20, http.StatusInternalServerError)
	rec := output.NewRecorder("apple")
	if err := Measure(context.Background(), f.options(), rec); err == nil {
		t.Fatal("Measure succeeded")
	}
	if got, _ := rec.Final(); got.Status != output.StatusError || got.StopReason != output.StopReasonMeasurementError {
		t.Fatalf("final = %q/%q", got.Status, got.StopReason)
	}
}

func TestDirectionUsesElapsedTimeWhenSamplingIsDelayed(t *testing.T) {
	const rate = 8 << 20
	f := newFixture(t, rate, http.StatusOK)
	opts := f.options()
	opts.MaxDirection, opts.interval = 10*time.Second, time.Second
	s := &session{opts: opts, urls: urls{Small: f.srv.URL + "/small", Large: f.srv.URL + "/large"}}
	type sample struct {
		at    time.Time
		bytes uint64
	}
	var samples []sample
	_, err := s.direction(context.Background(), false, func(bps float64, _ int, bytes uint64) {
		at := time.Now()
		if len(samples) >= mad {
			prior := samples[len(samples)-mad]
			want := float64(bytes-prior.bytes) * 8 / at.Sub(prior.at).Seconds()
			if math.Abs(bps-want) > want/10 {
				t.Errorf("delayed sampling = %.0f bps, measured %.0f +/-10%%", bps, want)
			}
		}
		samples = append(samples, sample{at, bytes})
		time.Sleep(1500 * time.Millisecond)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) <= mad {
		t.Fatal("not enough samples to validate the delayed measurement window")
	}
}

func TestMeasureRejectsNonHTTPSTestURLs(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"urls":{"small_https_download_url":"http://x/s","large_https_download_url":"https://x/l","https_upload_url":"https://x/u"}}`))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	opts := Options{ConfigURL: srv.URL, TLSConfig: srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()}
	err := Measure(context.Background(), opts, output.NewRecorder("apple"))
	if err == nil || !strings.Contains(err.Error(), "invalid test URL") {
		t.Fatalf("err = %v, want invalid test URL", err)
	}
}

func TestLoadRejectsPrematureUploadSuccess(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	s := &session{urls: urls{Upload: srv.URL}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var total atomic.Uint64
	err := s.load(ctx, srv.Client(), true, &total)
	if err == nil || !strings.Contains(err.Error(), "upload ended") {
		t.Fatalf("premature upload response = %v, want explicit measurement error", err)
	}
}

func TestMeasureRejectsRedirectAndInvalidLatencyBody(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFixture(t, 64<<20, http.StatusOK)
			var redirected atomic.Bool
			f.srv.Config.Handler.(*http.ServeMux).HandleFunc("/bad-small", func(w http.ResponseWriter, r *http.Request) {
				if status == http.StatusFound {
					w.Header().Set("Location", "/redirected")
					w.WriteHeader(status)
					return
				}
				w.Write([]byte("not a one-byte latency object"))
			})
			f.srv.Config.Handler.(*http.ServeMux).HandleFunc("/redirected", func(w http.ResponseWriter, r *http.Request) {
				redirected.Store(true)
				w.Write([]byte{0})
			})
			s := &session{opts: f.options(), urls: urls{Small: f.srv.URL + "/bad-small"}}
			transport := s.transport()
			defer transport.CloseIdleConnections()
			_, err := s.small(context.Background(), s.client(transport))
			if err == nil || redirected.Load() {
				t.Fatalf("invalid latency probe: err=%v followed redirect=%t", err, redirected.Load())
			}
		})
	}
}

func TestStable(t *testing.T) {
	if stable([]float64{100, 100, 100}) {
		t.Error("stable with fewer than MAD values")
	}
	if !stable([]float64{10, 100, 101, 99, 100}) {
		t.Error("last four within 5% not stable")
	}
	if stable([]float64{60, 80, 100, 120}) {
		t.Error("ramp reported stable")
	}
}

func TestTrimmedMeanDropsTopFivePercent(t *testing.T) {
	v := make([]float64, 20)
	for i := range v {
		v[i] = 10
	}
	v[7] = 1000
	if got := trimmedMean(v); got != 10 {
		t.Fatalf("trimmedMean = %v, want 10", got)
	}
}
