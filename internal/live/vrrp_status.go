package live

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/services"
)

// vrrpStatus explains a router that has no heartbeat to plot: ACTIVE, holding the
// address without a recorded role, or without Keepalived. Standbys are silent by
// design (RFC 9568), so it never rates one as healthy or failed. BACKUP and the
// remaining roles return nil and keep the heartbeat chart.
func vrrpStatus(vip interfaceVIP, source netip.Addr, journal cachedVRRPJournal, live probe.VRRPSnapshot, liveOK bool, local map[netip.Addr]bool, neighbors []collect.Neighbor) *demo.VRRPView {
	role, since, _ := vrrpLocalRole(vip.group, journal)
	held := local[vip.IP]
	peers := vrrpKnownPeers(vip.group, journal.groups[vip.group.Name], live, local, source)
	switch {
	case role == services.VRRPStopped:
		return vrrpStoppedStatus(vip, held, peers)
	case role == services.VRRPActive, role == "Unknown" && held:
	default:
		return nil
	}

	view := &demo.VRRPView{Tone: "ok", Headline: fmt.Sprintf("This router is ACTIVE and holds %s", vip.IP)}
	switch {
	case role != services.VRRPActive:
		view.Headline = fmt.Sprintf("This router holds %s", vip.IP)
		view.Detail = "The retained Keepalived journal does not record its current role."
	case !since.IsZero():
		view.Detail = fmt.Sprintf("For %s, since %s UTC", vrrpSpan(time.Since(since)), vrrpTime(since))
	}
	if role == services.VRRPActive && !held && vip.InterfacePresent {
		view.Tone, view.Headline = "warning", fmt.Sprintf("This router is ACTIVE, but %s was not found on it", vip.IP)
	}

	rival, conflict := vrrpRival(vip.group, live, liveOK && held, local, since)
	switch {
	case conflict:
		view.Tone, view.Headline = "critical", fmt.Sprintf("Two routers claim %s", vip.IP)
		view.Detail = fmt.Sprintf("%s also sends heartbeats, with priority %d. Clients may reach either router.", rival.Source, rival.Priority)
		view.Facts = vrrpConflictFacts(vip, rival)
		return view
	case !liveOK:
		if view.Tone == "ok" {
			view.Tone = "warning"
		}
		view.Facts = append(view.Facts, demo.VRRPFact{Tone: "warning", Title: "Conflicts can’t be checked",
			Detail: "The heartbeat listener is unavailable, so a second ACTIVE router would go unnoticed. Check", Command: "vyview-probe.service"})
	default:
		view.Facts = append(view.Facts, vrrpQuietFact(vip.group, live, local))
	}
	view.Facts = append(view.Facts, vrrpStandbyFacts(vip.group, peers, neighbors)...)
	view.Takeover = vrrpTakeover(vip, journal, live, local, source)
	return view
}

func vrrpStoppedStatus(vip interfaceVIP, held bool, peers []netip.Addr) *demo.VRRPView {
	view := &demo.VRRPView{Tone: "critical", Headline: "Keepalived is not running here",
		Detail: fmt.Sprintf("This router takes no part in %s, and %s is not on it.", vip.group.Name, vip.IP)}
	if held {
		view.Detail = fmt.Sprintf("This router takes no part in %s, but %s is still on it. Another router may hold it too.", vip.group.Name, vip.IP)
	}
	check := demo.VRRPFact{Tone: "info", Title: "What to check", Detail: "Read the journal of", Command: "keepalived.service"}
	if len(peers) > 0 {
		check.After = fmt.Sprintf("here, then check the role of %s.", vrrpJoin(peers))
	}
	view.Facts = []demo.VRRPFact{{Tone: "unknown", Title: "Who is ACTIVE? A silent member proves nothing",
		Detail: "Without Keepalived, this router may no longer receive other routers’ heartbeats."}, check}
	return view
}

// vrrpKnownPeers lists the other members from configuration, the journal and heartbeats.
func vrrpKnownPeers(group services.VRRPGroup, evidence services.VRRPJournal, live probe.VRRPSnapshot, local map[netip.Addr]bool, source netip.Addr) []netip.Addr {
	peers := slices.Clone(group.Peers)
	for addr := range evidence.Peers {
		peers = append(peers, addr)
	}
	for _, v6 := range []bool{false, true} {
		for addr := range vrrpAdvertisers(group, v6, live, local) {
			peers = append(peers, addr)
		}
	}
	peers = slices.DeleteFunc(peers, func(addr netip.Addr) bool { return addr == source || local[addr] })
	slices.SortFunc(peers, netip.Addr.Compare)
	return slices.Compact(peers)
}

