package routing

import (
	"slices"
	"testing"
)

// Shapes follow FRR's ospfd/ospf6d JSON writers (ospf_vty.c, ospf6_intra.c, ospf6_neighbor.c).

func TestParseOSPFNeighbors(t *testing.T) {
	v2 := []byte(`{"neighbors": {
		"10.255.0.2": [{"nbrState": "Full/DR", "ifaceAddress": "10.0.12.2", "ifaceName": "eth2:10.0.12.1", "areaId": "0.0.0.0"}],
		"10.255.0.3": [{"nbrState": "2-Way/DROther", "ifaceAddress": "10.0.13.3", "ifaceName": "eth3:10.0.13.1"}]
	}}`)
	got := ParseOSPFNeighborsJSON(v2, 2)
	want := []OSPFNeighbor{
		{RouterID: "10.255.0.2", Address: "10.0.12.2", Interface: "eth2", State: "Full/DR", Area: "0.0.0.0", Version: 2},
		{RouterID: "10.255.0.3", Address: "10.0.13.3", Interface: "eth3", State: "2-Way/DROther", Version: 2},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("v2 neighbors = %+v\nwant %+v", got, want)
	}
	// Older FRR releases print the router-ID map without the "neighbors" wrapper.
	legacy := []byte(`{"10.255.0.2": [{"nbrState": "Full/DR", "ifaceAddress": "10.0.12.2", "ifaceName": "eth2:10.0.12.1"}]}`)
	if got := ParseOSPFNeighborsJSON(legacy, 2); len(got) != 1 || got[0].RouterID != "10.255.0.2" {
		t.Fatalf("legacy v2 neighbors = %+v", got)
	}

	v3 := []byte(`{"neighbors": [{"neighborId": "10.255.0.2", "state": "Full", "interfaceName": "eth2", "duration": "01:02:03"}]}`)
	got = ParseOSPFNeighborsJSON(v3, 3)
	if len(got) != 1 || got[0] != (OSPFNeighbor{RouterID: "10.255.0.2", Interface: "eth2", State: "Full", Version: 3}) {
		t.Fatalf("v3 neighbors = %+v", got)
	}
	if ParseOSPFNeighborsJSON([]byte(`not json`), 2) != nil {
		t.Fatal("invalid JSON must give no neighbors")
	}
}

