package live

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/containers"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/diag"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/routing"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/vyosconfig"
	"github.com/hw-offload/vyview/internal/wan"
)

// statfs is replaced in tests; it reads filesystem usage without a shell.
var statfs = syscall.Statfs

// overviewDiskPaths are the mounts whose exhaustion silently breaks logging,
// DHCP leases and config saves.
var overviewDiskPaths = []string{"/", "/config", "/var/log"}

// clusterInputs is every source the Overview cards read. Optional sources stay
// nil when they are not configured or could not be read, and their card is
// omitted rather than shown as zero.
type clusterInputs struct {
	now  time.Time
	snap ring.Snapshot
	live bool // snap is a current sample
	wan  *collect.Interface
	diag diag.Snapshot

	checksOff bool            // WAN network checks are disabled
	public    *wan.PublicIP   // last public IPv4 lookup from the WAN page, nil when never run
	publicAt  time.Time       // when that lookup finished
	addrAge   addrObservation // WAN IPv4 address, observed in memory
	publicAge addrObservation // public IPv4, observed at each cached lookup
	lease     *wan.DHCPLease
	leaseNote string // why the lease file could not be used

	speed            *ring.SpeedPoint
	baseDown, baseUp float64
	baseRuns         int

	talker *demo.Talker
	optics []probe.ModuleInfo

	dhcpConfigured bool
	leasesReadable bool
	leases         *demo.HostLeases // IPv6 and EUI-64 counts for the DHCP pools card
	pools          []services.DHCPPool
	svc            *services.Snapshot
	pods           *containers.Snapshot

	firewallConfigured bool
	nft                *probe.NftSnapshot
	dropRate           float64
	hasDropRate        bool
	conntrack          *probe.ConntrackSnapshot
	firewallLog        *demo.Vital

	wg                *probe.WGSnapshot
	routingConfigured bool
	routing           *routing.Snapshot
	qdiscs            []probe.Qdisc
	qosDropRate       float64
	hasQoSDropRate    bool

	disks []diskUsage
}

// addrObservation is how long vyview has seen the same address. Since is a
// lower bound unless Changed, because vyview keeps no history across restarts.
type addrObservation struct {
	Since   time.Time
	Changed bool
}

type seenAddr struct {
	addr string
	obs  addrObservation
}

// observeAddr records addr under key and reports when it was first seen.
func (p *Provider) observeAddr(key, addr string, at time.Time) addrObservation {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.addrSeen == nil {
		p.addrSeen = make(map[string]seenAddr)
	}
	prev, ok := p.addrSeen[key]
	switch {
	case !ok:
		prev = seenAddr{addr: addr, obs: addrObservation{Since: at}}
	case prev.addr != addr:
		prev = seenAddr{addr: addr, obs: addrObservation{Since: at, Changed: true}}
	}
	p.addrSeen[key] = prev
	return prev.obs
}

// wanIdentityInputs reads the WAN page's cached public-IP lookup and the
// dhclient lease file. It never starts a lookup.
func (p *Provider) wanIdentityInputs(in *clusterInputs) {
	if p.WAN == nil {
		in.checksOff = true
	} else if v, at, ok := p.WAN.Cached(); ok {
		in.public, in.publicAt = &v.PublicV4, at
		if v.PublicV4.Addr != "" {
			in.publicAge = p.observeAddr("public4", v.PublicV4.Addr, at)
		}
	}
	if in.wan == nil || !in.live {
		return
	}
	addr := firstAddrOfScope(in.wan.Addresses, "IPv4")
	if addr == nil {
		return
	}
	ip4 := strings.Split(addr.CIDR, "/")[0]
	in.addrAge = p.observeAddr("wan4", in.wan.Name+" "+ip4, in.now)
	if !strings.HasPrefix(addr.Meta, "DHCP") {
		return
	}
	path, ok := wan.DHClientLeasesPath(in.wan.Name)
	if !ok || p.ConfigRoot == nil {
		in.leaseNote = "no dhclient lease file"
		return
	}
	data, err := fs.ReadFile(p.ConfigRoot, path)
	if err != nil {
		in.leaseNote = "no dhclient lease file"
		return
	}
	switch l, ok := wan.ParseDHClientLeases(data); {
	case !ok:
		in.leaseNote = "lease file has no complete lease"
	case l.Address != ip4:
		in.leaseNote = "lease file is for another address"
	default:
		in.lease = &l
	}
}

type diskUsage struct {
	Path               string
	Used, Size         uint64
	FreeInodes, Inodes uint64
}

func (d diskUsage) pct() float64 { return 100 * float64(d.Used) / float64(d.Size) }

func (d diskUsage) capacityDetail(count func(uint64) string) string {
	detail := fmt.Sprintf("%s used of %s", formatBytes(d.Used), formatBytes(d.Size))
	if d.Inodes > 0 && d.FreeInodes <= d.Inodes {
		detail += fmt.Sprintf(" · %s of %s inodes free", count(d.FreeInodes), count(d.Inodes))
	}
	return detail
}

type counterSample struct {
	total   uint64
	at      time.Time
	rate    float64
	hasRate bool
}

// counterRate turns a cumulative counter into a per-second rate between the
// Overview reads that saw it change. Its sources are cached for several seconds,
// so an unchanged total keeps the last rate for a while instead of reading as
// zero. A counter that went backwards was reset, so it has no rate.
func (p *Provider) counterRate(key string, total uint64, now time.Time) (float64, bool) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.counterPrev == nil {
		p.counterPrev = make(map[string]counterSample)
	}
	prev, ok := p.counterPrev[key]
	dt := now.Sub(prev.at).Seconds()
	if ok && total == prev.total && dt < 30 {
		return prev.rate, prev.hasRate
	}
	next := counterSample{total: total, at: now}
	if ok && total >= prev.total && dt >= 1 && dt <= 10*60 {
		next.rate, next.hasRate = float64(total-prev.total)/dt, true
	}
	p.counterPrev[key] = next
	return next.rate, next.hasRate
}

