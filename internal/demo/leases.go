package demo

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// LeaseInput is what the Leases tab merges: Kea leases, static mappings, pool and
// router-advert configuration, and the ARP/NDP table. Times are absolute.
type LeaseInput struct {
	Now       time.Time
	V4        []Lease4
	V6        []Lease6
	Static    []StaticLease
	Pools     []LeasePool
	Neighbors []LeaseNeighbor
	Talking   map[string]bool // addresses with an active conntrack flow; nil when unknown
	RA        []RAInterface
	HA        string // high-availability summary; empty when not configured
}

// Lease4 is one DHCPv4 lease. State is active, declined, expired or released.
type Lease4 struct {
	IP, MAC, ClientID, Hostname string
	Start, End                  time.Time
	State                       string
}

// Lease6 is one DHCPv6 lease; Addr is a prefix for IA_PD. Kea keeps no grant
// time, only the last time the client spoke (cltt).
type Lease6 struct {
	Addr, DUID, MAC, Hostname string
	Type                      string // IA_NA, IA_TA or IA_PD
	Last, End                 time.Time
	State                     string
}

// StaticLease is a static mapping from the DHCP server configuration.
type StaticLease struct {
	Name, MAC, IP, DUID, IPv6 string
}

// LeasePool is one configured subnet. Size is 0 when it cannot be counted.
type LeasePool struct {
	Name, Subnet, Range, Iface string
	Family                     int
	Size                       uint64
	Lease                      time.Duration
	Router, DNS, Domain        string
	Delegation                 bool
}

type LeaseNeighbor struct {
	IP, MAC, Iface, State string
}

// RAInterface is one `service router-advert interface`, read from the configuration.
type RAInterface struct {
	Name, Description                   string
	Managed, Other                      bool
	Lifetime, Preference, MTU, Interval string
	Prefixes                            []RAPrefix
	DNS, Search                         []string
}

type RAPrefix struct {
	Prefix, Note       string
	Autonomous, OnLink bool
	Valid, Preferred   string
}

// HostLeases is the Leases tab: one device per MAC (or DUID), the pools and the
// router advertisements. IPv6Leases and EUI64Devices feed the Overview card.
type HostLeases struct {
	KPIs         []KPI
	Devices      []LeaseDevice
	Pools        []LeasePoolView
	RA           []RAView
	HA           string
	IPv6Leases   int
	EUI64Devices int
}

type LeaseDevice struct {
	ID, Name, Iface, MAC, ClientID string
	Status, StatusLabel, Neighbor  string // Status: online, idle or offline
	StatusIcon                     string
	IPv4, Pool, Subnet, State      string
	Static, Ended, EUI64           bool
	Granted, GrantedAgo            string
	Expires, ExpiresIn, LeaseTime  string
	IPv6                           []LeaseAddr
	search                         string
	addrs, pools                   []string
	end                            time.Time
}

// LeaseAddr is one IPv6 address or delegated prefix of a device.
type LeaseAddr struct {
	Addr, Source, Class   string
	Last, Expires, DUID   string
	EUI64, Static, Leased bool
}

type LeasePoolView struct {
	LeasePool
	Used              int
	Free, Usage       string
	Status, LeaseTime string
}

type RAView struct {
	RAInterface
	Mode string
}

const leaseSoon = time.Hour

// EUI64 reports whether addr's interface ID is the modified EUI-64 of mac
// (RFC 4291 appendix A): the MAC with ff:fe in the middle and the U/L bit flipped.
func EUI64(addr netip.Addr, mac string) bool {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 || !addr.Is6() || addr.Is4In6() {
		return false
	}
	b := addr.As16()
	want := [8]byte{hw[0] ^ 2, hw[1], hw[2], 0xff, 0xfe, hw[3], hw[4], hw[5]}
	return [8]byte(b[8:]) == want
}

// duidMAC returns the link-layer address in an Ethernet DUID-LLT or DUID-LL.
func duidMAC(duid string) string {
	hw, err := hex.DecodeString(strings.NewReplacer(":", "", "-", "").Replace(duid))
	if err != nil {
		return ""
	}
	switch {
	case len(hw) == 14 && hw[0] == 0 && hw[1] == 1 && hw[2] == 0 && hw[3] == 1:
		return net.HardwareAddr(hw[8:]).String()
	case len(hw) == 10 && hw[0] == 0 && hw[1] == 3 && hw[2] == 0 && hw[3] == 1:
		return net.HardwareAddr(hw[4:]).String()
	}
	return ""
}