func TestParseOSPFRouterLSAs(t *testing.T) {
	v2 := []byte(`{"routerId": "10.255.0.1", "routerLinkStates": {"areas": {"0.0.0.0": [
		{"lsaType": "router-LSA", "linkStateId": "10.255.0.1", "advertisingRouter": "10.255.0.1", "routerLinks": {
			"link0": {"linkType": "another Router (point-to-point)", "neighborRouterId": "10.255.0.2", "routerInterfaceAddress": "10.0.12.1"},
			"link1": {"linkType": "a Transit Network", "designatedRouterAddress": "10.0.13.3", "routerInterfaceAddress": "10.0.13.1"},
			"link2": {"linkType": "Stub Network", "networkAddress": "10.10.0.0", "networkMask": "255.255.255.0"}}},
		{"lsaType": "router-LSA", "advertisingRouter": "10.255.0.3", "routerLinks": {
			"link0": {"linkType": "a Transit Network", "designatedRouterAddress": "10.0.13.3", "routerInterfaceAddress": "10.0.13.3"},
			"link1": {"linkType": "Stub Network", "networkAddress": "10.30.0.0", "networkMask": "255.255.255.0"}}},
		{"lsaType": "router-LSA", "advertisingRouter": "10.255.0.2", "routerLinks": {
			"link0": {"linkType": "another Router (point-to-point)", "neighborRouterId": "10.255.0.1"},
			"link1": {"linkType": "another Router (point-to-point)", "neighborRouterId": "10.255.0.4"}}},
		{"lsaType": "router-LSA", "advertisingRouter": "10.255.0.4", "routerLinks": {
			"link0": {"linkType": "another Router (point-to-point)", "neighborRouterId": "10.255.0.2"},
			"link1": {"linkType": "Stub Network", "networkAddress": "10.21.0.0", "networkMask": "255.255.255.0"}}}
	]}}}`)
	self, lsas := ParseOSPFRouterLSAsJSON(v2)
	if self != "10.255.0.1" || len(lsas) != 4 {
		t.Fatalf("self=%q lsas=%d", self, len(lsas))
	}
	r3 := lsas[slices.IndexFunc(lsas, func(l OSPFRouterLSA) bool { return l.RouterID == "10.255.0.3" })]
	if r3.Area != "0.0.0.0" || !slices.Equal(r3.Segments, []string{"v2:10.0.13.3"}) || !slices.Equal(r3.Stubs, []string{"10.30.0.0/24"}) {
		t.Fatalf("r3 = %+v", r3)
	}

	v3 := []byte(`{"areaScopedLinkStateDb": [{"areaId": "0.0.0.0", "lsa": [
		{"type": "Router", "linkStateId": "0.0.0.0", "advertisingRouter": "10.255.0.1", "lsaDescription": [
			{"type": "Point-To-Point", "neighborInterfaceId": "0.0.0.5", "neighborRouterId": "10.255.0.2"},
			{"type": "Transit-Network", "neighborInterfaceId": "0.0.0.7", "neighborRouterId": "10.255.0.5"}]},
		{"type": "Router", "advertisingRouter": "10.255.0.5", "lsaDescription": [
			{"type": "Transit-Network", "neighborInterfaceId": "0.0.0.7", "neighborRouterId": "10.255.0.5"}]}
	]}]}`)
	_, lsas6 := ParseOSPFRouterLSAsJSON(v3)
	if len(lsas6) != 2 || !slices.Equal(lsas6[0].Neighbors, []string{"10.255.0.2"}) || !slices.Equal(lsas6[0].Segments, []string{"v3:10.255.0.5/0.0.0.7"}) {
		t.Fatalf("v3 lsas = %+v", lsas6)
	}
}

func TestOSPFTopologyHopsAndOwners(t *testing.T) {
	topo := BuildOSPFTopology("10.255.0.1", []OSPFRouterLSA{
		{RouterID: "10.255.0.1", Area: "0.0.0.0", Neighbors: []string{"10.255.0.2"}, Segments: []string{"v2:10.0.13.3"}, Stubs: []string{"10.10.0.0/24"}},
		{RouterID: "10.255.0.2", Area: "0.0.0.0", Neighbors: []string{"10.255.0.1", "10.255.0.4"}},
		{RouterID: "10.255.0.3", Area: "0.0.0.0", Segments: []string{"v2:10.0.13.3"}, Stubs: []string{"10.30.0.0/24"}},
		{RouterID: "10.255.0.4", Area: "0.0.0.0", Neighbors: []string{"10.255.0.2"}, Stubs: []string{"10.21.0.0/24"}},
		// A point-to-point link counts only when both ends advertise it.
		{RouterID: "10.255.0.9", Area: "0.0.0.0", Neighbors: []string{"10.255.0.4"}},
	})
	hops := map[string]int{}
	parent := map[string]string{}
	for _, r := range topo.Routers {
		hops[r.RouterID] = r.Hops
		parent[r.RouterID] = r.Parent
	}
	if hops["10.255.0.2"] != 1 || hops["10.255.0.3"] != 1 || hops["10.255.0.4"] != 2 || parent["10.255.0.4"] != "10.255.0.2" {
		t.Fatalf("hops=%v parent=%v", hops, parent)
	}
	if _, ok := hops["10.255.0.1"]; ok {
		t.Fatal("the router itself must not be listed")
	}
	if h, ok := hops["10.255.0.9"]; !ok || h != 0 {
		t.Fatalf("unreachable router should be listed with Hops 0, got %v %v", h, ok)
	}
	if owner, ok := topo.OwnerOf("10.21.0.31"); !ok || owner != "10.255.0.4" {
		t.Fatalf("owner of 10.21.0.31 = %q %v", owner, ok)
	}
	if _, ok := topo.OwnerOf("10.10.0.5"); ok {
		t.Fatal("prefixes of the router itself have no remote owner")
	}
}
