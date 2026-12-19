package routing

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
)

// OSPFNeighbor is one adjacency from "show ip ospf neighbor json" (Version 2)
// or "show ipv6 ospf6 neighbor json" (Version 3).
type OSPFNeighbor struct {
	RouterID  string
	Address   string // interface address; empty for OSPFv3 (link-local only)
	Interface string
	State     string // e.g. "Full/DR" (v2) or "Full" (v3)
	Area      string
	Version   int
}

// Full reports whether the adjacency has finished database exchange.
func (n OSPFNeighbor) Full() bool { return strings.HasPrefix(n.State, "Full") }

// OSPFRouterLSA is the part of one router-LSA the network map needs.
type OSPFRouterLSA struct {
	RouterID  string
	Area      string
	Neighbors []string // point-to-point and virtual-link neighbor router-IDs
	Segments  []string // transit networks, keyed so routers on one segment share the key
	Stubs     []string // OSPFv2 stub networks as prefixes
}

// OSPFRouter is a remote router placed by hop count from this router.
type OSPFRouter struct {
	RouterID string
	Areas    []string
	Hops     int    // router hops from this router; 0 when not reachable in the LSDB
	Parent   string // previous router on one shortest hop path; empty at one hop
	Stubs    []string
}

// OSPFTopology is the router graph seen from this router, OSPFv2 and OSPFv3 merged by router-ID.
type OSPFTopology struct {
	SelfID    string
	Neighbors []OSPFNeighbor
	Routers   []OSPFRouter
}

// OwnerOf returns the remote router that advertises the longest stub prefix holding ip.
func (t OSPFTopology) OwnerOf(ip string) (string, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	best, bestBits := "", -1
	for _, r := range t.Routers {
		for _, s := range r.Stubs {
			p, err := netip.ParsePrefix(s)
			if err == nil && p.Contains(addr) && p.Bits() > bestBits {
				best, bestBits = r.RouterID, p.Bits()
			}
		}
	}
	return best, bestBits >= 0
}

type ospf2Neighbor struct {
	State   string `json:"nbrState"`
	Address string `json:"ifaceAddress"`
	Iface   string `json:"ifaceName"`
	Area    string `json:"areaId"`
}

