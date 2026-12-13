package wan

import (
	"context"
	"errors"
	"math"
	"sort"
	"sync"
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
	Enabled  bool
	HasRun   bool
	Running  string // provider currently measuring
	Latest   SpeedRun
	Next     time.Time
	Interval time.Duration
}

// SpeedTester runs the in-process providers sequentially on a fixed schedule.
type SpeedTester struct {
	Providers  []speedtest.Provider
	Interval   time.Duration
	FirstDelay time.Duration
	OnRun      func(SpeedRun)

	mu      sync.Mutex
	status  SpeedStatus
	kick    chan struct{}
	looping bool
}

// NewSpeedTester schedules providers, all of them when empty, every interval.
func NewSpeedTester(providers []speedtest.Provider, interval time.Duration) *SpeedTester {
	if len(providers) == 0 {
		providers = speedtest.All()
	}
	return &SpeedTester{Providers: providers, Interval: interval, FirstDelay: 5 * time.Minute}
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
	st.Interval = t.Interval
	st.Latest.Results = append([]SpeedResult(nil), t.status.Latest.Results...)
	return st
}

// KickFirstRun starts the scheduled first run now if Run is waiting for it.
// It never adds a run: once any run has finished or one is measuring, it does nothing.
func (t *SpeedTester) KickFirstRun() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.looping || t.status.HasRun || t.status.Running != "" || len(t.Providers) == 0 {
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
		t.RunOnce(ctx)
		next = next.Add(t.Interval)
		if now := time.Now(); next.Before(now) {
			next = now.Add(t.Interval)
		}
	}
}

// RunOnce measures each provider in turn and reports the run to OnRun.
func (t *SpeedTester) RunOnce(ctx context.Context) SpeedRun {
	run := SpeedRun{At: time.Now().UTC()}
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
	}
	run.Done = time.Now().UTC()

	t.mu.Lock()
	t.status.Running = ""
	t.status.HasRun = true
	t.status.Latest = run
	t.mu.Unlock()
	if t.OnRun != nil {
		t.OnRun(run)
	}
	return run
}
