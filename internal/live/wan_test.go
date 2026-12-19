package live

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/speedtest"
	"github.com/hw-offload/vyview/internal/speedtest/output"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/wan"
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
	if k := page.Vitals.Metrics[0]; k.Name != "WAN IPv4" || k.Value != "203.0.113.5" {
		t.Fatalf("the WAN address is in memory and renders with the page: %+v", k)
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
	tester.FirstDelay, tester.InitialSweep = time.Hour, true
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
	for _, tb := range v.Tables {
		if tb.ID == "speed" {
			t.Fatalf("provider results belong to the Bandwidth tab, not vitals: %+v", tb)
		}
	}
	if note := speedNote(tester.Status(), nil); note != "First run in progress: measuring fastly." {
		t.Fatalf("opening vitals before the first run: note = %q", note)
	}
	if v.Refresh <= 0 {
		t.Fatal("vitals measuring a speed test must ask the browser to refresh")
	}
}

func TestSpeedCardsWaitForInternetConnection(t *testing.T) {
	st := wan.SpeedStatus{Enabled: true, Offline: "DNS lookup failed", Next: time.Date(2026, 12, 13, 9, 41, 0, 0, time.UTC)}
	if down, up := speedKPIs(st, nil); down.Detail != "Waiting for an internet connection" || up.Detail != down.Detail || down.Value != "—" {
		t.Fatalf("offline before the first run: download %+v, upload %+v", down, up)
	}
	if note := speedNote(st, nil); note != "No run yet: waiting for an internet connection (DNS lookup failed). Next check 09:41 UTC." {
		t.Fatalf("offline before the first run: note = %q", note)
	}
	st.HasRun = true
	st.Latest = wan.SpeedRun{Done: time.Now().UTC().Truncate(24 * time.Hour).Add(8 * time.Hour),
		Results: []wan.SpeedResult{{Provider: "fastly", Status: "complete", DownBps: 9e8, UpBps: 4e8}}}
	if down, _ := speedKPIs(st, nil); down.Value != "900 Mb/s" {
		t.Fatalf("offline after a run must keep the last medians: %+v", down)
	}
	if c := speedNote(st, nil); c != "Run at 08:00 UTC · waiting for an internet connection (DNS lookup failed) · next check 09:41 UTC" {
		t.Fatalf("offline after a run: note = %q", c)
	}
}

