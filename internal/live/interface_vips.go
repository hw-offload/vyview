package live

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

type interfaceVIP struct {
	services.VRRPAddress
	group services.VRRPGroup
}

func interfaceVIPs(config *vyosconfig.Node, ifaces []collect.Interface) []interfaceVIP {
	var vips []interfaceVIP
	for _, group := range services.CollectVRRP(config, ifaces) {
		for _, address := range group.Addresses {
			vips = append(vips, interfaceVIP{VRRPAddress: address, group: group})
		}
	}
	return vips
}

func (v interfaceVIP) navTitle() string {
	if len(v.group.Addresses) > 1 {
		return v.group.Name + " · " + v.IP.String()
	}
	return v.group.Name
}

func (v interfaceVIP) path() string {
	return "/interfaces/vip/" + url.PathEscape(v.group.Name) + "/" + v.IP.String()
}

func (v interfaceVIP) status() string {
	switch {
	case v.Bound:
		return "Bound locally"
	case v.InterfacePresent:
		return "Not bound"
	default:
		return "Unknown"
	}
}

func (v interfaceVIP) record() demo.Record {
	scope := "IPv6"
	if v.IP.Is4() {
		scope = "IPv4"
	}
	return demo.Record{
		ID: v.path(), Name: v.group.Name, Related: v.path(),
		Status:   v.status(),
		Category: "VRRP", Group: "Virtual IPs", Icon: "icon-topology",
		Addresses: []demo.InterfaceAddress{{CIDR: v.CIDR, Scope: scope}},
		Values:    []string{v.CIDR, "—", v.Interface, "—"},
	}
}

