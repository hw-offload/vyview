package demo

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// NetMapInput is everything the network map is drawn from. All of it is
// already collected read-only: conntrack talkers, the neighbor cache, the FRR
// routing table, BGP and OSPF state, and WireGuard/IPsec peers.
type NetMapInput struct {
	Self     NetMapSelf
	Clients  []NetMapClient
	Routes   []NetMapRoute // selected routes only
	BGPPeers []NetMapBGPPeer
	Tunnels  []NetMapTunnel
	OSPF     NetMapOSPF
}

type NetMapSelf struct {
	Name, RouterID string
	Addrs          []string // the router's own addresses; never drawn as clients
}

type NetMapClient struct {
	Name, IP, Iface string
	OnLink          bool // seen in the ARP/NDP neighbor cache
	Facts           []NetMapFact
	Href            string
}

type NetMapRoute struct{ Prefix, Protocol, NextHop, Iface string }

type NetMapBGPPeer struct {
	Peer, ASN, State string
	Prefixes         int
}

type NetMapTunnel struct {
	ID, Name, Iface, Kind, Addr string
	Prefixes                    []string // allowed IPs / remote subnets
	Facts                       []NetMapFact
}

type NetMapOSPF struct {
	Neighbors []NetMapOSPFNeighbor
	Routers   []NetMapOSPFRouter
}

type NetMapOSPFNeighbor struct{ RouterID, Addr, Iface, State, Versions string }

type NetMapOSPFRouter struct {
	RouterID string
	Areas    []string
	Hops     int // 0 = in the LSDB but not reachable from this router
	Parent   string
	Stubs    []string
}

type NetMapFact struct{ Key, Value string }

// NetMap is a server-laid-out radial map: this router in the centre, one ring per hop.
type NetMap struct {
	Title, Summary, Description string
	Nodes                       []NetMapNode
	Edges                       []NetMapEdge
	Rings                       []NetMapRing
	Beyond                      int     // ring holding everything whose hop count is unknown
	Gap                         float64 // distance between rings
	ViewX, ViewY, ViewW, ViewH  float64
}

type NetMapNode struct {
	ID, Kind, Edge, Name, Addr string // Kind: self, router, host or group; Edge: known, tunnel or unknown
	Ring                       int
	X, Y, Size                 float64
	Facts                      []NetMapFact
	Href                       string
	Label                      NetMapLabel
	// Shape box for rect-drawn kinds (self, router, group); hosts use X, Y and Size.
	ShapeX, ShapeY, ShapeW, ShapeH, ShapeRX float64
	Tooltip                                 string
}

// NetMapLabel places the two label lines: radial for leaves, below the shape otherwise.
type NetMapLabel struct {
	Transform string
	X, Y1, Y2 float64
	Anchor    string
	Radial    bool
}

type NetMapEdge struct {
	X1, Y1, X2, Y2 float64
	Kind           string
}

type NetMapRing struct {
	R, LabelY float64
	Label     string
	Beyond    bool
}

const (
	netMapGap   = 150.0 // minimum ring spacing
	netMapSpace = 56.0  // minimum arc between neighbouring nodes on a ring
)

type nmNode struct {
	NetMapNode
	parent  *nmNode
	kids    []*nmNode
	need    float64
	angle   float64
	remote  int
	unknown bool
}

type netMapBuilder struct {
	nodes  []*nmNode
	byID   map[string]*nmNode
	byAddr map[netip.Addr]*nmNode
	self   *nmNode
	routes []parsedRoute
}

type parsedRoute struct {
	NetMapRoute
	prefix netip.Prefix
}

