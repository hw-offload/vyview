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

func TestBuildNetMapHops(t *testing.T) {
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
		"10.255.0.4": 2, "pos-01": 2, "desk-3-01": 3, "AS64496": 2, "10.255.0.7": 1,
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
	for _, name := range []string{"AS64496", "AS64500", "10.255.0.7"} {
		n := netMapNodeByName(m, name)
		if n == nil || n.Edge != "unknown" {
			t.Errorf("%s should be marked hop count unknown: %+v", name, n)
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

func TestNetMapSegmentLayout(t *testing.T) {
	in := exampleNetMapInput()
	for i := 0; i < 30; i++ { // a busy LAN
		in.Clients = append(in.Clients, NetMapClient{Name: "host-" + strconv.Itoa(i), IP: "10.10.0." + strconv.Itoa(30+i), Iface: "eth1", OnLink: true})
	}
	m := BuildNetMap(in)
	box := func(label string) *NetMapBox {
		t.Helper()
		for i := range m.Boxes {
			if m.Boxes[i].Label == label {
				return &m.Boxes[i]
			}
		}
		var have []string
		for _, b := range m.Boxes {
			have = append(have, b.Label)
		}
		t.Fatalf("box %q missing; have %v", label, have)
		return nil
	}
	inside := func(b *NetMapBox, name string) {
		t.Helper()
		n := netMapNodeByName(m, name)
		if n == nil || n.X < b.X || n.X > b.X+b.W || n.Y < b.Y || n.Y > b.Y+b.H {
			t.Errorf("%s not inside box %q: %+v", name, b.Label, n)
		}
	}
	eth1 := box("eth1")
	if !strings.Contains(eth1.Detail, "10.10.0.0/24") || !strings.Contains(eth1.Detail, "32 hosts") {
		t.Errorf("eth1 box detail = %q", eth1.Detail)
	}
	inside(eth1, "laptop-01")
	inside(eth1, "nas-01") // on a connected subnet but missing from the neighbor cache
	inside(eth1, "host-29")
	inside(box("wg0"), "wg-roam-01")
	inside(box("via wg-branch"), "pos-01")
	inside(box("via 10.255.0.4"), "desk-3-01")

	self := netMapNodeByName(m, "vyos")
	gw := netMapNodeByName(m, "isp-modem")
	for _, b := range m.Boxes {
		if self.X >= b.X || gw.X <= b.X+b.W {
			t.Fatalf("router must sit left and the gateway right of every box: self %v, gw %v, box %+v", self.X, gw.X, b)
		}
	}
	// Right column: gateway first, peers and tunnels below it; a router behind
	// a router sits directly under its parent, one step further right.
	for _, name := range []string{"10.255.0.2", "wg-branch", "198.51.100.1"} {
		n := netMapNodeByName(m, name)
		if n.X != gw.X || n.Y <= gw.Y {
			t.Errorf("%s should be in the right column under the gateway: %+v", name, n)
		}
	}
	parent, child := netMapNodeByName(m, "198.51.100.1"), netMapNodeByName(m, "AS64496")
	if child.X <= parent.X || child.Y <= parent.Y {
		t.Errorf("AS64496 should sit under and right of its peer: peer %+v, group %+v", parent, child)
	}
	if !strings.Contains(box("wg0").Detail, "1 host") || strings.Contains(box("wg0").Detail, "10.40.0.0/24") {
		t.Errorf("a box lists only connected subnets: %q", box("wg0").Detail)
	}
	for i := range m.Nodes {
		a := m.Nodes[i]
		if a.X < m.ViewX || a.X > m.ViewX+m.ViewW || a.Y < m.ViewY || a.Y > m.ViewY+m.ViewH {
			t.Fatalf("%s at (%v,%v) outside viewBox %v", a.Name, a.X, a.Y, m.ViewBox())
		}
		for j := i + 1; j < len(m.Nodes); j++ {
			b := m.Nodes[j]
			if math.Hypot(a.X-b.X, a.Y-b.Y) < 40 {
				t.Fatalf("%s and %s overlap", a.Name, b.Name)
			}
		}
	}
	for i, a := range m.Boxes {
		for _, b := range m.Boxes[i+1:] {
			if a.Y < b.Y+b.H && b.Y < a.Y+a.H && a.X < b.X+b.W && b.X < a.X+a.W {
				t.Fatalf("boxes %q and %q overlap", a.Label, b.Label)
			}
		}
	}
}

func TestNetMapDrawsFlowsBetweenNodes(t *testing.T) {
	in := exampleNetMapInput()
	in.Flows = []NetMapFlow{
		{Src: "10.10.0.21", Dst: "203.0.113.80", Bytes: 9000}, // internet: drawn to the gateway
		{Src: "10.10.0.21", Dst: "203.0.113.81", Bytes: 1000},
		{Src: "10.10.0.21", Dst: "10.10.0.5", Bytes: 4000},
		{Src: "10.10.0.5", Dst: "224.0.0.251", Bytes: 50}, // one multicast node
		{Src: "10.10.0.21", Dst: "10.10.0.1", Bytes: 80},  // to the router itself
		{Src: "10.10.0.21", Dst: "10.10.0.21", Bytes: 1},  // a loop is not an arrow
	}
	m := BuildNetMap(in)
	id := func(name string) string {
		t.Helper()
		n := netMapNodeByName(m, name)
		if n == nil {
			t.Fatalf("node %q missing; have %v", name, netMapNames(m))
		}
		return n.ID
	}
	edge := func(from, to string) NetMapFlowEdge {
		t.Helper()
		for _, f := range m.Flows {
			if f.From == id(from) && f.To == id(to) {
				return f
			}
		}
		t.Fatalf("no arrow %s → %s in %+v", from, to, m.Flows)
		return NetMapFlowEdge{}
	}
	toGW := edge("laptop-01", "isp-modem")
	if !strings.Contains(toGW.Title, "9.8 KiB") || !strings.Contains(toGW.Title, "2 flows") {
		t.Errorf("internet flows merge on the gateway arrow: %q", toGW.Title)
	}
	toNAS := edge("laptop-01", "nas-01")
	if toGW.Width <= toNAS.Width || toNAS.Width <= edge("nas-01", "multicast").Width {
		t.Errorf("arrow width must follow bytes: gw %v nas %v mcast %v", toGW.Width, toNAS.Width, edge("nas-01", "multicast").Width)
	}
	edge("laptop-01", "vyos")
	if len(m.Flows) != 4 {
		t.Errorf("want 4 arrows, got %d: %+v", len(m.Flows), m.Flows)
	}
	if n := netMapNodeByName(m, "multicast"); n == nil || n.Kind != "multicast" || !strings.Contains(n.Addr, "224.0.0.251") {
		t.Errorf("multicast node = %+v", n)
	}
	for _, f := range m.Flows {
		if !strings.HasPrefix(f.D, "M") {
			t.Errorf("arrow path = %q", f.D)
		}
	}
}

func TestBuildNetMapEmpty(t *testing.T) {
	if m := BuildNetMap(NetMapInput{Self: NetMapSelf{Name: "vyos"}}); m != nil {
		t.Fatalf("a router with nothing around it needs no map, got %d nodes", len(m.Nodes))
	}
}