// vrrpRival finds another router whose heartbeats continue after this one became
// ACTIVE. The two may overlap by an interval while one of them gives way.
func vrrpRival(group services.VRRPGroup, live probe.VRRPSnapshot, usable bool, local map[netip.Addr]bool, since time.Time) (probe.VRRPAdvertiser, bool) {
	var rival probe.VRRPAdvertiser
	if !usable {
		return rival, false
	}
	found := false
	// One VRRP instance may carry addresses of both families, so its heartbeats can use either.
	for _, v6 := range []bool{false, true} {
		for _, ad := range vrrpAdvertisers(group, v6, live, local) {
			overlap := 2 * time.Duration(ad.IntervalMS) * time.Millisecond
			current := ad.Priority > 0 && live.Now.Sub(ad.LastSeen) <= vrrpDownInterval(ad, vrrpPriority(group))
			if current && ad.LastSeen.Sub(since) > overlap && (!found || ad.Priority > rival.Priority) {
				rival, found = ad, true
			}
		}
	}
	return rival, found
}

func vrrpConflictFacts(vip interfaceVIP, rival probe.VRRPAdvertiser) []demo.VRRPFact {
	ours := vrrpPriority(vip.group)
	why := fmt.Sprintf("This router has priority %d. One of the two probably can’t hear the other, or rejects its heartbeats.", ours)
	if rival.Priority < ours {
		why = fmt.Sprintf("This router has priority %d, so %s should give way. It probably can’t hear this router.", ours, rival.Source)
	}
	path := "IP protocol 112"
	if len(vip.group.Peers) == 0 {
		group := "224.0.0.18"
		if strings.Contains(rival.Source, ":") {
			group = "ff02::12"
		}
		path += " or multicast " + group
	}
	return []demo.VRRPFact{
		{Tone: "info", Title: "Why", Detail: why},
		{Tone: "info", Title: "What to check", Detail: fmt.Sprintf("Look for a firewall or switch that drops %s between the routers, and compare the VRRP version, interval and authentication on both.", path)},
	}
}

// vrrpQuietFact states what the listener has heard from other routers, never more than that.
func vrrpQuietFact(group services.VRRPGroup, live probe.VRRPSnapshot, local map[netip.Addr]bool) demo.VRRPFact {
	var last probe.VRRPAdvertiser
	for _, v6 := range []bool{false, true} {
		for _, ad := range vrrpAdvertisers(group, v6, live, local) {
			if ad.LastSeen.After(last.LastSeen) {
				last = ad
			}
		}
	}
	listening := live.Now.Sub(live.ListeningSince)
	switch {
	case last.Source != "":
		return demo.VRRPFact{Tone: "ok", Title: "No other router claims it now",
			Detail: fmt.Sprintf("The last heartbeat from another router came from %s at %s UTC.", last.Source, vrrpTime(last.LastSeen))}
	case listening < 3*vrrpInterval(group)+time.Second:
		return demo.VRRPFact{Tone: "unknown", Title: "Listening for other routers", Detail: "The heartbeat listener has just started."}
	}
	return demo.VRRPFact{Tone: "ok", Title: "No other router heard claiming it",
		Detail: fmt.Sprintf("No heartbeat from another router on %s in the %s the listener has been running.", group.Interface, vrrpSpan(listening))}
}

func vrrpStandbyFacts(group services.VRRPGroup, peers []netip.Addr, neighbors []collect.Neighbor) []demo.VRRPFact {
	var facts []demo.VRRPFact
	if len(peers) == 0 {
		return append(facts, demo.VRRPFact{Tone: "unknown", Title: "No other member has been seen",
			Detail: "A standby that never took over leaves no trace here. There may be one, or none."})
	}
	facts = append(facts, demo.VRRPFact{Tone: "unknown", Title: "Is a standby ready? Can’t be seen from here",
		Detail: "A BACKUP router sends nothing. A healthy one, a faulted one and one that is switched off all look the same."})
	// Unicast heartbeats keep the neighbour entry of a configured peer fresh; multicast never creates one.
	var up []netip.Addr
	for _, n := range neighbors {
		addr, err := netip.ParseAddr(n.IP)
		if err == nil && n.IfName == group.Interface && slices.Contains(group.Peers, addr) && slices.Contains([]string{"Reachable", "Delay", "Probe"}, n.State) {
			up = append(up, addr)
		}
	}
	if len(up) > 0 {
		slices.SortFunc(up, netip.Addr.Compare)
		facts = append(facts, demo.VRRPFact{Tone: "info", Title: vrrpJoin(up) + " answered on " + group.Interface,
			Detail: "The machine was up on the network within about the last minute. That does not show whether Keepalived runs on it."})
	}
	return append(facts, demo.VRRPFact{Tone: "info", Title: "Check it on the standby",
		Detail: fmt.Sprintf("On %s, run", vrrpJoin(peers)), Command: "show vrrp", After: fmt.Sprintf("or open its %s page. Expect BACKUP.", group.Name)})
}

func vrrpInterval(group services.VRRPGroup) time.Duration {
	return time.Duration(max(group.AdvertiseInterval, 1)) * time.Second
}