// overviewClusters reads cached or in-memory sources only, so opening the
// Overview never triggers a network check.
func (p *Provider) overviewClusters(ctx context.Context, o *demo.Overview, snap ring.Snapshot, live bool, wanIface *collect.Interface, d diag.Snapshot, cfg vyosconfig.Snapshot) []demo.VitalGroup {
	now := time.Now()
	in := clusterInputs{now: now, snap: snap, live: live, wan: wanIface, diag: d, speed: p.storedSpeed()}
	p.wanIdentityInputs(&in)
	in.baseDown, in.baseUp, in.baseRuns = p.store.SpeedBaseline(24)
	if len(o.Talkers) > 0 {
		in.talker = &o.Talkers[0]
	}
	if v, ok := demo.FirewallLogVital(*o); ok {
		in.firewallLog = &v
	}
	var svc, fw, protocols *vyosconfig.Node
	if cfg.Root != nil {
		svc, fw, protocols = overviewChild(cfg.Root, "service"), overviewChild(cfg.Root, "firewall"), overviewChild(cfg.Root, "protocols")
	}
	in.firewallConfigured = fw != nil
	if dhcp := overviewChild(svc, "dhcp-server"); dhcp != nil && overviewChild(dhcp, "disable") == nil {
		in.dhcpConfigured = true
		in.pools, in.leasesReadable, _ = p.overviewPools(cfg, dhcp)
		in.leases = p.overviewLeases(cfg, snap, live)
	}
	if p.ServicesFn != nil {
		s := p.loadServicesCached(ctx)
		in.svc = &s
	}
	if pods, ok := p.loadContainersCached(ctx); ok {
		in.pods = &pods
	}
	if nft, ok := p.loadNftCached(ctx); ok {
		in.nft = &nft
		in.dropRate, in.hasDropRate = p.counterRate("nft-drops", nftDropTotal(nft), now)
		if len(nft.Flowtables) > 0 {
			if ct, ok := p.loadConntrackCached(ctx); ok {
				in.conntrack = &ct
			}
		}
	}
	if wg, ok := p.loadWGCached(ctx); ok {
		in.wg = &wg
	}
	if overviewChild(protocols, "bgp") != nil || overviewChild(protocols, "bfd") != nil {
		in.routingConfigured = true
		if r, ok := p.loadRoutingCached(ctx); ok {
			in.routing = &r
		}
	}
	if qd, ok := p.loadQdiscsCached(ctx); ok {
		in.qdiscs = shaperQdiscs(qd)
		if len(in.qdiscs) > 0 {
			var drops uint64
			for _, q := range in.qdiscs {
				drops += q.Drops
			}
			in.qosDropRate, in.hasQoSDropRate = p.counterRate("qos-drops", drops, now)
		}
	}
	if live {
		for _, iface := range physicalPorts(snap.Interfaces.Interfaces) {
			if !iface.LinkUp {
				continue
			}
			if m, ok := p.loadModuleCached(ctx, iface.Name); ok && m.HasDOM {
				m.Interface = iface.Name
				in.optics = append(in.optics, m)
			}
		}
		in.disks = readDisks(overviewDiskPaths)
	}
	return demo.Clusters(buildClusterCards(in))
}

func readDisks(paths []string) []diskUsage {
	var out []diskUsage
	seen := map[string]bool{}
	for _, path := range paths {
		var st syscall.Statfs_t
		if statfs(path, &st) != nil || st.Blocks == 0 {
			continue
		}
		id := fmt.Sprint(st.Fsid)
		if seen[id] {
			continue
		}
		seen[id] = true
		if st.Bsize <= 0 {
			continue
		}
		bs := uint64(st.Bsize)
		var usedBlocks uint64
		if st.Blocks > st.Bfree {
			usedBlocks = st.Blocks - st.Bfree
		}
		out = append(out, diskUsage{Path: path, Size: st.Blocks * bs, Used: usedBlocks * bs, FreeInodes: st.Ffree, Inodes: st.Files})
	}
	return out
}

func physicalPorts(ifaces []collect.Interface) []collect.Interface {
	var out []collect.Interface
	for _, iface := range ifaces {
		if iface.Kind == "Ethernet" && iface.InfoKind == "" && iface.VLANID == 0 && !iface.KernelInternal {
			out = append(out, iface)
		}
	}
	return out
}

func shaperQdiscs(all []probe.Qdisc) []probe.Qdisc {
	var out []probe.Qdisc
	for _, q := range all {
		switch q.Kind {
		case "cake", "htb", "hfsc", "tbf":
			if q.Root {
				out = append(out, q)
			}
		}
	}
	return out
}

func nftDropTotal(nft probe.NftSnapshot) uint64 {
	var total uint64
	for _, r := range nft.Rules {
		if r.Table == "vyos_filter" && (r.Verdict == "drop" || r.Verdict == "reject") {
			total += r.Packets
		}
	}
	return total
}

