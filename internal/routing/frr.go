package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

type Route struct {
	Prefix    string
	Family    int // 4 or 6
	Protocol  string
	VRF       string
	NextHop   string
	Interface string
	Distance  int
	Metric    int
	Selected  bool
	Installed bool
	Uptime    string
}

type Neighbor struct {
	Peer      string
	ASN       string
	Protocol  string // "BGP" or "BFD"
	State     string
	Prefixes  int
	Uptime    string
	Interface string
}

type Snapshot struct {
	Routes    []Route
	Neighbors []Neighbor
	OSPF      OSPFTopology
	// TooLarge lists the address families (4, 6) whose full table exceeded the
	// exec output cap; their Routes hold only kernel, connected, static and OSPF.
	TooLarge []int
}

// runVtysh is the allowlisted FRR runner; tests replace it.
var runVtysh = vyexec.RunVtyshJSON

// fallbackQueries are read one at a time when a full table is too large.
var fallbackQueries = map[int][]string{
	4: {"ip-route-kernel", "ip-route-connected", "ip-route-static", "ip-route-ospf"},
	6: {"ipv6-route-kernel", "ipv6-route-connected", "ipv6-route-static", "ipv6-route-ospf6"},
}

// collectRoutes reads one family's table. When the output is cut off (a full
// BGP table runs to hundreds of MiB), it reads the smaller per-protocol tables
// instead and reports that BGP routes are not included.
func collectRoutes(ctx context.Context, query string, family int) (routes []Route, tooLarge bool, err error) {
	raw, err := runVtysh(ctx, query)
	if err == nil {
		return ParseRoutesJSON(raw, family), false, nil
	}
	if !errors.Is(err, vyexec.ErrOutputTruncated) {
		return nil, false, err
	}
	for _, q := range fallbackQueries[family] {
		if raw, qerr := runVtysh(ctx, q); qerr == nil {
			routes = append(routes, ParseRoutesJSON(raw, family)...)
		}
	}
	return routes, true, nil
}

// Collect queries FRR read-only JSON endpoints concurrently via the allowlisted exec runner.
func Collect(ctx context.Context) (Snapshot, error) {
	var (
		v4Routes, v6Routes []Route
		bgpPeers, bfdPeers []Neighbor
		v4Large, v6Large   bool
		firstErr           error
		wg                 sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		var err error
		v4Routes, v4Large, err = collectRoutes(ctx, "ip-route", 4)
		if err != nil {
			firstErr = err
		}
	}()
	go func() {
		defer wg.Done()
		v6Routes, v6Large, _ = collectRoutes(ctx, "ipv6-route", 6)
	}()
	go func() {
		defer wg.Done()
		if raw, err := runVtysh(ctx, "bgp-summary"); err == nil {
			bgpPeers = ParseBGPSummaryJSON(raw)
		}
	}()
	go func() {
		defer wg.Done()
		if raw, err := runVtysh(ctx, "bfd-peers"); err == nil {
			bfdPeers = ParseBFDPeersJSON(raw)
		}
	}()
	var ospf OSPFTopology
	wg.Add(1)
	go func() {
		defer wg.Done()
		ospf = collectOSPF(ctx)
	}()
	wg.Wait()

	snap := Snapshot{
		Routes:    append(v4Routes, v6Routes...),
		Neighbors: append(bgpPeers, bfdPeers...),
		OSPF:      ospf,
	}
	if v4Large {
		snap.TooLarge = append(snap.TooLarge, 4)
	}
	if v6Large {
		snap.TooLarge = append(snap.TooLarge, 6)
	}
	if len(snap.Routes) == 0 && len(snap.Neighbors) == 0 && firstErr != nil {
		return snap, firstErr
	}
	return snap, nil
}

// collectOSPF reads OSPFv2 and OSPFv3 neighbors and router-LSAs one query at a
// time, so it adds a single concurrent vtysh to Collect. The database is read
// only when that OSPF version answers its neighbor query.
func collectOSPF(ctx context.Context) OSPFTopology {
	var (
		nbrs []OSPFNeighbor
		lsas []OSPFRouterLSA
		self string
	)
	if raw, err := runVtysh(ctx, "ospf-neighbor"); err == nil {
		if n := ParseOSPFNeighborsJSON(raw, 2); len(n) > 0 {
			nbrs = append(nbrs, n...)
			if raw, err := runVtysh(ctx, "ospf-router-lsa"); err == nil {
				id, l := ParseOSPFRouterLSAsJSON(raw)
				self = id
				lsas = append(lsas, l...)
			}
		}
	}
	if raw, err := runVtysh(ctx, "ospf6-neighbor"); err == nil {
		if n := ParseOSPFNeighborsJSON(raw, 3); len(n) > 0 {
			nbrs = append(nbrs, n...)
			if raw, err := runVtysh(ctx, "ospf6-router-lsa"); err == nil {
				_, l := ParseOSPFRouterLSAsJSON(raw)
				lsas = append(lsas, l...)
			}
			if self == "" {
				if raw, err := runVtysh(ctx, "ospf6"); err == nil {
					self = ParseOSPF6RouterID(raw)
				}
			}
		}
	}
	if len(nbrs) == 0 {
		return OSPFTopology{}
	}
	topo := BuildOSPFTopology(self, lsas)
	slices.SortStableFunc(nbrs, func(a, b OSPFNeighbor) int { return strings.Compare(a.RouterID, b.RouterID) })
	topo.Neighbors = nbrs
	return topo
}