// BuildNetMap places every node and returns nil when there is nothing around the router.
func BuildNetMap(in NetMapInput) *NetMap {
	b := &netMapBuilder{byID: map[string]*nmNode{}, byAddr: map[netip.Addr]*nmNode{}}
	selfAddr := in.Self.RouterID
	b.self = b.add(nil, "self", "self", "known", in.Self.Name, selfAddr)
	selfAddrs := map[netip.Addr]bool{}
	for _, a := range append(slices.Clone(in.Self.Addrs), in.Self.RouterID) {
		if ip, ok := parseIP(a); ok {
			selfAddrs[ip] = true
		}
	}
	for _, r := range in.Routes {
		if p, err := netip.ParsePrefix(r.Prefix); err == nil {
			b.routes = append(b.routes, parsedRoute{r, p.Masked()})
		}
	}

	b.addOSPF(in.OSPF)
	tunnels := b.addTunnels(in.Tunnels)
	b.addGateways()
	b.addBGP(in.BGPPeers)
	b.addClients(in.Clients, selfAddrs, tunnels, in.OSPF)

	if len(b.nodes) == 1 {
		return nil
	}
	return b.finish()
}

func parseIP(s string) (netip.Addr, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Addr().Unmap(), true
	}
	a, err := netip.ParseAddr(s)
	return a.WithZone("").Unmap(), err == nil
}

func (b *netMapBuilder) add(parent *nmNode, id, kind, edge, name, addr string) *nmNode {
	n := &nmNode{NetMapNode: NetMapNode{ID: id, Kind: kind, Edge: edge, Name: name, Addr: addr}, parent: parent}
	if parent != nil {
		parent.kids = append(parent.kids, n)
		n.Ring = parent.Ring + 1
		n.unknown = edge == "unknown" || parent.unknown
	}
	b.nodes = append(b.nodes, n)
	b.byID[id] = n
	b.own(addr, n)
	return n
}

func (b *netMapBuilder) own(addr string, n *nmNode) {
	if ip, ok := parseIP(addr); ok {
		if _, taken := b.byAddr[ip]; !taken {
			b.byAddr[ip] = n
		}
	}
}

func (n *nmNode) fact(key, value string) {
	if value != "" {
		n.Facts = append(n.Facts, NetMapFact{key, value})
	}
}

func (b *netMapBuilder) lookup(ip netip.Addr) (parsedRoute, bool) {
	best, bits := parsedRoute{}, -1
	for _, r := range b.routes {
		if r.prefix.Contains(ip) && r.prefix.Bits() > bits {
			best, bits = r, r.prefix.Bits()
		}
	}
	return best, bits >= 0
}

func (b *netMapBuilder) addOSPF(o NetMapOSPF) {
	for _, nb := range o.Neighbors {
		if !strings.HasPrefix(nb.State, "Full") {
			continue
		}
		n := b.byID["ospf:"+nb.RouterID]
		if n == nil {
			addr := nb.Addr
			if addr == "" {
				addr = "router-id"
			}
			n = b.add(b.self, "ospf:"+nb.RouterID, "router", "known", nb.RouterID, addr)
			n.fact("Router-ID", nb.RouterID)
			b.own(nb.RouterID, n)
		}
		n.fact("OSPF neighbor", strings.TrimSpace(nb.Versions+" "+nb.State))
		n.fact("Interface", nb.Iface)
	}
	routers := slices.Clone(o.Routers)
	slices.SortStableFunc(routers, func(a, c NetMapOSPFRouter) int { return a.Hops - c.Hops })
	for _, r := range routers {
		n := b.byID["ospf:"+r.RouterID]
		switch {
		case n != nil:
		case r.Hops == 0:
			n = b.add(b.self, "ospf:"+r.RouterID, "router", "unknown", r.RouterID, "not reachable")
			n.fact("Router-ID", r.RouterID)
		default:
			parent := b.self
			if p := b.byID["ospf:"+r.Parent]; p != nil && r.Parent != "" {
				parent = p
			}
			n = b.add(parent, "ospf:"+r.RouterID, "router", "known", r.RouterID, "OSPF router")
			n.fact("Router-ID", r.RouterID)
			n.Ring = r.Hops
		}
		b.own(r.RouterID, n)
		if r.Hops > 0 {
			n.fact("OSPF hops", strconv.Itoa(r.Hops))
		}
		n.fact("OSPF areas", strings.Join(r.Areas, ", "))
		if len(r.Stubs) > 0 {
			n.fact("Networks", strings.Join(r.Stubs, ", "))
		}
	}
}

type tunnelPrefix struct {
	node   *nmNode
	prefix netip.Prefix
}

