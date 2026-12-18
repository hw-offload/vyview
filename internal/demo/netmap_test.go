package demo

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func exampleNetMapInput() NetMapInput {
	return NetMapInput{
		Self: NetMapSelf{Name: "vyos", RouterID: "10.255.0.1", Addrs: []string{"10.10.0.1", "192.0.2.10", "10.255.0.1"}},
		Clients: []NetMapClient{
			{Name: "laptop-01", IP: "10.10.0.21", Iface: "eth1", OnLink: true},
			{Name: "isp-modem", IP: "192.0.2.1", Iface: "eth0", OnLink: true},
			{Name: "vyos-self", IP: "10.10.0.1", Iface: "eth1", OnLink: true},
			{Name: "nas-01", IP: "10.10.0.5"},          // connected subnet, missing from the neighbor cache
			{Name: "desk-3-01", IP: "10.21.0.31"},      // behind OSPF router 10.255.0.4
			{Name: "pos-01", IP: "10.40.0.20"},         // behind the WireGuard site
			{Name: "203.0.113.80", IP: "203.0.113.80"}, // internet, via the default route
		},
		Routes: []NetMapRoute{
			{Prefix: "0.0.0.0/0", Protocol: "STATIC", NextHop: "192.0.2.1", Iface: "eth0"},
			{Prefix: "10.10.0.0/24", Protocol: "CONNECTED", NextHop: "On-link", Iface: "eth1"},
			{Prefix: "192.0.2.0/24", Protocol: "CONNECTED", NextHop: "On-link", Iface: "eth0"},
			{Prefix: "198.51.100.0/30", Protocol: "CONNECTED", NextHop: "On-link", Iface: "eth5"},
			{Prefix: "10.21.0.0/24", Protocol: "OSPF", NextHop: "10.0.12.2", Iface: "eth2"},
			{Prefix: "10.255.0.9/32", Protocol: "OSPF", NextHop: "10.0.12.2", Iface: "eth2"},
			{Prefix: "10.40.0.0/24", Protocol: "STATIC", NextHop: "On-link", Iface: "wg0"},
		},
		BGPPeers: []NetMapBGPPeer{
			{Peer: "198.51.100.1", ASN: "AS64496", State: "Established", Prefixes: 812440},
			{Peer: "10.255.0.4", ASN: "AS64500", State: "Established", Prefixes: 3},
		},
		Tunnels: []NetMapTunnel{
			{ID: "wg0-a", Name: "wg-branch", Iface: "wg0", Kind: "WireGuard", Addr: "203.0.113.40:51820", Prefixes: []string{"10.99.0.2/32", "10.40.0.0/24"}},
			{ID: "wg0-b", Name: "wg-roam-01", Iface: "wg0", Kind: "WireGuard", Prefixes: []string{"10.99.0.10/32"}},
		},
		OSPF: NetMapOSPF{
			Neighbors: []NetMapOSPFNeighbor{{RouterID: "10.255.0.2", Addr: "10.0.12.2", Iface: "eth2", State: "Full/DR", Versions: "OSPFv2"}},
			Routers: []NetMapOSPFRouter{
				{RouterID: "10.255.0.2", Hops: 1},
				{RouterID: "10.255.0.4", Hops: 2, Parent: "10.255.0.2", Stubs: []string{"10.21.0.0/24"}},
				{RouterID: "10.255.0.7", Hops: 0},
			},
		},
	}
}

func netMapNodeByName(m *NetMap, name string) *NetMapNode {
	for i := range m.Nodes {
		if m.Nodes[i].Name == name {
			return &m.Nodes[i]
		}
	}
	return nil
}

