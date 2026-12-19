// Package speedtest runs the WAN bandwidth providers in-process.
//
// The providers under this directory are a pruned copy of the netspeed tool
// from github.com/mihakralj/ookla-cli (Apache-2.0), reduced to the measurement
// engines: no command line, no rendering, no result sharing and no configuration
// files. Each provider reports scalar snapshots to an output.Sink; this package
// binds them to vyview's bounded profile and returns the final snapshot.
package speedtest

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/release"
	"github.com/hw-offload/vyview/internal/speedtest/apple"
	"github.com/hw-offload/vyview/internal/speedtest/cloudflare"
	"github.com/hw-offload/vyview/internal/speedtest/fast"
	"github.com/hw-offload/vyview/internal/speedtest/fastly"
	"github.com/hw-offload/vyview/internal/speedtest/mlab"
	"github.com/hw-offload/vyview/internal/speedtest/ookla"
	"github.com/hw-offload/vyview/internal/speedtest/output"
	"github.com/hw-offload/vyview/internal/speedtest/waveform"
)

// DefaultTimeout bounds one provider run, including discovery and drains.
const DefaultTimeout = 3 * time.Minute

// Provider is one bandwidth measurement. Runtime is bounded; data volume
// follows from the runtime and the link rate unless the provider caps it.
type Provider struct {
	Name    string
	Timeout time.Duration
	// Endpoint is the host:port the provider contacts first. A TCP connection
	// to it shows that the internet is reachable before a run starts.
	Endpoint string
	// MinInterval is the least time between this provider's runs, for
	// services that limit automated tests; zero runs it on every schedule.
	MinInterval time.Duration
	// LimitGroup names the server whose rate limit the provider shares; a
	// Retry-After holds every provider in the group. Empty uses Endpoint's host.
	LimitGroup string
	// Run measures and reports snapshots to sink until it returns.
	Run func(ctx context.Context, sink output.Sink) error
}

// All returns every provider in run order. Defaults omits the opt-in ones.
func All() []Provider {
	version := release.Version
	return []Provider{
		{Name: "ookla", Timeout: DefaultTimeout, Endpoint: "cli.speedtest.net:443", Run: ookla.Measure},
		{Name: "fast", Timeout: DefaultTimeout, Endpoint: "api.fast.com:443", Run: func(ctx context.Context, sink output.Sink) error {
			return fast.Measure(ctx, fast.Options{Extended: true, ClientVersion: version}, sink)
		}},
		{Name: "fastly", Timeout: DefaultTimeout, Endpoint: "speed.edgecompute.app:443", Run: func(ctx context.Context, sink output.Sink) error {
			return fastly.Measure(ctx, fastly.Options{ClientVersion: version}, sink)
		}},
		{Name: "apple", Timeout: DefaultTimeout, Endpoint: "mensura.cdn-apple.com:443", Run: func(ctx context.Context, sink output.Sink) error {
			return apple.Measure(ctx, apple.Options{ClientVersion: version}, sink)
		}},
		// M-Lab's acceptable use policy allows automated clients at most four
		// tests a day; Locate answers more frequent runs with HTTP 429.
		{Name: "mlab", Timeout: DefaultTimeout, Endpoint: "locate.measurementlab.net:443", MinInterval: 6 * time.Hour, Run: func(ctx context.Context, sink output.Sink) error {
			return mlab.Measure(ctx, mlab.Options{ClientVersion: version}, sink)
		}},
		{Name: "cloudflare", Timeout: DefaultTimeout, Endpoint: "speed.cloudflare.com:443", Run: func(ctx context.Context, sink output.Sink) error {
			return cloudflare.Measure(ctx, cloudflare.Options{MaxTotalBytes: 16_000_000_000, MaxDuration: 90 * time.Second}, sink)
		}},
		{Name: "waveform", Timeout: DefaultTimeout, Endpoint: "latency-c0.waveform.com:443", LimitGroup: "speed.cloudflare.com", Run: func(ctx context.Context, sink output.Sink) error {
			return waveform.Measure(ctx, waveform.Options{MaxDuration: 2 * time.Minute}, sink)
		}},
	}
}

// optIn names providers that run only when selected by name. Waveform's only
// unchallenged throughput host is speed.cloudflare.com; at multi-gigabit rates
// its 20-second loaded windows move enough data to trip that host's per-IP
// rate limit, which then also fails the cloudflare provider for about an hour.
var optIn = map[string]bool{"waveform": true}

// Defaults returns the providers that run when none are selected.
func Defaults() []Provider {
	var out []Provider
	for _, p := range All() {
		if !optIn[p.Name] {
			out = append(out, p)
		}
	}
	return out
}

// Select resolves a comma-separated provider list in the given order; empty
// means Defaults. Duplicates are dropped and unknown names are an error.
func Select(list string) ([]Provider, error) {
	if strings.TrimSpace(list) == "" {
		return Defaults(), nil
	}
	all := All()
	var out []Provider
	seen := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		i := indexOf(all, name)
		if i < 0 {
			return nil, fmt.Errorf("unknown speed-test provider %q", name)
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, all[i])
		}
	}
	return out, nil
}

func indexOf(providers []Provider, name string) int {
	for i, p := range providers {
		if p.Name == name {
			return i
		}
	}
	return -1
}

// Measure runs p and returns its newest snapshot, whether one was reported,
// and the provider's error. A panic on the calling goroutine becomes an error
// so a provider defect cannot take the dashboard down with it.
func (p Provider) Measure(ctx context.Context) (final output.Instrumentation, ok bool, err error) {
	recorder := output.NewRecorder(p.Name)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("speedtest: %s provider panic: %v\n%s", p.Name, r, debug.Stack())
			err = fmt.Errorf("provider failed: %v", r)
		}
		final, ok = recorder.Final()
	}()
	if p.Run == nil {
		return output.Instrumentation{}, false, fmt.Errorf("%s provider has no measurement", p.Name)
	}
	err = p.Run(ctx, recorder)
	return
}