// vrrpMetricGroup bounds group names that fit the /api/series metric pattern.
var vrrpMetricGroup = regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`)

func vrrpFamily(ip netip.Addr) string {
	if ip.Is4() {
		return "4"
	}
	return "6"
}

func (v interfaceVIP) metric() string {
	if !vrrpMetricGroup.MatchString(v.group.Name) {
		return ""
	}
	return "vrrp:" + v.group.Name + ":" + vrrpFamily(v.IP)
}

func (p *Provider) interfaceVIPPage(ctx context.Context, path string, snap ring.Snapshot) (demo.Page, error) {
	cfg, _ := p.loadConfigCached()
	vips := interfaceVIPs(cfg.Root, snap.Interfaces.Interfaces)
	for _, vip := range vips {
		decodedPath, err := url.PathUnescape(vip.path())
		if err != nil || decodedPath != path {
			continue
		}
		journal := p.loadVRRPJournal(ctx)
		live, liveOK := p.loadVRRPLive(ctx)
		note := "Only the ACTIVE router sends heartbeats; a silent member is BACKUP, INIT, FAULT or offline."
		if !journal.available {
			note += " The Keepalived journal is unavailable."
		}
		if !liveOK {
			note += " The heartbeat listener is unavailable."
		}
		source, local := vrrpLocalAddress(vip, vips, snap.Interfaces.Interfaces), localAddrs(snap.Interfaces.Interfaces)
		members, lead := vrrpMembers(vip, source, journal, live, liveOK, local)
		status := vrrpStatus(vip, source, journal, live, liveOK, local, snap.Interfaces.Neighbors)
		if role, _, _ := vrrpLocalRole(vip.group, journal); status != nil && role != services.VRRPStopped {
			lead = nil // the status panel states the same facts
		}
		page := demo.Page{
			Path: vip.path(), Title: vip.group.Name, Description: "VRRP virtual IP. " + note, Lead: lead, VRRP: status,
			Source: "VyOS configuration, Linux Netlink, VRRP heartbeats & Keepalived journal",
			Sections: []demo.Section{{
				ID: "binding", Title: "Virtual IP binding", Columns: []string{"Configured address", "Interface"},
				Records: []demo.Record{{
					ID: "binding", Name: vip.group.Name, Status: vip.status(), Values: []string{vip.CIDR, vip.Interface},
				}},
			}, members, vrrpSwitchHistory(journal.groups[vip.group.Name], journal.available)},
		}
		// A router that is ACTIVE or stopped has a heartbeat chart only once another router was heard.
		plottable := status == nil || len(vrrpAdvertisers(vip.group, vip.IP.Is6(), live, local)) > 0
		if metric := vip.metric(); metric != "" && liveOK && plottable {
			page.Series = map[string]*demo.Series{"binding": {
				Title: "Heartbeat · time since last VRRP advertisement", Unit: "ms",
				Metric: metric, Mode: "line", Ranges: []string{"live", "1h"},
			}}
		}
		return page, nil
	}
	return demo.Page{}, demo.ErrNotFound
}

type cachedVRRPJournal struct {
	groups    map[string]services.VRRPJournal
	running   bool
	at        time.Time
	available bool
}

func (p *Provider) loadVRRPJournal(ctx context.Context) cachedVRRPJournal {
	if p.VRRPJournalFn == nil {
		return cachedVRRPJournal{}
	}
	v, _, _ := p.sfGroup.Do("vrrp-journal", func() (any, error) {
		p.cacheMu.Lock()
		cached := p.vrrpJournal
		root := p.ConfigRoot
		p.cacheMu.Unlock()
		if time.Since(cached.at) < journalTailTTL {
			return cached, nil
		}
		evidence, err := p.VRRPJournalFn(context.WithoutCancel(ctx), root)
		if err != nil {
			log.Printf("VRRP journal: %v", err)
		}
		cached = cachedVRRPJournal{groups: evidence.Groups, running: evidence.Running, at: time.Now(), available: err == nil}
		p.cacheMu.Lock()
		p.vrrpJournal = cached
		p.cacheMu.Unlock()
		return cached, nil
	})
	return v.(cachedVRRPJournal)
}

func (p *Provider) vrrpLiveFn() func(context.Context, time.Time) (probe.VRRPSnapshot, error) {
	if p.VRRPLiveFn != nil {
		return p.VRRPLiveFn
	}
	if p.Probe != nil {
		return p.Probe.VRRP
	}
	return nil
}

// loadVRRPLive is short-lived so heartbeat ages stay accurate to a fraction of a second.
func (p *Provider) loadVRRPLive(ctx context.Context) (probe.VRRPSnapshot, bool) {
	fetch := p.vrrpLiveFn()
	if fetch == nil {
		return probe.VRRPSnapshot{}, false
	}
	return cachedFetch(p, "probe:vrrp", 250*time.Millisecond, &p.vrrpLive, &p.vrrpLiveAt, &p.hasVRRPLive,
		func(c context.Context) (probe.VRRPSnapshot, error) { return fetch(c, time.Time{}) }, ctx)
}

func localAddrs(ifaces []collect.Interface) map[netip.Addr]bool {
	out := make(map[netip.Addr]bool)
	for _, iface := range ifaces {
		for _, address := range iface.Addresses {
			if prefix, err := netip.ParsePrefix(address.CIDR); err == nil {
				out[prefix.Addr()] = true
			}
		}
	}
	return out
}

// vrrpAdvertisers returns the heartbeat senders for one group and address family, newest data from the probe.
func vrrpAdvertisers(group services.VRRPGroup, v6 bool, snap probe.VRRPSnapshot, local map[netip.Addr]bool) map[netip.Addr]probe.VRRPAdvertiser {
	vrid, err := strconv.Atoi(group.VRID)
	if err != nil {
		return nil
	}
	out := make(map[netip.Addr]probe.VRRPAdvertiser)
	for _, ad := range snap.Advertisers {
		addr, err := netip.ParseAddr(ad.Source)
		if err != nil || ad.VRID != vrid || ad.Interface != group.Interface || addr.Is6() != v6 || local[addr] {
			continue
		}
		out[addr] = ad
	}
	return out
}

// vrrpSkew is RFC 9568's Skew_Time for a router of the given priority. Version 2
// (RFC 3768) spreads it over one second whatever the interval.
func vrrpSkew(version, priority int, interval time.Duration) time.Duration {
	if version == 2 {
		interval = time.Second
	}
	return time.Duration(256-priority) * interval / 256
}

// vrrpDownInterval is RFC 9568's Active_Down_Interval: how long a router of the given
// priority waits for the sender's next heartbeat. The skew uses the waiting router's own priority.
func vrrpDownInterval(ad probe.VRRPAdvertiser, priority int) time.Duration {
	interval := time.Duration(ad.IntervalMS) * time.Millisecond
	return 3*interval + vrrpSkew(ad.Version, priority, interval)
}

// vrrpPriority is the group's configured priority; Keepalived and VyOS default to 100.
func vrrpPriority(group services.VRRPGroup) int {
	if priority, err := strconv.Atoi(group.Priority); err == nil {
		return priority
	}
	return 100
}

// vrrpLocalRole returns this router's role with its start time and the reason when it takes no part.
func vrrpLocalRole(group services.VRRPGroup, journal cachedVRRPJournal) (role string, since time.Time, detail string) {
	evidence := journal.groups[group.Name]
	switch {
	case group.Disabled:
		return "INIT", time.Time{}, "Disabled in configuration"
	case journal.available && !journal.running:
		return services.VRRPStopped, time.Time{}, "keepalived.service is not running"
	case evidence.LocalRole == "":
		return "Unknown", evidence.RoleSince, ""
	}
	return evidence.LocalRole, evidence.RoleSince, ""
}

func vrrpLocalAddress(vip interfaceVIP, vips []interfaceVIP, ifaces []collect.Interface) netip.Addr {
	if source := vip.group.HelloSource; source.IsValid() && source.Is4() == vip.IP.Is4() {
		return source
	}
	var local netip.Addr
	for _, iface := range ifaces {
		if iface.Name != vip.group.Interface {
			continue
		}
		for _, address := range iface.Addresses {
			prefix, err := netip.ParsePrefix(address.CIDR)
			if err != nil || address.Tentative {
				continue
			}
			ip := prefix.Addr()
			if ip.Is4() != vip.IP.Is4() || ip.Is4() && !ip.IsGlobalUnicast() || ip.Is6() && !ip.IsLinkLocalUnicast() {
				continue
			}
			if slices.ContainsFunc(vips, func(other interfaceVIP) bool { return other.IP == ip && other.Interface == iface.Name }) {
				continue
			}
			if local.IsValid() && local != ip {
				return netip.Addr{}
			}
			local = ip
		}
	}
	return local
}

// vrrpMembers returns the members table and the group-level heartbeat timing and journal facts shown above it.
func vrrpMembers(vip interfaceVIP, source netip.Addr, journal cachedVRRPJournal, live probe.VRRPSnapshot, liveOK bool, local map[netip.Addr]bool) (demo.Section, []string) {
	var lead []string
	group := vip.group
	evidence := journal.groups[group.Name]
	name := "Local IP unknown"
	if source.IsValid() {
		name = source.String() + " (local)"
	}
	role, since, detail := vrrpLocalRole(group, journal)
	// Keepalived joins the multicast group, so silence proves nothing while it takes no part here.
	receiving := role == services.VRRPActive || role == services.VRRPBackup || role == "Unknown" && local[vip.IP]
	// One Priority column: a router never hears its own adverts, so the local value is configured and peers' are advertised.
	configuredPriority := cmp.Or(group.Priority, "100") + " · configured"
	if group.Priority == "" {
		configuredPriority = "100 · default"
	}
	section := demo.Section{
		ID: "members", Title: "VRRP members",
		Columns: []string{"Priority", "Last heartbeat", "Role since (UTC)", "Evidence"},
		Records: []demo.Record{{
			ID: "local", Name: name, Status: role,
			Values: []string{configuredPriority, "—", vrrpTime(since), cmp.Or(detail, "—")},
		}},
	}
	advertisers := vrrpAdvertisers(group, vip.IP.Is6(), live, local)
	peers := make(map[netip.Addr]struct{})
	for _, peer := range group.Peers {
		peers[peer] = struct{}{}
	}
	for peer := range evidence.Peers {
		peers[peer] = struct{}{}
	}
	for peer := range advertisers {
		peers[peer] = struct{}{}
	}
	delete(peers, source)
	addrs := make([]netip.Addr, 0, len(peers))
	for peer := range peers {
		if !local[peer] {
			addrs = append(addrs, peer)
		}
	}
	slices.SortFunc(addrs, netip.Addr.Compare)
	interval := time.Duration(max(group.AdvertiseInterval, 1)) * time.Second
	for _, addr := range addrs {
		status, priority, seen := "Unknown", "—", "—"
		var notes []string
		ad, heard := advertisers[addr]
		switch {
		case heard && live.Now.Sub(ad.LastSeen) <= vrrpDownInterval(ad, vrrpPriority(group)):
			status = services.VRRPActive
			notes = append(notes, "Heartbeat heard")
			line := fmt.Sprintf("Heartbeat from %s every %s", addr, vrrpSeconds(time.Duration(ad.IntervalMS)*time.Millisecond))
			if role == services.VRRPBackup {
				line += fmt.Sprintf("; this router takes over after %s of silence", vrrpSeconds(vrrpDownInterval(ad, vrrpPriority(group))))
			}
			lead = append(lead, line+".")
			if ad.Priority == 0 {
				status, notes = "Leaving ACTIVE", []string{"Advertised priority 0 to hand over ACTIVE"}
			}
		case liveOK && !receiving:
			notes = append(notes, "No heartbeat, but this router may not receive any while it takes no part")
		case liveOK && live.Now.Sub(live.ListeningSince) >= 3*interval+time.Second:
			status = "Not ACTIVE"
			notes = append(notes, "No heartbeat: BACKUP, INIT, FAULT or offline")
		case liveOK:
			notes = append(notes, "Listening for heartbeats")
		default:
			notes = append(notes, "Heartbeat listener unavailable")
		}
		if heard {
			priority, seen = strconv.Itoa(ad.Priority)+" · advertised", vrrpAgo(live.Now.Sub(ad.LastSeen), ad.LastSeen)
		}
		if observed, ok := evidence.Peers[addr]; ok {
			if !heard && observed.Priority > 0 {
				priority = fmt.Sprintf("%d · last heard %s", observed.Priority, observed.SeenAt.UTC().Format(time.DateOnly))
			}
			verb := "advertised ACTIVE"
			if observed.Priority == 0 {
				verb = "relinquished ACTIVE"
			}
			lead = append(lead, fmt.Sprintf("Keepalived journal: %s last %s at %s UTC with priority %d.", addr, verb, vrrpTime(observed.SeenAt), observed.Priority))
		}
		section.Records = append(section.Records, demo.Record{
			ID: "peer-" + addr.String(), Name: addr.String(), Status: status,
			Values: []string{priority, seen, "—", cmp.Or(strings.Join(notes, ". "), "—")},
		})
	}
	return section, lead
}

func vrrpSwitchHistory(evidence services.VRRPJournal, available bool) demo.Section {
	const limit = 20
	section := demo.Section{ID: "switch", Title: "ACTIVE switch history", Columns: []string{"Time (UTC)"}}
	recent := evidence.Switches[max(0, len(evidence.Switches)-limit):]
	for _, event := range slices.Backward(recent) {
		record := demo.Record{
			ID:     "switch-" + strconv.FormatInt(event.At.UnixMicro(), 10),
			Name:   "Local role change",
			Status: cmp.Or(event.From, "Unknown") + " → " + event.Role,
			Values: []string{vrrpTime(event.At)},
		}
		switch {
		case event.Unrecorded:
			record.Name = "No recorded stop; revealed by the next Keepalived start"
		case event.Role == services.VRRPStopped:
			record.Name = "Keepalived stopped"
		}
		section.Records = append(section.Records, record)
	}
	if len(section.Records) == 0 {
		status := "No switches found in the journal tail"
		if !available {
			status = "Journal unavailable"
		}
		section.Records = []demo.Record{{ID: "no-switch", Name: "Local role change", Status: status, Values: []string{"—"}}}
	}
	return section
}

func vrrpSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Round(time.Millisecond).Seconds(), 'f', -1, 64) + " s"
}

func vrrpAgo(age time.Duration, at time.Time) string {
	switch {
	case age < 0:
		return "now"
	case age < time.Minute:
		return strconv.FormatFloat(age.Seconds(), 'f', 1, 64) + " s ago"
	case age < time.Hour:
		return strconv.Itoa(int(age.Minutes())) + " min ago"
	}
	return vrrpTime(at) + " UTC"
}

func vrrpTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format("2006-01-02 15:04:05")
}
