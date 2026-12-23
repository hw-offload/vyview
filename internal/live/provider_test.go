package live

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/diag"
	"github.com/hw-offload/vyview/internal/logs"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/routing"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/sse"
	"github.com/hw-offload/vyview/internal/system"
)

func TestConntrackAndNATViewsAreSeparate(t *testing.T) {
	snapshot := probe.ConntrackSnapshot{
		Total:    2,
		NATCount: 1,
		Flows: []probe.ConntrackFlow{
			{Protocol: "TCP", State: "ESTABLISHED", Src: "192.0.2.20:52646", Dst: "198.51.100.80:443", NAT: "SNAT → 203.0.113.42:52646", Path: "Hardware"},
			{Protocol: "UDP", State: "ASSURED", Src: "192.0.2.12:50253", Dst: "198.51.100.53:53", Path: "Software"},
		},
	}

	conntrack := conntrackView(snapshot, true)
	if conntrack.Title != "conntrack" || len(conntrack.Sections[0].Records) != 2 {
		t.Fatalf("unexpected conntrack view: %+v", conntrack)
	}
	for _, column := range conntrack.Sections[0].Columns {
		if column == "NAT" {
			t.Fatal("conntrack view still includes a NAT column")
		}
	}

	nat := natView(snapshot, true, nil)
	if nat.Title != "nat" || len(nat.Sections[0].Records) != 1 {
		t.Fatalf("unexpected NAT view: %+v", nat)
	}
	record := nat.Sections[0].Records[0]
	if record.Name != "SNAT" || record.Values[4] != "203.0.113.42:52646" {
		t.Fatalf("translation details missing from NAT view: %+v", record)
	}
}

func TestDiagnosticsDoNotShowLossForTCPFallback(t *testing.T) {
	result := diag.ProbeResult{Method: "TCP :443", Reachable: true, HasData: true}
	if got := formatLossKPI(result, true); got != "—" {
		t.Fatalf("TCP RTT must not be presented as packet loss, got %q", got)
	}
	if got := diagLossKPIStatus(result, true); got != "unknown" {
		t.Fatalf("TCP RTT must not mark packet loss as measured, got %q", got)
	}

	result.Method = "ICMP"
	result.LossMeasured = true
	if got := formatLossKPI(result, true); got != "0%" {
		t.Fatalf("measured ICMP loss should be displayed, got %q", got)
	}
	if got := diagLossKPIStatus(result, true); got != "ok" {
		t.Fatalf("zero measured ICMP loss should be healthy, got %q", got)
	}
}

func TestUnavailableDiagnosticsShowReasonWithoutPacketLoss(t *testing.T) {
	const reason = "ICMP socket permission denied; check net.ipv4.ping_group_range"
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{
		DefaultRoute: &collect.DefaultRoute{Family: 4, Gateway: "192.0.2.1", IfName: "eth0"},
	})
	diagCol := diag.NewCollector(store)
	diagCol.ProbeFn = func(_ context.Context, ip string, _ int) diag.ProbeResult {
		return diag.ProbeResult{Target: ip, Method: "ICMP", Detail: reason}
	}
	diagCol.DNSFn = func(_ context.Context, ip string) diag.ProbeResult {
		return diag.ProbeResult{Target: ip, Method: "DNS UDP", Reachable: true, HasData: true}
	}
	diagCol.ProbeOnce(context.Background())

	prov := NewProvider(store)
	prov.Diag = diagCol
	handler, err := demo.HandlerWithProvider(prov)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/diagnostics?tab=targets", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /diagnostics?tab=targets: status %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, reason) || !strings.Contains(body, "Probe detail") {
		t.Fatalf("unavailable probe reason is not visible in targets table: %s", body)
	}

	page := prov.diagnosticsPage("live", ring.Snapshot{}, false)
	if got := page.Sections[1].Records[0].Values[4]; got != "—" {
		t.Fatalf("unavailable ICMP probe must not show packet loss, got %q", got)
	}
}

func TestMetaHidesConntrackAndNATWithoutSource(t *testing.T) {
	p := NewProvider(ring.NewStore(10))
	meta := p.Meta(context.Background())
	for _, path := range []string{"/conntrack", "/nat"} {
		if !meta.HiddenPaths[path] {
			t.Errorf("%s is visible without a connection-tracking source", path)
		}
	}
}

func TestDetectedInterfacesHaveNavigationAndDetailPages(t *testing.T) {
	store := ring.NewStore(10)
	ifaces := []collect.Interface{
		{Name: "eth0", Kind: "Ethernet"},
		{Name: "eth2.1", Kind: "VLAN", Parent: "eth2"},
		{Name: "tailscale0", Kind: "Tunnel"},
		{Name: "lo", Kind: "Loopback"},
		{Name: "sit0", KernelInternal: true},
	}
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: ifaces})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{}
	h, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces[:len(ifaces)-1] {
		path := "/interfaces/" + iface.Name
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{`href="/interfaces"`, `href="` + path + `"`, "<h1>" + iface.Name + "</h1>"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %s", path, want)
			}
		}
		if strings.Contains(body, `href="/interfaces/sit0"`) {
			t.Errorf("%s: kernel-internal interface leaked into navigation", path)
		}
	}
	store.Record(time.Now().Add(time.Second), system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: ifaces[:1]})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/interfaces", nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `href="/interfaces/tailscale0"`) {
		t.Fatal("removed interface remains linked in the inventory or navigation")
	}
}

