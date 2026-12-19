package live

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/routing"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

// netMapInput gathers the network map's inputs from caches the dashboard
// already keeps: FRR routing (routes, BGP, OSPF), WireGuard from the probe,
// IPsec from the saved configuration, and the netlink interface snapshot.
func (p *Provider) netMapInput(ctx context.Context, snap ring.Snapshot, hasSnap bool, clients []demo.NetMapClient) demo.NetMapInput {
	in := demo.NetMapInput{Self: demo.NetMapSelf{Name: "vyos"}, Clients: clients}
	if hasSnap {
		if h := snap.System.Hostname; h != "" {
			in.Self.Name = h
		}
		for _, iface := range snap.Interfaces.Interfaces {
			for _, a := range iface.Addresses {
				in.Self.Addrs = append(in.Self.Addrs, a.CIDR)
			}
		}
	}

	rSnap, haveRouting := p.loadRoutingCached(ctx)
	if haveRouting && len(rSnap.Routes) > 0 {
		for _, r := range rSnap.Routes {
			if r.Selected {
				in.Routes = append(in.Routes, demo.NetMapRoute{Prefix: r.Prefix, Protocol: r.Protocol, NextHop: r.NextHop, Iface: r.Interface})
			}
		}
	} else if hasSnap {
		in.Routes = interfaceRoutes(snap)
	}
	for _, nb := range rSnap.Neighbors {
		if nb.Protocol == "BGP" {
			in.BGPPeers = append(in.BGPPeers, demo.NetMapBGPPeer{Peer: nb.Peer, ASN: nb.ASN, State: nb.State, Prefixes: nb.Prefixes})
		}
	}
	in.OSPF = netMapOSPF(rSnap.OSPF)
	in.Self.RouterID = rSnap.OSPF.SelfID

	if wg, ok := p.loadWGCached(ctx); ok {
		for _, peer := range wg.Peers {
			key := peer.PublicKey
			if len(key) > 8 {
				key = key[:8]
			}
			t := demo.NetMapTunnel{ID: peer.Interface + ":" + peer.PublicKey, Name: peer.Interface + " · " + key, Iface: peer.Interface, Kind: "WireGuard", Addr: peer.Endpoint}
			for _, a := range strings.Split(peer.AllowedIPs, ",") {
				if a = strings.TrimSpace(a); a != "" && a != "(none)" {
					t.Prefixes = append(t.Prefixes, a)
				}
			}
			if peer.LatestHandshake > 0 {
				t.Facts = append(t.Facts, demo.NetMapFact{Key: "Last handshake", Value: (time.Duration(peer.HandshakeAgeSec) * time.Second).String() + " ago"})
			} else {
				t.Facts = append(t.Facts, demo.NetMapFact{Key: "Last handshake", Value: "never"})
			}
			in.Tunnels = append(in.Tunnels, t)
		}
	}
	var cfgRoot *vyosconfig.Node
	if cfg, ok := p.loadConfigCached(); ok {
		cfgRoot = cfg.Root
	}
	{
		for _, peer := range services.CollectIPsec(cfgRoot, snap.Interfaces.Interfaces) {
			t := demo.NetMapTunnel{ID: "ipsec:" + peer.Name, Name: peer.Name, Iface: peer.BindIface, Kind: "IPsec", Addr: peer.Name}
			t.Facts = append(t.Facts, demo.NetMapFact{Key: "State", Value: peer.State})
			if peer.Description != "" {
				t.Facts = append(t.Facts, demo.NetMapFact{Key: "Description", Value: peer.Description})
			}
			in.Tunnels = append(in.Tunnels, t)
		}
	}
	return in
}

// interfaceRoutes stands in for the FRR table when vtysh is unavailable:
// connected subnets from interface addresses and the kernel default routes.
func interfaceRoutes(snap ring.Snapshot) []demo.NetMapRoute {
	var out []demo.NetMapRoute
	for _, iface := range snap.Interfaces.Interfaces {
		for _, a := range iface.Addresses {
			out = append(out, demo.NetMapRoute{Prefix: a.CIDR, Protocol: "CONNECTED", NextHop: "On-link", Iface: iface.Name})
		}
	}
	if d := snap.Interfaces.DefaultRoute; d != nil && d.Gateway != "" {
		out = append(out, demo.NetMapRoute{Prefix: "0.0.0.0/0", Protocol: "KERNEL", NextHop: d.Gateway, Iface: d.IfName})
	}
	if d := snap.Interfaces.DefaultRoute6; d != nil && d.Gateway != "" {
		out = append(out, demo.NetMapRoute{Prefix: "::/0", Protocol: "KERNEL", NextHop: d.Gateway, Iface: d.IfName})
	}
	return out
}

func netMapOSPF(t routing.OSPFTopology) demo.NetMapOSPF {
	var out demo.NetMapOSPF
	byID := map[string]int{}
	for _, n := range t.Neighbors {
		if !n.Full() {
			continue
		}
		version := fmt.Sprintf("OSPFv%d", n.Version)
		if i, ok := byID[n.RouterID]; ok {
			nb := &out.Neighbors[i]
			if !strings.Contains(nb.Versions, version) {
				nb.Versions += ", " + version
			}
			if nb.Addr == "" {
				nb.Addr = n.Address
			}
			continue
		}
		byID[n.RouterID] = len(out.Neighbors)
		out.Neighbors = append(out.Neighbors, demo.NetMapOSPFNeighbor{RouterID: n.RouterID, Addr: n.Address, Iface: n.Interface, State: n.State, Versions: version})
	}
	for _, r := range t.Routers {
		out.Routers = append(out.Routers, demo.NetMapOSPFRouter{RouterID: r.RouterID, Areas: slices.Clone(r.Areas), Hops: r.Hops, Parent: r.Parent, Stubs: slices.Clone(r.Stubs)})
	}
	return out
}