// vrrpTakeover calculates how long a working standby would wait, from the highest
// peer priority on record, and reports the last time another router was ACTIVE.
func vrrpTakeover(vip interfaceVIP, journal cachedVRRPJournal, live probe.VRRPSnapshot, local map[netip.Addr]bool, source netip.Addr) *demo.VRRPTakeover {
	evidence := journal.groups[vip.group.Name]
	var last netip.Addr
	var seen services.VRRPPeerObservation
	priority := 0
	for _, addr := range vrrpKnownPeers(vip.group, evidence, live, local, source) {
		if obs := evidence.Peers[addr]; obs.Priority > 0 {
			priority = max(priority, obs.Priority)
			if obs.SeenAt.After(seen.SeenAt) {
				last, seen = addr, obs
			}
		}
	}
	for _, v6 := range []bool{false, true} {
		for addr, ad := range vrrpAdvertisers(vip.group, v6, live, local) {
			priority = max(priority, ad.Priority)
			if ad.Priority > 0 && ad.LastSeen.After(seen.SeenAt) {
				last, seen = addr, services.VRRPPeerObservation{Priority: ad.Priority, SeenAt: ad.LastSeen}
			}
		}
	}

	version := vip.group.Version
	if !vip.IP.Is4() {
		version = 3
	}
	interval := vrrpInterval(vip.group)
	longest := 3*interval + vrrpSkew(version, 0, interval)
	skew := vrrpSkew(version, max(priority, 1), interval)
	clean, crash := vrrpRounded(skew), vrrpRounded(3*interval+skew)
	reason := fmt.Sprintf("Three missed %s heartbeats, plus %s for priority %d.", vrrpSeconds(interval), clean, priority)
	if priority == 0 {
		clean = "up to " + vrrpSeconds(vrrpSkew(version, 0, interval))
		crash = fmt.Sprintf("%s to %s", strings.TrimSuffix(vrrpSeconds(3*interval), " s"), vrrpSeconds(longest))
		reason = fmt.Sprintf("Three missed %s heartbeats, plus a delay that depends on the standby’s priority.", vrrpSeconds(interval))
	}
	out := &demo.VRRPTakeover{
		Note: fmt.Sprintf("How long a working standby waits before it takes %s. Calculated, not measured.", vip.IP),
		Waits: []demo.VRRPWait{
			{Label: "Keepalived stopped cleanly", Time: clean, Pct: 100 * float64(skew) / float64(longest), Detail: "A stopping ACTIVE router announces it with a priority 0 heartbeat."},
			{Label: "Crash, power loss or cut cable", Time: crash, Pct: 100 * float64(3*interval+skew) / float64(longest), Detail: reason},
		},
		LastTitle: "Last time another router was ACTIVE",
	}
	if !last.IsValid() {
		out.Last = []string{"Not on record. The retained Keepalived journal and the heartbeat listener show no other ACTIVE router."}
		if !journal.available {
			out.Last = []string{"The Keepalived journal is unavailable."}
		}
		return out
	}
	out.Ago = vrrpSpan(time.Since(seen.SeenAt)) + " ago"
	story := fmt.Sprintf("%s was last heard as ACTIVE at %s UTC, with priority %d.", last, vrrpTime(seen.SeenAt), seen.Priority)
	if left, back, ok := vrrpAbsence(evidence.Switches, seen.SeenAt); ok {
		cause := fmt.Sprintf("This router left ACTIVE for %s at %s UTC.", left.Role, vrrpTime(left.At))
		switch {
		case left.Unrecorded:
			cause = "This router stopped without a record of when."
		case left.Role == services.VRRPStopped:
			cause = fmt.Sprintf("Keepalived stopped here at %s UTC.", vrrpTime(left.At))
		}
		story = fmt.Sprintf("%s %s was ACTIVE with priority %d until this router took over again at %s UTC.", cause, last, seen.Priority, vrrpTime(back))
	}
	out.Last = []string{story, "That does not show whether it is ready now."}
	return out
}

// vrrpAbsence returns the local departure from ACTIVE and the return to it that enclose at.
func vrrpAbsence(switches []services.VRRPSwitch, at time.Time) (left services.VRRPSwitch, back time.Time, ok bool) {
	for i := 1; i < len(switches); i++ {
		prev, next := switches[i-1], switches[i]
		if prev.From == services.VRRPActive && next.Role == services.VRRPActive && !at.Before(prev.At) && !at.After(next.At) {
			return prev, next.At, true
		}
	}
	return services.VRRPSwitch{}, time.Time{}, false
}

func vrrpJoin(addrs []netip.Addr) string {
	names := make([]string, len(addrs))
	for i, addr := range addrs {
		names[i] = addr.String()
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// vrrpRounded shows two decimals: enough to compare waits without implying a measurement.
func vrrpRounded(d time.Duration) string {
	return fmt.Sprintf("%.2f s", d.Seconds())
}

// vrrpSpan is a duration in its two largest units, at minute precision.
func vrrpSpan(d time.Duration) string {
	minutes := int(d.Minutes())
	days, hours := minutes/(24*60), minutes/60%24
	unit := func(n int, name string) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprintf("%d %s", n, name)
	}
	dayName := "days"
	if days == 1 {
		dayName = "day"
	}
	parts := []string{unit(days, dayName), unit(hours, "h"), unit(minutes%60, "min")}
	if days > 0 {
		parts = parts[:min(2, len(parts))]
	}
	if days > 1 {
		parts = parts[:1]
	}
	return cmp.Or(strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " "), "less than a minute")
}