func TestVRRPVirtualIPsInInterfaceInventoryAndNavigation(t *testing.T) {
	const vip = "192.0.2.1"
	const path = "/interfaces/vip/LAN-GW/" + vip
	store := ring.NewStore(10)
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte(`high-availability {
  vrrp {
    group LAN-GW {
      interface "eth0"
      vrid "1"
      priority "90"
      peer-address "192.0.2.3"
      address 192.0.2.1/24 {
      }
      address 2001:db8::1/64 {
      }
    }
    group SINGLE-VIP {
      interface "eth0"
      hello-source-address "198.51.100.10"
      address 198.51.100.1/24 {
      }
    }
  }
}
`)}}
	switchAt := time.Date(2026, 11, 16, 21, 41, 16, 0, time.UTC)
	p.VRRPJournalFn = func(context.Context, fs.FS) (services.VRRPJournalSnapshot, error) {
		return services.VRRPJournalSnapshot{Running: true, Groups: map[string]services.VRRPJournal{"LAN-GW": {
			LocalRole: services.VRRPBackup, RoleSince: switchAt,
			Switches: []services.VRRPSwitch{
				{At: switchAt.Add(-3 * time.Hour), From: services.VRRPBackup, Role: services.VRRPActive},
				{At: switchAt.Add(-2 * time.Hour), From: services.VRRPActive, Role: services.VRRPStopped, Unrecorded: true},
				{At: switchAt.Add(-time.Hour), From: services.VRRPFault, Role: services.VRRPActive},
				{At: switchAt, From: services.VRRPActive, Role: services.VRRPBackup},
			},
			Peers: map[netip.Addr]services.VRRPPeerObservation{
				netip.MustParseAddr("192.0.2.2"): {Priority: 70, SeenAt: switchAt.Add(-time.Second)},
			},
		}}}, nil
	}
	heartbeatNow := time.Now()
	var arrivals []int64
	for age := 30 * time.Second; age > 0; age -= time.Second {
		if age < 20*time.Second || age > 23*time.Second {
			arrivals = append(arrivals, heartbeatNow.Add(-age-500*time.Millisecond).UnixMilli())
		}
	}
	heartbeat := probe.VRRPAdvertiser{Interface: "eth0", Source: "192.0.2.2", VRID: 1, Priority: 70, Version: 3,
		IntervalMS: 1000, FirstSeen: heartbeatNow.Add(-30 * time.Second), LastSeen: heartbeatNow.Add(-1500 * time.Millisecond)}
	var liveSince []time.Time
	p.VRRPLiveFn = func(_ context.Context, since time.Time) (probe.VRRPSnapshot, error) {
		liveSince = append(liveSince, since)
		ad := heartbeat
		if !since.IsZero() {
			ad.Arrivals = arrivals
		}
		return probe.VRRPSnapshot{ListeningSince: heartbeatNow.Add(-time.Minute), Now: heartbeatNow, Advertisers: []probe.VRRPAdvertiser{
			ad,
			{Interface: "eth0", Source: "192.0.2.10", VRID: 1, Priority: 90, IntervalMS: 1000, LastSeen: heartbeatNow},
			{Interface: "eth1", Source: "192.0.2.4", VRID: 1, Priority: 50, IntervalMS: 1000, LastSeen: heartbeatNow},
		}}, nil
	}
	h, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	render := func(route string, status int, wants ...string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", route, nil))
		if rec.Code != status {
			t.Fatalf("%s: got HTTP %d, want %d", route, rec.Code, status)
		}
		body := rec.Body.String()
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", route, want)
			}
		}
		return body
	}

	now := time.Now()
	iface := collect.Interface{Name: "eth0", Kind: "Ethernet", LinkUp: true,
		Addresses: []collect.Address{{CIDR: "192.0.2.10/24"}}}
	store.Record(now, system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: []collect.Interface{iface}})
	render("/interfaces", http.StatusOK, `class="mono iface-link" href="`+path+`">LAN-GW</a>`, "Virtual IPs", vip+"/24", "Not bound")
	render("/interfaces?view=flat&types=VRRP", http.StatusOK, `class="mono iface-link" href="`+path+`"`)
	render("/interfaces/eth0", http.StatusOK,
		`href="`+path+`" title="LAN-GW · `+vip+`"`,
		`href="/interfaces/vip/LAN-GW/2001:db8::1" title="LAN-GW · 2001:db8::1"`,
		`href="/interfaces/vip/SINGLE-VIP/198.51.100.1" title="SINGLE-VIP"`)
	body := render(path, http.StatusOK, "<h1>LAN-GW</h1>", "Not bound", vip+"/24", "eth0",
		"VRRP members", ">Priority</th>", ">90 · configured</td>", ">BACKUP</td>", ">192.0.2.10 (local)</a>",
		">192.0.2.2</a>", ">ACTIVE</td>", ">70 · advertised</td>", "1.5 s ago", `<p class="page-lead">Heartbeat from 192.0.2.2 every 1 s; BACKUP routers take over after 3.727 s of silence.</p>`,
		`<p class="page-lead">Keepalived journal: 192.0.2.2 last advertised ACTIVE at 2026-11-16 21:41:15 UTC with priority 70.</p>`,
		">192.0.2.3</a>", ">Not ACTIVE</td>", "No heartbeat: BACKUP, INIT, FAULT or offline",
		`data-metric="vrrp:LAN-GW:4"`,
		"ACTIVE switch history", ">BACKUP → ACTIVE</td>", ">FAULT → ACTIVE</td>", ">ACTIVE → BACKUP</td>",
		">ACTIVE → STOPPED</td>", "No recorded stop; revealed by the next Keepalived start", "2026-11-16 20:41:16")
	if strings.Index(body, "ACTIVE → BACKUP") > strings.Index(body, "FAULT → ACTIVE") {
		t.Error("ACTIVE switch history is not newest first")
	}
	if lead := strings.Index(body, `class="page-lead"`); lead < 0 || lead > strings.Index(body, "VRRP members") {
		t.Error("heartbeat timing and journal facts are not a standalone lead above the members table")
	}
	for _, unwanted := range []string{"MASTER", "Local router", "Configured priority", "Advertised priority", ">192.0.2.4</a>", "(local)</a>\n<td>ACTIVE", "take over after 3.727 s of silence</td>", "priority 70</td>"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("VIP page contains %q", unwanted)
		}
	}

	series, ok := p.QuerySeries(context.Background(), "vrrp:LAN-GW:4", "live")
	chart, isNullable := series.(ring.NullableSeries)
	if !ok || !isNullable || len(chart.Series) != 1 || chart.Series[0].Label != "192.0.2.2" ||
		len(chart.Thresholds) != 1 || chart.Thresholds[0].Value != 3726 {
		t.Fatalf("VRRP heartbeat series = %+v, %v", series, ok)
	}
	if want := heartbeatNow.Add(-5*time.Minute - time.Minute).Truncate(time.Second); len(liveSince) == 0 || liveSince[len(liveSince)-1].Before(want) {
		t.Errorf("history requested since %v", liveSince)
	}
	var peak float64
	var heard int
	for _, v := range chart.Values[0] {
		if v != nil {
			heard++
			peak = max(peak, *v)
		}
	}
	if heard < 25 || peak != 5000 {
		t.Errorf("heartbeat ages: %d buckets heard, peak %v ms; want about 30 and the 5 s gap", heard, peak)
	}
	tick, ok := p.LatestTick(context.Background())
	if ok {
		if vals := tick.(ring.TickPayload).Metrics["vrrp:LAN-GW:4"]; len(vals) != 1 || vals[0] != 1500 {
			t.Errorf("VRRP tick = %v", vals)
		}
	}
	if _, ok := p.QuerySeries(context.Background(), "vrrp:LAN-GW:4", "24h"); ok {
		t.Error("VRRP heartbeats served beyond the listener's one-hour history")
	}
	render("/interfaces/vip/LAN-GW/192.0.2.99", http.StatusNotFound)

	iface.Addresses = append(iface.Addresses, collect.Address{CIDR: vip + "/32"})
	store.Record(now.Add(time.Second), system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: []collect.Interface{iface}})
	render(path, http.StatusOK, "Bound locally", ">192.0.2.10 (local)</a>")
	render("/interfaces/vip/LAN-GW/2001:db8::1", http.StatusOK, "Not bound")
	render("/interfaces/vip/SINGLE-VIP/198.51.100.1", http.StatusOK, ">198.51.100.10 (local)</a>")

	store.Record(now.Add(2*time.Second), system.Snapshot{}, collect.InterfaceSnapshot{})
	render(path, http.StatusOK, ">Unknown</td>", ">Local IP unknown</a>")

	// Without the listener, journal evidence must not pose as a current heartbeat or priority.
	p.VRRPLiveFn = func(context.Context, time.Time) (probe.VRRPSnapshot, error) {
		return probe.VRRPSnapshot{}, errors.New("probe has no VRRP listener")
	}
	p.vrrpLiveAt = time.Time{}
	body = render(path, http.StatusOK, "Heartbeat listener unavailable", `<p class="page-lead">Keepalived journal: 192.0.2.2 last advertised ACTIVE at 2026-11-16 21:41:15 UTC with priority 70.</p>`)
	if strings.Contains(body, ">2026-11-16 21:41:15 UTC</td>") || strings.Contains(body, ">70 · advertised</td>") {
		t.Error("journal advertisement shown as the current heartbeat")
	}
	if strings.Contains(body, `data-metric="vrrp:`) {
		t.Error("heartbeat chart shown without a listener")
	}
}

func TestDiagnosticContextMinimizesAndOmitsUnavailableEvidence(t *testing.T) {
	store := ring.NewStore(10)
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte(`firewall {
 ipv4 {
  input {
   filter {
    default-action drop
   }
  }
 }
}
system {
 host-name private-sentinel
}
`)}}
	now := time.Now()
	sys := system.Snapshot{
		Hostname: "private-sentinel", CPUModel: "private-sentinel",
		CPUs:       []system.CPUStat{{Name: "cpu", Idle: 100}},
		Memory:     &system.Memory{TotalBytes: 1024, AvailableBytes: 512},
		Thermals:   []system.ThermalSensor{{Name: "private-sentinel", TempC: 0}},
		Fans:       []system.FanSensor{{Name: "private-sentinel", RPM: 0}},
		PowerRails: []system.PowerSensor{{Name: "private-sentinel", Watts: 0}},
	}
	ifaces := collect.InterfaceSnapshot{Interfaces: []collect.Interface{{
		Name: "private-sentinel", Description: "private-sentinel", MAC: "02:00:00:00:00:01",
		Addresses: []collect.Address{{CIDR: "192.0.2.9/24"}}, HasStats: true,
		AdminUp: true, LinkUp: true, MTU: 1500,
	}}}
	store.Record(now, sys, ifaces)
	sys.CPUs[0].Idle++
	store.Record(now.Add(time.Second), sys, ifaces)
	data, err := p.DiagnosticContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-sentinel", "192.0.2.9", "02:00:00:00:00:01"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("context leaked %q", private)
		}
	}
	if data.CPUPercent == nil || *data.CPUPercent != 0 || data.Thermals[0].Celsius != 0 ||
		data.FanRPM[0] != 0 || data.PowerWatts[0] != 0 || data.Interfaces[0].Rates == nil ||
		data.Interfaces[0].Counters == nil || data.Firewall.BaseHooks[0].DefaultAction != "drop" {
		t.Fatalf("measured zero or firewall evidence lost: %s", raw)
	}
	store.Record(now.Add(2*time.Second), system.Snapshot{}, collect.InterfaceSnapshot{})
	p.ConfigRoot = nil
	data, err = p.DiagnosticContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if data.CPUPercent != nil || data.Memory != nil || len(data.Thermals) != 0 || len(data.FanRPM) != 0 ||
		len(data.PowerWatts) != 0 || len(data.Interfaces) != 0 || data.Firewall != nil ||
		data.ASK2Flows != nil || data.DPAAPorts != nil || data.CAAMDrivers != nil {
		t.Fatalf("unavailable evidence retained: %+v", data)
	}
}