func TestInternetBandwidthTabListsEveryProvider(t *testing.T) {
	complete := func(down, up, latency, jitter float64) func(context.Context, output.Sink) error {
		return func(_ context.Context, sink output.Sink) error {
			sink.Snapshot(output.Instrumentation{Phase: output.PhaseComplete, Status: output.StatusComplete,
				DownloadBPS: &down, UploadBPS: &up, LatencyMS: &latency, JitterMS: &jitter,
				DownloadBytes: new(uint64), UploadBytes: new(uint64)})
			return nil
		}
	}
	failed := func(context.Context, output.Sink) error {
		return errors.New("uplink phase: maximum total payload bytes reached")
	}
	tester := wan.NewSpeedTester([]speedtest.Provider{
		{Name: "ookla", Timeout: time.Minute, Run: complete(9.18e8, 8.89e8, 4.2, 0.35)},
		{Name: "waveform", Timeout: time.Minute, Run: failed},
		{Name: "mlab", Timeout: time.Minute, Run: complete(9.25e8, 8.84e8, 5.3, 0)},
	}, time.Hour)
	store := ring.NewStore(10)
	p := NewProvider(store)
	p.WAN = &wan.Service{Root: fstest.MapFS{}, Speed: tester, TTL: time.Minute}

	page, err := p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sections) < 2 || page.Sections[0].ID != "vitals" || page.Sections[1].ID != "bandwidth" {
		t.Fatalf("Bandwidth must be the second tab: %+v", page.Sections)
	}
	pending := page.Sections[1].Records
	if len(pending) != 3 || pending[0].Name != "ookla" || pending[0].Status != "Pending" || pending[0].Values[0] != "—" || len(pending[0].Spark) != 0 {
		t.Fatalf("before a run every provider is listed as pending: %+v", pending)
	}
	if page.TabNotes["bandwidth"] == "" {
		t.Fatal("the tab must say when the first run happens")
	}
	if c := page.Series["bandwidth"]; c == nil || c.Metric != "wan:speedtest" || c.Mode != "speed" || len(c.Ranges) == 0 || c.Ranges[0] != "24h" || c.Title != "Speed tests" {
		t.Fatalf("the Bandwidth tab carries the joint speed-test chart, 24 h and longer: %+v", c)
	}

	var runs []wan.SpeedRun
	tester.OnRun = func(r wan.SpeedRun) { runs = append(runs, r) }
	for range 3 {
		tester.RunOnce(context.Background())
	}
	base := time.Now().UTC().Add(-2 * time.Hour)
	for i := 0; i < 3; i++ {
		store.RecordSpeedtest(ring.SpeedPoint{At: base.Add(time.Duration(i) * time.Hour), DownBps: 9e8, UpBps: 8e8, LatencyMs: 5,
			Providers: []ring.ProviderSpeed{{Name: "ookla", DownBps: float64(i+1) * 3e8, UpBps: 2e8}}})
	}
	if len(runs) != 3 || len(runs[2].Results) != 1 || runs[2].Results[0].Provider != "mlab" {
		t.Fatalf("each run measures one provider in turn: %+v", runs)
	}

	page, err = p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	rows := page.Sections[1].Records
	if len(rows) != 3 {
		t.Fatalf("records = %+v", rows)
	}
	ookla, waveform, mlab := rows[0], rows[1], rows[2]
	if ookla.Status != "Complete" || strings.Join(ookla.Values, "|") != "918 Mb/s|889 Mb/s|4.20 ms|0.350 ms" {
		t.Fatalf("ookla = %+v", ookla)
	}
	if len(ookla.Spark) != 3 || len(ookla.SparkTX) != 3 || ookla.Spark[2] != 9e8 || ookla.SparkTX[0] != 2e8 {
		t.Fatalf("ookla history must chart download (above) and upload (below): %v / %v", ookla.Spark, ookla.SparkTX)
	}
	if ookla.RXLabel != "max 900 Mb/s" || ookla.TXLabel != "max 200 Mb/s" {
		t.Fatalf("labels = %q / %q", ookla.RXLabel, ookla.TXLabel)
	}
	if waveform.Status != "Failed" || !strings.Contains(waveform.Detail, "maximum total payload bytes reached") || waveform.Values[0] != "—" {
		t.Fatalf("waveform = %+v", waveform)
	}
	if mlab.Values[3] != "—" {
		t.Fatalf("a provider that reports no jitter shows a dash: %+v", mlab.Values)
	}
	if !strings.HasPrefix(page.TabNotes["bandwidth"], "Run at ") {
		t.Fatalf("note = %q", page.TabNotes["bandwidth"])
	}
}

func TestInternetBandwidthTabWhenSpeedTestsAreOff(t *testing.T) {
	p := NewProvider(ring.NewStore(10))
	page, err := p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sections) < 2 || page.Sections[1].ID != "bandwidth" || len(page.Sections[1].Records) != 0 ||
		!strings.HasPrefix(page.TabNotes["bandwidth"], "Speed tests are turned off") {
		t.Fatalf("bandwidth tab without a tester: %+v", page.Sections)
	}
	if c := page.Series["bandwidth"]; c != nil {
		t.Fatalf("no speed-test chart while speed tests are off: %+v", c)
	}
}

