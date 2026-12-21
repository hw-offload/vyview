package live

import (
	"fmt"
	"math/big"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/clients"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

// leaseConfig is what the Leases tab reads from the saved configuration.
type leaseConfig struct {
	configured bool
	pools      []demo.LeasePool
	static     []demo.StaticLease
	ra         []demo.RAInterface
	ha         string
}

func cfgChildren(n *vyosconfig.Node, name string) []*vyosconfig.Node {
	if n == nil {
		return nil
	}
	var out []*vyosconfig.Node
	for _, c := range n.Children {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

func cfgValue(n *vyosconfig.Node, path ...string) string {
	for _, p := range path {
		n = overviewChild(n, p)
	}
	if n == nil {
		return ""
	}
	return n.Value
}

func cfgValues(n *vyosconfig.Node, path ...string) []string {
	for _, p := range path[:len(path)-1] {
		n = overviewChild(n, p)
	}
	var out []string
	for _, c := range cfgChildren(n, path[len(path)-1]) {
		if c.Value != "" {
			out = append(out, c.Value)
		}
	}
	return out
}

// cfgTags returns the tag nodes "<tag> <name>" of n with their names.
func cfgTags(n *vyosconfig.Node, tag string) ([]*vyosconfig.Node, []string) {
	if n == nil {
		return nil, nil
	}
	var nodes []*vyosconfig.Node
	var names []string
	for _, c := range n.Children {
		if name, ok := strings.CutPrefix(c.Name, tag+" "); ok {
			nodes = append(nodes, c)
			names = append(names, name)
		}
	}
	return nodes, names
}

func enabled(n *vyosconfig.Node) bool { return n != nil && overviewChild(n, "disable") == nil }

// hostSectionsFor adds the Leases tab when a DHCP server or router advertisements are configured.
func hostSectionsFor(root *vyosconfig.Node) []demo.Section {
	if !readLeaseConfig(root).configured {
		return hostSections
	}
	out := slices.Clone(hostSections)
	i := slices.IndexFunc(out, func(s demo.Section) bool { return s.ID == "map" }) + 1
	return slices.Insert(out, i, demo.Section{ID: "leases", Title: "Leases"})
}

func seconds(v string, def int64) int64 {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n
	}
	return def
}

func lifetime(v string, def int64) string {
	if v == "infinity" {
		return "infinite"
	}
	return spanLabel(time.Duration(seconds(v, def)) * time.Second)
}

// spanLabel is a short duration: "30 d", "1 d 6 h", "4 h", "30 min", "45 s".
func spanLabel(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return fmt.Sprintf("%d d", d/(24*time.Hour))
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d d %d h", d/(24*time.Hour), d%(24*time.Hour)/time.Hour)
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	case d >= time.Minute:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	return fmt.Sprintf("%d s", d/time.Second)
}

// rangeSize counts start..stop; 0 when it is not a range or too large to count.
func rangeSize(start, stop string) uint64 {
	a, e1 := netip.ParseAddr(start)
	b, e2 := netip.ParseAddr(stop)
	if e1 != nil || e2 != nil || a.Is4() != b.Is4() || a.Compare(b) > 0 {
		return 0
	}
	as, bs := a.AsSlice(), b.AsSlice()
	n := new(big.Int).Sub(new(big.Int).SetBytes(bs), new(big.Int).SetBytes(as))
	n.Add(n, big.NewInt(1))
	if !n.IsUint64() || n.Uint64() > 1<<32 {
		return 0
	}
	return n.Uint64()
}

func readLeaseConfig(root *vyosconfig.Node) leaseConfig {
	var c leaseConfig
	svc := overviewChild(root, "service")
	if dhcp := overviewChild(svc, "dhcp-server"); enabled(dhcp) {
		c.configured = true
		if ha := overviewChild(dhcp, "high-availability"); ha != nil {
			mode := cfgValue(ha, "mode")
			if mode == "" {
				mode = "active-active"
			}
			c.ha = mode
			if r := cfgValue(ha, "remote"); r != "" {
				c.ha += " with " + r
			}
			if s := cfgValue(ha, "status"); s != "" {
				c.ha += ", this server " + s
			}
		}
		nets, names := cfgTags(dhcp, "shared-network-name")
		for i, nw := range nets {
			if !enabled(nw) {
				continue
			}
			subs, cidrs := cfgTags(nw, "subnet")
			for j, sub := range subs {
				if !enabled(sub) {
					continue
				}
				p := demo.LeasePool{Name: names[i], Family: 4, Subnet: cidrs[j], Lease: time.Duration(seconds(cfgValue(sub, "lease"), 86400)) * time.Second}
				if len(subs) > 1 {
					p.Name += " " + cidrs[j]
				}
				opt := func(name string) string {
					if v := cfgValues(sub, "option", name); len(v) > 0 {
						return strings.Join(v, ", ")
					}
					return strings.Join(cfgValues(nw, "option", name), ", ")
				}
				p.Router, p.DNS, p.Domain = opt("default-router"), opt("name-server"), opt("domain-name")
				ranges, _ := cfgTags(sub, "range")
				var spans []string
				for _, r := range ranges {
					start, stop := cfgValue(r, "start"), cfgValue(r, "stop")
					p.Size += rangeSize(start, stop)
					spans = append(spans, start+" – "+stop)
				}
				p.Range = strings.Join(spans, ", ")
				c.pools = append(c.pools, p)
				maps, hosts := cfgTags(sub, "static-mapping")
				for k, m := range maps {
					if enabled(m) {
						c.static = append(c.static, demo.StaticLease{Name: hosts[k], MAC: cfgValue(m, "mac"), IP: cfgValue(m, "ip-address"), DUID: cfgValue(m, "duid")})
					}
				}
			}
		}
	}
	if dhcp6 := overviewChild(svc, "dhcpv6-server"); enabled(dhcp6) {
		c.configured = true
		nets, names := cfgTags(dhcp6, "shared-network-name")
		for i, nw := range nets {
			if !enabled(nw) {
				continue
			}
			subs, cidrs := cfgTags(nw, "subnet")
			for j, sub := range subs {
				name := names[i]
				if len(subs) > 1 {
					name += " " + cidrs[j]
				}
				iface := cfgValue(sub, "interface")
				if iface == "" {
					iface = cfgValue(nw, "interface")
				}
				lease := time.Duration(seconds(cfgValue(sub, "lease-time", "default"), 86400)) * time.Second
				opt := func(n string) string {
					if v := cfgValues(sub, "option", n); len(v) > 0 {
						return strings.Join(v, ", ")
					}
					return strings.Join(cfgValues(nw, "option", n), ", ")
				}
				p := demo.LeasePool{Name: name, Family: 6, Subnet: cidrs[j], Iface: iface, Lease: lease, DNS: opt("name-server"), Domain: opt("domain-search")}
				ranges, _ := cfgTags(sub, "range")
				var spans []string
				for _, r := range ranges {
					if pfx, err := netip.ParsePrefix(cfgValue(r, "prefix")); err == nil {
						if bits := 128 - pfx.Bits(); bits <= 32 {
							p.Size += 1 << bits
						}
						spans = append(spans, pfx.String())
						continue
					}
					start, stop := cfgValue(r, "start"), cfgValue(r, "stop")
					p.Size += rangeSize(start, stop)
					spans = append(spans, start+" – "+stop)
				}
				p.Range = strings.Join(spans, ", ")
				c.pools = append(c.pools, p)
				pds, prefixes := cfgTags(overviewChild(sub, "prefix-delegation"), "prefix")
				for k, pd := range pds {
					plen, dlen := seconds(cfgValue(pd, "prefix-length"), 0), seconds(cfgValue(pd, "delegated-length"), 0)
					d := demo.LeasePool{Name: name + " prefixes", Family: 6, Iface: iface, Lease: lease, Delegation: true,
						Subnet: fmt.Sprintf("%s/%d", prefixes[k], plen), Range: fmt.Sprintf("/%d delegations", dlen)}
					if dlen >= plen && dlen-plen <= 20 {
						d.Size = 1 << (dlen - plen)
					}
					c.pools = append(c.pools, d)
				}
				maps, hosts := cfgTags(sub, "static-mapping")
				for k, m := range maps {
					if !enabled(m) {
						continue
					}
					s := demo.StaticLease{Name: hosts[k], MAC: cfgValue(m, "mac"), DUID: cfgValue(m, "duid"), IPv6: cfgValue(m, "ipv6-address")}
					if s.IPv6 == "" {
						s.IPv6 = cfgValue(m, "ipv6-prefix")
					}
					c.static = append(c.static, s)
				}
			}
		}
	}
	if ra := overviewChild(svc, "router-advert"); ra != nil {
		ifaces, names := cfgTags(ra, "interface")
		for i, n := range ifaces {
			c.configured = true
			maxInt := seconds(cfgValue(n, "interval", "max"), 600)
			minInt := seconds(cfgValue(n, "interval", "min"), maxInt*33/100)
			r := demo.RAInterface{Name: names[i],
				Managed: overviewChild(n, "managed-flag") != nil, Other: overviewChild(n, "other-config-flag") != nil,
				Lifetime: lifetime(cfgValue(n, "default-lifetime"), 3*maxInt), Preference: cfgValue(n, "default-preference"),
				MTU: cfgValue(n, "link-mtu"), Interval: fmt.Sprintf("%d – %d s", minInt, maxInt),
				DNS: cfgValues(n, "name-server"), Search: cfgValues(n, "dnssl")}
			if r.Preference == "" {
				r.Preference = "medium"
			}
			if r.MTU == "" {
				r.MTU = "not set"
			}
			if cfgValue(n, "default-lifetime") == "0" {
				r.Lifetime = "0 (not a default router)"
			}
			if overviewChild(n, "no-send-advert") != nil {
				r.Description = "advertisements off"
			}
			prefixes, pnames := cfgTags(n, "prefix")
			for k, p := range prefixes {
				rp := demo.RAPrefix{Prefix: pnames[k], Autonomous: overviewChild(p, "no-autonomous-flag") == nil, OnLink: overviewChild(p, "no-on-link-flag") == nil,
					Valid: lifetime(cfgValue(p, "valid-lifetime"), 2592000), Preferred: lifetime(cfgValue(p, "preferred-lifetime"), 14400)}
				if b := cfgValue(p, "base-interface"); b != "" {
					rp.Note = "from " + b
				}
				r.Prefixes = append(r.Prefixes, rp)
			}
			c.ra = append(c.ra, r)
		}
	}
	return c
}

// hostLeases builds the Leases tab from the Kea lease files, the configuration
// and the neighbor table. talking holds addresses with active flows, or nil.
func (p *Provider) hostLeases(root *vyosconfig.Node, snap ring.Snapshot, hasSnap bool, talking map[string]bool) *demo.HostLeases {
	c := readLeaseConfig(root)
	if !c.configured {
		return nil
	}
	now := time.Now()
	in := demo.LeaseInput{Now: now, Static: c.static, Pools: c.pools, RA: c.ra, HA: c.ha, Talking: talking}
	if p.ConfigRoot != nil {
		v4, v6 := clients.ReadKeaLeases(p.ConfigRoot, now)
		for _, l := range v4 {
			in.V4 = append(in.V4, demo.Lease4{IP: l.Addr, MAC: l.MAC, ClientID: l.ClientID, Hostname: l.Hostname, Start: l.Start, End: l.End, State: l.State})
		}
		for _, l := range v6 {
			in.V6 = append(in.V6, demo.Lease6{Addr: l.Addr, DUID: l.DUID, MAC: l.MAC, Hostname: l.Hostname, Type: l.Type, Last: l.Start, End: l.End, State: l.State})
		}
	}
	if hasSnap {
		for _, n := range snap.Interfaces.Neighbors {
			in.Neighbors = append(in.Neighbors, demo.LeaseNeighbor{IP: n.IP, MAC: n.MAC, Iface: n.IfName, State: n.State})
		}
		// A DHCPv4 pool sits on the interface whose address is inside it.
		for i := range in.Pools {
			pfx, err := netip.ParsePrefix(in.Pools[i].Subnet)
			if err != nil || in.Pools[i].Iface != "" {
				continue
			}
			for _, iface := range snap.Interfaces.Interfaces {
				for _, a := range iface.Addresses {
					if ap, err := netip.ParsePrefix(a.CIDR); err == nil && pfx.Contains(ap.Addr()) {
						in.Pools[i].Iface = iface.Name
					}
				}
			}
		}
		for i := range in.RA {
			for _, iface := range snap.Interfaces.Interfaces {
				if iface.Name == in.RA[i].Name && iface.Description != "" && in.RA[i].Description == "" {
					in.RA[i].Description = iface.Description
				}
			}
		}
	}
	return demo.BuildHostLeases(in)
}

// overviewLeases keeps the Leases tab's counts for 30 s so the Overview reads
// the lease files at most twice a minute.
func (p *Provider) overviewLeases(cfg vyosconfig.Snapshot, snap ring.Snapshot, hasSnap bool) *demo.HostLeases {
	p.cacheMu.Lock()
	if cfg.SetBlock == p.leasesConfig && time.Since(p.leasesCachedAt) < 30*time.Second {
		l := p.leasesReading
		p.cacheMu.Unlock()
		return l
	}
	p.cacheMu.Unlock()
	l := p.hostLeases(cfg.Root, snap, hasSnap, nil)
	p.cacheMu.Lock()
	p.leasesReading, p.leasesConfig, p.leasesCachedAt = l, cfg.SetBlock, time.Now()
	p.cacheMu.Unlock()
	return l
}