func TestLiveHardwareSensors(t *testing.T) {
	if os.Getenv("VYVIEW_HARDWARE_SMOKE") != "1" {
		t.Skip("set VYVIEW_HARDWARE_SMOKE=1 on a test router")
	}
	store := ring.NewStore(10)
	sampler := ring.NewHostSampler(store, time.Second)
	sampler.SampleOnce()
	time.Sleep(time.Second)
	sampler.SampleOnce()
	snap, ok := store.Latest()
	if !ok || !snap.HasCPU || snap.System.Memory == nil || len(snap.Interfaces.Interfaces) == 0 {
		t.Fatal("expected current CPU, memory, and interface readings")
	}
	t.Logf("architecture=%s uid=%d cpu=%t memory=%t thermals=%d fans=%d power_rails=%d interfaces=%d",
		runtime.GOARCH, os.Geteuid(), snap.HasCPU, snap.System.Memory != nil,
		len(snap.System.Thermals), len(snap.System.Fans), len(snap.System.PowerRails), len(snap.Interfaces.Interfaces))

	sock := filepath.Join(t.TempDir(), "probe.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: (&probe.Server{}).Handler(), ReadHeaderTimeout: time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	p := NewProvider(store)
	p.Probe = probe.NewClient(sock)
	p.ConfigRoot = fstest.MapFS{}
	p.JournalFn = func(context.Context, int, string, ...string) (logs.Snapshot, error) { return logs.Snapshot{}, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dp, dpOK := p.loadDataplaneCached(ctx)
	if !dpOK {
		t.Fatal("local read-only probe did not respond")
	}
	t.Logf("dataplane ask2=%t dpaa_ports=%d wgfp=%t caam=%t",
		dp.ASK2 != nil, len(dp.Ports), dp.WGFP != nil, dp.CAAM != nil && dp.CAAM.Available)
	handler, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/interfaces", "/system", "/system/cpu", "/system/thermals", "/search", "/dataplane"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil).WithContext(ctx))
		want := http.StatusOK
		if path == "/dataplane" && p.Meta(ctx).HiddenPaths[path] {
			want = http.StatusNotFound
		}
		if rec.Code != want {
			t.Fatalf("GET %s: got %d, want %d", path, rec.Code, want)
		}
		for metric, available := range map[string]bool{
			"sys:cpu":   (path == "/system" || path == "/system/cpu") && snap.HasCPU,
			"sys:power": path == "/system/thermals" && len(snap.System.PowerRails) > 0,
			"sys:temp":  path == "/system/thermals" && len(snap.System.Thermals) > 0,
		} {
			if strings.Contains(rec.Body.String(), `data-metric="`+metric+`"`) != available && strings.HasPrefix(path, "/system") {
				t.Errorf("GET %s: rendered %s availability does not match the host source", path, metric)
			}
		}
		t.Logf("GET %s status=%d", path, rec.Code)
	}
	// Remove readings only in the in-memory snapshot, never on the router.
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/system", nil).WithContext(ctx))
	for _, metric := range []string{"sys:cpu", "sys:power", "sys:temp"} {
		if strings.Contains(rec.Body.String(), `data-metric="`+metric+`"`) {
			t.Errorf("lost %s reading remained visible", metric)
		}
	}
}

func TestLiveSSEClearsLostSensorReadings(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{PowerRails: []system.PowerSensor{{Name: "Input", Watts: 0}}}, collect.InterfaceSnapshot{})
	hub := sse.NewHub()
	p := NewProviderWithHub(store, hub)
	p.ConfigRoot = fstest.MapFS{}
	handler, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/events?path=/system/thermals", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	readPatch := func() (html, rail string) {
		t.Helper()
		isPatch := false
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				isPatch = line == "event: patch"
			}
			if isPatch && strings.HasPrefix(line, "data: ") {
				var patch struct{ HTML, Rail string }
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &patch); err != nil {
					t.Fatal(err)
				}
				return patch.HTML, patch.Rail
			}
		}
		t.Fatalf("missing patch: %v", scanner.Err())
		return "", ""
	}
	before, _ := readPatch()
	if !strings.Contains(before, `data-metric="sys:power"`) {
		t.Fatal("measured zero power was not streamed")
	}
	time.Sleep(2100 * time.Millisecond)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{})
	hub.Notify()
	after, rail := readPatch()
	if strings.Contains(after, `data-metric="sys:power"`) || strings.Contains(after, "Input") {
		t.Fatal("unavailable power reading remained in the streamed view")
	}
	if !strings.Contains(rail, "Main navigation") || strings.Contains(rail, `href="/system/thermals`) {
		t.Fatal("stream did not update capability-filtered navigation")
	}
}

func TestLiveSensorVisibilityFollowsCurrentReadings(t *testing.T) {
	store := ring.NewStore(10)
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{}
	p.JournalFn = func(context.Context, int, string, ...string) (logs.Snapshot, error) { return logs.Snapshot{}, nil }
	handler, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	for i, available := range []bool{true, false, true} {
		sys := system.Snapshot{Hostname: "generic-vyos"}
		if available {
			sys.Memory = &system.Memory{TotalBytes: 1024, AvailableBytes: 1024}
			sys.Thermals = []system.ThermalSensor{{Name: "Board sensor", TempC: 0}}
			sys.PowerRails = []system.PowerSensor{{Name: "Input rail", Watts: 0}}
		}
		store.Record(time.Now().Add(time.Duration(i)*time.Second), sys, collect.InterfaceSnapshot{})
		overview, err := p.Overview(context.Background(), "live", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Memory", "Temperature", "Power"} {
			found := false
			for _, g := range append([]demo.VitalGroup{{Vitals: overview.Health}}, overview.Clusters...) {
				for _, v := range g.Vitals {
					found = found || v.Title == name
				}
			}
			if found != available {
				t.Errorf("sample %d: %s visibility = %v, want %v", i, name, found, available)
			}
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "/system/thermals", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("system: %d", rec.Code)
		}
		for _, metric := range []string{"sys:power", "sys:temp"} {
			shown := strings.Contains(rec.Body.String(), `data-metric="`+metric+`"`)
			if shown != available {
				t.Errorf("sample %d: chart %s visibility = %v, want %v", i, metric, shown, available)
			}
			meta := p.Meta(context.Background())
			for _, path := range []string{"/system/memory", "/system/thermals"} {
				if meta.HiddenPaths[path] == available {
					t.Errorf("sample %d: unexpected navigation visibility for %s", i, path)
				}
			}
			if _, found := p.QuerySeries(context.Background(), metric, "live"); found != available {
				t.Errorf("sample %d: live series %s availability = %v, want %v", i, metric, found, available)
			}
		}
		for _, unsupported := range []string{`data-metric="sys:cpu"`, "USB Power Delivery", "No hwmon sensor"} {
			if strings.Contains(rec.Body.String(), unsupported) {
				t.Errorf("sample %d: unsupported reading %q displayed", i, unsupported)
			}
		}
	}
}

