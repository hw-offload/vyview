package live

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mihakralj/vyview/internal/collect"
	"github.com/mihakralj/vyview/internal/demo"
	"github.com/mihakralj/vyview/internal/ring"
	"github.com/mihakralj/vyview/internal/speedtest"
	"github.com/mihakralj/vyview/internal/speedtest/output"
	"github.com/mihakralj/vyview/internal/system"
	"github.com/mihakralj/vyview/internal/wan"
)

func TestWANUsesOnlyDefaultRouteInterface(t *testing.T) {
	store := ring.NewStore(10)
	p := NewProvider(store)
	s := collect.InterfaceSnapshot{Interfaces: []collect.Interface{
		{Name: "lan", LinkUp: true, State: "Up"}, {Name: "uplink", LinkUp: true, State: "Up"},
	}}
	for _, withRoute := range []bool{false, true} {
		if withRoute {
			s.DefaultRoute = &collect.DefaultRoute{IfName: "uplink", Gateway: "203.0.113.1"}
		}
		store.Record(time.Now(), system.Snapshot{}, s)
		page, err := p.Page(context.Background(), "/internet", "live", "")
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		for _, sec := range page.Sections {
			if sec.ID == "link" {
				found = true
				if len(sec.Records) == 0 || !strings.Contains(sec.Records[0].Name, "uplink") {
					t.Fatal("link section not scoped to the default route")
				}
			}
		}
		if found != withRoute {
			t.Fatalf("link section visible=%t, default route present=%t", found, withRoute)
		}
	}
}

func TestInternetVitalsLoadOutsidePageRender(t *testing.T) {
	store := ring.NewStore(10)
	p := NewProvider(store)
	var collections atomic.Int32
	p.WAN = &wan.Service{
		Root: fstest.MapFS{"etc/resolv.conf": {Data: []byte("nameserver 192.0.2.53\n")}},
		Tracking: func(context.Context) ([]byte, error) {
			collections.Add(1)
			return []byte("D8EF230C,216.239.35.12,2,1797105262.497135908,0.000084225,-0.000031608,0.000121914,-48.811,-0.001,0.049,0.006328639,0.000398815,1043.5,Normal\n"), nil
		},
		Sources: func(context.Context) ([]byte, error) {
			return []byte("^,*,216.239.35.12,1,10,377,221,-0.000317246,-0.001002791,0.003665243\n"), nil
		},
		ProbeDNS: func(context.Context, wan.Resolver) (time.Duration, error) { return 9 * time.Millisecond, nil },
		TTL:      time.Minute,
	}
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Name: "lan", LinkUp: true, State: "Up", Addresses: []collect.Address{{CIDR: "192.168.1.1/24", Scope: "IPv4"}}},
			{Name: "uplink", LinkUp: true, State: "Up", Addresses: []collect.Address{
				{CIDR: "203.0.113.5/24", Scope: "IPv4", Meta: "DHCP · 22h"},
				{CIDR: "fd00::5/64", Scope: "IPv6 ULA"},
				{CIDR: "2001:db8:1::5/64", Scope: "IPv6 GUA"},
			}},
		},
		DefaultRoute:  &collect.DefaultRoute{Family: 4, IfName: "uplink", Gateway: "203.0.113.1"},
		DefaultRoute6: &collect.DefaultRoute{Family: 6, IfName: "uplink", Gateway: "fe80::1"},
	})

	page, err := p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Sections[0].ID != "vitals" || page.Vitals == nil || !page.Vitals.Placeholder {
		t.Fatalf("vitals must be the first tab and render as a placeholder: %+v", page.Sections[0])
	}
	if s := page.Series["vitals"]; s != nil {
		t.Fatalf("WAN page must not carry a bandwidth history chart: %+v", s)
	}
	if collections.Load() != 0 {
		t.Fatal("page render collected network vitals")
	}

	v, err := p.WANVitals(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if collections.Load() != 1 || v.Placeholder {
		t.Fatalf("WANVitals collections=%d placeholder=%t", collections.Load(), v.Placeholder)
	}
	kpis := map[string]demo.KPI{}
	for _, k := range v.Metrics {
		kpis[k.Name] = k
	}
	if k := kpis["WAN IPv4"]; k.Value != "203.0.113.5" || !strings.Contains(k.Detail, "uplink") || k.Status != "ok" {
		t.Fatalf("WAN IPv4 = %+v", k)
	}
	if k := kpis["WAN IPv6"]; k.Value != "2001:db8:1::5" {
		t.Fatalf("WAN IPv6 = %+v", k)
	}
	if k := kpis["Clock offset"]; k.Value != "0.084 ms slow" {
		t.Fatalf("clock = %+v", k)
	}
	if k := kpis["DNS"]; k.Value != "9 ms" {
		t.Fatalf("dns = %+v", k)
	}
	if k := kpis["Download"]; k.Value != "—" || k.Detail != "Speed tests are turned off" {
		t.Fatalf("download without speed tests = %+v", k)
	}
	if v.Refresh != 0 {
		t.Fatalf("idle vitals must not ask the browser to refresh, got %ds", v.Refresh)
	}
	if _, ok := p.QuerySeries(context.Background(), "wan:speedtest", "live"); !ok {
		t.Fatal("wan:speedtest series unavailable")
	}
}

