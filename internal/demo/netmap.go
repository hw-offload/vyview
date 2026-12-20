package demo

import (
	"cmp"
	"fmt"
	"math"
	"net"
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
	Flows    []NetMapFlow // conntrack entries; Src opened the connection
}

// NetMapFlow is one connection between two addresses, Src being the side that opened it.
type NetMapFlow struct {
	Src, Dst string
	Bytes    uint64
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

// NetMap is laid out by the server: this router on the left, a box of hosts per
// interface (or per router they sit behind) in the middle, and gateways, peers
// and tunnels on the right. Arrows are the flows between them.
type NetMap struct {
	Title, Summary, Description string
	Nodes                       []NetMapNode
	Edges                       []NetMapEdge
	Boxes                       []NetMapBox
	Flows                       []NetMapFlowEdge
	ViewX, ViewY, ViewW, ViewH  float64
}

// NetMapBox holds the hosts of one interface, or of the router they sit behind.
type NetMapBox struct {
	Label, Detail          string
	X, Y, W, H             float64
	TextY, LabelX, DetailX float64
}

// NetMapFlowEdge is every flow between two nodes merged into one arrow.
type NetMapFlowEdge struct {
	From, To, D, Title string
	Width              float64
}

type NetMapNode struct {
	ID, Kind, Edge, Name, Addr string // Kind: self, router, host, group or multicast; Edge: known, tunnel or unknown
	Ring                       int
	X, Y, Size                 float64
	Facts                      []NetMapFact
	Href                       string
	Label                      NetMapLabel
	// Shape box for rect-drawn kinds (self, router, group); hosts use X, Y and Size.
	ShapeX, ShapeY, ShapeW, ShapeH, ShapeRX float64
	Tooltip                                 string
}

// NetMapLabel places the two label lines below the shape.
type NetMapLabel struct {
	X, Y1, Y2 float64
}

type NetMapEdge struct {
	X1, Y1, X2, Y2 float64
	Kind           string
}

const (
	nmSelfX   = 80.0  // this router
	nmBoxX    = 230.0 // left edge of the host boxes
	nmCol     = 135.0 // host spacing inside a box
	nmRow     = 78.0
	nmPerRow  = 4
	nmPad     = 10.0
	nmHead    = 40.0 // box heading above the first row
	nmBoxGap  = 26.0
	nmRightDX = 140.0 // right column, from the boxes' right edge
	nmRightDY = 64.0
	nmDepthDX = 150.0 // a router behind a router sits one step further right
)

type nmNode struct {
	NetMapNode
	parent  *nmNode
	kids    []*nmNode
	iface   string
	remote  int
	unknown bool
}

type netMapBuilder struct {
	nodes     []*nmNode
	byID      map[string]*nmNode
	byAddr    map[netip.Addr]*nmNode
	self      *nmNode
	routes    []parsedRoute
	selfAddrs map[netip.Addr]bool
	tunnels   map[string][]tunnelPrefix
	mcast     *nmNode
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
	b.selfAddrs = selfAddrs
	b.tunnels = b.addTunnels(in.Tunnels)
	b.addGateways()
	b.addBGP(in.BGPPeers)
	b.addClients(in.Clients, selfAddrs, b.tunnels, in.OSPF)

	if len(b.nodes) == 1 {
		return nil
	}
	flows := b.flows(in.Flows)
	return b.finish(flows)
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
		n.iface = t.Iface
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
		iface := c.Iface
		if c.OnLink {
			parent = b.self
		} else if r, found := b.lookup(ip); found {
			if iface == "" || iface == "routed" {
				iface = r.Iface
			}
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
		n.iface = iface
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

// flows merges conntrack entries into one arrow per pair of drawn nodes.
func (b *netMapBuilder) flows(list []NetMapFlow) []*nmFlow {
	byPair := map[[2]*nmNode]*nmFlow{}
	var out []*nmFlow
	for _, f := range list {
		from, to := b.endpoint(f.Src), b.endpoint(f.Dst)
		if from == nil || to == nil || from == to {
			continue
		}
		key := [2]*nmNode{from, to}
		e := byPair[key]
		if e == nil {
			e = &nmFlow{from: from, to: to}
			byPair[key] = e
			out = append(out, e)
		}
		e.bytes += f.Bytes
		e.count++
	}
	return out
}

type nmFlow struct {
	from, to *nmNode
	bytes    uint64
	count    int
}

// endpoint finds the drawn node an address belongs to: the node itself, the
// router, one multicast node, or whatever the route to it leads to.
func (b *netMapBuilder) endpoint(s string) *nmNode {
	ip, ok := parseIP(hostOnly(s))
	if !ok {
		return nil
	}
	switch {
	case b.selfAddrs[ip]:
		return b.self
	case b.byAddr[ip] != nil:
		return b.byAddr[ip]
	case ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		if b.mcast == nil {
			b.mcast = &nmNode{NetMapNode: NetMapNode{ID: "multicast", Kind: "multicast", Edge: "known", Name: "multicast"}, parent: b.self}
			b.nodes = append(b.nodes, b.mcast)
		}
		if !strings.Contains(b.mcast.Addr, ip.String()) && strings.Count(b.mcast.Addr, "·") < 2 {
			b.mcast.Addr = strings.TrimPrefix(b.mcast.Addr+" · "+ip.String(), " · ")
		}
		return b.mcast
	}
	r, found := b.lookup(ip)
	if !found {
		return nil
	}
	if tp := tunnelFor(b.tunnels[r.Iface], ip); tp != nil {
		return tp
	}
	if nh, ok := parseIP(r.NextHop); ok {
		return b.byAddr[nh]
	}
	return nil
}

func hostOnly(s string) string {
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return s
}

func (b *netMapBuilder) finish(flows []*nmFlow) *NetMap {
	m := &NetMap{Title: "Host map"}
	for _, n := range b.nodes {
		if n.remote > 0 {
			n.fact("Remote endpoints", strconv.Itoa(n.remote))
		}
		switch n.Kind {
		case "self":
			n.Size = 24
		case "group", "multicast":
			n.Size = 11
		case "router":
			n.Size = 9
		default:
			n.Size = 8
		}
	}
	b.layout(m)

	hosts, routers := 0, 0
	for _, n := range b.nodes {
		switch n.Kind {
		case "host":
			hosts++
		case "router":
			routers++
		}
		w := 2 * n.Size
		if n.Kind == "group" || n.Kind == "multicast" {
			w = 3.2 * n.Size
			n.ShapeRX = n.Size
		}
		n.ShapeX, n.ShapeY, n.ShapeW, n.ShapeH = round1(n.X-w/2), round1(n.Y-n.Size), round1(w), 2*n.Size
		lines := []string{strings.TrimSpace(n.Name + "  " + n.Addr)}
		for _, f := range n.Facts {
			lines = append(lines, f.Key+": "+f.Value)
		}
		n.Tooltip = strings.Join(lines, "\n")
		n.Label = NetMapLabel{X: n.X, Y1: round1(n.Y + n.Size + 14), Y2: round1(n.Y + n.Size + 27)}
		m.Nodes = append(m.Nodes, n.NetMapNode)
	}
	b.drawFlows(m, flows)
	m.Summary = CountNoun(hosts, "host", "hosts") + " · " + CountNoun(routers, "router", "routers")
	if len(m.Flows) > 0 {
		m.Summary += " · " + CountNoun(len(m.Flows), "arrow", "arrows")
	}
	m.Description = "This router on the left; hosts in a box per interface, or per router they sit behind; gateways, peers and tunnels on the right. Each arrow points from the side that opened the connections; its width is bytes."
	b.viewBox(m)
	return m
}

// layout places the router left, the host boxes in the middle and every
// router, peer, tunnel and the multicast node in the right column.
func (b *netMapBuilder) layout(m *NetMap) {
	type group struct {
		label, detail string
		parent        *nmNode
		hosts         []*nmNode
	}
	var groups []*group
	byKey := map[string]*group{}
	var right []*nmNode
	for _, n := range b.nodes {
		switch {
		case n == b.self:
			continue
		case n.Kind != "host":
			right = append(right, n)
			continue
		}
		key, label := "if:"+n.iface, cmp.Or(n.iface, "on-link")
		if n.parent != b.self {
			key, label = "via:"+n.parent.ID, "via "+n.parent.Name
		}
		g := byKey[key]
		if g == nil {
			g = &group{label: label}
			if n.parent != b.self {
				g.parent = n.parent
			}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.hosts = append(g.hosts, n)
	}
	// The right column is a tree walk: gateways first, each router directly
	// under the one it sits behind and one step further right, multicast last.
	isRight := map[*nmNode]bool{}
	for _, n := range right {
		isRight[n] = true
	}
	gatewayFirst := func(list []*nmNode) []*nmNode {
		out := slices.Clone(list)
		slices.SortStableFunc(out, func(a, c *nmNode) int {
			role := func(n *nmNode) int {
				if slices.ContainsFunc(n.Facts, func(f NetMapFact) bool { return f.Key == "Role" }) {
					return 0
				}
				return 1
			}
			return role(a) - role(c)
		})
		return out
	}
	depth := map[*nmNode]int{}
	var ordered []*nmNode
	var walk func(n *nmNode, d int)
	walk = func(n *nmNode, d int) {
		for _, k := range gatewayFirst(n.kids) {
			if isRight[k] {
				depth[k] = d
				ordered = append(ordered, k)
				walk(k, d+1)
			} else {
				walk(k, d)
			}
		}
	}
	walk(b.self, 0)
	if b.mcast != nil {
		ordered = append(ordered, b.mcast)
	}
	right = ordered

	boxW := nmPerRow*nmCol + 2*nmPad
	y := 0.0
	for _, g := range groups {
		rows := (len(g.hosts) + nmPerRow - 1) / nmPerRow
		h := nmHead + float64(rows)*nmRow
		box := NetMapBox{Label: g.label, X: nmBoxX, Y: y, W: boxW, H: h, TextY: y + 18, LabelX: nmBoxX + 10, DetailX: nmBoxX + boxW - 10}
		var subnets []string
		for _, r := range b.routes {
			if g.parent == nil && r.Iface == g.label && r.Protocol == "CONNECTED" && r.prefix.Bits() > 0 {
				subnets = append(subnets, r.Prefix)
			}
		}
		box.Detail = strings.TrimPrefix(strings.Join(subnets, ", ")+" · "+CountNoun(len(g.hosts), "host", "hosts"), " · ")
		for i, n := range g.hosts {
			n.X = round1(nmBoxX + nmPad + nmCol/2 + float64(i%nmPerRow)*nmCol)
			n.Y = round1(y + nmHead + 12 + float64(i/nmPerRow)*nmRow)
		}
		m.Boxes = append(m.Boxes, box)
		y += h + nmBoxGap
	}
	boxesH := max(y-nmBoxGap, 0)
	rightX := nmBoxX + boxW + nmRightDX
	rightH := float64(max(len(right)-1, 0)) * nmRightDY
	top := max((boxesH-rightH)/2, 20)
	for i, n := range right {
		n.X, n.Y = rightX+float64(depth[n])*nmDepthDX, round1(top+float64(i)*nmRightDY)
	}
	b.self.X, b.self.Y = nmSelfX, round1(max(boxesH, rightH+2*top)/2)
	// Lines only where a box or node hangs behind something other than this router.
	for _, n := range right {
		if n.parent != nil && n.parent != b.self && n.parent.Kind != "host" {
			m.Edges = append(m.Edges, NetMapEdge{n.parent.X, n.parent.Y, n.X, n.Y, n.Edge})
		}
	}
	for i, g := range groups {
		if g.parent != nil {
			bx := m.Boxes[i]
			m.Edges = append(m.Edges, NetMapEdge{g.parent.X, g.parent.Y, bx.X + bx.W, round1(bx.Y + bx.H/2), g.hosts[0].Edge})
		}
	}
}

func (b *netMapBuilder) drawFlows(m *NetMap, flows []*nmFlow) {
	var most uint64
	for _, f := range flows {
		most = max(most, f.bytes)
	}
	slices.SortStableFunc(flows, func(a, c *nmFlow) int { return cmp.Compare(a.bytes, c.bytes) }) // biggest drawn last, on top
	for _, f := range flows {
		width := 1.5
		if most > 0 {
			width = round1(1.2 + 4.8*math.Log1p(float64(f.bytes))/math.Log1p(float64(most)))
		}
		dx, dy := f.to.X-f.from.X, f.to.Y-f.from.Y
		d := math.Hypot(dx, dy)
		if d == 0 {
			continue
		}
		ux, uy := dx/d, dy/d
		r1, r2 := f.from.Size+3, f.to.Size+6
		if f.to.Kind == "group" || f.to.Kind == "multicast" {
			r2 = 1.6*f.to.Size + 6
		}
		x1, y1 := f.from.X+ux*r1, f.from.Y+uy*r1
		x2, y2 := f.to.X-ux*r2, f.to.Y-uy*r2
		cx, cy := (x1+x2)/2-dy*0.12, (y1+y2)/2+dx*0.12
		title := f.from.Name + " → " + flowTarget(f.to) + ": "
		if f.bytes > 0 {
			title += trafficBytes(f.bytes) + " in "
		}
		title += CountNoun(f.count, "flow", "flows")
		m.Flows = append(m.Flows, NetMapFlowEdge{From: f.from.ID, To: f.to.ID, Width: width, Title: title,
			D: fmt.Sprintf("M%g %g Q%g %g %g %g", round1(x1), round1(y1), round1(cx), round1(cy), round1(x2), round1(y2))})
	}
}

func flowTarget(n *nmNode) string {
	if slices.ContainsFunc(n.Facts, func(f NetMapFact) bool { return f.Key == "Role" && f.Value == "default gateway" }) {
		return n.Name + " (Internet)"
	}
	return n.Name
}

func (b *netMapBuilder) viewBox(m *NetMap) {
	minX, minY, maxX, maxY := 0.0, 0.0, 0.0, 0.0
	grow := func(x, y float64) {
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	for _, n := range b.nodes {
		text := float64(max(len(n.Name), len(n.Addr))) * 7.5
		grow(n.X-text/2, n.Y-n.Size)
		grow(n.X+text/2, n.Label.Y2+4)
	}
	for _, bx := range m.Boxes {
		grow(bx.X, bx.Y)
		grow(bx.X+bx.W, bx.Y+bx.H)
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