type frrRouteEntry struct {
	Protocol  string `json:"protocol"`
	VRFName   string `json:"vrfName"`
	Prefix    string `json:"prefix"`
	Distance  int    `json:"distance"`
	Metric    int    `json:"metric"`
	Selected  bool   `json:"selected"`
	Installed bool   `json:"installed"`
	Uptime    string `json:"uptime"`
	Nexthops  []struct {
		IP               string `json:"ip"`
		InterfaceName    string `json:"interfaceName"`
		DirectlyConnected bool   `json:"directlyConnected"`
		Active           bool   `json:"active"`
	} `json:"nexthops"`
}

func ParseRoutesJSON(raw []byte, family int) []Route {
	var table map[string][]frrRouteEntry
	if err := json.Unmarshal(raw, &table); err != nil {
		return nil
	}
	prefixes := make([]string, 0, len(table))
	for p := range table {
		prefixes = append(prefixes, p)
	}
	slices.Sort(prefixes)

	var out []Route
	for _, pfx := range prefixes {
		for _, entry := range table[pfx] {
			nh := "On-link"
			iface := "—"
			if len(entry.Nexthops) > 0 {
				chosen := entry.Nexthops[0]
				for _, cand := range entry.Nexthops {
					if cand.Active {
						chosen = cand
						break
					}
				}
				if chosen.IP != "" {
					nh = chosen.IP
				} else if chosen.DirectlyConnected {
					nh = "On-link"
				}
				if chosen.InterfaceName != "" {
					iface = chosen.InterfaceName
				}
			}
			vrf := entry.VRFName
			if vrf == "" {
				vrf = "default"
			}
			prefix := entry.Prefix
			if prefix == "" {
				prefix = pfx
			}
			out = append(out, Route{
				Prefix:    prefix,
				Family:    family,
				Protocol:  strings.ToUpper(entry.Protocol),
				VRF:       vrf,
				NextHop:   nh,
				Interface: iface,
				Distance:  entry.Distance,
				Metric:    entry.Metric,
				Selected:  entry.Selected,
				Installed: entry.Installed,
				Uptime:    entry.Uptime,
			})
		}
	}
	return out
}

func ParseBGPSummaryJSON(raw []byte) []Neighbor {
	var top map[string]struct {
		Peers map[string]struct {
			RemoteAS   int    `json:"remoteAs"`
			State      string `json:"state"`
			PfxRcd     int    `json:"pfxRcd"`
			PeerUptime string `json:"peerUptime"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	afis := make([]string, 0, len(top))
	for k := range top {
		afis = append(afis, k)
	}
	slices.Sort(afis)

	byPeer := map[string]*Neighbor{}
	for _, afiName := range afis {
		afi := top[afiName]
		for addr, peer := range afi.Peers {
			if existing, ok := byPeer[addr]; ok {
				existing.Prefixes += peer.PfxRcd
				if existing.State == "Unknown" && peer.State != "" {
					existing.State = peer.State
				}
				continue
			}
			st := peer.State
			if st == "" {
				st = "Unknown"
			}
			byPeer[addr] = &Neighbor{
				Peer:     addr,
				ASN:      fmt.Sprintf("AS%d", peer.RemoteAS),
				Protocol: "BGP",
				State:    st,
				Prefixes: peer.PfxRcd,
				Uptime:   peer.PeerUptime,
			}
		}
	}
	out := make([]Neighbor, 0, len(byPeer))
	for _, n := range byPeer {
		out = append(out, *n)
	}
	slices.SortFunc(out, func(a, b Neighbor) int {
		return strings.Compare(a.Peer, b.Peer)
	})
	return out
}

func ParseBFDPeersJSON(raw []byte) []Neighbor {
	var peers []struct {
		Peer      string `json:"peer"`
		Interface string `json:"interface"`
		Status    string `json:"status"`
		Uptime    int64  `json:"uptime"`
	}
	if err := json.Unmarshal(raw, &peers); err != nil {
		return nil
	}
	var out []Neighbor
	for _, p := range peers {
		if p.Peer == "" {
			continue
		}
		st := strings.ToUpper(p.Status[:min(1, len(p.Status))]) + strings.ToLower(p.Status[min(1, len(p.Status)):])
		out = append(out, Neighbor{
			Peer:      p.Peer,
			Protocol:  "BFD",
			State:     st,
			Interface: p.Interface,
		})
	}
	return out
}