func buildClusterCards(in clusterInputs) map[string][]demo.Vital {
	cards := map[string][]demo.Vital{}
	add := func(cluster string, v demo.Vital) { cards[cluster] = append(cards[cluster], v) }
	snap := in.snap

	// WAN & internet
	add(demo.ClusterWAN, wanLinkVital(in))
	if v, ok := wanIdentityVital(in); ok {
		add(demo.ClusterWAN, v)
	}
	if v, ok := dhcpLeaseVital(in); ok {
		add(demo.ClusterWAN, v)
	}
	if in.live {
		add(demo.ClusterWAN, defaultRouteVital(snap.Interfaces))
	}
	add(demo.ClusterWAN, reachabilityVital(in.diag))
	if v, ok := wanLoadVital(in); ok {
		add(demo.ClusterWAN, v)
	}
	if v, ok := speedVital(in); ok {
		add(demo.ClusterWAN, v)
	}

	// Interfaces & LAN
	if in.live {
		if v, ok := faultsVital(snap); ok {
			add(demo.ClusterLAN, v)
		}
		if v, ok := lanHostsVital(snap.Interfaces.Neighbors); ok {
			add(demo.ClusterLAN, v)
		}
	}
	if t := in.talker; t != nil {
		add(demo.ClusterLAN, demo.Vital{ID: demo.CardTopTalker, Title: "Top talker", Icon: "icon-clients", Value: t.Name,
			Detail: "RX " + t.Received + " · TX " + t.Sent, Status: "ok", Link: "host:" + t.ID})
	}
	if v, ok := opticsVital(in.optics); ok {
		add(demo.ClusterLAN, v)
	}

	// Network services
	if dns := in.diag.DNS; in.diag.HasRun && dns.HasData {
		v := demo.Vital{ID: demo.CardDNS, Title: "DNS", Icon: "icon-tree", Path: "/diagnostics", Status: "ok", Detail: dns.Target}
		if dns.Reachable {
			v.Value = fmt.Sprintf("%.0f\u00a0ms", dns.AvgMS)
		} else {
			v.Value, v.Status = "Not answering", "critical"
		}
		add(demo.ClusterServices, v)
	}
	if v, ok := poolsVital(in); ok {
		add(demo.ClusterServices, v)
	}
	if in.svc != nil {
		if v, ok := ntpVital(in.svc.Chrony); ok {
			add(demo.ClusterServices, v)
		}
		if v, ok := daemonsVital(in.svc.Units); ok {
			add(demo.ClusterServices, v)
		}
	}
	if v, ok := containersVital(in.pods); ok {
		add(demo.ClusterServices, v)
	}

	// Security & firewall
	if in.nft != nil {
		add(demo.ClusterSecurity, firewallVital(*in.nft, in.firewallConfigured))
		if in.firewallConfigured {
			add(demo.ClusterSecurity, dropsVital(*in.nft, in.dropRate, in.hasDropRate))
		}
	}
	if ct := snap.System.Conntrack; in.live && ct != nil && ct.Max > 0 {
		pct := 100 * float64(ct.Count) / float64(ct.Max)
		add(demo.ClusterSecurity, demo.Vital{ID: demo.CardConntrack, Title: "Conntrack", Icon: "icon-connections",
			Value:  fmt.Sprintf("%.0f\u00a0%%", pct),
			Detail: fmt.Sprintf("%s of %s tracked flows", formatCompact(ct.Count), formatCompact(ct.Max)),
			Status: threshold(pct, 80, 90), Path: "/conntrack", Fallback: "/system"})
	}
	if ct := in.conntrack; ct != nil && ct.Total > 0 {
		// ParseConntrack counts hardware-offloaded flows inside ct.Offloaded too,
		// so ct.Offloaded is already the total fast-path flow count.
		fastPath := min(ct.Offloaded, ct.Total)
		pct := 100 * float64(fastPath) / float64(ct.Total)
		add(demo.ClusterSecurity, demo.Vital{ID: demo.CardOffload, Title: "Offload", Icon: "icon-acceleration",
			Value:  fmt.Sprintf("%.0f\u00a0%%", pct),
			Detail: fmt.Sprintf("%d of %d flows on the fast path", fastPath, ct.Total),
			Status: "ok", Path: "/dataplane", Fallback: "/conntrack"})
	}
	if in.firewallLog != nil {
		add(demo.ClusterSecurity, *in.firewallLog)
	}

	// Tunnels & routing
	if v, ok := wireguardVital(in.wg); ok {
		add(demo.ClusterTunnels, v)
	}
	if in.routingConfigured && in.routing != nil {
		if v, ok := routingVital(*in.routing); ok {
			add(demo.ClusterTunnels, v)
		}
	}
	if len(in.qdiscs) > 0 {
		v := demo.Vital{ID: demo.CardQoS, Title: "QoS", Icon: "icon-qos", Path: "/qos", Status: "ok", Value: "No drops"}
		devs := make([]string, 0, len(in.qdiscs))
		for _, q := range in.qdiscs {
			devs = append(devs, q.Kind+" on "+q.Dev)
		}
		v.Detail = strings.Join(devs, " · ")
		switch {
		case in.hasQoSDropRate && in.qosDropRate > 0:
			v.Value, v.Status = formatPps(in.qosDropRate)+" dropped", "info"
		case !in.hasQoSDropRate:
			v.Value = "Shaping"
		}
		add(demo.ClusterTunnels, v)
	}

	// System & hardware
	if in.live {
		for _, v := range systemVitals(snap, in.disks) {
			add(demo.ClusterSystem, v)
		}
	}
	return cards
}