func TestLiveDataplaneOnlyShowsAvailableSources(t *testing.T) {
	for _, mode := range []string{"unsupported", "software", "hardware"} {
		t.Run(mode, func(t *testing.T) {
			store := ring.NewStore(10)
			sys := system.Snapshot{Hostname: "generic-vyos"}
			if mode == "software" {
				sys.Conntrack = &system.ConntrackCount{Count: 0, Max: 100}
			}
			store.Record(time.Now(), sys, collect.InterfaceSnapshot{})
			p := NewProvider(store)
			p.ConfigRoot = fstest.MapFS{}
			p.Probe = probe.NewClient(filepath.Join(t.TempDir(), "missing.sock"))
			p.hasDPCache, p.dpCachedAt = true, time.Now()
			if mode == "hardware" {
				p.dpCache.ASK2 = &probe.ASK2Info{DriverVersion: "test", MaxFlows: 100}
			}
			page, err := p.Page(context.Background(), "/dataplane", "live", "")
			if mode == "unsupported" {
				if !errors.Is(err, demo.ErrNotFound) {
					t.Fatalf("unsupported dataplane should not render, got %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				for _, section := range page.Sections {
					if len(section.Records) == 0 {
						t.Errorf("empty capability tab %s exposed", section.ID)
					}
					if mode == "software" && section.ID != "offload" {
						t.Errorf("hardware tab %s exposed on software-only router", section.ID)
					}
				}
			}
			handler, err := demo.HandlerWithProvider(p)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", "/search", nil))
			shown := strings.Contains(rec.Body.String(), `href="/system/offload`)
			if shown != (mode != "unsupported") {
				t.Errorf("dataplane navigation visibility = %v", shown)
			}
		})
	}
}

func TestSystemOffloadShowsCryptoWithoutProbe(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{CryptoEngines: []system.CryptoEngine{
		{Kind: system.CryptoSoftware, Drivers: 2},
		{Kind: system.CryptoX86, Drivers: 3},
		{Kind: system.CryptoCAAM, Drivers: 1},
	}}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{}
	ctx := context.Background()
	page, err := p.Page(ctx, "/system/offload", "live", "crypto")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range page.Sections {
		if s.ID != "crypto" {
			continue
		}
		var got []string
		for _, r := range s.Records {
			if r.Status != "Registered" || !strings.Contains(r.Detail, "not measured") {
				t.Errorf("registry record should not imply use: %+v", r)
			}
			got = append(got, r.Name)
		}
		want := []string{"Generic kernel crypto", "x86 AES-NI / VAES", "NXP SEC / CAAM"}
		if !slices.Equal(got, want) {
			t.Errorf("crypto engine names = %v, want %v", got, want)
		}
		return
	}
	t.Fatal("crypto tab missing")
}

func TestLiveOffloadPageSharesAndHidesEmptyTabs(t *testing.T) {
	for _, mode := range []string{"unsupported", "hardware"} {
		t.Run(mode, func(t *testing.T) {
			store := ring.NewStore(10)
			store.Record(time.Now(), system.Snapshot{Hostname: "ls1046a"}, collect.InterfaceSnapshot{})
			p := NewProvider(store)
			p.ConfigRoot = fstest.MapFS{}
			p.Probe = probe.NewClient(filepath.Join(t.TempDir(), "missing.sock"))
			p.hasDPCache, p.dpCachedAt = true, time.Now()
			p.offCachedAt = time.Now()
			if mode == "hardware" {
				t0 := time.Unix(1_000, 0)
				state := 0
				p.offPrev = probe.OffloadSnapshot{CollectedAt: t0, PortStats: []probe.FDOPortStats{{Ifname: "eth3", HWRxPackets: 1000, CPURxPackets: 1000, HWRxBytes: 1_000_000, CPURxBytes: 1_000_000}}}
				p.offCache = probe.OffloadSnapshot{
					CollectedAt: t0.Add(10 * time.Second), Family: "fdo",
					Engine:    &probe.ASK2Info{DriverVersion: "1.0", NumFlows: 3, RevokeState: &state, MURAMTotal: 1000, MURAMFree: 250, Fallbacks: probe.ASK2Fallbacks{HWError: 2}},
					PortStats: []probe.FDOPortStats{{Ifname: "eth3", HWRxPackets: 1900, CPURxPackets: 1100, HWRxBytes: 10_000_000, CPURxBytes: 2_000_000}},
				}
				p.hasOffCache = true
			}
			page, err := p.Page(context.Background(), "/offload", "live", "")
			if mode == "unsupported" {
				if !errors.Is(err, demo.ErrNotFound) {
					t.Fatalf("offload page without offload data should not render, got %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				tabs := map[string]demo.Section{}
				for _, section := range page.Sections {
					if len(section.Records) == 0 && page.Offload[section.ID] == nil {
						t.Errorf("empty tab %s exposed", section.ID)
					}
					tabs[section.ID] = section
				}
				for _, id := range []string{"overview", "engine"} {
					if _, ok := tabs[id]; !ok {
						t.Errorf("tab %s missing", id)
					}
				}
				for _, id := range []string{"flows", "crypto", "cpu"} {
					if _, ok := tabs[id]; ok {
						t.Errorf("tab %s shown without data", id)
					}
				}
				overview := page.Offload["overview"]
				// 9 of the 10 MB and 900 of the 1,000 packets in the last 10 s were forwarded in hardware.
				if len(overview.Splits) != 1 || overview.Splits[0].HardwarePct != "90.0%" || overview.Splits[0].Hardware != "7.2 Mb/s" {
					t.Errorf("hardware byte share = %+v, want 90.0%% at 7.2 Mb/s", overview.Splits)
				}
				if want := "over the last 10 s. By packets it is 90.0%."; !strings.Contains(overview.SplitNote, want) {
					t.Errorf("share note = %q, want %q", overview.SplitNote, want)
				}
				hwError := ""
				for _, table := range overview.Tables {
					for _, r := range table.Rows {
						if table.ID == "fallbacks" && r.Name == "Hardware error" {
							hwError = r.Status
						}
					}
				}
				if hwError != "Warning" {
					t.Errorf("hardware error fallbacks status = %q", hwError)
				}
			}
			handler, err := demo.HandlerWithProvider(p)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", "/search", nil))
			if shown := strings.Contains(rec.Body.String(), `href="/system/offload`); shown != (mode == "hardware") {
				t.Errorf("offload navigation visibility = %v", shown)
			}
			if mode == "hardware" {
				rec = httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest("GET", "/system/offload", nil))
				if body := rec.Body.String(); rec.Code != 200 || !strings.Contains(body, "Hardware and CPU share") || !strings.Contains(body, "Why flows stay on the CPU") {
					t.Errorf("offload page render: status %d", rec.Code)
				}
			}
		})
	}
}

func TestLivePartialOpticsDoesNotInventMeasurementsOrThresholds(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: []collect.Interface{
		{Name: "eth0", Kind: "Ethernet", SpeedMbps: 10000, State: "Up", LinkUp: true},
	}})
	p := NewProvider(store)
	p.Probe = probe.NewClient(filepath.Join(t.TempDir(), "missing.sock"))
	p.modCache = map[string]cachedModule{
		"eth0": {info: probe.ParseEthtoolModule("eth0", "Module temperature : 0.0 degrees C\n"), ok: true, at: time.Now()},
	}
	page, err := p.Page(context.Background(), "/interfaces/eth0", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.InterfaceDetail.Optics) != 0 {
		t.Error("optical gauges must not use unreported warning/alarm thresholds")
	}
	var optics []demo.Record
	for _, section := range page.Sections {
		if section.ID == "optics" {
			optics = section.Records
		}
		if section.ID == "counters" {
			t.Error("counters displayed without a stats source")
		}
	}
	if len(optics) != 1 || optics[0].ID != "dom-temp" || optics[0].Values[0] != "0.0 °C" {
		t.Fatalf("expected only the measured zero-degree temperature, got %+v", optics)
	}
	if strings.Contains(page.InterfaceDetail.Mode, "SFP") {
		t.Error("connector type inferred from link speed")
	}
	h, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/interfaces/eth0", nil))
	body := rec.Body.String()
	for _, want := range []string{`id="optics"`, "0.0 °C", `id="addresses"`, "No addresses"} {
		if rec.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("interface page (%d) missing %q", rec.Code, want)
		}
	}
	for _, unwanted := range []string{`id="counters"`, "<meter", `href="/interfaces/eth0?tab=`, `class="compact-views"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("interface page contains unavailable reading or subview %q", unwanted)
		}
	}
}

func TestLiveProviderHTTPViews(t *testing.T) {
	store := ring.NewStore(60)
	t0 := time.Now().Add(-2 * time.Second)
	uptime := 90061.0
	crit := 95.0

	sys0 := system.Snapshot{
		Hostname:      "vyos-mono",
		OSPrettyName:  "VyOS 1.5-rolling",
		Kernel:        "6.18.2-vyos",
		CPUModel:      "Mono Gateway LS1046A",
		UptimeSeconds: &uptime,
		Load:          &[3]float64{0.25, 0.20, 0.15},
		Memory:        &system.Memory{TotalBytes: 8 << 30, AvailableBytes: 6 << 30},
		CPUs: []system.CPUStat{
			{Name: "cpu", User: 100, Idle: 900},
			{Name: "cpu0", User: 50, Idle: 450},
			{Name: "cpu1", User: 50, Idle: 450},
		},
		Thermals:   []system.ThermalSensor{{Name: "tmp431 #1 · remote", TempC: 54.5, CritC: &crit}},
		PowerRails: []system.PowerSensor{{Name: "USB Power Delivery", Watts: 10.8, Volts: 1.25, Amps: 0.033}},
		Storage:    []system.BlockWear{{Device: "mmcblk0", Model: "BGND3R", LifeTimeRaw: "0x02 0x03", TypeAPct: "10–20%", TypeBPct: "20–30%", MaxPct: 30, PreEOL: "Normal"}},
		Conntrack:  &system.ConntrackCount{Count: 4200, Max: 262144},
	}
	sys1 := sys0
	sys1.CPUs = []system.CPUStat{
		{Name: "cpu", User: 120, Idle: 980},
		{Name: "cpu0", User: 65, Idle: 485},
		{Name: "cpu1", User: 55, Idle: 495},
	}

	makeNet := func(rxB, txB, rxErr uint64) collect.InterfaceSnapshot {
		return collect.InterfaceSnapshot{
			DefaultRoute: &collect.DefaultRoute{Family: 4, Gateway: "10.99.50.1", IfIndex: 25, IfName: "pppoe10"},
			Interfaces: []collect.Interface{
				{
					Index: 3, Name: "eth0", Kind: "Ethernet", Group: "Physical & L2",
					Description: "MGMT", AltName: "end1", AdminUp: true, LinkUp: true, State: "Up", SL: "u/u",
					MTU: 1500, MAC: "e8:f6:d7:00:16:00", SpeedMbps: 1000, Duplex: "full", VRF: "default",
					Addresses: []collect.Address{{CIDR: "192.168.1.185/16", Scope: "IPv4", Meta: "DHCP · 22h"}},
					HasStats:  true, Counters: collect.Counters{RxBytes: rxB / 10, TxBytes: txB / 10},
				},
				{
					Index: 5, Name: "eth3", Kind: "Ethernet", Group: "Physical & L2",
					Description: "SFP+ left", AdminUp: true, LinkUp: true, State: "Up", SL: "u/u",
					MTU: 1500, MAC: "e8:f6:d7:00:16:02", SpeedMbps: 10000, Duplex: "full", VRF: "default",
					HasStats: true, Counters: collect.Counters{RxBytes: rxB, TxBytes: txB, RxErrors: rxErr},
				},
				{
					Index: 25, Name: "pppoe10", Kind: "PPPoE", Group: "Physical & L2",
					Parent: "eth3", Depth: 1, AdminUp: true, LinkUp: true, State: "Up", SL: "u/u",
					MTU: 1492, MAC: "n/a", VRF: "default",
					Addresses: []collect.Address{{CIDR: "10.99.50.16", Scope: "IPv4", Peer: "10.99.50.1/32"}},
					HasStats:  true, Counters: collect.Counters{RxBytes: rxB, TxBytes: txB},
				},
				{
					Index: 7, Name: "pim6reg", Kind: "Kernel", Group: "Loopback & Control", KernelInternal: true,
					AdminUp: true, LinkUp: true, State: "Up", SL: "u/u", MTU: 1452, VRF: "default",
				},
			},
		}
	}

	store.Record(t0, sys0, makeNet(1_000_000, 500_000, 0))
	store.Record(t0.Add(time.Second), sys1, makeNet(13_500_000, 3_000_000, 2))
	sys2 := sys1
	sys2.CPUs = append([]system.CPUStat(nil), sys1.CPUs...)
	for i := range sys2.CPUs {
		sys2.CPUs[i].Idle += 100
	}
	store.Record(t0.Add(2*time.Second), sys2, makeNet(26_000_000, 5_500_000, 2))

	handler, err := demo.HandlerWithProvider(NewProvider(store))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		path   string
		want   []string
		forbid []string
	}{
		{
			path:   "/",
			want:   []string{"vyos-mono", "Live", "Interfaces", "eth0", "eth3", "pppoe10", "54\u00a0°C", "10.8\u00a0W"},
			forbid: []string{"Demo data", "Example gateway", "demo-router", `data-metric="iface:`},
		},
		{
			path:   "/interfaces",
			want:   []string{"eth0", "192.168.1.185/16", "DHCP · 22h", "pppoe10", "10.99.50.1/32", "2 rx err"},
			forbid: []string{"pim6reg", "Demo data"},
		},
		{
			path:   "/interfaces/eth3",
			want:   []string{"eth3", "10G full", "rx_bytes"},
			forbid: []string{"Fixture ·"},
		},
		{
			path:   "/system/cpu",
			want:   []string{"Per-core CPU utilization"},
			forbid: []string{"Example core utilization"},
		},
		{
			path: "/system/thermals",
			want: []string{"tmp431 #1 · remote", "54.5 °C", "USB Power Delivery", "10.80 W"},
		},
		{
			path:   "/system/storage",
			want:   []string{"mmcblk0", "20–30%"},
			forbid: []string{"Example EXT_CSD"},
		},
		{
			path: "/system/os",
			want: []string{"VyOS 1.5-rolling"},
		},
		{
			path:   "/health",
			want:   []string{"Interface faults · eth3", "2 rx err"},
			forbid: []string{"phone peer"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", tc.path, rec.Code)
			}
			body := rec.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("GET %s: missing expected substring %q", tc.path, w)
				}
			}
			for _, f := range tc.forbid {
				if strings.Contains(body, f) {
					t.Errorf("GET %s: found forbidden demo/internal substring %q", tc.path, f)
				}
			}
		})
	}
}