func TestBandwidthFallsBackToStoredRuns(t *testing.T) {
	store := ring.NewStore(10)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	store.RecordSpeedtest(ring.SpeedPoint{At: at, DownBps: 9e8, UpBps: 3e8, LatencyMs: 5, Providers: []ring.ProviderSpeed{
		{Name: "ookla", DownBps: 9e8, UpBps: 3e8, LatencyMs: 4.2, JitterMs: 0.35},
		{Name: "fast", DownBps: 8e8, UpBps: math.NaN(), LatencyMs: 7.9, JitterMs: math.NaN()},
	}})
	complete := func(_ context.Context, sink output.Sink) error {
		down, up, latency := 9.5e8, 4e8, 3.0
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseComplete, Status: output.StatusComplete,
			DownloadBPS: &down, UploadBPS: &up, LatencyMS: &latency})
		return nil
	}
	failed := func(context.Context, output.Sink) error { return errors.New("connection refused") }
	tester := wan.NewSpeedTester([]speedtest.Provider{
		{Name: "ookla", Timeout: time.Minute, Run: complete},
		{Name: "fast", Timeout: time.Minute, Run: failed},
		{Name: "waveform", Timeout: time.Minute, Run: failed},
	}, time.Hour)
	p := NewProvider(store)
	p.WAN = &wan.Service{Root: fstest.MapFS{}, Speed: tester, TTL: time.Minute}

	page, err := p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	rows := page.Sections[1].Records
	if len(rows) != 3 {
		t.Fatalf("records = %+v", rows)
	}
	if r := rows[0]; strings.Join(r.Values, "|") != "900 Mb/s|300 Mb/s|4.20 ms|0.350 ms" || !strings.HasPrefix(r.Detail, "Last result ") {
		t.Fatalf("before this process measures, ookla shows its stored result: %+v", r)
	}
	if r := rows[1]; strings.Join(r.Values, "|") != "800 Mb/s|—|7.90 ms|—" {
		t.Fatalf("fast stored result = %+v", r)
	}
	if r := rows[1]; r.RXLabel != "max 800 Mb/s" || r.TXLabel != "max —" {
		t.Fatalf("a direction never measured must not chart a 0 b/s peak: %q / %q", r.RXLabel, r.TXLabel)
	}
	if r := rows[2]; strings.Join(r.Values, "|") != "—|—|—|—" || r.Detail != "No result yet" {
		t.Fatalf("a provider with nothing stored shows dashes: %+v", r)
	}
	if note := page.TabNotes["bandwidth"]; !strings.HasPrefix(note, "Run at ") {
		t.Fatalf("note must date the stored run: %q", note)
	}
	cards := map[string]demo.KPI{}
	for _, k := range page.Vitals.Metrics {
		cards[k.Name] = k
	}
	if k := cards["Download"]; k.Value != "900 Mb/s" || !strings.HasPrefix(k.Detail, "Median of 2 providers · ") || k.Status != "ok" {
		t.Fatalf("the Download card renders the stored median with the page: %+v", k)
	}
	if k := cards["Upload"]; k.Value != "300 Mb/s" {
		t.Fatalf("upload card = %+v", k)
	}
	if k := cards["Public IPv4"]; k.Status != "pending" {
		t.Fatalf("network vitals still load after the page: %+v", k)
	}

	tester.RunOnce(context.Background())
	tester.RunOnce(context.Background())
	page, err = p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	rows = page.Sections[1].Records
	if r := rows[0]; r.Status != "Complete" || strings.Join(r.Values, "|") != "950 Mb/s|400 Mb/s|3.00 ms|—" {
		t.Fatalf("a fresh result replaces the stored one: %+v", r)
	}
	if r := rows[1]; r.Status != "Failed" || strings.Join(r.Values, "|") != "800 Mb/s|—|7.90 ms|—" ||
		!strings.Contains(r.Detail, "connection refused") || !strings.Contains(r.Detail, "last result ") {
		t.Fatalf("a failed provider keeps its last known result: %+v", r)
	}
}

func TestBandwidthShowsTheProviderMeasuringNow(t *testing.T) {
	store := ring.NewStore(10)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	store.RecordSpeedtest(ring.SpeedPoint{At: at, DownBps: 9e8, UpBps: 3e8, Providers: []ring.ProviderSpeed{
		{Name: "ookla", DownBps: 9e8, UpBps: 3e8, LatencyMs: 4.2, JitterMs: 0.35},
	}})
	complete := func(_ context.Context, sink output.Sink) error {
		down, up, latency := 9.5e8, 4e8, 3.0
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseComplete, Status: output.StatusComplete,
			DownloadBPS: &down, UploadBPS: &up, LatencyMS: &latency})
		return nil
	}
	measuring, release := make(chan struct{}), make(chan struct{})
	slow := func(ctx context.Context, _ output.Sink) error {
		close(measuring)
		<-release
		return errors.New("stopped")
	}
	tester := wan.NewSpeedTester([]speedtest.Provider{
		{Name: "ookla", Timeout: time.Minute, Run: complete},
		{Name: "fast", Timeout: time.Minute, Run: slow},
	}, time.Hour)
	p := NewProvider(store)
	p.WAN = &wan.Service{Root: fstest.MapFS{}, Speed: tester, TTL: time.Minute}

	tester.RunOnce(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); tester.RunOnce(context.Background()) }()
	<-measuring
	page, err := p.Page(context.Background(), "/internet", "live", "")
	close(release)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	rows := page.Sections[1].Records
	if r := rows[0]; r.Status != "Complete" || strings.Join(r.Values, "|") != "950 Mb/s|400 Mb/s|3.00 ms|—" {
		t.Fatalf("the previous slot's result shows while the next provider measures: %+v", r)
	}
	if r := rows[1]; r.Status != "Measuring" {
		t.Fatalf("the provider measuring now = %+v", r)
	}
}