func TestInternetVitalsWithoutIPv6DefaultRoute(t *testing.T) {
	store := ring.NewStore(10)
	p := NewProvider(store)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{
		Interfaces:   []collect.Interface{{Name: "uplink", LinkUp: true, State: "Up", Addresses: []collect.Address{{CIDR: "100.64.3.9/10", Scope: "IPv4"}, {CIDR: "2001:db8:1::5/64", Scope: "IPv6 GUA"}}}},
		DefaultRoute: &collect.DefaultRoute{Family: 4, IfName: "uplink", Gateway: "100.64.0.1"},
	})
	v, err := p.WANVitals(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range v.Metrics {
		if k.Name == "WAN IPv6" && (k.Value != "—" || k.Detail != "No IPv6 default route") {
			t.Fatalf("WAN IPv6 without a v6 default route = %+v", k)
		}
		if k.Name == "WAN IPv4" && !strings.Contains(k.Detail, "CGNAT") {
			t.Fatalf("shared address space must be flagged as CGNAT: %+v", k)
		}
	}
}

func TestInternetVitalsStartFirstSpeedRunAndRefreshWhileMeasuring(t *testing.T) {
	tester := wan.NewSpeedTester([]speedtest.Provider{{Name: "fastly", Timeout: time.Minute,
		Run: func(ctx context.Context, _ output.Sink) error {
			<-ctx.Done()
			return ctx.Err()
		}}}, time.Hour)
	tester.FirstDelay = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { tester.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })
	for deadline := time.Now().Add(2 * time.Second); tester.Status().Next.IsZero(); {
		if time.Now().After(deadline) {
			t.Fatal("speed-test scheduler did not start")
		}
		time.Sleep(time.Millisecond)
	}

	p := NewProvider(ring.NewStore(10))
	p.WAN = &wan.Service{
		Root:     fstest.MapFS{},
		Tracking: func(context.Context) ([]byte, error) { return nil, nil },
		Sources:  func(context.Context) ([]byte, error) { return nil, nil },
		Speed:    tester,
		TTL:      time.Minute,
	}
	v, err := p.WANVitals(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	var table demo.VitalsTable
	for _, tb := range v.Tables {
		if tb.ID == "speed" {
			table = tb
		}
	}
	if table.Empty != "First run in progress: measuring fastly." {
		t.Fatalf("opening vitals before the first run: speed table = %q", table.Empty)
	}
	if v.Refresh <= 0 {
		t.Fatal("vitals measuring a speed test must ask the browser to refresh")
	}
}

func TestSpeedCardsWaitForInternetConnection(t *testing.T) {
	st := wan.SpeedStatus{Enabled: true, Offline: "DNS lookup failed", Next: time.Date(2026, 12, 13, 9, 41, 0, 0, time.UTC)}
	if down, up := speedKPIs(st); down.Detail != "Waiting for an internet connection" || up.Detail != down.Detail || down.Value != "—" {
		t.Fatalf("offline before the first run: download %+v, upload %+v", down, up)
	}
	if table := speedTable(st); table.Empty != "No run yet: waiting for an internet connection (DNS lookup failed). Next check 09:41 UTC." {
		t.Fatalf("offline before the first run: speed table = %q", table.Empty)
	}
	st.HasRun = true
	st.Latest = wan.SpeedRun{Done: time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC),
		Results: []wan.SpeedResult{{Provider: "fastly", Status: "complete", DownBps: 9e8, UpBps: 4e8}}}
	if down, _ := speedKPIs(st); down.Value != "900 Mb/s" {
		t.Fatalf("offline after a run must keep the last medians: %+v", down)
	}
	if c := speedTable(st).Caption; c != "Run at 08:00 UTC · waiting for an internet connection (DNS lookup failed) · next check 09:41 UTC" {
		t.Fatalf("offline after a run: caption = %q", c)
	}
}