func threshold(v, warn, crit float64) string {
	switch {
	case v >= crit:
		return "critical"
	case v >= warn:
		return "warning"
	}
	return "ok"
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func wanLinkVital(in clusterInputs) demo.Vital {
	v := demo.Vital{ID: demo.CardWANLink, Title: "WAN link", Icon: "icon-internet", Path: "/internet", Status: "ok"}
	iface := in.wan
	if iface == nil {
		v.Value, v.Status = "Unknown", "unknown"
		v.Detail = "No current default route names a WAN interface."
		if !in.live {
			v.Detail = "Waiting for a current router sample."
		}
		return v
	}
	parts := []string{iface.Name}
	if iface.SpeedMbps > 0 {
		parts = append(parts, formatSpeedShort(iface.SpeedMbps))
	}
	if !iface.LinkUp {
		v.Value, v.Status = "Down", "critical"
		v.Detail = strings.Join(append(parts, "link down"), " · ")
		return v
	}
	v.Value = "Up"
	if firstAddrOfScope(iface.Addresses, "IPv4") == nil {
		v.Status = "warning"
		parts = append(parts, "no IPv4 address")
	}
	v.Detail = strings.Join(parts, " · ")
	return v
}

// wanIdentityVital compares the WAN interface address with the public IPv4
// the WAN page last saw, so CGNAT and upstream NAT show without a lookup.
func wanIdentityVital(in clusterInputs) (demo.Vital, bool) {
	if in.wan == nil {
		return demo.Vital{}, false
	}
	addr := firstAddrOfScope(in.wan.Addresses, "IPv4")
	if addr == nil {
		return demo.Vital{}, false
	}
	ip4 := strings.Split(addr.CIDR, "/")[0]
	v := demo.Vital{ID: demo.CardWANIdentity, Title: "WAN identity", Icon: "icon-internet", Path: "/internet", Status: "ok", Value: ip4}
	local := in.wan.Name + " " + ip4
	public := ""
	if in.public != nil {
		public = in.public.Addr
	}
	if public != "" {
		v.Value = public
	}
	var parts []string
	ip, _ := netip.ParseAddr(ip4)
	switch {
	case wan.IsSharedAddr(ip):
		parts, v.Status = append(parts, "CGNAT · "+local), "info"
	case ip.IsPrivate():
		parts, v.Status = append(parts, "upstream NAT · "+local), "info"
	case public != "" && public != ip4:
		parts, v.Status = append(parts, "upstream NAT · "+local), "info"
	case public != "":
		parts = append(parts, "matches "+in.wan.Name+" · no NAT")
	default:
		parts = append(parts, in.wan.Name+" address")
	}
	switch {
	case in.checksOff:
		parts = append(parts, "public IP checks off")
	case in.public == nil:
		parts = append(parts, "public IP not checked yet")
	case public == "":
		parts = append(parts, "public IP lookup failed")
	default:
		parts = append(parts, "checked "+formatAgeSec(int64(in.now.Sub(in.publicAt).Seconds())))
	}
	recent := func(o addrObservation) bool { return o.Changed && in.now.Sub(o.Since) < time.Hour }
	switch o := in.addrAge; {
	case o.Changed:
		parts = append(parts, "address changed "+formatAgeSec(int64(in.now.Sub(o.Since).Seconds())))
	case !o.Since.IsZero() && in.now.Sub(o.Since) >= time.Minute:
		parts = append(parts, "unchanged ≥\u00a0"+shortSpan(in.now.Sub(o.Since)))
	}
	if in.publicAge.Changed && public != "" {
		parts = append(parts, "public IP changed "+formatAgeSec(int64(in.now.Sub(in.publicAge.Since).Seconds())))
	}
	if recent(in.addrAge) || recent(in.publicAge) {
		v.Status = "info"
	}
	if v6 := firstAddrOfScope(in.wan.Addresses, "IPv6 GUA"); v6 != nil {
		parts = append(parts, "IPv6 "+strings.Split(v6.CIDR, "/")[0])
	}
	v.Detail = strings.Join(parts, " · ")
	return v, true
}

// dhcpLeaseVital counts down to T1 from dhclient's lease file. Without it,
// the kernel's remaining lifetime is all that is known.
func dhcpLeaseVital(in clusterInputs) (demo.Vital, bool) {
	if in.wan == nil {
		return demo.Vital{}, false
	}
	addr := firstAddrOfScope(in.wan.Addresses, "IPv4")
	if addr == nil {
		return demo.Vital{}, false
	}
	left, dhcp := strings.CutPrefix(addr.Meta, "DHCP · ")
	if !dhcp {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardDHCPLease, Title: "DHCP lease", Icon: "icon-clock", Link: "iface:" + in.wan.Name, Status: "ok"}
	l := in.lease
	if l == nil {
		note := in.leaseNote
		if note == "" {
			note = "no dhclient lease file"
		}
		v.Value = left + " left"
		v.Detail = in.wan.Name + " · renewal time unavailable: " + note
		return v, true
	}
	until := func(t time.Time) string { return "in " + shortSpan(t.Sub(in.now)) }
	since := func(t time.Time) string { return formatAgeSec(int64(in.now.Sub(t).Seconds())) }
	var parts []string
	switch {
	case !l.Expire.IsZero() && !in.now.Before(l.Expire):
		v.Value, v.Status = "Expired", "critical"
		parts = append(parts, "expired "+since(l.Expire))
	case !l.Rebind.IsZero() && !in.now.Before(l.Rebind):
		v.Value, v.Status = "Rebinding", "critical"
		parts = append(parts, "T2 passed "+since(l.Rebind))
	case !l.Renew.IsZero() && in.now.Sub(l.Renew) > time.Minute:
		v.Value, v.Status = "Renewal overdue", "warning"
		parts = append(parts, "T1 passed "+since(l.Renew))
	case !l.Renew.IsZero():
		v.Value = "Renews " + until(l.Renew)
	default:
		v.Value = left + " left"
	}
	if !l.Rebind.IsZero() && in.now.Before(l.Rebind) {
		parts = append(parts, "rebind "+until(l.Rebind))
	}
	if !l.Expire.IsZero() && in.now.Before(l.Expire) {
		parts = append(parts, "expires "+until(l.Expire))
	}
	if ob := l.Obtained(); !ob.IsZero() {
		parts = append(parts, shortSpan(l.LeaseTime)+" lease obtained "+since(ob))
	}
	v.Detail = strings.Join(parts, " · ")
	return v, true
}

// shortSpan renders a positive duration in its largest whole unit.
func shortSpan(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return strings.TrimSuffix(formatAgeSec(int64(d.Seconds())), " ago")
}

func defaultRouteVital(ifs collect.InterfaceSnapshot) demo.Vital {
	v := demo.Vital{ID: demo.CardDefaultRoute, Title: "Default route", Icon: "icon-routing", Path: "/routing", Fallback: "/internet", Status: "ok"}
	route := func(r *collect.DefaultRoute) string {
		if r.Gateway == "" {
			return r.IfName
		}
		return r.IfName + " via " + r.Gateway
	}
	v4, v6 := ifs.DefaultRoute, ifs.DefaultRoute6
	switch {
	case v4 == nil && v6 == nil:
		v.Value, v.Status, v.Detail = "None", "critical", "No IPv4 or IPv6 default route installed."
		return v
	case v4 == nil:
		v.Value, v.Status, v.Detail = "IPv6 only", "warning", "No IPv4 default route · IPv6 via "+route(v6)
	case v6 == nil:
		v.Value, v.Detail = "IPv4 only", route(v4)
	default:
		v.Value, v.Detail = "IPv4 + IPv6", route(v4)+" · IPv6 via "+route(v6)
	}
	return v
}

func reachabilityVital(d diag.Snapshot) demo.Vital {
	v := demo.Vital{ID: demo.CardReachability, Title: "Reachability", Icon: "icon-diagnostics", Path: "/diagnostics", Status: "ok"}
	r := d.Upstream
	if !d.HasRun || !r.HasData {
		r = d.Gateway
	}
	if !d.HasRun || !r.HasData {
		v.Value, v.Status, v.Detail = "Not run", "unknown", "Scheduled probes have not reported yet."
		return v
	}
	if !r.Reachable {
		v.Value, v.Status = "Unreachable", "critical"
		v.Detail = strings.TrimSpace(r.Target + " · " + r.Detail)
		return v
	}
	v.Value = fmt.Sprintf("%.0f\u00a0ms", r.AvgMS)
	parts := []string{r.Target}
	if r.MaxMS > r.MinMS {
		parts = append(parts, fmt.Sprintf("%.0f–%.0f\u00a0ms", r.MinMS, r.MaxMS))
	}
	status := threshold(r.AvgMS, 200, 500)
	if r.LossMeasured {
		parts = append(parts, fmt.Sprintf("%.0f\u00a0%% loss", r.LossPct))
		if s := threshold(r.LossPct, 10, 20); severity(s) > severity(status) {
			status = s
		}
	}
	v.Status, v.Detail = status, strings.Join(parts, " · ")
	return v
}

func severity(status string) int {
	switch status {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	}
	return 0
}

func wanLoadVital(in clusterInputs) (demo.Vital, bool) {
	if !in.live || in.wan == nil || !in.wan.LinkUp {
		return demo.Vital{}, false
	}
	r, ok := in.snap.Rates[in.wan.Name]
	if !ok || !r.HasRate {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardWANLoad, Title: "WAN load", Icon: "icon-bandwidth", Path: "/internet", Status: "ok"}
	rates := fmt.Sprintf("RX %s · TX %s", formatRate(r.RxBps10), formatRate(r.TxBps10))
	if in.wan.SpeedMbps <= 0 {
		v.Value, v.Detail = formatRate(max(r.RxBps10, r.TxBps10)), rates+" · 10\u00a0s average"
		return v, true
	}
	line := float64(in.wan.SpeedMbps) * 1e6
	pct10 := 100 * max(r.RxBps10, r.TxBps10) / line
	pct30 := 100 * max(r.RxBps30, r.TxBps30) / line
	v.Value = fmt.Sprintf("%.0f\u00a0%%", pct10)
	v.Detail = fmt.Sprintf("%s · 30\u00a0s %.0f\u00a0%% of %s link", rates, pct30, formatSpeedShort(in.wan.SpeedMbps))
	v.Status = threshold(pct10, 80, 95)
	return v, true
}

func speedVital(in clusterInputs) (demo.Vital, bool) {
	s := in.speed
	if s == nil {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardSpeedTest, Title: "Speed test", Icon: "icon-history", Path: "/internet", Status: "ok",
		Value: fmt.Sprintf("%.0f / %.0f", s.DownBps/1e6, s.UpBps/1e6)}
	parts := []string{"Mb/s down / up", formatAgeSec(int64(in.now.Sub(s.At).Seconds()))}
	if in.baseRuns >= 3 && in.baseDown > 0 {
		delta := 100 * (s.DownBps - in.baseDown) / in.baseDown
		parts = append(parts, fmt.Sprintf("%+.0f\u00a0%% vs median of %d", delta, in.baseRuns))
		if delta <= -25 {
			v.Status = "info"
		}
	}
	v.Detail = strings.Join(parts, " · ")
	return v, true
}

func faultsVital(snap ring.Snapshot) (demo.Vital, bool) {
	var errs, drops uint64
	var window time.Duration
	rated := false
	for _, iface := range snap.Interfaces.Interfaces {
		r, ok := snap.Rates[iface.Name]
		if iface.KernelInternal || iface.Kind == "Loopback" || !ok || !r.HasRate {
			continue
		}
		rated = true
		errs += r.RxErrWin + r.TxErrWin
		drops += r.RxDropWin + r.TxDropWin
		window = max(window, r.Window)
	}
	if !rated || window <= 0 {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardErrorsDrops, Title: "Errors & drops", Icon: "icon-counters", Path: "/interfaces", Status: "ok",
		Value:  fmt.Sprintf("%s\u00a0error%s", formatCount(errs), plural(int(min(errs, 2)))),
		Detail: fmt.Sprintf("%s drop%s · last %s", formatCount(drops), plural(int(min(drops, 2))), formatWindow(window))}
	switch {
	case errs > 0:
		v.Status = "warning"
	case drops > 0:
		v.Status = "info"
	}
	return v, true
}

func formatWindow(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d\u00a0s", int(d.Seconds()))
	}
	return fmt.Sprintf("%d\u00a0min", int(math.Round(d.Minutes())))
}

