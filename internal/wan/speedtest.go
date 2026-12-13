package wan

import (
	"context"
	"errors"
	"log"
	"math"
	"net"
	"slices"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/mihakralj/vyview/internal/speedtest"
	"github.com/mihakralj/vyview/internal/speedtest/output"
)

// SpeedResult is the final snapshot of one provider run.
type SpeedResult struct {
	Provider   string
	Status     string // complete, partial, error
	StopReason string
	Detail     string
	DownBps    float64
	UpBps      float64
	LatencyMs  float64
	JitterMs   float64 // 0 when the provider reports none
	DownBytes  int64
	UpBytes    int64
	At         time.Time
}

// Usable reports whether the result carries a measurement worth charting.
func (r SpeedResult) Usable() bool {
	return (r.Status == "complete" || r.Status == "partial") && (r.DownBps > 0 || r.UpBps > 0)
}

// SpeedRun is one pass over all configured providers.
type SpeedRun struct {
	At      time.Time // start
	Done    time.Time
	Results []SpeedResult
}

// Medians returns the median download, upload, and latency of usable results; NaN when none.
func (r SpeedRun) Medians() (down, up, latency float64) {
	var ds, us, ls []float64
	for _, res := range r.Results {
		if !res.Usable() {
			continue
		}
		if res.DownBps > 0 {
			ds = append(ds, res.DownBps)
		}
		if res.UpBps > 0 {
			us = append(us, res.UpBps)
		}
		if res.LatencyMs > 0 {
			ls = append(ls, res.LatencyMs)
		}
	}
	return median(ds), median(us), median(ls)
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	sort.Float64s(v)
	mid := len(v) / 2
	if len(v)%2 == 1 {
		return v[mid]
	}
	return (v[mid-1] + v[mid]) / 2
}

// speedResult converts a provider's final snapshot. A measurement that
// ended without a terminal snapshot is an error, described by err.
func speedResult(provider string, final output.Instrumentation, ok bool, err error) SpeedResult {
	res := SpeedResult{Provider: provider, Status: output.StatusError, Detail: "No result reported"}
	if err != nil {
		res.Detail = err.Error()
	}
	if !ok || final.Status == "" || final.Status == output.StatusRunning {
		return res
	}
	if err == nil {
		res.Detail = ""
	}
	res.Status, res.StopReason = final.Status, final.StopReason
	res.DownBps, res.UpBps, res.LatencyMs = value(final.DownloadBPS), value(final.UploadBPS), value(final.LatencyMS)
	res.JitterMs = value(final.JitterMS)
	res.DownBytes, res.UpBytes = int64(count(final.DownloadBytes)), int64(count(final.UploadBytes))
	return res
}

func value(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func count(p *uint64) uint64 {
	if p == nil {
		return 0
	}
	return *p
}

// SpeedStatus is the tester state shown on the WAN page.
type SpeedStatus struct {
	Enabled   bool
	Providers []string // configured, in run order
	HasRun    bool
	Running   string // provider currently measuring
	Offline   string // why the last internet check failed; empty once one succeeds
	Latest    SpeedRun
	Current   []SpeedResult // results of the run in progress, in run order
	Next      time.Time     // next run, or the next internet check while Offline
	Interval  time.Duration
}

// Internet checks before a run: the whole check, and each connection attempt.
const (
	onlineCheckTimeout = 15 * time.Second
	onlineDialTimeout  = 5 * time.Second
)

// SpeedTester runs the in-process providers sequentially on a fixed schedule.
// A due run starts only once Online succeeds.
type SpeedTester struct {
	Providers  []speedtest.Provider
	Interval   time.Duration
	FirstDelay time.Duration
	// Online checks for an internet connection before each run; nil skips the check.
	Online func(context.Context) error
	// Retry is the wait between internet checks while offline.
	Retry time.Duration
	OnRun func(SpeedRun)

	mu      sync.Mutex
	status  SpeedStatus
	kick    chan struct{}
	looping bool
}

// NewSpeedTester schedules providers, all of them when empty, every interval.
// A run waits until one of the providers' endpoints accepts a TCP connection.
func NewSpeedTester(providers []speedtest.Provider, interval time.Duration) *SpeedTester {
	if len(providers) == 0 {
		providers = speedtest.All()
	}
	var endpoints []string
	for _, p := range providers {
		if p.Endpoint != "" && !slices.Contains(endpoints, p.Endpoint) {
			endpoints = append(endpoints, p.Endpoint)
		}
	}
	return &SpeedTester{Providers: providers, Interval: interval, FirstDelay: 5 * time.Minute,
		Online: connectAny(endpoints), Retry: time.Minute}
}

// connectAny returns a check that succeeds once a TCP connection to one of
// endpoints opens, trying them in order. Without endpoints there is nothing to check.
func connectAny(endpoints []string) func(context.Context) error {
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, onlineCheckTimeout)
		defer cancel()
		dialer := net.Dialer{Timeout: onlineDialTimeout}
		var err error
		for _, endpoint := range endpoints {
			var conn net.Conn
			if conn, err = dialer.DialContext(ctx, "tcp", endpoint); err == nil {
				conn.Close()
				return nil
			}
			if ctx.Err() != nil {
				break
			}
		}
		return err
	}
}