func normMAC(mac string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil || len(hw) != 6 {
		return ""
	}
	return hw.String()
}

func leaseClock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// leaseSpan is a rounded duration: "3 d 4 h", "20 h", "4 h 10 min", "12 min".
func leaseSpan(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case h >= 48 || (h >= 24 && h%24 == 0):
		if h%24 == 0 {
			return fmt.Sprintf("%d d", h/24)
		}
		return fmt.Sprintf("%d d %d h", h/24, h%24)
	case h > 0 && m > 0:
		return fmt.Sprintf("%d h %d min", h, m)
	case h > 0:
		return fmt.Sprintf("%d h", h)
	case m > 0:
		return fmt.Sprintf("%d min", m)
	}
	return "under a minute"
}

func neighborStatus(state string) string {
	switch strings.ToLower(state) {
	case "reachable", "delay", "probe", "permanent":
		return "online"
	case "stale":
		return "idle"
	}
	return ""
}

// BuildHostLeases merges the inputs into one record per device.
func BuildHostLeases(in LeaseInput) *HostLeases {
	out := &HostLeases{HA: in.HA}
	raAuto := map[string]bool{}
	for _, ra := range in.RA {
		for _, p := range ra.Prefixes {
			if p.Autonomous {
				raAuto[ra.Name] = true
			}
		}
		out.RA = append(out.RA, RAView{RAInterface: ra, Mode: raMode(ra)})
	}
	staticByMAC, staticByIP := map[string]StaticLease{}, map[string]StaticLease{}
	for _, s := range in.Static {
		if m := normMAC(s.MAC); m != "" {
			staticByMAC[m] = s
		}
		if s.IP != "" {
			staticByIP[s.IP] = s
		}
	}
	devices := map[string]*LeaseDevice{}
	var order []string
	device := func(key string) *LeaseDevice {
		if d, ok := devices[key]; ok {
			return d
		}
		d := &LeaseDevice{ID: key}
		if strings.Count(key, ":") == 5 {
			d.MAC = key
		}
		devices[key] = d
		order = append(order, key)
		return d
	}
	for _, l := range in.V4 {
		key := normMAC(l.MAC)
		if key == "" {
			key = "ip:" + l.IP
		}
		d := device(key)
		if d.IPv4 != "" && d.State == "active" && l.State != "active" {
			continue // keep the live lease over an ended one
		}
		d.IPv4, d.ClientID, d.State, d.end = l.IP, l.ClientID, l.State, l.End
		if l.Hostname != "" {
			d.Name = l.Hostname
		}
		d.Ended = l.State != "active"
		d.Granted, d.Expires = leaseClock(l.Start), leaseClock(l.End)
		if !l.Start.IsZero() {
			d.GrantedAgo = leaseSpan(in.Now.Sub(l.Start)) + " ago"
		}
		switch {
		case l.End.IsZero():
		case l.End.After(in.Now):
			d.ExpiresIn = "in " + leaseSpan(l.End.Sub(in.Now))
		default:
			d.ExpiresIn = leaseSpan(in.Now.Sub(l.End)) + " ago"
		}
		if s, ok := staticByIP[l.IP]; ok && (normMAC(s.MAC) == "" || normMAC(s.MAC) == normMAC(l.MAC)) {
			d.Static = true
		}
	}
	for _, s := range in.Static {
		m := normMAC(s.MAC)
		if m == "" && s.DUID != "" {
			m = duidMAC(s.DUID)
		}
		if m == "" || s.IP == "" {
			continue
		}
		if d, ok := devices[m]; ok && d.IPv4 != "" {
			continue
		}
		d := device(m)
		d.IPv4, d.State, d.Static = s.IP, "reserved", true
		if d.Name == "" {
			d.Name = s.Name
		}
	}
	for _, l := range in.V6 {
		key := normMAC(l.MAC)
		if key == "" {
			key = duidMAC(l.DUID)
		}
		if key == "" {
			key = "duid:" + l.DUID
		}
		d := device(key)
		if d.Name == "" {
			d.Name = l.Hostname
		}
		a := LeaseAddr{Addr: l.Addr, DUID: l.DUID, Leased: true, Source: "DHCPv6", Class: "dhcp6", Last: leaseClock(l.Last)}
		switch l.Type {
		case "IA_PD":
			a.Source, a.Class = "delegated prefix", "pd"
		case "IA_TA":
			a.Source = "DHCPv6 temporary"
		}
		if l.State != "active" {
			a.Source += " · " + l.State
			a.Class = "ended"
		} else if !l.End.IsZero() {
			a.Expires = leaseClock(l.End)
		}
		for _, s := range in.Static {
			if s.IPv6 != "" && s.IPv6 == l.Addr {
				a.Static = true
			}
		}
		d.IPv6 = append(d.IPv6, a)
	}
	// Neighbors: status for every device, SLAAC addresses for devices we already know.
	byIP := map[string]LeaseNeighbor{}
	for _, n := range in.Neighbors {
		byIP[n.IP] = n
	}
	for _, n := range in.Neighbors {
		addr, err := netip.ParseAddr(n.IP)
		m := normMAC(n.MAC)
		if err != nil || m == "" || !addr.Is6() || addr.IsLinkLocalUnicast() || !addr.IsGlobalUnicast() {
			continue
		}
		d, ok := devices[m]
		if !ok && !raAuto[n.Iface] {
			continue
		}
		if !ok {
			d = device(m)
		}
		if slices.ContainsFunc(d.IPv6, func(a LeaseAddr) bool { return a.Addr == n.IP }) {
			continue
		}
		a := LeaseAddr{Addr: n.IP, Source: "NDP", Class: "ndp"}
		if raAuto[n.Iface] {
			a.Source, a.Class = "SLAAC", "slaac"
		}
		a.EUI64 = !addr.IsPrivate() && EUI64(addr, m)
		d.IPv6 = append(d.IPv6, a)
	}
	for _, key := range order {
		d := devices[key]
		d.EUI64 = slices.ContainsFunc(d.IPv6, func(a LeaseAddr) bool { return a.EUI64 })
		d.addrs = []string{d.IPv4}
		for _, a := range d.IPv6 {
			d.addrs = append(d.addrs, a.Addr)
		}
		active := d.State == "active" || d.State == "reserved" || slices.ContainsFunc(d.IPv6, func(a LeaseAddr) bool { return a.Class != "ended" })
		d.Ended = !active
		d.Status, d.Neighbor = "offline", "no ARP/NDP entry"
		for _, ip := range d.addrs {
			n, ok := byIP[ip]
			if !ok {
				continue
			}
			if d.Iface == "" {
				d.Iface = n.Iface
			}
			if s := neighborStatus(n.State); s == "online" || (s == "idle" && d.Status == "offline") {
				d.Status, d.Neighbor = s, "ARP/NDP "+strings.ToLower(n.State)
			}
		}
		if active && d.Status != "online" {
			for _, ip := range d.addrs {
				if in.Talking[ip] {
					d.Status, d.Neighbor = "online", "active flows"
				}
			}
		}
		if d.Ended {
			d.Status = "offline"
		}
		d.StatusLabel = map[string]string{"online": "Online", "idle": "Idle", "offline": "Offline"}[d.Status]
		d.StatusIcon = map[string]string{"online": "ok", "idle": "info", "offline": "unknown"}[d.Status]
		if d.Iface == "" {
			for _, p := range in.Pools {
				if pfx, err := netip.ParsePrefix(p.Subnet); err == nil && slices.ContainsFunc(d.addrs, func(ip string) bool {
					a, err := netip.ParseAddr(ip)
					return err == nil && pfx.Contains(a)
				}) && p.Iface != "" {
					d.Iface = p.Iface
				}
			}
		}
	}
	// Pools: usage from active leases, the device's pool from its IPv4 address.
	for _, p := range in.Pools {
		v := LeasePoolView{LeasePool: p, LeaseTime: leaseSpan(p.Lease), Status: "ok"}
		pfx, err := netip.ParsePrefix(p.Subnet)
		for _, key := range order {
			d := devices[key]
			if p.Family == 4 && err == nil {
				if a, e := netip.ParseAddr(d.IPv4); e == nil && pfx.Contains(a) {
					if d.Pool == "" {
						d.Pool, d.Subnet, d.LeaseTime = p.Name, p.Subnet, leaseSpan(p.Lease)
						d.pools = append(d.pools, p.Name)
					}
					if d.State == "active" {
						v.Used++
					}
				}
				continue
			}
			for _, a := range d.IPv6 {
				if !a.Leased || a.Class == "ended" || (a.Class == "pd") != p.Delegation {
					continue
				}
				ap, e := netip.ParsePrefix(a.Addr)
				if e != nil {
					if aa, e2 := netip.ParseAddr(a.Addr); e2 == nil {
						ap, e = aa.Prefix(128)
					}
				}
				if e == nil && err == nil && pfx.Overlaps(ap) {
					v.Used++
					d.pools = append(d.pools, p.Name)
				}
			}
		}
		if p.Size > 0 {
			pct := float64(v.Used) / float64(p.Size) * 100
			v.Free = fmt.Sprintf("%d", p.Size-min(p.Size, uint64(v.Used)))
			v.Usage = fmt.Sprintf("%.0f %%", pct)
			if pct > 0 && pct < 1 {
				v.Usage = "<1 %"
			}
			v.Status = threshold3(pct, 85, 95)
		}
		out.Pools = append(out.Pools, v)
	}
	for _, key := range order {
		d := devices[key]
		d.search = strings.ToLower(strings.Join(append([]string{d.Name, d.MAC, d.ClientID, d.Iface, d.Pool, d.State}, append(d.addrs, duids(d)...)...), " "))
		out.Devices = append(out.Devices, *d)
	}
	slices.SortStableFunc(out.Devices, func(a, b LeaseDevice) int {
		if c := cmp.Compare(boolInt(a.IPv4 == ""), boolInt(b.IPv4 == "")); c != 0 {
			return c
		}
		aa, _ := netip.ParseAddr(a.IPv4)
		ba, _ := netip.ParseAddr(b.IPv4)
		if c := aa.Compare(ba); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	out.KPIs = leaseKPIs(out, in.Now)
	return out
}

func duids(d *LeaseDevice) []string {
	var out []string
	for _, a := range d.IPv6 {
		if a.DUID != "" {
			out = append(out, a.DUID)
		}
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func threshold3(v, warn, crit float64) string {
	switch {
	case v >= crit:
		return "critical"
	case v >= warn:
		return "warning"
	}
	return "ok"
}

func raMode(ra RAInterface) string {
	auto := slices.ContainsFunc(ra.Prefixes, func(p RAPrefix) bool { return p.Autonomous })
	switch {
	case ra.Managed && auto:
		return "SLAAC and DHCPv6 addresses"
	case ra.Managed:
		return "DHCPv6 addresses only"
	case auto && ra.Other:
		return "SLAAC addresses, other options by DHCPv6"
	case auto:
		return "SLAAC only, DNS from the advertisement"
	}
	return "No addresses offered"
}

func leaseKPIs(l *HostLeases, now time.Time) []KPI {
	var kpis []KPI
	var used, size uint64
	var parts []string
	v4 := 0
	for _, p := range l.Pools {
		if p.Family != 4 {
			continue
		}
		v4++
		used += uint64(p.Used)
		size += p.Size
		if p.Size > 0 {
			parts = append(parts, fmt.Sprintf("%s %d/%d", p.Name, p.Used, p.Size))
		}
	}
	if v4 > 0 {
		k := KPI{Name: "DHCPv4 pools", Value: fmt.Sprintf("%d of %d", used, size), Detail: strings.Join(parts, " · "), Status: "ok"}
		for _, p := range l.Pools {
			if p.Family == 4 && p.Status != "ok" && (k.Status == "ok" || p.Status == "critical") {
				k.Status = p.Status
			}
		}
		kpis = append(kpis, k)
	}
	var pd, slaac int
	for _, d := range l.Devices {
		for _, a := range d.IPv6 {
			if a.Leased && a.Class != "ended" {
				l.IPv6Leases++
				if a.Class == "pd" {
					pd++
				}
			}
		}
		if slices.ContainsFunc(d.IPv6, func(a LeaseAddr) bool { return a.Class == "slaac" }) {
			slaac++
		}
		if d.EUI64 && !d.Ended {
			l.EUI64Devices++
		}
	}
	hasV6 := len(l.RA) > 0 || slices.ContainsFunc(l.Pools, func(p LeasePoolView) bool { return p.Family == 6 })
	if hasV6 {
		kpis = append(kpis, KPI{Name: "IPv6 leases", Value: fmt.Sprintf("%d", l.IPv6Leases),
			Detail: fmt.Sprintf("%s · %s on SLAAC", plural(pd, "delegated prefix", "delegated prefixes"), plural(slaac, "device", "devices")), Status: "ok"})
	}
	var on, idle, off int
	var soon []string
	for _, d := range l.Devices {
		if d.Ended {
			continue
		}
		switch d.Status {
		case "online":
			on++
		case "idle":
			idle++
		default:
			off++
		}
		if d.State == "active" && !d.end.IsZero() && d.end.After(now) && d.end.Sub(now) < leaseSoon {
			name := d.Name
			if name == "" {
				name = d.IPv4
			}
			soon = append(soon, name)
		}
	}
	kpis = append(kpis, KPI{Name: "Online now", Value: fmt.Sprintf("%d", on), Detail: fmt.Sprintf("%d idle · %d offline with a lease", idle, off), Status: "ok"})
	soonDetail := "none"
	if len(soon) > 0 {
		soonDetail = strings.Join(soon, ", ")
	}
	kpis = append(kpis, KPI{Name: "Expiring within 1 h", Value: fmt.Sprintf("%d", len(soon)), Detail: soonDetail, Status: "ok"})
	if hasV6 {
		k := KPI{Name: "MAC-based IPv6 (EUI-64)", Value: fmt.Sprintf("%d", l.EUI64Devices), Detail: "global addresses that reveal the device's MAC", Status: "ok"}
		if l.EUI64Devices > 0 {
			k.Status = "warning"
		}
		kpis = append(kpis, k)
	}
	return kpis
}

// LeasesView is the Leases tab after the filters in the URL: q, fam (v4, v6),
// st (online, idle, offline), pool, all (ended leases too), eui and dev.
type LeasesView struct {
	Leases                      *HostLeases
	Devices                     []LeaseDeviceView
	Selected                    *LeaseDevice
	Query, Family, Status, Pool string
	All, EUI                    bool
	Total                       int
	PoolNames                   []string
	Close, EUIHref, ClearEUI    string
}

type LeaseDeviceView struct {
	LeaseDevice
	Href    string
	Current bool
}

func leasesView(l *HostLeases, query url.Values, link func(pairs ...string) string) *LeasesView {
	v := &LeasesView{Leases: l, Query: strings.TrimSpace(query.Get("q")), Family: query.Get("fam"), Status: query.Get("st"),
		Pool: query.Get("pool"), All: query.Get("all") == "1", EUI: query.Get("eui") == "1"}
	if !slices.Contains([]string{"v4", "v6"}, v.Family) {
		v.Family = ""
	}
	if !slices.Contains([]string{"online", "idle", "offline"}, v.Status) {
		v.Status = ""
	}
	for _, p := range l.Pools {
		v.PoolNames = append(v.PoolNames, p.Name)
	}
	if !slices.Contains(v.PoolNames, v.Pool) {
		v.Pool = ""
	}
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return ""
	}
	state := func(eui bool, dev string) string {
		return link("q", v.Query, "fam", v.Family, "st", v.Status, "pool", v.Pool, "all", flag(v.All), "eui", flag(eui), "dev", dev)
	}
	v.Close = state(v.EUI, "-") + "#leases-title" // "-": closed, so a search with one match does not reopen it
	v.EUIHref, v.ClearEUI = state(true, "")+"#leases-title", state(false, "")+"#leases-title"
	dev := query.Get("dev")
	for _, d := range l.Devices {
		if d.Ended && !v.All {
			continue
		}
		v.Total++
		if !matches(v.Query, d.search) ||
			(v.Family == "v4" && d.IPv4 == "") || (v.Family == "v6" && len(d.IPv6) == 0) ||
			(v.Status != "" && d.Status != v.Status) || (v.Pool != "" && !slices.Contains(d.pools, v.Pool)) || (v.EUI && !d.EUI64) {
			continue
		}
		v.Devices = append(v.Devices, LeaseDeviceView{LeaseDevice: d, Href: state(v.EUI, d.ID) + "#lease-details"})
	}
	if dev == "" && v.Query != "" && len(v.Devices) == 1 {
		dev = v.Devices[0].ID
	}
	for i := range v.Devices {
		if v.Devices[i].ID == dev {
			v.Devices[i].Current = true
			d := v.Devices[i].LeaseDevice
			v.Selected = &d
		}
	}
	return v
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
