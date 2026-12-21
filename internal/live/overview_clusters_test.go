package live

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/wan"
)

func findVital(t *testing.T, cards map[string][]demo.Vital, cluster, title string) demo.Vital {
	t.Helper()
	for _, v := range cards[cluster] {
		if v.Title == title {
			return v
		}
	}
	t.Fatalf("cluster %s has no %q card: %+v", cluster, title, cards[cluster])
	return demo.Vital{}
}

func TestOverviewClusterCardsFlagOnlyBreaches(t *testing.T) {
	wan := collect.Interface{Name: "eth0", Kind: "Ethernet", LinkUp: true, AdminUp: true, SpeedMbps: 1000,
		Addresses: []collect.Address{{CIDR: "100.64.1.2/10", Scope: "IPv4", Meta: "DHCP · 22h"}}}
	lan := collect.Interface{Name: "eth1", Kind: "Ethernet", AdminUp: true}
	snap := ring.Snapshot{
		HasCPU: true, CPUTotal: 20, CPUCores: []float64{20, 30}, CoreSoftIRQ: []float64{5, 85},
		System: system.Snapshot{Memory: &system.Memory{TotalBytes: 100, AvailableBytes: 50, HasSwap: true, SwapTotalBytes: 100, SwapFreeBytes: 40}},
		Interfaces: collect.InterfaceSnapshot{
			Interfaces:    []collect.Interface{wan, lan},
			DefaultRoute6: &collect.DefaultRoute{Family: 6, Gateway: "fe80::1", IfName: "eth0"},
		},
		Rates: map[string]ring.InterfaceRates{"eth0": {HasRate: true, RxErrWin: 3, Window: time.Hour, RxBps10: 900e6}},
	}
	cards := buildClusterCards(clusterInputs{
		now: time.Now(), snap: snap, live: true, wan: &wan,
		dhcpConfigured: true, leasesReadable: true, pools: []services.DHCPPool{{Network: "LAN", Subnet: "192.0.2.0/24", UtilizationPct: 88, ActiveLeases: 44, Capacity: 50}},
		svc: &services.Snapshot{Units: []services.UnitStatus{{Unit: "kea-dhcp4-server.service", Active: "failed"}, {Unit: "frr.service", Active: "active"}}},
		wg:  &probe.WGSnapshot{Peers: []probe.WGPeer{{Interface: "wg0", LatestHandshake: 1, HandshakeAgeSec: 30}, {Interface: "wg0", LatestHandshake: 1, HandshakeAgeSec: 600}}},
	})
	for _, c := range []struct{ cluster, title, status string }{
		{demo.ClusterWAN, "WAN link", "ok"},
		{demo.ClusterWAN, "WAN identity", "info"},
		{demo.ClusterWAN, "Default route", "warning"},
		{demo.ClusterWAN, "WAN load", "warning"},
		{demo.ClusterLAN, "Errors & drops", "warning"},
		{demo.ClusterServices, "DHCP pools", "warning"},
		{demo.ClusterServices, "Daemons", "critical"},
		{demo.ClusterTunnels, "WireGuard", "warning"},
		{demo.ClusterSystem, "CPU", "warning"},
		{demo.ClusterSystem, "Memory", "warning"},
	} {
		if got := findVital(t, cards, c.cluster, c.title); got.Status != c.status {
			t.Errorf("%s status = %q, want %q (%+v)", c.title, got.Status, c.status, got)
		}
	}
	if v := findVital(t, cards, demo.ClusterSystem, "CPU"); v.Detail != "hottest core 30\u00a0% · softirq 85\u00a0% on cpu1" {
		t.Errorf("CPU detail = %q", v.Detail)
	}

	quiet := buildClusterCards(clusterInputs{now: time.Now(), snap: ring.Snapshot{HasCPU: true, CPUTotal: 10}, live: true})
	if len(quiet[demo.ClusterTunnels]) != 0 || len(quiet[demo.ClusterSecurity]) != 0 {
		t.Errorf("unconfigured clusters rendered: %+v", quiet)
	}
	if v := findVital(t, quiet, demo.ClusterSystem, "CPU"); v.Status != "ok" {
		t.Errorf("idle CPU flagged: %+v", v)
	}
	if v := findVital(t, quiet, demo.ClusterWAN, "Reachability"); v.Value != "Not run" || v.Status != "unknown" {
		t.Errorf("unrun probes = %+v", v)
	}
}