func (b *netMapBuilder) addTunnels(list []NetMapTunnel) map[string][]tunnelPrefix {
	byIface := map[string][]tunnelPrefix{}
	for _, t := range list {
		kind := "host"
		var prefixes []netip.Prefix
		for _, s := range t.Prefixes {
			if p, err := netip.ParsePrefix(strings.TrimSpace(s)); err == nil {
				prefixes = append(prefixes, p.Masked())
				if p.Bits() < p.Addr().BitLen() {
					kind = "router"
				}
			}
		}
		addr := t.Addr
		if addr == "" && len(prefixes) > 0 {
			addr = prefixes[0].String()
		}
		n := b.add(b.self, "tun:"+t.ID, kind, "tunnel", t.Name, addr)
		n.fact("Tunnel", strings.TrimSpace(t.Kind+" on "+t.Iface))
		n.Facts = append(n.Facts, t.Facts...)
		for _, p := range prefixes {
			if p.IsSingleIP() {
				b.own(p.Addr().String(), n)
			}
			byIface[t.Iface] = append(byIface[t.Iface], tunnelPrefix{n, p})
		}
		if len(prefixes) == 0 { // e.g. an IPsec VTI: anything routed into the interface is behind it
			byIface[t.Iface] = append(byIface[t.Iface], tunnelPrefix{node: n})
		}
	}
	return byIface
}

func (b *netMapBuilder) addGateways() {
	for _, r := range b.routes {
		if r.prefix.Bits() != 0 {
			continue
		}
		gw, ok := parseIP(r.NextHop)
		if !ok {
			continue
		}
		n := b.byAddr[gw]
		if n == nil {
			n = b.add(b.self, "gw:"+gw.String(), "router", "known", "gateway", gw.String())
		}
		n.fact("Role", "default gateway")
		n.fact("Interface", r.Iface)
	}
}

func (b *netMapBuilder) addBGP(peers []NetMapBGPPeer) {
	for _, p := range peers {
		ip, ok := parseIP(p.Peer)
		if !ok {
			continue
		}
		prefixes := groupDigits(p.Prefixes) + " prefixes"
		peer := b.byAddr[ip]
		if peer == nil {
			if r, found := b.lookup(ip); found {
				if r.NextHop == "On-link" {
					peer = b.add(b.self, "bgp:"+p.Peer, "router", "known", p.Peer, "BGP peer")
				} else if nh, ok := parseIP(r.NextHop); ok && b.byAddr[nh] != nil && r.prefix.Bits() > 0 {
					peer = b.add(b.byAddr[nh], "bgp:"+p.Peer, "router", "known", p.Peer, "BGP peer")
				}
			}
		}
		if peer == nil || peer.unknown {
			// Not placeable: the AS group stands in for the peer.
			g := b.add(b.self, "as:"+p.Peer, "group", "unknown", p.ASN, prefixes)
			g.fact("BGP peer", p.Peer+" · "+p.State)
			continue
		}
		peer.fact("BGP", p.ASN+" · "+p.State)
		g := b.add(peer, "as:"+p.Peer, "group", "unknown", p.ASN, prefixes)
		g.fact("Learned from", p.Peer)
		g.fact("State", p.State)
	}
}