func TestRunAtDatesEarlierDays(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 30, 0, 0, time.UTC)
	if got := runAt(now.Add(-40*time.Minute), now); got != "12 Dec 23:50 UTC" {
		t.Fatalf("run before midnight = %q", got)
	}
	if got := runAt(now.Add(-40*time.Minute).In(time.FixedZone("PST", -8*3600)), now); got != "12 Dec 23:50 UTC" {
		t.Fatalf("run time must be named in UTC: %q", got)
	}
	if got := runAt(now.Add(time.Minute), now); got != "00:31 UTC" {
		t.Fatalf("same-day run = %q", got)
	}
}

func TestBandwidthShowsWhenASpacedProviderRunsNext(t *testing.T) {
	store := ring.NewStore(10)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	store.RecordSpeedtest(ring.SpeedPoint{At: at, Providers: []ring.ProviderSpeed{{Name: "mlab", DownBps: 5e9, UpBps: 4e9, LatencyMs: 3, JitterMs: math.NaN()}}})
	tester := wan.NewSpeedTester([]speedtest.Provider{
		{Name: "mlab", MinInterval: 6 * time.Hour, Run: func(context.Context, output.Sink) error { return errors.New("must not run") }},
	}, time.Hour)
	tester.RanAt("mlab", at)
	tester.RunOnce(context.Background())
	p := NewProvider(store)
	p.WAN = &wan.Service{Root: fstest.MapFS{}, Speed: tester, TTL: time.Minute}

	page, err := p.Page(context.Background(), "/internet", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	r := page.Sections[1].Records[0]
	if r.LastTest != runAt(at, time.Now()) ||
		strings.Join(r.Values, "|") != "5.00 Gb/s|4.00 Gb/s|3.00 ms|—" {
		t.Fatalf("a provider waiting out its MinInterval keeps its last result: %+v", r)
	}
}

func TestBandwidthShowsLastTestAndCountdownToNext(t *testing.T) {
	now := time.Now()
	last := now.Add(-3 * time.Hour).UTC().Truncate(time.Minute)
	next := now.Add(2*time.Hour + 5*time.Minute + 30*time.Second)
	st := wan.SpeedStatus{Enabled: true, Providers: []string{"ookla", "fast", "mlab"}, Running: "fast",
		Last:     map[string]time.Time{"ookla": last},
		Upcoming: map[string]time.Time{"ookla": next, "fast": now.Add(-time.Second)}}
	rows := bandwidthSection(st, nil).Records
	if r := rows[0]; r.LastTest != runAt(last, now) || r.LastISO != last.Format(time.RFC3339) ||
		r.NextISO != next.UTC().Format(time.RFC3339) || r.NextIn != "in 2:05:30" && r.NextIn != "in 2:05:29" {
		t.Fatalf("ookla last/next = %q %q / %q %q", r.LastTest, r.LastISO, r.NextIn, r.NextISO)
	}
	if r := rows[1]; r.LastTest != "" || r.NextIn != "due now" {
		t.Fatalf("a never-tested provider whose slot has come = %q / %q", r.LastTest, r.NextIn)
	}
	if r := rows[2]; r.NextIn != "" || r.NextISO != "" {
		t.Fatalf("a provider with no projected run shows no countdown: %q", r.NextIn)
	}
}

func TestCountdown(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Minute: "due now", 0: "due now", 59 * time.Second: "in 0:59",
		42*time.Minute + 13*time.Second: "in 42:13", 3*time.Hour + 2*time.Minute + 3*time.Second: "in 3:02:03",
		1500 * time.Millisecond: "in 0:01",
	} {
		if got := countdown(d); got != want {
			t.Errorf("countdown(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestBandwidthOffersRunNowForEachProvider(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	hold := func(ctx context.Context, sink output.Sink) error {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	tester := wan.NewSpeedTester([]speedtest.Provider{{Name: "ookla", Run: hold}, {Name: "fast", Run: hold}}, time.Hour)
	tester.FirstDelay, tester.Online = time.Hour, nil
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tester.Run(ctx)
	waitFor := func(what string, ok func() bool) {
		deadline := time.Now().Add(2 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor("scheduler start", func() bool { return tester.Status().RunNow != nil })
	p := NewProvider(ring.NewStore(10))
	p.WAN = &wan.Service{Root: fstest.MapFS{}, Speed: tester, TTL: time.Minute}
	rows := func() []demo.Record {
		page, err := p.Page(context.Background(), "/internet", "live", "")
		if err != nil {
			t.Fatal(err)
		}
		return page.Sections[1].Records
	}
	if r := rows(); r[0].RunState != "ready" || r[1].RunState != "ready" {
		t.Fatalf("idle scheduler must offer Run now on every row: %+v", r)
	}
	var refusal *demo.ActionError
	if err := p.RunSpeedTest("nope"); !errors.As(err, &refusal) || refusal.Status != http.StatusNotFound {
		t.Fatalf("RunSpeedTest(unknown) = %v", err)
	}
	if err := p.SetSpeedTestProvider("ookla", false); err != nil {
		t.Fatal(err)
	}
	if err := p.RunSpeedTest("ookla"); !errors.As(err, &refusal) || refusal.Status != http.StatusConflict || !strings.Contains(refusal.Message, "switched off") {
		t.Fatalf("RunSpeedTest(switched off) = %v", err)
	}
	if err := p.SetSpeedTestProvider("ookla", true); err != nil {
		t.Fatal(err)
	}
	if err := p.RunSpeedTest("fast"); err != nil {
		t.Fatalf("RunSpeedTest(fast) = %v", err)
	}
	r := rows()
	if r[1].RunState != "measuring" || r[0].RunState != "busy" || r[0].RunNote != "" {
		t.Fatalf("while fast measures: %+v / %+v", r[0], r[1])
	}
	if err := p.RunSpeedTest("ookla"); !errors.As(err, &refusal) || refusal.Status != http.StatusConflict {
		t.Fatalf("RunSpeedTest during a run = %v", err)
	}
}

func TestBandwidthShowsProviderSwitches(t *testing.T) {
	st := wan.SpeedStatus{Enabled: true, Providers: []string{"ookla", "fast"},
		Disabled: map[string]bool{"fast": true},
		Upcoming: map[string]time.Time{"ookla": time.Now().Add(time.Hour)},
		RunNow:   map[string]error{"ookla": nil, "fast": wan.ErrProviderDisabled}}
	rows := bandwidthSection(st, nil).Records
	if r := rows[0]; r.Switch != "on" || r.RunState != "ready" {
		t.Fatalf("enabled provider = switch %q, run %q", r.Switch, r.RunState)
	}
	if r := rows[1]; r.Switch != "off" || r.Status != "Off" || !strings.HasPrefix(r.Detail, "Switched off") ||
		r.RunState != "blocked" || r.RunNote != "Switched off" || r.NextIn != "" {
		t.Fatalf("switched-off provider = %+v", r)
	}
	if note := switchNote(st); note != " · provider switches last until vyview restarts" {
		t.Fatalf("unsaved switch note = %q", note)
	}
	st.SwitchesSaved = true
	if note := switchNote(st); note != "" {
		t.Fatalf("saved switch note = %q", note)
	}
	st.RunNow = nil
	if r := bandwidthSection(st, nil).Records[0]; r.Switch != "" {
		t.Fatalf("switch without a running scheduler = %q", r.Switch)
	}
}