func TestSystemComponentPagesExposeMeasuredHostVitals(t *testing.T) {
	provider := NewProvider(ring.NewStore(10))
	pressure := &system.Pressure{SomeAvg10: 1.25, SomeAvg60: 2.5, SomeAvg300: 3.75, HasSome: true}
	memoryPressure := &system.Pressure{SomeAvg10: 0.25, HasSome: true}
	critical := 100.0
	snap := ring.Snapshot{
		HasCPU: true,
		System: system.Snapshot{
			CPUModel: "Example CPU",
			Load:     &[3]float64{1.0, 0.8, 0.5},
			CPUInfo: system.CPUInfo{
				Sockets: 1, PhysicalCores: 4, LogicalCPUs: 8,
				CurrentFrequencyHz: 3_000_000_000, BaseFrequencyHz: 2_000_000_000,
				MaxFrequencyHz: 3_800_000_000, FrequencyDriver: "intel_pstate",
				Governor: "performance", PowerPreference: "balance_performance",
				Threads: 120, ProcessCount: 30, HasThreads: true, HasProcessCount: true,
				RunQueue: 2, Blocked: 1, HasRunQueue: true, HasBlocked: true,
				Pressure: pressure, Caches: []system.CPUCache{{Level: "1", Type: "Data", Size: "32K"}},
			},
			CPUModes: map[string]float64{"User": 20, "Idle": 80},
			Memory: &system.Memory{
				TotalBytes: 8 << 30, AvailableBytes: 6 << 30, CacheBytes: 1 << 20,
				AnonBytes: 2 << 20, CommittedBytes: 3 << 20, CommitLimit: 6 << 20,
				SlabBytes: 300 << 10, Reclaimable: 100 << 10, Unreclaimable: 200 << 10,
				HugePageBytes: 4 << 20, HugePageFree: 0, HasDetails: true,
				ZramOriginal: 8 << 20, ZramCompressed: 3 << 20, ZramMemory: 4 << 20, ZramDevices: 1, HasZram: true,
				KnownFields: map[string]bool{
					"AnonPages:": true, "Cached:": true, "Committed_AS:": true, "CommitLimit:": true,
					"Slab:": true, "SReclaimable:": true, "SUnreclaim:": true,
					"HugePages_Total:": true, "HugePages_Free:": true, "Hugepagesize:": true,
				},
				HasSwap: true, SwapTotalBytes: 128 << 20, SwapFreeBytes: 128 << 20,
				Pressure: memoryPressure,
				Activity: system.MemoryActivity{OOMKills: 0, SwapInPages: 12, HasCounters: true, HasSwapIn: true, HasOOMKills: true},
			},
			Devices: []system.BlockDevice{{
				Name: "nvme0n1", Model: "Example NVMe", SizeBytes: 1 << 30, HasSize: true,
				HasRotational: true, Rotational: false, HasRO: true,
				LogicalBlockBytes: 512, PhysicalBlockBytes: 4096,
				Counters:   system.DiskCounters{SectorsRead: 200, SectorsWritten: 400, HasCounters: true},
				IO:         system.DiskRates{ReadBytesPerSecond: 1024, WriteBytesPerSecond: 2048, BusyPercent: 5, AverageLatencyMS: 1.5, HasRate: true},
				Partitions: []system.BlockPartition{{Name: "nvme0n1p1", Number: 1, SizeBytes: 1 << 29, HasSize: true}},
			}},
			Thermals:     []system.ThermalSensor{{Name: "CPU package", TempC: 50, CritC: &critical}},
			ThermalZones: []system.ThermalZone{{Name: "cpu-zone", Trips: []system.ThermalTrip{{Type: "critical", Temp: 100}}}},
			Cooling:      []system.CoolingDevice{{Type: "Fan", Current: 0, Maximum: 1, HasState: true}},
			Throttle:     &system.CPUThrottle{PackageCount: 3, PackageTimeMS: 0, HasPackageCount: true, HasPackageTime: true},
			PowerRails:   []system.PowerSensor{{Name: "Board input", Watts: 12.5}},
		},
	}

	hasRecord := func(page demo.Page, id string) bool {
		for _, section := range page.Sections {
			for _, record := range section.Records {
				if record.ID == id {
					return true
				}
			}
		}
		return false
	}
	cpu := provider.systemCPUPage("live", snap)
	for _, id := range []string{"frequency", "topology", "load", "run-queue", "blocked-tasks", "tasks", "cpu-pressure", "mode-user", "base-frequency", "max-frequency", "cache-0"} {
		if !hasRecord(cpu, id) {
			t.Errorf("CPU page missing record %q", id)
		}
	}
	memory := systemMemoryPage(snap)
	for _, id := range []string{"memory", "cache-memory", "application-memory", "committed-memory", "hugepages", "hugepages-free", "zram-memory", "memory-pressure-some", "oom-kills", "swap-in-pages"} {
		if !hasRecord(memory, id) {
			t.Errorf("Memory page missing record %q", id)
		}
	}
	if memory.Series["overview"] == nil {
		t.Fatal("Memory page missing live utilization history")
	}
	if len(memory.ResourceCharts) != 1 || memory.ResourceCharts[0].Metric != "sys:mem:pressure_some" {
		t.Fatal("Memory page missing source-backed PSI pressure history")
	}
	storage := provider.systemStoragePage(snap)
	for _, id := range []string{"device-nvme0n1", "device-io-nvme0n1", "partition-nvme0n1p1"} {
		if !hasRecord(storage, id) {
			t.Errorf("Storage page missing record %q", id)
		}
	}
	thermals := systemThermalsPage(snap)
	for _, id := range []string{"thermal-0", "trip-0-0", "cooling-0", "throttle-counts", "throttle-time", "power-mode", "power-0"} {
		if !hasRecord(thermals, id) {
			t.Errorf("Thermals page missing record %q", id)
		}
	}
	if !systemThermalsAvailable(snap) {
		t.Fatal("Thermals page should be available when telemetry is present")
	}
}

func TestSystemDurationsKeepCountsThatExceedTimeDuration(t *testing.T) {
	if got := optionalDuration(9_223_372_036_855, true); got != "9,223,372,036,855 ms" {
		t.Errorf("throttle duration = %q, want original millisecond count", got)
	}
	if got := formatDurationUS(9_223_372_036_854_776); got != "9,223,372,036,854,776 µs" {
		t.Errorf("idle duration = %q, want original microsecond count", got)
	}
}