func lanHostsVital(neigh []collect.Neighbor) (demo.Vital, bool) {
	macs, reachable := map[string]bool{}, map[string]bool{}
	for _, n := range neigh {
		if n.MAC == "" || n.State == "Permanent" {
			continue
		}
		macs[n.MAC] = true
		if n.State == "Reachable" || n.State == "Delay" || n.State == "Probe" {
			reachable[n.MAC] = true
		}
	}
	if len(macs) == 0 {
		return demo.Vital{}, false
	}
	return demo.Vital{ID: demo.CardLANHosts, Title: "LAN hosts", Icon: "icon-topology", Path: "/clients", Status: "ok",
		Value:  fmt.Sprintf("%d", len(macs)),
		Detail: fmt.Sprintf("%d reachable now · ARP/NDP neighbours by MAC", len(reachable))}, true
}

func opticsVital(mods []probe.ModuleInfo) (demo.Vital, bool) {
	var worst *probe.ModuleInfo
	for i := range mods {
		if mods[i].RxPowerDBm != nil && (worst == nil || *mods[i].RxPowerDBm < *worst.RxPowerDBm) {
			worst = &mods[i]
		}
	}
	if worst == nil {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardOptics, Title: "Optics", Icon: "icon-link", Status: "ok", Link: "iface:" + worst.Interface,
		Value: fmt.Sprintf("%.1f\u00a0dBm", *worst.RxPowerDBm)}
	parts := []string{worst.Interface + " RX power"}
	if worst.TempC != nil {
		parts = append(parts, fmt.Sprintf("%.0f\u00a0°C", *worst.TempC))
	}
	if len(mods) > 1 {
		parts = append(parts, fmt.Sprintf("weakest of %d modules", len(mods)))
	}
	v.Detail = strings.Join(parts, " · ")
	return v, true
}