func TestReadDisksDedupesSharedFilesystems(t *testing.T) {
	old := statfs
	t.Cleanup(func() { statfs = old })
	statfs = func(path string, st *syscall.Statfs_t) error {
		st.Bsize, st.Blocks, st.Bfree = 1, 100, 10
		if path == "/config" {
			st.Fsid.X__val[0] = 1
		}
		return nil
	}
	disks := readDisks([]string{"/", "/config", "/var/log"})
	if len(disks) != 2 || disks[0].Path != "/" || disks[1].Path != "/config" {
		t.Fatalf("disks = %+v", disks)
	}
	v, ok := diskVital(disks, nil)
	if !ok || v.Status != "warning" || v.Value != "90\u00a0%" {
		t.Fatalf("disk vital = %+v", v)
	}
}

func TestCounterRateSkipsResetCounters(t *testing.T) {
	p := NewProvider(ring.NewStore(1))
	t0 := time.Now()
	if _, ok := p.counterRate("x", 100, t0); ok {
		t.Fatal("first read produced a rate")
	}
	if r, ok := p.counterRate("x", 2100, t0.Add(2*time.Second)); !ok || r != 1000 {
		t.Fatalf("rate = %v %v", r, ok)
	}
	if r, ok := p.counterRate("x", 2100, t0.Add(3*time.Second)); !ok || r != 1000 {
		t.Fatalf("unchanged cached counter rate = %v %v, want the last rate", r, ok)
	}
	if _, ok := p.counterRate("x", 5, t0.Add(4*time.Second)); ok {
		t.Fatal("reset counter produced a rate")
	}
}

func TestOverviewWANIdentityFlagsNATFromCachedPublicIP(t *testing.T) {
	now := time.Now()
	iface := func(cidr string) *collect.Interface {
		return &collect.Interface{Name: "eth0", LinkUp: true, AdminUp: true,
			Addresses: []collect.Address{{CIDR: cidr, Scope: "IPv4", Meta: "DHCP · 22h"}, {CIDR: "2001:db8::5/64", Scope: "IPv6 GUA"}}}
	}
	pub := func(addr string) *wan.PublicIP { return &wan.PublicIP{Addr: addr, Source: "api.ipify.org"} }
	for _, c := range []struct {
		name     string
		in       clusterInputs
		value    string
		status   string
		contains []string
	}{
		{"cgnat", clusterInputs{wan: iface("100.64.1.2/10"), public: pub("198.51.100.7"), publicAt: now.Add(-4 * time.Minute)},
			"198.51.100.7", "info", []string{"CGNAT · eth0 100.64.1.2", "checked 4m ago", "IPv6 2001:db8::5"}},
		{"private", clusterInputs{wan: iface("10.0.0.2/24"), public: pub("198.51.100.7"), publicAt: now},
			"198.51.100.7", "info", []string{"upstream NAT · eth0 10.0.0.2"}},
		{"no nat", clusterInputs{wan: iface("203.0.113.5/24"), public: pub("203.0.113.5"), publicAt: now},
			"203.0.113.5", "ok", []string{"matches eth0 · no NAT"}},
		{"differs", clusterInputs{wan: iface("203.0.113.5/24"), public: pub("198.51.100.7"), publicAt: now},
			"198.51.100.7", "info", []string{"upstream NAT · eth0 203.0.113.5"}},
		{"not checked", clusterInputs{wan: iface("203.0.113.5/24")},
			"203.0.113.5", "ok", []string{"public IP not checked yet"}},
		{"checks off", clusterInputs{wan: iface("100.64.1.2/10"), checksOff: true},
			"100.64.1.2", "info", []string{"CGNAT · eth0", "public IP checks off"}},
		{"failed lookup", clusterInputs{wan: iface("203.0.113.5/24"), public: &wan.PublicIP{Err: "No answer"}, publicAt: now},
			"203.0.113.5", "ok", []string{"public IP lookup failed"}},
		{"recent change", clusterInputs{wan: iface("203.0.113.5/24"), addrAge: addrObservation{Since: now.Add(-12 * time.Minute), Changed: true}},
			"203.0.113.5", "info", []string{"address changed 12m ago"}},
		{"stable", clusterInputs{wan: iface("203.0.113.5/24"), addrAge: addrObservation{Since: now.Add(-3 * time.Hour)}},
			"203.0.113.5", "ok", []string{"unchanged ≥\u00a03h"}},
		{"public change", clusterInputs{wan: iface("10.0.0.2/24"), public: pub("198.51.100.7"), publicAt: now, publicAge: addrObservation{Since: now.Add(-2 * time.Minute), Changed: true}},
			"198.51.100.7", "info", []string{"public IP changed 2m ago"}},
	} {
		c.in.now, c.in.live = now, true
		v, ok := wanIdentityVital(c.in)
		if !ok || v.Value != c.value || v.Status != c.status || v.Path != "/internet" {
			t.Errorf("%s: identity = %+v, %v", c.name, v, ok)
			continue
		}
		for _, s := range c.contains {
			if !strings.Contains(v.Detail, s) {
				t.Errorf("%s: detail %q lacks %q", c.name, v.Detail, s)
			}
		}
	}
	if v, _ := wanIdentityVital(clusterInputs{now: now, wan: iface("203.0.113.5/24"), addrAge: addrObservation{Since: now}}); strings.Contains(v.Detail, "unchanged") {
		t.Errorf("a just-started observation claims stability: %q", v.Detail)
	}
	if _, ok := wanIdentityVital(clusterInputs{now: now, wan: &collect.Interface{Name: "eth0", LinkUp: true}}); ok {
		t.Error("identity card rendered without an IPv4 address")
	}
	if v := findVital(t, buildClusterCards(clusterInputs{now: now, live: true, wan: iface("100.64.1.2/10")}), demo.ClusterWAN, "WAN link"); v.Status != "ok" || strings.Contains(v.Detail, "100.64") {
		t.Errorf("WAN link should carry link state only: %+v", v)
	}
}