func TestLiveSSEPatchStream(t *testing.T) {
	store := ring.NewStore(10)
	hub := sse.NewHub()
	start := time.Now()
	net := collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Index: 1, Name: "eth0", Kind: "Ethernet", Group: "Physical & L2", State: "Up", SL: "u/u", LinkUp: true, AdminUp: true, MTU: 1500, VRF: "default", HasStats: true},
		},
	}
	store.Record(start, system.Snapshot{Hostname: "vyos-sse"}, net)
	store.Record(start.Add(time.Second), system.Snapshot{Hostname: "vyos-sse"}, net)
	handler, err := demo.HandlerWithProvider(NewProviderWithHub(store, hub))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/events?path=/interfaces", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(rec, req)
		close(done)
	}()

	time.Sleep(30 * time.Millisecond)
	hub.Notify()
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done

	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}
	body := rec.Body.String()
	if strings.Count(body, "event: tick") < 2 || !strings.Contains(body, "event: patch") || !strings.Contains(body, "eth0") {
		t.Fatalf("expected SSE patch + tick events containing eth0, got: %q", body[:min(len(body), 400)])
	}
	if !strings.Contains(body, `"hostname":"vyos-sse"`) || strings.Contains(body, `"breadcrumb":`) {
		t.Fatal("expected SSE patch to send just the router name for the header")
	}

	// Verify /api/series and /api/export (CSV & JSON) including 30d/90d ranges.
	for _, metric := range []string{"iface:eth0", "iface:all"} {
		serRec := httptest.NewRecorder()
		handler.ServeHTTP(serRec, httptest.NewRequest("GET", "/api/series?metric="+metric+"&range=live", nil))
		if serRec.Code != http.StatusOK || !strings.Contains(serRec.Body.String(), `"metric":"`+metric+`"`) || !strings.Contains(serRec.Body.String(), `"unit":"bps"`) || !strings.Contains(serRec.Body.String(), `"mode":"btop"`) {
			t.Fatalf("unexpected /api/series(%s) response: %d %s", metric, serRec.Code, serRec.Body.String())
		}
	}
	csvRec := httptest.NewRecorder()
	handler.ServeHTTP(csvRec, httptest.NewRequest("GET", "/api/export?metric=iface:all&range=30d&format=csv", nil))
	if csvRec.Code != http.StatusOK || !strings.Contains(csvRec.Header().Get("Content-Type"), "text/csv") || !strings.Contains(csvRec.Body.String(), "timestamp_utc,TX_bps,RX_bps") {
		t.Fatalf("unexpected CSV export: %d %q %s", csvRec.Code, csvRec.Header().Get("Content-Type"), csvRec.Body.String())
	}
	jsonRec := httptest.NewRecorder()
	handler.ServeHTTP(jsonRec, httptest.NewRequest("GET", "/api/export?metric=iface:all&range=90d&format=json", nil))
	if jsonRec.Code != http.StatusOK || !strings.Contains(jsonRec.Header().Get("Content-Type"), "application/json") || !strings.Contains(jsonRec.Body.String(), `"range":"90d"`) {
		t.Fatalf("unexpected JSON export: %d %s", jsonRec.Code, jsonRec.Body.String())
	}
}

func TestLiveConfigAndLogsPages(t *testing.T) {
	now := time.Now()
	store := ring.NewStore(10)
	store.Record(now, system.Snapshot{Hostname: "vyos-cfg"}, collect.InterfaceSnapshot{})

	priorCfg := "interfaces {\n  ethernet eth0 {\n    description \"Old\"\n  }\n}\nsystem {\n  login {\n    user vyos {\n      authentication {\n        encrypted-password \"OLD-SECRET\"\n      }\n    }\n  }\n}\n"
	activeCfg := "interfaces {\n  ethernet eth0 {\n    description \"New\"\n  }\n}\nsystem {\n  login {\n    user vyos {\n      authentication {\n        encrypted-password \"NEW-SECRET\"\n      }\n    }\n  }\n}\n"
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte(priorCfg))
	_ = gw.Close()

	prov := NewProvider(store)
	prov.ConfigRoot = fstest.MapFS{
		"config/config.boot": {Data: []byte(activeCfg)},
		"config/archive/commits": {Data: fmt.Appendf(nil, "|%d|vyos|cli|Update description|\n|%d|root|vyos-boot-config-loader|commit|\n",
			now.Add(-time.Hour).Unix(), now.Add(-2*time.Hour).Unix())},
		"config/archive/config.boot.1.gz": {Data: gzBuf.Bytes()},
	}
	prov.JournalFn = func(_ context.Context, _ int, _ string, _ ...string) (logs.Snapshot, error) {
		return logs.ParseJSONLines(fmt.Appendf(nil, `{"PRIORITY":"4","__REALTIME_TIMESTAMP":"%d","_SYSTEMD_UNIT":"kea-dhcp4.service","MESSAGE":"Pool warning"}`+"\n",
			now.Add(-time.Minute).UnixMicro()), now.UTC()), nil
	}
	prov.JournalPageFn = func(ctx context.Context, q logs.PageQuery) (logs.Page, error) {
		snap, err := prov.JournalFn(ctx, logs.PageSize, q.Window, q.Sources...)
		return logs.Page{Entries: snap.Entries}, err
	}
	prov.JournalCountFn = func(context.Context, string, string) (logs.Counts, error) {
		return logs.Counts{Sources: []logs.SourceCounts{{Name: "kea-dhcp4", Levels: [8]int{4: 1}}}}, nil
	}

	handler, err := demo.HandlerWithProvider(prov)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path   string
		want   []string
		forbid []string
	}{
		{"/config", []string{"Saved configuration tree", "[REDACTED]", "/interfaces/eth0"}, []string{"NEW-SECRET", "OLD-SECRET"}},
		{"/config?node=system+login", []string{`data-config-path="system login user vyos"`, "[REDACTED]"}, []string{"NEW-SECRET", `data-config-path="interfaces"`}},
		{"/config?tab=set", []string{"set interfaces ethernet eth0 description", "\n\nset system login user vyos authentication encrypted-password", "[REDACTED]"}, []string{"NEW-SECRET", `id="records-title"`}},
		{"/config?tab=diff", []string{"Old", "New", "•••••• (changed)"}, []string{"NEW-SECRET", "OLD-SECRET"}},
		{"/config?tab=history", []string{"Revision r0", "vyos", "CLI", "Update description"}, nil},
		{"/logs", []string{"kea-dhcp4", "Pool warning", `id="log-sources"`}, []string{"Journal entries per bucket"}},
		{"/logs?tab=events", []string{"Commit r0", "Pool warning"}, nil},
		{"/", []string{`data-key="ov-wan-link"`}, []string{`id="events"`, "Commit r0"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", tc.path, rec.Code)
			}
			body := rec.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("GET %s: missing %q", tc.path, w)
				}
			}
			for _, f := range tc.forbid {
				if strings.Contains(body, f) {
					t.Errorf("GET %s: leaked forbidden %q", tc.path, f)
				}
			}
		})
	}
}

func TestLiveRoutingClientsServicesFirewallDataplane(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{
		Hostname:  "vyos-rt",
		Conntrack: &system.ConntrackCount{Count: 1500, Max: 262144},
	}, collect.InterfaceSnapshot{
		DefaultRoute: &collect.DefaultRoute{Family: 4, Gateway: "192.168.1.1", IfIndex: 3, IfName: "eth0"},
		Interfaces: []collect.Interface{
			{Index: 3, Name: "eth0", Kind: "Ethernet", State: "Up", SL: "u/u", LinkUp: true, AdminUp: true, SpeedMbps: 1000, MTU: 1500, VRF: "default"},
		},
		Neighbors: []collect.Neighbor{
			{IP: "192.168.1.165", Family: 4, MAC: "be:85:68:c5:ca:8b", RandomizedMAC: true, IfName: "eth0", State: "Delay"},
		},
	})

	prov := NewProvider(store)
	prov.ConfigRoot = fstest.MapFS{
		"config/config.boot": {Data: []byte("firewall {\n  flowtable FT {\n    interface \"eth3\"\n    offload \"hardware\"\n  }\n  ipv4 {\n    forward {\n      filter {\n        rule 10 {\n          action \"offload\"\n          offload-target \"FT\"\n        }\n      }\n    }\n  }\n}\n")},
	}
	prov.RoutingFn = func(_ context.Context) (routing.Snapshot, error) {
		return routing.Snapshot{
			Routes: []routing.Route{{Prefix: "10.99.20.0/24", Family: 4, Protocol: "CONNECTED", VRF: "default", NextHop: "On-link", Interface: "eth4.20", Installed: true}},
		}, nil
	}
	prov.ServicesFn = func(_ context.Context) services.Snapshot {
		return services.Snapshot{
			Chrony: &services.ChronyStatus{Reference: "216.239.35.8", Stratum: 2, OffsetMs: -0.03, Leap: "Normal"},
			Units:  []services.UnitStatus{{Unit: "frr.service", DisplayName: "FRR routing suite", Active: "active", SubState: "running"}},
		}
	}

	handler, err := demo.HandlerWithProvider(prov)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path string
		want []string
	}{
		{"/routing?tab=routes&ip=10.99.20.113", []string{"10.99.20.0/24", "CONNECTED", "eth4.20"}},
		{"/clients?tab=neighbors", []string{"192.168.1.165", "Private MAC (LAA)", "eth0"}},
		{"/topology", []string{"vyos-rt", "Default gateway (192.168.1.1)", "1 neighbors"}},
		{"/services", []string{"NTP (chrony)", "216.239.35.8", "FRR routing suite"}},
		{"/firewall", []string{"Rule 10", "target FT", "offload"}},
		{"/firewall?tab=flowtables", []string{">FT<", "hardware", "eth3"}},
		{"/dataplane", []string{"Flowtable FT", "hardware offload", "1,500"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", tc.path, rec.Code)
			}
			body := rec.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("GET %s: missing %q", tc.path, w)
				}
			}
		})
	}
}