func poolsVital(in clusterInputs) (demo.Vital, bool) {
	if !in.dhcpConfigured || len(in.pools) == 0 {
		return demo.Vital{}, false
	}
	full := in.pools[0]
	for _, p := range in.pools[1:] {
		if p.UtilizationPct > full.UtilizationPct {
			full = p
		}
	}
	v := demo.Vital{ID: demo.CardDHCPPools, Title: "DHCP pools", Icon: "icon-records", Path: "/clients?tab=leases", Fallback: "/services"}
	if !in.leasesReadable {
		// Configured but unmeasured: say so rather than draw a zero.
		v.Value, v.Status = "—", "unknown"
		v.Detail = fmt.Sprintf("%s %s · %d addresses · leases not readable", full.Network, full.Subnet, full.Capacity)
		return v, true
	}
	detail := fmt.Sprintf("%s %s · %d / %d leases", full.Network, full.Subnet, full.ActiveLeases, full.Capacity)
	if len(in.pools) > 1 {
		detail += fmt.Sprintf(" · fullest of %d pools", len(in.pools))
	}
	// With IPv6 served too, the subnet makes way for the IPv6 lease and EUI-64 counts.
	if l := in.leases; l != nil && (len(l.RA) > 0 || slices.ContainsFunc(l.Pools, func(p demo.LeasePoolView) bool { return p.Family == 6 })) {
		detail = fmt.Sprintf("%s %d / %d", full.Network, full.ActiveLeases, full.Capacity)
		if len(in.pools) > 1 {
			detail += fmt.Sprintf(" · fullest of %d", len(in.pools))
		}
		detail += fmt.Sprintf(" · IPv6 %d · %d EUI-64", l.IPv6Leases, l.EUI64Devices)
	}
	v.Detail, v.Value, v.Status = detail, fmt.Sprintf("%.0f\u00a0%%", full.UtilizationPct), threshold(full.UtilizationPct, 85, 95)
	return v, true
}

func ntpVital(c *services.ChronyStatus) (demo.Vital, bool) {
	if c == nil {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardNTP, Title: "NTP", Icon: "icon-clock", Path: "/services", Status: "ok", Value: "Synced"}
	if c.Stratum <= 0 || c.Stratum >= 16 || strings.Contains(strings.ToLower(c.Leap), "not") {
		v.Value, v.Status = "Unsynced", "warning"
		v.Detail = "Clock drift breaks WireGuard, DNSSEC and TLS."
		return v, true
	}
	v.Detail = fmt.Sprintf("stratum %d · offset %s", c.Stratum, strings.ReplaceAll(c.FormatOffset(), " ", "\u00a0"))
	if c.Reference != "" {
		v.Detail += " · " + c.Reference
	}
	if math.Abs(c.OffsetMs) > 100 {
		v.Status = "warning"
	}
	return v, true
}