func TestOverviewDHCPLeaseCountsDownToRenewal(t *testing.T) {
	now := time.Date(2026, 12, 15, 18, 43, 0, 0, time.UTC)
	iface := &collect.Interface{Name: "eth0", LinkUp: true, Addresses: []collect.Address{{CIDR: "203.0.113.10/18", Scope: "IPv4", Meta: "DHCP · 29m"}}}
	lease := wan.DHCPLease{Address: "203.0.113.10", LeaseTime: 30 * time.Minute,
		Renew: now.Add(12 * time.Minute), Rebind: now.Add(25 * time.Minute), Expire: now.Add(29 * time.Minute)}
	for _, c := range []struct {
		name          string
		now           time.Time
		lease         *wan.DHCPLease
		note          string
		value, status string
		contains      []string
	}{
		{"healthy", now, &lease, "", "Renews in 12m", "ok", []string{"rebind in 25m", "expires in 29m", "30m lease obtained 1m ago"}},
		{"overdue", now.Add(14 * time.Minute), &lease, "", "Renewal overdue", "warning", []string{"T1 passed 2m ago", "rebind in 11m"}},
		{"rebinding", now.Add(26 * time.Minute), &lease, "", "Rebinding", "critical", []string{"expires in 3m"}},
		{"expired", now.Add(31 * time.Minute), &lease, "", "Expired", "critical", []string{"expired 2m ago"}},
		{"no file", now, nil, "no dhclient lease file", "29m left", "ok", []string{"renewal time unavailable: no dhclient lease file"}},
	} {
		v, ok := dhcpLeaseVital(clusterInputs{now: c.now, live: true, wan: iface, lease: c.lease, leaseNote: c.note})
		if !ok || v.Value != c.value || v.Status != c.status {
			t.Errorf("%s: lease = %+v, %v", c.name, v, ok)
			continue
		}
		for _, s := range c.contains {
			if !strings.Contains(v.Detail, s) {
				t.Errorf("%s: detail %q lacks %q", c.name, v.Detail, s)
			}
		}
	}
	static := &collect.Interface{Name: "eth0", LinkUp: true, Addresses: []collect.Address{{CIDR: "203.0.113.10/18", Scope: "IPv4"}}}
	if _, ok := dhcpLeaseVital(clusterInputs{now: now, wan: static}); ok {
		t.Error("lease card rendered for a static address")
	}
}