func TestLiveTopTalkersAndDiagnostics(t *testing.T) {
	dir, err := os.MkdirTemp("", "vyp-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctFile := filepath.Join(dir, "ct")
	ctData := "ipv4 2 tcp 6 300 ESTABLISHED src=192.168.1.101 dst=1.1.1.1 sport=50000 dport=443 packets=120 bytes=64000 src=1.1.1.1 dst=203.0.113.5 sport=443 dport=50000 packets=400 bytes=512000 [ASSURED] [HW_OFFLOAD] mark=0 use=2\n"
	// The router's own address talks too (here to a resolver); it is not a client.
	ctData += "ipv4 2 udp 17 30 src=192.168.1.185 dst=9.9.9.9 sport=40000 dport=53 packets=1 bytes=60 src=9.9.9.9 dst=192.168.1.185 sport=53 dport=40000 packets=1 bytes=120 mark=0 use=1\n"
	if err := os.WriteFile(ctFile, []byte(ctData), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "p.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := &probe.Server{ConntrackPath: ctFile}
	go func() { _ = srv.ListenAndServe(ctx, sock) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	store := ring.NewStore(16)
	store.Record(time.Now(), system.Snapshot{Hostname: "vyos-mono"}, collect.InterfaceSnapshot{
		DefaultRoute: &collect.DefaultRoute{Family: 4, Gateway: "192.168.1.1", IfIndex: 2, IfName: "eth0"},
		Interfaces: []collect.Interface{
			{Index: 2, Name: "eth0", Kind: "Ethernet", State: "Up", SL: "u/u", LinkUp: true, AdminUp: true, SpeedMbps: 1000, MTU: 1500, VRF: "default", Addresses: []collect.Address{{CIDR: "192.168.1.185/24", Scope: "IPv4"}}},
		},
		Neighbors: []collect.Neighbor{
			{IP: "192.168.1.101", Family: 4, MAC: "aa:bb:cc:dd:ee:01", IfName: "eth0", State: "Reachable"},
		},
	})

	diagCol := diag.NewCollector(store)
	diagCol.ProbeFn = func(_ context.Context, ip string, _ int) diag.ProbeResult {
		if ip == "192.168.1.1" {
			return diag.ProbeResult{Target: ip, Method: "ICMP", Reachable: true, HasData: true, AvgMS: 0.7, MinMS: 0.5, MaxMS: 0.9, LossPct: 0, LossMeasured: true, Detail: "ICMP OK"}
		}
		return diag.ProbeResult{Target: ip, Method: "ICMP", Reachable: true, HasData: true, AvgMS: 9.2, MinMS: 8.8, MaxMS: 9.6, LossPct: 0, LossMeasured: true, Detail: "ICMP OK"}
	}
	diagCol.DNSFn = func(_ context.Context, ip string) diag.ProbeResult {
		return diag.ProbeResult{Target: ip, Method: "DNS UDP", Reachable: true, HasData: true, AvgMS: 4.5, MinMS: 4.5, MaxMS: 4.5, LossPct: 0, Detail: "DNS OK"}
	}
	diagCol.ProbeOnce(ctx)

	prov := NewProvider(store)
	prov.Probe = probe.NewClient(sock)
	prov.Diag = diagCol
	prov.ConfigRoot = fstest.MapFS{
		"run/kea/dhcp4-leases.csv": {Data: []byte("address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state\n192.168.1.101,aa:bb:cc:dd:ee:01,,3600,4102444800,1,0,0,workstation,0\n")},
	}

	handler, err := demo.HandlerWithProvider(prov)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path   string
		want   []string
		absent []string
	}{
		{"/", []string{"workstation", "192.168.1.101", "500.0 KiB", "62.5 KiB"}, nil},
		{"/clients", []string{"workstation", "192.168.1.101", "500.0 KiB", "1/1 offloaded",
			// Live Sankey and biggest flows above the records; remote ends as IP and port only.
			`class="sankey"`, ">1.1.1.1:443<", "Biggest active flows", ">50000<", "Built from 2 of 2 active flows"},
			// The router's own address is not a client, in the records, the count, the Sankey or the flows;
			// the map has its own tab.
			[]string{"host-192.168.1.185", ">192.168.1.185<", ">9.9.9.9", "data-netmap"}},
		{"/clients?tab=map", []string{
			// Host map: the client in its interface box, the default gateway, one arrow to the Internet.
			`data-netmap`, `aria-label="workstation 192.168.1.101"`, `data-node="gw:192.168.1.1"`, ">eth0<",
			`data-from="host:0:192.168.1.101" data-to="gw:192.168.1.1"`, "1 host · 1 router · 1 arrow<"},
			[]string{"host-192.168.1.185", `data-from="self"`, `id="firewall-rules"`}},
		{"/clients?tab=neighbors", []string{"workstation", "aa:bb:cc:dd:ee:01"}, nil},
		{"/diagnostics", []string{"1. Physical WAN link", "3. Default gateway", "0.7 ms", "4.5 ms", "9.2 ms", `data-metric="diag:rtt"`}, nil},
		{"/diagnostics?tab=targets", []string{"Default gateway", "DNS resolver", "Upstream internet", "ICMP"}, nil},
		{"/diagnostics?tab=history", []string{"WAN connectivity check", "GW 0.7 ms"}, nil},
		{"/api/series?metric=diag:rtt&range=live", []string{`"metric":"diag:rtt"`, `"unit":"ms"`, `"windowSec":300`, `"Gateway"`, `"Upstream"`, `"DNS"`}, nil},
		// The chart spans the selected range even though the probe history is short.
		{"/api/series?metric=diag:rtt&range=24h", []string{`"windowSec":86400`, `"values":[[0.7]`}, nil},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", tc.path, rec.Code)
			}
			body := rec.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("GET %s: missing %q", tc.path, w)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(body, a) {
					t.Errorf("GET %s: should not contain %q", tc.path, a)
				}
			}
		})
	}
}

func TestRoutingViewSaysWhenBGPRoutesAreNotListed(t *testing.T) {
	page := routingView(routing.Snapshot{TooLarge: []int{4}}, true)
	if note := page.TabNotes["routes"]; !strings.Contains(note, "IPv4") || !strings.Contains(note, "BGP routes are not listed") {
		t.Fatalf("routes tab note = %q", note)
	}
	if note := routingView(routing.Snapshot{}, true).TabNotes["routes"]; note != "" {
		t.Fatalf("a complete table needs no note, got %q", note)
	}
}

func TestLiveFirewallMatrixSecurityAndServicesDepth(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{Hostname: "vyos-sec"}, collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Index: 2, Name: "eth4", Kind: "Ethernet", State: "Up", SL: "u/u", LinkUp: true, AdminUp: true, Addresses: []collect.Address{{CIDR: "192.168.10.1/24", Scope: "IPv4"}}},
			{Index: 3, Name: "vti0", Kind: "IPsec", State: "Up", SL: "u/u", LinkUp: true, AdminUp: true},
		},
	})

	prov := NewProvider(store)
	prov.ConfigRoot = fstest.MapFS{
		"config/config.boot": {Data: []byte(`firewall {
  ipv4 {
    name LAN-TO-WAN {
      default-action "accept"
      rule 10 {
        action "drop"
      }
    }
  }
  zone WAN {
    default-action "drop"
    from LAN {
      firewall {
        name "LAN-TO-WAN"
      }
    }
  }
  zone LAN {
    default-action "drop"
  }
  zone LOCAL {
    local-zone
    default-action "drop"
  }
}
service {
  ssh {
    disable-password-authentication
    listen-address "192.168.10.1"
  }
  dhcp-server {
    shared-network-name LAN {
      subnet 192.168.10.0/24 {
        range 0 {
          start "192.168.10.100"
          stop "192.168.10.199"
        }
      }
    }
  }
}
container {
  name pihole {
    image "pihole/pihole:latest"
    network "lan-net"
  }
}
high-availability {
  vrrp {
    group LAN-GW {
      interface "eth4"
      vrid "10"
      priority "200"
      address "192.168.10.1/24"
    }
  }
}
vpn {
  ipsec {
    site-to-site {
      peer 198.51.100.10 {
        authentication {
          mode "pre-shared-secret"
          pre-shared-secret "DO-NOT-LEAK"
        }
        vti {
          bind "vti0"
        }
      }
    }
  }
}
`)},
		"run/kea/dhcp4-leases.csv": {Data: []byte("address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state\n192.168.10.101,aa:bb:cc:dd:ee:01,,3600,4102444800,1,0,0,laptop,0\n")},
	}
	prov.ServicesFn = func(_ context.Context) services.Snapshot {
		return services.Snapshot{
			Chrony: &services.ChronyStatus{Reference: "216.239.35.8", Stratum: 2, OffsetMs: 0.12, Leap: "Normal"},
			Units:  []services.UnitStatus{{Unit: "kea-dhcp4-server.service", DisplayName: "Kea DHCPv4", Active: "active", SubState: "running"}},
		}
	}

	handler, err := demo.HandlerWithProvider(prov)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path   string
		want   []string
		forbid []string
	}{
		{"/firewall", []string{"WAN", "LAN", "LOCAL", "mixed"}, nil},
		{"/health?tab=security", []string{"Router input protection", "Forwarding &amp; zone segmentation", "SSH management access", "Pass"}, nil},
		{"/services", []string{"Kea DHCPv4", "DHCP pools", "Containers / HA"}, nil},
		{"/services?tab=dhcp", []string{"192.168.10.0/24", "1 / 100", "1.0%"}, nil},
		{"/services?tab=containers", []string{"pihole", "pihole/pihole:latest", "lan-net"}, nil},
		{"/services?tab=ha", []string{"VRRP · LAN-GW", "ACTIVE", "IPsec · 198.51.100.10", "vti0"}, []string{"DO-NOT-LEAK"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d", tc.path, rec.Code)
			}
			body := rec.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("GET %s: missing %q", tc.path, w)
				}
			}
			for _, f := range tc.forbid {
				if strings.Contains(body, f) {
					t.Errorf("GET %s: leaked forbidden %q", tc.path, f)
				}
			}
		})
	}
}

