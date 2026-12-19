package wan

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	vyexec "github.com/hw-offload/vyview/internal/exec"
	"github.com/hw-offload/vyview/internal/services"
)

const collectTimeout = 12 * time.Second

// NTPStatus is chrony's tracking summary plus its source table.
type NTPStatus struct {
	Tracking *services.ChronyStatus
	Sources  []NTPSource
	Err      string
}

// Vitals is one on-demand WAN collection.
type Vitals struct {
	At       time.Time
	PublicV4 PublicIP
	PublicV6 PublicIP
	DNS      DNSSetup
	NTP      NTPStatus
	Speed    SpeedStatus
}

// Service collects WAN vitals only when asked (the /internet fragment), caches
// them for TTL, and coalesces concurrent callers into one collection.
type Service struct {
	Root     fs.FS
	Tracking func(context.Context) ([]byte, error)
	Sources  func(context.Context) ([]byte, error)
	ProbeDNS func(context.Context, Resolver) (time.Duration, error)
	PublicIP *PublicIPLookup
	Speed    *SpeedTester
	TTL      time.Duration

	mu       sync.Mutex
	cached   Vitals
	cachedAt time.Time
	inflight chan struct{}
}

// NewService wires the router's real sources.
func NewService(speed *SpeedTester) *Service {
	return &Service{
		Root:     os.DirFS("/"),
		Tracking: vyexec.RunChronyTracking,
		Sources:  vyexec.RunChronySources,
		ProbeDNS: ProbeResolver,
		PublicIP: DefaultPublicIPLookup(),
		Speed:    speed,
		TTL:      time.Minute,
	}
}

// Cached returns the last collection and when it finished, without collecting,
// probing or starting a speed test. Speed is left empty.
func (s *Service) Cached() (Vitals, time.Time, bool) {
	if s == nil {
		return Vitals{}, time.Time{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cached, s.cachedAt, !s.cachedAt.IsZero()
}

// Vitals returns cached vitals inside TTL; speed-test status is always current.
// Opening vitals before the initial sweep starts it now.
func (s *Service) Vitals(ctx context.Context) Vitals {
	s.Speed.KickFirstRun()
	s.mu.Lock()
	if !s.cachedAt.IsZero() && time.Since(s.cachedAt) < s.TTL {
		v := s.cached
		s.mu.Unlock()
		v.Speed = s.Speed.Status()
		return v
	}
	if ch := s.inflight; ch != nil {
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return Vitals{Speed: s.Speed.Status()}
		}
		s.mu.Lock()
		v := s.cached
		s.mu.Unlock()
		v.Speed = s.Speed.Status()
		return v
	}
	ch := make(chan struct{})
	s.inflight = ch
	s.mu.Unlock()

	// A closed browser tab must not abort the shared collection.
	// Always clear s.inflight and close ch in defer so a panic never wedges future callers.
	var v Vitals
	completed := false
	defer func() {
		s.mu.Lock()
		if completed {
			s.cached, s.cachedAt = v, time.Now()
		}
		s.inflight = nil
		s.mu.Unlock()
		close(ch)
	}()
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), collectTimeout)
	v = s.collect(cctx)
	cancel()
	completed = true
	v.Speed = s.Speed.Status()
	return v
}

func (s *Service) collect(ctx context.Context) Vitals {
	v := Vitals{At: time.Now().UTC()}
	root := s.Root
	if root == nil {
		root = os.DirFS("/")
	}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		v.PublicV4 = s.PublicIP.Lookup(ctx, 4)
	}()
	go func() {
		defer wg.Done()
		v.PublicV6 = s.PublicIP.Lookup(ctx, 6)
	}()
	go func() {
		defer wg.Done()
		v.NTP = s.collectNTP(ctx)
	}()
	go func() {
		defer wg.Done()
		v.DNS = s.collectDNS(ctx, root)
	}()
	wg.Wait()
	return v
}

func (s *Service) collectNTP(ctx context.Context) NTPStatus {
	var st NTPStatus
	if s.Tracking == nil {
		st.Err = "Not checked"
		return st
	}
	raw, err := s.Tracking(ctx)
	if err != nil {
		st.Err = "chrony unavailable"
		return st
	}
	st.Tracking = services.ParseChronyTrackingCSV(strings.TrimSpace(string(raw)))
	if st.Tracking == nil {
		st.Err = "chrony returned no tracking data"
	}
	if s.Sources != nil {
		if raw, err := s.Sources(ctx); err == nil {
			st.Sources = ParseChronySources(raw)
		}
	}
	return st
}

func (s *Service) collectDNS(ctx context.Context, root fs.FS) DNSSetup {
	setup := ReadDNSSetup(root)
	probe := s.ProbeDNS
	if probe == nil {
		probe = ProbeResolver
	}
	var wg sync.WaitGroup
	for i := range setup.Resolvers {
		wg.Add(1)
		go func(r *Resolver) {
			defer wg.Done()
			r.Probe = "query"
			if r.Protocol == "DoT" {
				r.Probe = "TCP connect"
			}
			d, err := probe(ctx, *r)
			if err != nil {
				r.Err = err.Error()
				return
			}
			r.Answered = true
			r.LatencyMs = float64(d) / float64(time.Millisecond)
		}(&setup.Resolvers[i])
	}
	wg.Wait()
	return setup
}