func TestOverviewWANInputsReadCacheAndLeaseFileOnly(t *testing.T) {
	p := NewProvider(ring.NewStore(1))
	var collections atomic.Int32
	p.WAN = &wan.Service{
		Tracking: func(context.Context) ([]byte, error) { collections.Add(1); return nil, nil },
		PublicIP: &wan.PublicIPLookup{V4: []string{"https://v4.invalid/"}, Client: func(string) *http.Client {
			return &http.Client{Transport: echoTransport("198.51.100.7")}
		}},
		TTL: time.Minute,
	}
	p.ConfigRoot = fstest.MapFS{"run/dhclient/dhclient_eth0.leases": {Data: []byte(
		"lease {\n  fixed-address 203.0.113.10;\n  option dhcp-lease-time 1800;\n  renew 2 2026/12/15 18:55:52;\n  rebind 2 2026/12/15 19:08:35;\n  expire 2 2026/12/15 19:12:20;\n}\n")}}
	iface := &collect.Interface{Name: "eth0", LinkUp: true, Addresses: []collect.Address{{CIDR: "203.0.113.10/18", Scope: "IPv4", Meta: "DHCP · 29m"}}}
	t0 := time.Now()

	in := clusterInputs{now: t0, live: true, wan: iface}
	p.wanIdentityInputs(&in)
	if collections.Load() != 0 || in.public != nil || in.checksOff {
		t.Fatalf("Overview inputs collected WAN vitals: collections=%d public=%+v", collections.Load(), in.public)
	}
	if in.lease == nil || in.lease.Address != "203.0.113.10" || in.lease.Renew.IsZero() {
		t.Fatalf("lease = %+v note=%q", in.lease, in.leaseNote)
	}
	if in.addrAge.Changed || !in.addrAge.Since.Equal(t0) {
		t.Fatalf("first observation = %+v", in.addrAge)
	}

	p.WAN.Vitals(context.Background())
	in = clusterInputs{now: t0.Add(time.Minute), live: true, wan: iface}
	p.wanIdentityInputs(&in)
	if in.public == nil || in.public.Addr != "198.51.100.7" || in.publicAt.IsZero() {
		t.Fatalf("cached public IP not used: %+v", in.public)
	}

	moved := &collect.Interface{Name: "eth0", LinkUp: true, Addresses: []collect.Address{{CIDR: "203.0.113.77/18", Scope: "IPv4", Meta: "DHCP · 29m"}}}
	in = clusterInputs{now: t0.Add(2 * time.Minute), live: true, wan: moved}
	p.wanIdentityInputs(&in)
	if !in.addrAge.Changed || !in.addrAge.Since.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("address change not tracked: %+v", in.addrAge)
	}
	if in.lease != nil || in.leaseNote != "lease file is for another address" {
		t.Fatalf("stale lease file used: %+v note=%q", in.lease, in.leaseNote)
	}

	p.WAN = nil
	in = clusterInputs{now: t0, live: true, wan: iface}
	p.wanIdentityInputs(&in)
	if !in.checksOff {
		t.Fatal("disabled WAN checks not reported")
	}
}

type echoTransport string

func (e echoTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(e))), Request: r, Header: http.Header{}}, nil
}

func TestOffloadVitalDoesNotDoubleCountHardwareFlows(t *testing.T) {
	in := clusterInputs{
		live: true,
		conntrack: &probe.ConntrackSnapshot{
			Total:           100,
			Offloaded:       100, // ParseConntrack counts Hardware flows in both Offloaded and HardwareOffload
			HardwareOffload: 100,
		},
	}
	cards := buildClusterCards(in)
	for _, group := range cards {
		for _, v := range group {
			if v.Title == "Offload" {
				if v.Value != "100\u00a0%" {
					t.Fatalf("Offload value = %q (detail=%q), want 100%% (double-counted)", v.Value, v.Detail)
				}
				return
			}
		}
	}
	t.Fatal("Offload vital missing")
}