func (b *netMapBuilder) addClients(clients []NetMapClient, selfAddrs map[netip.Addr]bool, tunnels map[string][]tunnelPrefix, o NetMapOSPF) {
	stubOwner := func(ip netip.Addr) *nmNode {
		var best *nmNode
		bits := -1
		for _, r := range o.Routers {
			for _, s := range r.Stubs {
				if p, err := netip.ParsePrefix(s); err == nil && p.Contains(ip) && p.Bits() > bits {
					best, bits = b.byID["ospf:"+r.RouterID], p.Bits()
				}
			}
		}
		return best
	}
	for i, c := range clients {
		ip, ok := parseIP(c.IP)
		if !ok || selfAddrs[ip] {
			continue
		}
		if n := b.byAddr[ip]; n != nil { // a gateway, peer or tunnel endpoint we already drew
			if n.Name == "gateway" || n.Name == ip.String() {
				n.Name = c.Name
			}
			n.fact("Interface", c.Iface)
			n.Facts = append(n.Facts, c.Facts...)
			if n.Href == "" {
				n.Href = c.Href
			}
			continue
		}
		var parent *nmNode
		edge := "known"
		note := ""
		if c.OnLink {
			parent = b.self
		} else if r, found := b.lookup(ip); found {
			tp := tunnelFor(tunnels[r.Iface], ip)
			switch {
			case tp != nil:
				parent, edge = tp, "tunnel"
			case r.prefix.Bits() == 0 || r.Protocol == "BGP":
				if nh, ok := parseIP(r.NextHop); ok && b.byAddr[nh] != nil {
					b.byAddr[nh].remote++
				} else {
					b.self.remote++
				}
				continue
			case r.Protocol == "OSPF" && stubOwner(ip) != nil:
				parent = stubOwner(ip)
			case r.NextHop == "On-link":
				parent, note = b.self, "not in the neighbor cache"
			default:
				if nh, ok := parseIP(r.NextHop); ok {
					parent = b.byAddr[nh]
				}
			}
		}
		if parent == nil {
			b.self.remote++
			continue
		}
		if parent.unknown {
			parent.remote++
			continue
		}
		n := b.add(parent, "host:"+strconv.Itoa(i)+":"+c.IP, "host", edge, c.Name, c.IP)
		if parent.Kind == "host" { // a host behind a host is drawn as a router
			parent.Kind = "router"
		}
		n.fact("Interface", c.Iface)
		n.fact("Note", note)
		n.Facts = append(n.Facts, c.Facts...)
		n.Href = c.Href
	}
}

func tunnelFor(list []tunnelPrefix, ip netip.Addr) *nmNode {
	var best *nmNode
	bits := -1
	for _, t := range list {
		if !t.prefix.IsValid() {
			if best == nil {
				best = t.node
			}
			continue
		}
		if t.prefix.Contains(ip) && t.prefix.Bits() > bits {
			best, bits = t.node, t.prefix.Bits()
		}
	}
	if bits < 0 && len(list) > 1 {
		return nil // several peers on the interface and none claims the address
	}
	return best
}

func (b *netMapBuilder) finish() *NetMap {
	m := &NetMap{Title: "Network map", Gap: netMapGap}
	deepest := 0
	for _, n := range b.nodes {
		if !n.unknown && n.Ring > deepest {
			deepest = n.Ring
		}
	}
	m.Beyond = deepest + 1
	hasUnknown := false
	for _, n := range b.nodes {
		if n.unknown {
			n.Ring = m.Beyond
			hasUnknown = true
		}
		if n.remote > 0 {
			n.fact("Remote endpoints", strconv.Itoa(n.remote))
		}
	}
	if !hasUnknown {
		m.Beyond = deepest
	}
	b.layout(m)

	hosts, routers, beyond := 0, 0, 0
	for _, n := range b.nodes {
		switch {
		case n.unknown:
			beyond++
		case n.Kind == "host":
			hosts++
		case n.Kind == "router":
			routers++
		}
		switch n.Kind {
		case "self":
			n.Size = 24
		case "group":
			n.Size = 11
		case "router":
			n.Size = 9
		default:
			n.Size = 8
		}
		w := 2 * n.Size
		if n.Kind == "group" {
			w = 3.2 * n.Size
			n.ShapeRX = n.Size
		}
		n.ShapeX, n.ShapeY, n.ShapeW, n.ShapeH = round1(n.X-w/2), round1(n.Y-n.Size), round1(w), 2*n.Size
		lines := []string{strings.TrimSpace(n.Name + "  " + n.Addr)}
		for _, f := range n.Facts {
			lines = append(lines, f.Key+": "+f.Value)
		}
		n.Tooltip = strings.Join(lines, "\n")
		b.label(n)
		m.Nodes = append(m.Nodes, n.NetMapNode)
		if n.parent != nil {
			m.Edges = append(m.Edges, NetMapEdge{n.parent.X, n.parent.Y, n.X, n.Y, n.Edge})
		}
	}
	m.Summary = CountNoun(hosts, "host", "hosts") + " · " + CountNoun(routers, "router", "routers")
	if beyond > 0 {
		m.Summary += fmt.Sprintf(" · %d beyond", beyond)
	}
	m.Description = "This router in the centre; each ring is one hop further out. Dashed lines lead to what the router cannot count hops to."
	for i := 1; i <= m.Beyond; i++ {
		label := strconv.Itoa(i) + " hops"
		if i == 1 {
			label = "1 hop"
		}
		isBeyond := hasUnknown && i == m.Beyond
		if isBeyond {
			label = "beyond · hops unknown"
		}
		r := round1(float64(i) * m.Gap)
		m.Rings = append(m.Rings, NetMapRing{R: r, LabelY: -r - 6, Label: label, Beyond: isBeyond})
	}
	b.viewBox(m)
	return m
}

