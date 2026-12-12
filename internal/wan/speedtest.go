package wan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	vyexec "github.com/mihakralj/vyview/internal/exec"
)

const (
	instrumentationSchema = "netspeed.instrumentation.v1"
	maxStderrTail         = 16 << 10
)

// SpeedProvider is one netspeed subcommand with bounded data volume and runtime.
type SpeedProvider struct {
	Name    string
	Args    []string
	Timeout time.Duration
}

// speedProviders is the default hourly set, in run order.
var speedProviders = []SpeedProvider{
	{Name: "ookla", Args: []string{"ookla", "--format", "json"}, Timeout: 3 * time.Minute},
	{Name: "fast", Args: []string{"fast", "--format", "json", "--max-total-bytes", "400000000"}, Timeout: 3 * time.Minute},
	{Name: "fastly", Args: []string{"fastly", "--format", "json", "--max-payload-size", "25m"}, Timeout: 3 * time.Minute},
	{Name: "cloudflare", Args: []string{"cloudflare", "--format", "json", "--max-total-bytes", "1000000000", "--max-duration", "90s"}, Timeout: 3 * time.Minute},
	{Name: "mlab", Args: []string{"mlab", "--format", "json"}, Timeout: 3 * time.Minute},
	{Name: "waveform", Args: []string{"waveform", "--format", "json", "--max-duration", "2m"}, Timeout: 3 * time.Minute},
}

// SelectSpeedProviders resolves a comma-separated provider list; empty means all.
func SelectSpeedProviders(list string) ([]SpeedProvider, error) {
	if strings.TrimSpace(list) == "" {
		return append([]SpeedProvider(nil), speedProviders...), nil
	}
	var out []SpeedProvider
	seen := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		var found *SpeedProvider
		for i := range speedProviders {
			if speedProviders[i].Name == name {
				found = &speedProviders[i]
			}
		}
		if found == nil {
			return nil, fmt.Errorf("unknown speed-test provider %q", name)
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, *found)
		}
	}
	return out, nil
}

// SpeedResult is the final instrumentation event of one provider run.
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

type instrumentationEvent struct {
	Schema     string  `json:"schema_version"`
	Status     string  `json:"status"`
	StopReason string  `json:"stop_reason"`
	DownBps    float64 `json:"download_bps"`
	UpBps      float64 `json:"upload_bps"`
	LatencyMs  float64 `json:"latency_ms"`
	DownBytes  int64   `json:"download_bytes"`
	UpBytes    int64   `json:"upload_bytes"`
}

// ParseInstrumentation extracts the final netspeed.instrumentation.v1 event and
// the last human-readable stderr line. A run without a final event is an error.
func ParseInstrumentation(provider string, stderr []byte) SpeedResult {
	var final *instrumentationEvent
	var lastText string
	sc := bufio.NewScanner(bytes.NewReader(stderr))
	sc.Buffer(make([]byte, 0, 4096), maxStderrTail)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") {
			var ev instrumentationEvent
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Schema == instrumentationSchema {
				if ev.Status != "" && ev.Status != "running" {
					e := ev
					final = &e
				}
				continue
			}
		}
		lastText = line
	}
	res := SpeedResult{Provider: provider, Status: "error", Detail: lastText}
	if final == nil {
		if res.Detail == "" {
			res.Detail = "No result reported"
		}
		return res
	}
	res.Status = final.Status
	res.StopReason = final.StopReason
	res.DownBps, res.UpBps, res.LatencyMs = final.DownBps, final.UpBps, final.LatencyMs
	res.DownBytes, res.UpBytes = final.DownBytes, final.UpBytes
	return res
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

// SpeedTester runs netspeed providers sequentially on a fixed schedule.
type SpeedTester struct {
	Bin        string
	Providers  []SpeedProvider
	Interval   time.Duration
	FirstDelay time.Duration
	OnRun      func(SpeedRun)

	exec    func(ctx context.Context, bin string, args []string, stderr io.Writer) error
	mu      sync.Mutex
	status  SpeedStatus
	kick    chan struct{}
	looping bool
}

// NewSpeedTester validates bin as an absolute path to an executable regular file.
func NewSpeedTester(bin string, providers []SpeedProvider, interval time.Duration) (*SpeedTester, error) {
	if !filepath.IsAbs(bin) {
		return nil, fmt.Errorf("netspeed path %q must be absolute", bin)
	}
	fi, err := os.Stat(bin)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("netspeed path %q is not an executable file", bin)
	}
	if len(providers) == 0 {
		providers = append([]SpeedProvider(nil), speedProviders...)
	}
	return &SpeedTester{Bin: bin, Providers: providers, Interval: interval, FirstDelay: 5 * time.Minute}, nil
}

// Status returns a copy of the tester state; a nil tester is disabled.
func (t *SpeedTester) Status() SpeedStatus {
	if t == nil {
		return SpeedStatus{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.status
	st.Enabled = t.Bin != ""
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
	execFn := t.exec
	if execFn == nil {
		execFn = vyexec.RunNetspeed
	}
	for _, p := range t.Providers {
		if ctx.Err() != nil {
			break
		}
		t.mu.Lock()
		t.status.Running = p.Name
		t.mu.Unlock()

		timeout := p.Timeout
		if timeout <= 0 {
			timeout = 3 * time.Minute
		}
		pctx, cancel := context.WithTimeout(ctx, timeout)
		tail := &tailBuffer{limit: maxStderrTail}
		err := execFn(pctx, t.Bin, p.Args, tail)
		timedOut := errors.Is(pctx.Err(), context.DeadlineExceeded)
		cancel()

		res := ParseInstrumentation(p.Name, tail.Bytes())
		res.At = time.Now().UTC()
		if res.Status == "error" && err != nil && (res.Detail == "" || res.Detail == "No result reported") {
			res.Detail = err.Error()
		}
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

// tailBuffer keeps only the last limit bytes written.
type tailBuffer struct {
	mu      sync.Mutex
	buf     []byte
	limit   int
	trimmed bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
		b.trimmed = true
	}
	return len(p), nil
}

// Bytes returns the retained tail without its first, possibly cut, line.
func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.buf
	if b.trimmed {
		if i := bytes.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return append([]byte(nil), out...)
}