// ParseOSPFNeighborsJSON reads FRR neighbor JSON for OSPFv2 (version 2) or OSPFv3 (version 3).
func ParseOSPFNeighborsJSON(raw []byte, version int) []OSPFNeighbor {
	var out []OSPFNeighbor
	if version == 3 {
		var doc struct {
			Neighbors []struct {
				ID    string `json:"neighborId"`
				State string `json:"state"`
				Iface string `json:"interfaceName"`
				Area  string `json:"areaId"`
			} `json:"neighbors"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			return nil
		}
		for _, n := range doc.Neighbors {
			if n.ID != "" {
				out = append(out, OSPFNeighbor{RouterID: n.ID, Interface: n.Iface, State: n.State, Area: n.Area, Version: 3})
			}
		}
		return out
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return nil
	}
	byID := top
	if wrapped, ok := top["neighbors"]; ok {
		byID = nil
		if json.Unmarshal(wrapped, &byID) != nil {
			return nil
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		if _, err := netip.ParseAddr(id); err == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		var list []ospf2Neighbor
		if json.Unmarshal(byID[id], &list) != nil {
			continue
		}
		for _, n := range list {
			iface, _, _ := strings.Cut(n.Iface, ":") // FRR prints "eth2:10.0.12.1"
			out = append(out, OSPFNeighbor{RouterID: id, Address: n.Address, Interface: iface, State: n.State, Area: n.Area, Version: 2})
		}
	}
	return out
}

// ParseOSPFRouterLSAsJSON reads "show ip ospf database router json" (OSPFv2) or
// "show ipv6 ospf6 database router detail json" (OSPFv3). The router-ID is
// returned only by the OSPFv2 output.
func ParseOSPFRouterLSAsJSON(raw []byte) (string, []OSPFRouterLSA) {
	var doc struct {
		RouterID string `json:"routerId"`
		V2       struct {
			Areas map[string][]struct {
				AdvRouter string `json:"advertisingRouter"`
				Links     map[string]struct {
					Type     string `json:"linkType"`
					Neighbor string `json:"neighborRouterId"`
					DR       string `json:"designatedRouterAddress"`
					Network  string `json:"networkAddress"`
					Mask     string `json:"networkMask"`
				} `json:"routerLinks"`
			} `json:"areas"`
		} `json:"routerLinkStates"`
		V3 []struct {
			Area string `json:"areaId"`
			LSA  []struct {
				Type      string `json:"type"`
				AdvRouter string `json:"advertisingRouter"`
				Links     []struct {
					Type        string `json:"type"`
					NeighborID  string `json:"neighborRouterId"`
					NeighborIfc string `json:"neighborInterfaceId"`
				} `json:"lsaDescription"`
			} `json:"lsa"`
		} `json:"areaScopedLinkStateDb"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "", nil
	}
	var out []OSPFRouterLSA
	areas := make([]string, 0, len(doc.V2.Areas))
	for a := range doc.V2.Areas {
		areas = append(areas, a)
	}
	slices.Sort(areas)
	for _, area := range areas {
		for _, lsa := range doc.V2.Areas[area] {
			if lsa.AdvRouter == "" {
				continue
			}
			r := OSPFRouterLSA{RouterID: lsa.AdvRouter, Area: area}
			names := make([]string, 0, len(lsa.Links))
			for k := range lsa.Links {
				names = append(names, k)
			}
			slices.SortFunc(names, func(a, b string) int { // link2 before link10
				if len(a) != len(b) {
					return len(a) - len(b)
				}
				return strings.Compare(a, b)
			})
			for _, k := range names {
				l := lsa.Links[k]
				switch {
				case strings.Contains(l.Type, "point-to-point") || strings.Contains(l.Type, "Virtual"):
					r.Neighbors = appendUnique(r.Neighbors, l.Neighbor)
				case strings.Contains(l.Type, "Transit") && l.DR != "":
					r.Segments = appendUnique(r.Segments, "v2:"+l.DR)
				case strings.Contains(l.Type, "Stub"):
					if p, ok := maskedPrefix(l.Network, l.Mask); ok {
						r.Stubs = appendUnique(r.Stubs, p)
					}
				}
			}
			out = append(out, r)
		}
	}
	for _, a := range doc.V3 {
		for _, lsa := range a.LSA {
			if lsa.AdvRouter == "" || (lsa.Type != "" && lsa.Type != "Router") {
				continue
			}
			r := OSPFRouterLSA{RouterID: lsa.AdvRouter, Area: a.Area}
			for _, l := range lsa.Links {
				switch l.Type {
				case "Point-To-Point", "Virtual-Link":
					r.Neighbors = appendUnique(r.Neighbors, l.NeighborID)
				case "Transit-Network":
					r.Segments = appendUnique(r.Segments, "v3:"+l.NeighborID+"/"+l.NeighborIfc)
				}
			}
			out = append(out, r)
		}
	}
	return doc.RouterID, out
}

// ParseOSPF6RouterID reads the router-ID from "show ipv6 ospf6 json".
func ParseOSPF6RouterID(raw []byte) string {
	var doc struct {
		RouterID string `json:"routerId"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	return doc.RouterID
}

// BuildOSPFTopology turns router-LSAs (OSPFv2 and OSPFv3 together) into hop
// counts from selfID. A point-to-point link counts only when both ends list
// each other; routers listing the same transit segment are one hop apart.
func BuildOSPFTopology(selfID string, lsas []OSPFRouterLSA) OSPFTopology {
	type info struct {
		areas, stubs []string
		p2p          map[string]bool
	}
	routers := map[string]*info{}
	segments := map[string][]string{}
	for _, l := range lsas {
		r := routers[l.RouterID]
		if r == nil {
			r = &info{p2p: map[string]bool{}}
			routers[l.RouterID] = r
		}
		r.areas = appendUnique(r.areas, l.Area)
		for _, s := range l.Stubs {
			r.stubs = appendUnique(r.stubs, s)
		}
		for _, n := range l.Neighbors {
			r.p2p[n] = true
		}
		for _, s := range l.Segments {
			segments[s] = appendUnique(segments[s], l.RouterID)
		}
	}
	adj := map[string][]string{}
	link := func(a, b string) {
		if a != b && !slices.Contains(adj[a], b) {
			adj[a] = append(adj[a], b)
			adj[b] = append(adj[b], a)
		}
	}
	ids := make([]string, 0, len(routers))
	for id := range routers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		for n := range routers[id].p2p {
			if routers[n] != nil && routers[n].p2p[id] {
				link(id, n)
			}
		}
	}
	segKeys := make([]string, 0, len(segments))
	for k := range segments {
		segKeys = append(segKeys, k)
	}
	slices.Sort(segKeys)
	for _, k := range segKeys {
		members := segments[k]
		for i := range members {
			for j := i + 1; j < len(members); j++ {
				link(members[i], members[j])
			}
		}
	}
	for _, id := range ids {
		slices.Sort(adj[id])
	}
	hops := map[string]int{selfID: 0}
	parent := map[string]string{}
	queue := []string{selfID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range adj[cur] {
			if _, seen := hops[n]; !seen {
				hops[n] = hops[cur] + 1
				if cur != selfID {
					parent[n] = cur
				}
				queue = append(queue, n)
			}
		}
	}
	topo := OSPFTopology{SelfID: selfID}
	for _, id := range ids {
		if id == selfID {
			continue
		}
		r := routers[id]
		topo.Routers = append(topo.Routers, OSPFRouter{RouterID: id, Areas: r.areas, Hops: hops[id], Parent: parent[id], Stubs: r.stubs})
	}
	return topo
}

func maskedPrefix(network, mask string) (string, bool) {
	addr, err := netip.ParseAddr(network)
	m, err2 := netip.ParseAddr(mask)
	if err != nil || err2 != nil || !addr.Is4() || !m.Is4() {
		return "", false
	}
	b := m.As4()
	bits := 0
	for _, octet := range b {
		for i := 7; i >= 0; i-- {
			if octet&(1<<i) == 0 {
				p, err := addr.Prefix(bits)
				return p.String(), err == nil
			}
			bits++
		}
	}
	p, err := addr.Prefix(bits)
	return p.String(), err == nil
}

func appendUnique(list []string, v string) []string {
	if v == "" || slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}