func daemonsVital(units []services.UnitStatus) (demo.Vital, bool) {
	if len(units) == 0 {
		return demo.Vital{}, false
	}
	var failed []string
	active := 0
	for _, u := range units {
		switch u.Active {
		case "failed":
			failed = append(failed, strings.TrimSuffix(u.Unit, ".service"))
		case "active":
			active++
		}
	}
	v := demo.Vital{ID: demo.CardDaemons, Title: "Daemons", Icon: "icon-services", Path: "/services", Status: "ok",
		Value: fmt.Sprintf("All %d up", active), Detail: "Tracked router services · systemd"}
	if len(failed) > 0 {
		v.Value = fmt.Sprintf("%d failed", len(failed))
		v.Detail, v.Status = strings.Join(failed, " · "), "critical"
	}
	return v, true
}

func containersVital(s *containers.Snapshot) (demo.Vital, bool) {
	if s == nil || len(s.Containers) == 0 {
		return demo.Vital{}, false
	}
	running := 0
	var bad []string
	for _, c := range s.Containers {
		switch {
		case c.Health == "unhealthy":
			bad = append(bad, c.Name+" unhealthy")
		case c.State == "exited" && c.ExitCode != 0:
			bad = append(bad, fmt.Sprintf("%s exited %d", c.Name, c.ExitCode))
		}
		if c.State == "running" {
			running++
		}
	}
	v := demo.Vital{ID: demo.CardContainers, Title: "Containers", Icon: "icon-container", Path: demo.ContainersPath, Status: "ok",
		Value: fmt.Sprintf("%d / %d running", running, len(s.Containers)), Detail: "Podman"}
	if len(bad) > 0 {
		v.Status, v.Detail = "warning", strings.Join(bad, " · ")
	}
	return v, true
}

func firewallVital(nft probe.NftSnapshot, configured bool) demo.Vital {
	filter, nat := 0, 0
	for _, r := range nft.Rules {
		if _, _, ok := nftChain(r.Family, r.Table, r.Chain); ok {
			filter++
		}
		if r.Table == "vyos_nat" {
			nat++
		}
	}
	v := demo.Vital{ID: demo.CardFirewall, Title: "Firewall", Icon: "icon-firewall", Path: "/firewall", Status: "ok",
		Value:  fmt.Sprintf("%s\u00a0rule%s", formatCount(uint64(filter)), plural(filter)),
		Detail: fmt.Sprintf("%s NAT rule%s · nftables loaded", formatCount(uint64(nat)), plural(nat))}
	if configured && filter == 0 {
		v.Status, v.Detail = "warning", "Firewall is configured but no filter rules are loaded."
	}
	if !configured && filter == 0 {
		v.Value = "Not configured"
	}
	return v
}

func dropsVital(nft probe.NftSnapshot, rate float64, hasRate bool) demo.Vital {
	v := demo.Vital{ID: demo.CardFirewallDrops, Title: "Firewall drops", Icon: "icon-shield", Path: "/firewall", Status: "ok"}
	total := nftDropTotal(nft)
	if !hasRate {
		v.Value = formatCompact(total)
		v.Detail = "packets dropped by rules · rate on next refresh"
		return v
	}
	v.Value = formatPps(rate)
	v.Detail = formatCompact(total) + " packets dropped by rules since load"
	v.Status = threshold(rate, 1000, math.Inf(1))
	return v
}

func wireguardVital(wg *probe.WGSnapshot) (demo.Vital, bool) {
	if wg == nil || len(wg.Peers) == 0 {
		return demo.Vital{}, false
	}
	up := 0
	var stale []string
	for _, peer := range wg.Peers {
		if peer.LatestHandshake > 0 && peer.HandshakeAgeSec < 180 {
			up++
			continue
		}
		name := peer.Interface
		if peer.Endpoint != "" {
			name += " " + peer.Endpoint
		}
		stale = append(stale, name)
	}
	v := demo.Vital{ID: demo.CardWireGuard, Title: "WireGuard", Icon: "icon-vpn", Path: "/vpn/wireguard", Fallback: "/interfaces", Status: "ok",
		Value: fmt.Sprintf("%d / %d peers", up, len(wg.Peers)), Detail: "Handshake within 3\u00a0min"}
	if len(stale) > 0 {
		v.Status = "warning"
		v.Detail = "Stale: " + strings.Join(stale[:min(len(stale), 3)], " · ")
		if len(stale) > 3 {
			v.Detail += fmt.Sprintf(" · +%d", len(stale)-3)
		}
	}
	return v, true
}

func routingVital(r routing.Snapshot) (demo.Vital, bool) {
	if len(r.Neighbors) == 0 {
		return demo.Vital{}, false
	}
	up := 0
	protos := map[string]bool{}
	for _, n := range r.Neighbors {
		protos[n.Protocol] = true
		if strings.EqualFold(n.State, "established") || strings.EqualFold(n.State, "up") {
			up++
		}
	}
	names := make([]string, 0, len(protos))
	for p := range protos {
		names = append(names, p)
	}
	slices.Sort(names)
	v := demo.Vital{ID: demo.CardRoutingPeers, Title: "Routing peers", Icon: "icon-routing", Path: "/routing", Status: "ok",
		Value:  fmt.Sprintf("%d / %d up", up, len(r.Neighbors)),
		Detail: fmt.Sprintf("%s · %s routes installed", strings.Join(names, "/"), formatCount(uint64(len(r.Routes))))}
	switch {
	case up == 0:
		v.Status = "critical"
	case up < len(r.Neighbors):
		v.Status = "warning"
	}
	return v, true
}