func TestLiveLogsPageCountsOncePerWindowAndFiltersSources(t *testing.T) {
	prov := NewProvider(ring.NewStore(10))
	prov.ConfigRoot = fstest.MapFS{}
	var tails []logs.PageQuery
	prov.JournalPageFn = func(_ context.Context, q logs.PageQuery) (logs.Page, error) {
		tails = append(tails, q)
		return logs.Page{}, nil
	}
	scans := map[string]int{}
	prov.JournalCountFn = func(_ context.Context, _, window string) (logs.Counts, error) {
		scans[window]++
		return logs.Counts{Window: window, Partial: window == "7d", Sources: []logs.SourceCounts{
			{Name: "kernel", Levels: [8]int{4: 3}}, {Name: logs.OtherSources, Levels: [8]int{6: 2}},
		}}, nil
	}
	waitForCounts(t, prov, "10m")
	for range 2 {
		page, err := prov.LogsPage(context.Background(), logs.PageQuery{Window: "10m", Priority: 4, Sources: []string{"kernel", "sshd"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		got := page.LogSummary
		if got == nil || got.Query.Window != "10m" || len(got.Sources) != 2 || !got.Sources[0].Selectable || got.Sources[1].Selectable || got.Note != "" {
			t.Fatalf("summary = %+v", got)
		}
		if got.Scope != "Newest 0 entries from kernel, sshd in the last 10 min." {
			t.Fatalf("scope = %q", got.Scope)
		}
		if page.Series["journal"] != nil {
			t.Fatal("journal volume chart is still built")
		}
	}
	if scans["10m"] != 1 {
		t.Fatalf("10m scans = %d, want 1 cached scan", scans["10m"])
	}
	if len(tails) != 1 || tails[0].Window != "10m" || tails[0].Priority != 4 || !slices.Equal(tails[0].Sources, []string{"kernel", "sshd"}) {
		t.Fatalf("journal tails = %v, want the 10m window filtered to kernel and sshd", tails)
	}
	waitForCounts(t, prov, "7d")
	if page, _ := prov.LogsPage(context.Background(), logs.PageQuery{Window: "7d", Priority: 7}, ""); !strings.Contains(page.LogSummary.Note, "lower bounds") {
		t.Fatalf("partial 7d note = %q", page.LogSummary.Note)
	}
	if _, err := prov.LogsPage(context.Background(), logs.PageQuery{Window: "30d", Priority: 7}, ""); err == nil {
		t.Fatal("30d window accepted")
	}
}

// waitForCounts starts the window's background scan and waits until its counts are cached.
func waitForCounts(t *testing.T, prov *Provider, window string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, _, pending := prov.countsFor("", window); !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s counts are still pending", window)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLiveLogsCountsLoadInBackground(t *testing.T) {
	prov := NewProvider(ring.NewStore(10))
	prov.ConfigRoot = fstest.MapFS{}
	prov.JournalPageFn = func(context.Context, logs.PageQuery) (logs.Page, error) { return logs.Page{}, nil }
	release := make(chan struct{})
	var scans atomic.Int32
	prov.JournalCountFn = func(_ context.Context, _, window string) (logs.Counts, error) {
		scans.Add(1)
		<-release
		return logs.Counts{Window: window, Sources: []logs.SourceCounts{{Name: "kernel", Levels: [8]int{6: int(scans.Load())}}}}, nil
	}
	q := logs.PageQuery{Window: "7d", Priority: 7}
	for range 3 {
		done := make(chan demo.Page, 1)
		go func() {
			page, _ := prov.LogsPage(context.Background(), q, "")
			done <- page
		}()
		select {
		case page := <-done:
			if !page.LogSummary.Pending || len(page.LogSummary.Sources) != 0 {
				t.Fatalf("summary while scanning = %+v, want pending without counts", page.LogSummary)
			}
		case <-time.After(time.Second):
			t.Fatal("LogsPage waited for the journal count scan")
		}
	}
	close(release)
	waitForCounts(t, prov, "7d")
	if scans.Load() != 1 {
		t.Fatalf("scans = %d, want concurrent requests to share one", scans.Load())
	}
	page, _ := prov.LogsPage(context.Background(), q, "")
	if page.LogSummary.Pending || len(page.LogSummary.Sources) != 1 {
		t.Fatalf("summary after scan = %+v", page.LogSummary)
	}

	prov.cacheMu.Lock()
	c := prov.countCache["|7d"]
	c.at = c.at.Add(-time.Hour)
	prov.countCache["|7d"] = c
	prov.cacheMu.Unlock()
	page, _ = prov.LogsPage(context.Background(), q, "")
	if page.LogSummary.Pending || page.LogSummary.Sources[0].Levels[6] != 1 {
		t.Fatalf("stale summary = %+v, want the previous counts while refreshing", page.LogSummary)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		prov.cacheMu.Lock()
		refreshed := prov.countCache["|7d"].counts.Sources[0].Levels[6] == 2
		prov.cacheMu.Unlock()
		if refreshed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stale counts were not refreshed in the background")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLiveLogsReadAnArchivedImageJournal(t *testing.T) {
	prov := NewProvider(ring.NewStore(10))
	prov.ConfigRoot = fstest.MapFS{}
	end := time.Date(2026, 10, 27, 20, 48, 37, 0, time.UTC)
	prov.JournalImagesFn = func() []logs.Image { return []logs.Image{{Name: "y"}} }
	var pages []logs.PageQuery
	prov.JournalPageFn = func(_ context.Context, q logs.PageQuery) (logs.Page, error) {
		pages = append(pages, q)
		if q.Image != "" {
			return logs.Page{End: end}, nil
		}
		return logs.Page{}, nil
	}
	var counted []string
	var mu sync.Mutex
	prov.JournalCountFn = func(_ context.Context, image, window string) (logs.Counts, error) {
		mu.Lock()
		counted = append(counted, image+"|"+window)
		mu.Unlock()
		return logs.Counts{Window: window, Sources: []logs.SourceCounts{{Name: "sshd", Levels: [8]int{6: len(image)}}}}, nil
	}
	running := logs.PageQuery{Window: "1h", Priority: 7}
	archived := logs.PageQuery{Window: "1h", Priority: 7, Image: "y"}
	if _, err := prov.LogsPage(context.Background(), running, ""); err != nil {
		t.Fatal(err)
	}
	page, err := prov.LogsPage(context.Background(), archived, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[1].Image != "y" {
		t.Fatalf("journal queries = %+v, want the archived page read rather than served from the running cache", pages)
	}
	if !reflect.DeepEqual(page.LogSummary.Images, []logs.Image{{Name: "y"}}) {
		t.Fatalf("images = %+v", page.LogSummary.Images)
	}
	if want := "Newest 0 entries from all sources in the last 1 h of image y, which ended 2026-10-27 20:48:37 UTC."; page.LogSummary.Scope != want {
		t.Fatalf("scope = %q\nwant    %q", page.LogSummary.Scope, want)
	}
	// Both scans run in the background: wait for them rather than assume they finished.
	deadline := time.Now().Add(2 * time.Second)
	for {
		counts, _, pending := prov.countsFor("y", "1h")
		mu.Lock()
		scanned := slices.Contains(counted, "y|1h") && slices.Contains(counted, "|1h")
		seen := slices.Clone(counted)
		mu.Unlock()
		if !pending && scanned {
			if len(counts.Sources) != 1 || counts.Sources[0].Levels[6] != 1 {
				t.Fatalf("archived counts = %+v, want the image's own scan", counts)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 2 s: archived counts pending = %v, count scans = %v, want one per image", pending, seen)
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := prov.LogsPage(context.Background(), logs.PageQuery{Window: "1h", Priority: 7, Image: "gone"}, ""); !errors.Is(err, demo.ErrNotFound) {
		t.Fatalf("unknown image err = %v, want not found", err)
	}
}
