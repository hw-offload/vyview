package wan

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func TestServiceCachesAndCoalescesCollections(t *testing.T) {
	var tracking, probes atomic.Int32
	gate := make(chan struct{})
	svc := &Service{
		Root: fstest.MapFS{"etc/resolv.conf": {Data: []byte("nameserver 192.0.2.53\n")}},
		Tracking: func(context.Context) ([]byte, error) {
			tracking.Add(1)
			<-gate
			return []byte("D8EF230C,216.239.35.12,2,1797105063.389465898,0.000522890,-0.000685545,0.000299144,29.248,-0.120,0.202,0.007175909,0.000604992,1032.1,Normal\n"), nil
		},
		Sources: func(context.Context) ([]byte, error) { return []byte(chronySources), nil },
		ProbeDNS: func(_ context.Context, r Resolver) (time.Duration, error) {
			probes.Add(1)
			return 12 * time.Millisecond, nil
		},
		PublicIP: &PublicIPLookup{
			V4: []string{"https://v4.invalid/"},
			Client: func(string) *http.Client {
				return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					return nil, errors.New("offline")
				})}
			},
		},
		TTL: time.Minute,
	}

	var wg sync.WaitGroup
	results := make([]Vitals, 3)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = svc.Vitals(context.Background())
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	if tracking.Load() != 1 || probes.Load() != 1 {
		t.Fatalf("concurrent callers ran %d collections and %d probes, want 1 and 1", tracking.Load(), probes.Load())
	}
	v := results[2]
	if v.At.IsZero() || v.NTP.Tracking == nil || v.NTP.Tracking.FreqPPM != 29.248 || len(v.NTP.Sources) != 5 {
		t.Fatalf("ntp = %+v", v.NTP)
	}
	if len(v.DNS.Resolvers) != 1 || !v.DNS.Resolvers[0].Answered || v.DNS.Resolvers[0].LatencyMs != 12 {
		t.Fatalf("dns = %+v", v.DNS)
	}
	if v.PublicV4.Addr != "" || v.PublicV4.Err == "" || v.PublicV6.Err != "Not checked" {
		t.Fatalf("public ip = %+v / %+v", v.PublicV4, v.PublicV6)
	}

	svc.Vitals(context.Background())
	if tracking.Load() != 1 {
		t.Fatal("cached vitals were collected again inside the TTL")
	}
	svc.mu.Lock()
	svc.cachedAt = svc.cachedAt.Add(-2 * time.Minute)
	svc.mu.Unlock()
	svc.Vitals(context.Background())
	if tracking.Load() != 2 {
		t.Fatal("expired vitals were not collected again")
	}
}

func TestServiceVitalsReportsSpeedStatusUncached(t *testing.T) {
	tester := &SpeedTester{Bin: "/opt/netspeed"}
	svc := &Service{Root: fstest.MapFS{}, Speed: tester, TTL: time.Hour,
		ProbeDNS: func(context.Context, Resolver) (time.Duration, error) { return 0, nil }}
	if v := svc.Vitals(context.Background()); !v.Speed.Enabled || v.Speed.HasRun {
		t.Fatalf("speed = %+v", v.Speed)
	}
	tester.mu.Lock()
	tester.status.HasRun = true
	tester.mu.Unlock()
	if v := svc.Vitals(context.Background()); !v.Speed.HasRun {
		t.Fatal("speed status was served from the vitals cache")
	}
}