func TestBuildNetMapRings(t *testing.T) {
	m := BuildNetMap(exampleNetMapInput())
	ring := func(name string) int {
		t.Helper()
		n := netMapNodeByName(m, name)
		if n == nil {
			t.Fatalf("node %q missing; have %v", name, netMapNames(m))
		}
		return n.Ring
	}
	cases := map[string]int{
		"vyos": 0, "laptop-01": 1, "nas-01": 1, "isp-modem": 1, "10.255.0.2": 1,
		"wg-branch": 1, "wg-roam-01": 1, "198.51.100.1": 1,
		"10.255.0.4": 2, "pos-01": 2, "desk-3-01": 3,
	}
	for name, want := range cases {
		if got := ring(name); got != want {
			t.Errorf("%s: ring %d, want %d", name, got, want)
		}
	}
	if netMapNodeByName(m, "vyos-self") != nil {
		t.Error("the router's own address must not appear as a client")
	}
	if netMapNodeByName(m, "203.0.113.80") != nil {
		t.Error("internet endpoints are counted on the gateway, not drawn")
	}
	if m.Beyond != 4 {
		t.Fatalf("beyond ring = %d, want 4 (one past the deepest known ring)", m.Beyond)
	}
	for _, name := range []string{"AS64496", "AS64500", "10.255.0.7"} {
		n := netMapNodeByName(m, name)
		if n == nil || n.Ring != m.Beyond || n.Edge != "unknown" {
			t.Errorf("%s should sit on the beyond ring with a dashed edge: %+v", name, n)
		}
	}
	if n := netMapNodeByName(m, "AS64496"); n.Addr != groupDigits(812440)+" prefixes" || n.Kind != "group" {
		t.Errorf("BGP group = %+v", n)
	}
	if n := netMapNodeByName(m, "pos-01"); n.Edge != "tunnel" {
		t.Errorf("client behind a tunnel must use a tunnel edge: %+v", n)
	}
	if n := netMapNodeByName(m, "wg-branch"); n.Edge != "tunnel" || n.Kind != "router" {
		t.Errorf("site tunnel peer = %+v", n)
	}
	if n := netMapNodeByName(m, "wg-roam-01"); n.Kind != "host" {
		t.Errorf("single-address tunnel peer should be a host: %+v", n)
	}
	// The iBGP peer at 10.255.0.4 is that OSPF router: one node, carrying both.
	if n := netMapNodeByName(m, "10.255.0.4"); !hasFact(n, "BGP", "AS64500") {
		t.Errorf("iBGP peer facts missing on OSPF router: %+v", n.Facts)
	}
	// The modem is both an on-link client and the default gateway.
	if n := netMapNodeByName(m, "isp-modem"); n.Kind != "router" || !hasFact(n, "Role", "default gateway") || !hasFact(n, "Remote endpoints", "1") {
		t.Errorf("gateway = %+v", n)
	}
	if !strings.Contains(m.Summary, "hosts") {
		t.Errorf("summary = %q", m.Summary)
	}
}

func hasFact(n *NetMapNode, key, sub string) bool {
	for _, f := range n.Facts {
		if f.Key == key && strings.Contains(f.Value, sub) {
			return true
		}
	}
	return false
}

func netMapNames(m *NetMap) []string {
	var out []string
	for _, n := range m.Nodes {
		out = append(out, n.Name)
	}
	return out
}

func TestNetMapLayoutKeepsNodesApartAndInView(t *testing.T) {
	in := exampleNetMapInput()
	for i := 0; i < 120; i++ { // a busy LAN
		in.Clients = append(in.Clients, NetMapClient{Name: "host", IP: "10.10.0." + strconv.Itoa(30+i), Iface: "eth1", OnLink: true})
	}
	m := BuildNetMap(in)
	for i := range m.Nodes {
		a := m.Nodes[i]
		if a.X < m.ViewX || a.X > m.ViewX+m.ViewW || a.Y < m.ViewY || a.Y > m.ViewY+m.ViewH {
			t.Fatalf("%s at (%v,%v) outside viewBox %v %v %v %v", a.Name, a.X, a.Y, m.ViewX, m.ViewY, m.ViewW, m.ViewH)
		}
		if got := math.Hypot(a.X, a.Y); a.Ring > 0 && math.Abs(got-float64(a.Ring)*m.Gap) > 0.6 {
			t.Fatalf("%s is %.1f from the centre, want ring %d × %.1f", a.Name, got, a.Ring, m.Gap)
		}
		for j := i + 1; j < len(m.Nodes); j++ {
			b := m.Nodes[j]
			if math.Hypot(a.X-b.X, a.Y-b.Y) < 20 {
				t.Fatalf("%s and %s overlap", a.Name, b.Name)
			}
		}
	}
	if len(m.Rings) != m.Beyond {
		t.Fatalf("rings = %d, want %d", len(m.Rings), m.Beyond)
	}
}

func TestBuildNetMapEmpty(t *testing.T) {
	if m := BuildNetMap(NetMapInput{Self: NetMapSelf{Name: "vyos"}}); m != nil {
		t.Fatalf("a router with nothing around it needs no map, got %d nodes", len(m.Nodes))
	}
}