func systemVitals(snap ring.Snapshot, disks []diskUsage) []demo.Vital {
	var out []demo.Vital
	if snap.HasCPU {
		v := demo.Vital{ID: demo.CardCPU, Title: "CPU", Icon: "icon-resources", Path: "/system",
			Value: fmt.Sprintf("%.0f\u00a0%%", snap.CPUTotal), Status: threshold(snap.CPUTotal, 85, math.Inf(1))}
		var parts []string
		if i, hot := maxIndex(snap.CPUCores); i >= 0 {
			parts = append(parts, fmt.Sprintf("hottest core %.0f\u00a0%%", hot))
			if severity(threshold(hot, 95, math.Inf(1))) > severity(v.Status) {
				v.Status = "warning"
			}
		}
		if i, soft := maxIndex(snap.CoreSoftIRQ); i >= 0 {
			parts = append(parts, fmt.Sprintf("softirq %.0f\u00a0%% on cpu%d", soft, i))
			if soft >= 80 {
				v.Status = "warning"
			}
		}
		if snap.System.Load != nil {
			parts = append(parts, fmt.Sprintf("load %.2f", snap.System.Load[0]))
		}
		v.Detail = strings.Join(parts, " · ")
		out = append(out, v)
	}
	if m := snap.System.Memory; systemMemoryAvailable(snap) {
		used := m.TotalBytes - m.AvailableBytes
		pct := 100 * float64(used) / float64(m.TotalBytes)
		v := demo.Vital{ID: demo.CardMemory, Title: "Memory", Icon: "icon-resources", Path: "/system",
			Value:  fmt.Sprintf("%.0f\u00a0%%", pct),
			Detail: fmt.Sprintf("%s of %s", formatGiB(used), formatGiB(m.TotalBytes)), Status: threshold(pct, 85, 95)}
		if m.HasSwap {
			swapPct := 100 * float64(m.SwapTotalBytes-m.SwapFreeBytes) / float64(m.SwapTotalBytes)
			v.Detail += fmt.Sprintf(" · swap %.0f\u00a0%%", swapPct)
			if swapPct > 50 && v.Status == "ok" {
				v.Status = "warning"
			}
		}
		out = append(out, v)
	}
	if v, ok := diskVital(disks, snap.System.Storage); ok {
		out = append(out, v)
	}
	if v, ok := thermalVital(snap.System); ok {
		out = append(out, v)
	}
	if v, ok := fansVital(snap.System.Fans); ok {
		out = append(out, v)
	}
	if len(snap.System.PowerRails) > 0 {
		rail := snap.System.PowerRails[0]
		out = append(out, demo.Vital{ID: demo.CardPower, Title: "Power", Icon: "icon-plug", Path: "/system", Status: "info", // a reading without a known limit
			Value: fmt.Sprintf("%.1f\u00a0W", rail.Watts), Detail: rail.Name})
	}
	if up := snap.System.UptimeSeconds; up != nil {
		v := demo.Vital{ID: demo.CardUptime, Title: "Uptime", Icon: "icon-history", Path: "/system", Status: "ok",
			Value: system.FormatUptime(*up)}
		if *up < 86400 {
			v.Status, v.Detail = "info", "Recent reboot"
		}
		out = append(out, v)
	}
	return out
}

func maxIndex(vals []float64) (int, float64) {
	idx, best := -1, 0.0
	for i, v := range vals {
		if idx < 0 || v > best {
			idx, best = i, v
		}
	}
	return idx, best
}

func diskVital(disks []diskUsage, wear []system.BlockWear) (demo.Vital, bool) {
	if len(disks) == 0 && len(wear) == 0 {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardDisk, Title: "Disk", Icon: "icon-storage", Path: "/system", Status: "ok"}
	var parts []string
	worst := -1.0
	for _, d := range disks {
		pct := d.pct()
		parts = append(parts, fmt.Sprintf("%s %.0f\u00a0%%", d.Path, pct))
		worst = max(worst, pct)
	}
	if worst >= 0 {
		v.Value, v.Status = fmt.Sprintf("%.0f\u00a0%%", worst), threshold(worst, 85, 95)
	}
	for _, w := range wear {
		if w.MaxPct == 0 && w.PreEOL == "" {
			continue
		}
		note := w.Device + " wear " + w.TypeAPct
		status := threshold(float64(w.MaxPct), 90, 90)
		switch w.PreEOL {
		case "Urgent":
			status = "critical"
		case "Warning":
			if status == "ok" {
				status = "warning"
			}
		}
		if status != "ok" {
			note += " · pre-EOL " + w.PreEOL
		}
		parts = append(parts, note)
		if severity(status) > severity(v.Status) {
			v.Status = status
		}
		if v.Value == "" {
			v.Value = w.TypeAPct + " worn"
		}
	}
	if v.Value == "" {
		return demo.Vital{}, false
	}
	v.Detail = strings.Join(parts, " · ")
	return v, true
}

func thermalVital(s system.Snapshot) (demo.Vital, bool) {
	if len(s.Thermals) == 0 {
		return demo.Vital{}, false
	}
	v := demo.Vital{ID: demo.CardTemperature, Title: "Temperature", Icon: "icon-system", Path: "/system", Status: "ok"}
	hot := s.Thermals[0]
	for _, t := range s.Thermals[1:] {
		if t.TempC > hot.TempC {
			hot = t
		}
	}
	v.Value = fmt.Sprintf("%.0f\u00a0°C", hot.TempC)
	v.Detail = hot.Name
	switch {
	case hot.CritC != nil && hot.TempC >= *hot.CritC:
		v.Status = "critical"
	case hot.TempC >= hot.WarnC():
		v.Status = "warning"
	}
	return v, true
}