// offlineReason names why an internet check failed, for the WAN page.
func offlineReason(err error) string {
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case noRoute(err):
		return "no route to the internet"
	case errors.As(err, &dnsErr):
		return "DNS lookup failed"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "connection timed out"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	default:
		return "connection failed"
	}
}

// Status returns a copy of the tester state; a nil tester is disabled.
func (t *SpeedTester) Status() SpeedStatus {
	if t == nil {
		return SpeedStatus{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.status
	st.Enabled = len(t.Providers) > 0
	for _, p := range t.Providers {
		st.Providers = append(st.Providers, p.Name)
	}
	st.Interval = t.Interval
	st.Latest.Results = append([]SpeedResult(nil), t.status.Latest.Results...)
	st.Current = append([]SpeedResult(nil), t.status.Current...)
	return st
}

// KickFirstRun starts the scheduled first run now if Run is waiting for it.
// It never adds a run: once any run has finished or one is measuring, it does
// nothing, and while the last internet check failed it leaves the retries to Run.
func (t *SpeedTester) KickFirstRun() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.looping || t.status.HasRun || t.status.Running != "" || t.status.Offline != "" || len(t.Providers) == 0 {
		return false
	}
	select {
	case t.kick <- struct{}{}:
		t.status.Running = t.Providers[0].Name
		return true
	default:
		return false
	}
}

// Run waits FirstDelay, or until KickFirstRun, then measures every Interval until ctx ends.
// A due run waits for an internet connection, checking every Retry; the schedule
// then continues from the delayed run.
func (t *SpeedTester) Run(ctx context.Context) {
	if t == nil || t.Interval <= 0 {
		return
	}
	kick := make(chan struct{}, 1)
	t.mu.Lock()
	t.kick, t.looping = kick, true
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.looping, t.status.Running = false, ""
		t.mu.Unlock()
	}()
	next := time.Now().Add(t.FirstDelay)
	for {
		t.mu.Lock()
		t.status.Next = next
		t.mu.Unlock()
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-kick:
			timer.Stop()
			if t.Status().HasRun {
				continue
			}
			next = time.Now()
		}
		if !t.online(ctx) {
			if ctx.Err() != nil {
				return
			}
			next = time.Now().Add(t.retry())
			continue
		}
		t.RunOnce(ctx)
		next = next.Add(t.Interval)
		if now := time.Now(); next.Before(now) {
			next = now.Add(t.Interval)
		}
	}
}

// online runs the internet check and records the outcome; changes are logged once.
func (t *SpeedTester) online(ctx context.Context) bool {
	if t.Online == nil {
		return true
	}
	err := t.Online(ctx)
	if ctx.Err() != nil {
		return false
	}
	reason := ""
	if err != nil {
		reason = offlineReason(err)
	}
	t.mu.Lock()
	was := t.status.Offline
	t.status.Offline = reason
	if reason != "" {
		t.status.Running = ""
	}
	t.mu.Unlock()
	switch {
	case reason != "" && was == "":
		log.Printf("WAN speed tests: waiting for an internet connection (%v); checking every %s", err, t.retry())
	case reason == "" && was != "":
		log.Print("WAN speed tests: internet connection detected")
	}
	return reason == ""
}

func (t *SpeedTester) retry() time.Duration {
	if t.Retry > 0 {
		return t.Retry
	}
	return time.Minute
}

// RunOnce measures each provider in turn, publishing each result in Current
// as it finishes, and reports the run to OnRun.
func (t *SpeedTester) RunOnce(ctx context.Context) SpeedRun {
	run := SpeedRun{At: time.Now().UTC()}
	t.mu.Lock()
	t.status.Current = nil
	t.mu.Unlock()
	for _, p := range t.Providers {
		if ctx.Err() != nil {
			break
		}
		t.mu.Lock()
		t.status.Running = p.Name
		t.mu.Unlock()

		timeout := p.Timeout
		if timeout <= 0 {
			timeout = speedtest.DefaultTimeout
		}
		pctx, cancel := context.WithTimeout(ctx, timeout)
		final, ok, err := p.Measure(pctx)
		timedOut := errors.Is(pctx.Err(), context.DeadlineExceeded)
		cancel()

		res := speedResult(p.Name, final, ok, err)
		res.At = time.Now().UTC()
		if timedOut && !res.Usable() {
			res.Detail = "Timed out after " + timeout.String()
		}
		run.Results = append(run.Results, res)
		t.mu.Lock()
		t.status.Current = append(t.status.Current, res)
		t.mu.Unlock()
	}
	run.Done = time.Now().UTC()

	t.mu.Lock()
	t.status.Running = ""
	t.status.HasRun = true
	t.status.Latest = run
	t.status.Current = nil
	t.mu.Unlock()
	if t.OnRun != nil {
		t.OnRun(run)
	}
	return run
}