func (b *netMapBuilder) layout(m *NetMap) {
	var need func(n *nmNode) float64
	need = func(n *nmNode) float64 {
		sum := 0.0
		for _, k := range n.kids {
			sum += need(k)
		}
		own := 0.0
		if n.Ring > 0 {
			own = netMapSpace / (float64(n.Ring) * m.Gap)
		}
		n.need = math.Max(own, sum)
		return n.need
	}
	if total := need(b.self); total > 2*math.Pi {
		m.Gap = math.Ceil(m.Gap * total / (2 * math.Pi))
		need(b.self)
	}
	var place func(n *nmNode, a0, a1 float64)
	place = func(n *nmNode, a0, a1 float64) {
		n.angle = (a0 + a1) / 2
		r := float64(n.Ring) * m.Gap
		n.X, n.Y = round1(r*math.Cos(n.angle)), round1(r*math.Sin(n.angle))
		sum := 0.0
		for _, k := range n.kids {
			sum += k.need
		}
		a := a0
		for _, k := range n.kids {
			span := (a1 - a0) * k.need / sum
			place(k, a, a+span)
			a += span
		}
	}
	place(b.self, -math.Pi/2, 1.5*math.Pi)
	b.self.X, b.self.Y = 0, 0
}

func (b *netMapBuilder) label(n *nmNode) {
	switch {
	case n.Kind == "self":
		n.Label = NetMapLabel{X: 0, Y1: -2, Y2: 13, Anchor: "middle"}
	case len(n.kids) == 0:
		deg := n.angle * 180 / math.Pi
		off, anchor := n.Size+7, "start"
		if n.Kind == "group" {
			off = n.Size*1.7 + 7
		}
		if math.Cos(n.angle) < 0 {
			deg += 180
			off, anchor = -off, "end"
		}
		n.Label = NetMapLabel{Radial: true, Transform: fmt.Sprintf("translate(%g %g) rotate(%g)", n.X, n.Y, round1(deg)),
			X: round1(off), Y1: -2, Y2: 11, Anchor: anchor}
	default:
		n.Label = NetMapLabel{X: n.X, Y1: round1(n.Y + n.Size + 14), Y2: round1(n.Y + n.Size + 27), Anchor: "middle"}
	}
}

func (b *netMapBuilder) viewBox(m *NetMap) {
	minX, minY, maxX, maxY := -40.0, -40.0, 40.0, 40.0
	grow := func(x, y float64) {
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	for _, n := range b.nodes {
		text := float64(max(len(n.Name), len(n.Addr))) * 7.5
		if n.Label.Radial {
			ext := n.Size + 10 + text
			grow(n.X+ext*math.Cos(n.angle), n.Y+ext*math.Sin(n.angle))
		} else {
			grow(n.X-text/2, n.Y-n.Size)
			grow(n.X+text/2, n.Label.Y2+4)
		}
		grow(n.X, n.Y)
	}
	const pad = 24
	m.ViewX, m.ViewY = round1(minX-pad), round1(minY-pad)
	m.ViewW, m.ViewH = round1(maxX-minX+2*pad), round1(maxY-minY+2*pad)
}

// ViewBox is the SVG viewBox that shows the whole map.
func (m *NetMap) ViewBox() string {
	return fmt.Sprintf("%g %g %g %g", m.ViewX, m.ViewY, m.ViewW, m.ViewH)
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
