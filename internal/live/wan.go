package live

import (
	"context"
	"fmt"
	"math"
	"net/netip"
	"strings"

	"github.com/mihakralj/vyview/internal/collect"
	"github.com/mihakralj/vyview/internal/demo"
	"github.com/mihakralj/vyview/internal/wan"
)

// vitalsRefreshWhileMeasuring is how often, in seconds, an open WAN page
// re-fetches vitals while a speed test runs. Network checks stay cached by TTL.
const vitalsRefreshWhileMeasuring = 15

// WANVitals collects the /internet key vitals for the async fragment. Page
// renders only show the placeholder, so SSE re-renders never touch the network.
func (p *Provider) WANVitals(ctx context.Context, _ string) (demo.WANVitals, error) {
	snap, _ := p.store.Latest()
	var v wan.Vitals
	if p.WAN != nil {
		v = p.WAN.Vitals(ctx)
	}
	wan4, wan6 := wanAddrKPIs(snap.Interfaces)
	out := demo.WANVitals{Metrics: []demo.KPI{
		wan4,
		wan6,
		publicIPKPI("Public IPv4", 4, v.PublicV4, wan4.Value, p.WAN != nil),
		publicIPKPI("Public IPv6", 6, v.PublicV6, wan6.Value, p.WAN != nil),
		dnsKPI(v.DNS, p.WAN != nil),
		clockKPI(v.NTP, p.WAN != nil),
	}}
	down, up := speedKPIs(v.Speed)
	out.Metrics = append(out.Metrics, down, up)
	out.Tables = []demo.VitalsTable{dnsTable(v.DNS, p.WAN != nil), ntpTable(v.NTP, p.WAN != nil), speedTable(v.Speed)}
	if v.Speed.Running != "" {
		out.Refresh = vitalsRefreshWhileMeasuring
	}
	if p.WAN == nil {
		out.Updated = "Interface data only; network checks are off"
	} else {
		out.Updated = "Checked " + v.At.Format("15:04:05") + " UTC · refreshed at most once a minute"
	}
	return out, nil
}

func wanAddrKPIs(snap collect.InterfaceSnapshot) (v4, v6 demo.KPI) {
	v4 = demo.KPI{Name: "WAN IPv4", Value: "—", Detail: "No IPv4 default route", Status: "warning"}
	if dr := snap.DefaultRoute; dr != nil && dr.Family != 6 {
		v4.Detail = routeDetail(dr)
		if iface := findIface(snap, dr.IfName); iface != nil {
			if a := firstAddrOfScope(iface.Addresses, "IPv4"); a != nil {
				v4.Value, v4.Status = addrOnly(a.CIDR), "ok"
				if a.Meta != "" {
					v4.Detail += " · " + a.Meta
				}
				if ip, err := netip.ParseAddr(v4.Value); err == nil {
					switch {
					case wan.IsSharedAddr(ip):
						v4.Detail += " · CGNAT address"
					case ip.IsPrivate():
						v4.Detail += " · behind upstream NAT"
					}
				}
			} else {
				v4.Detail = "No IPv4 address on " + dr.IfName
			}
		}
	}
	v6 = demo.KPI{Name: "WAN IPv6", Value: "—", Detail: "No IPv6 default route", Status: "info"}
	if dr := snap.DefaultRoute6; dr != nil {
		v6.Detail, v6.Status = routeDetail(dr), "ok"
		var gua *collect.Address
		if iface := findIface(snap, dr.IfName); iface != nil {
			for i := range iface.Addresses {
				if a := &iface.Addresses[i]; a.Scope == "IPv6 GUA" && !a.Tentative {
					gua = a
					break
				}
			}
		}
		if gua != nil {
			v6.Value = addrOnly(gua.CIDR)
			if gua.Meta != "" {
				v6.Detail += " · " + gua.Meta
			}
		} else {
			v6.Detail, v6.Status = "No global IPv6 address on "+dr.IfName, "warning"
		}
	}
	return v4, v6
}

func findIface(snap collect.InterfaceSnapshot, name string) *collect.Interface {
	for i := range snap.Interfaces {
		if snap.Interfaces[i].Name == name {
			return &snap.Interfaces[i]
		}
	}
	return nil
}

func routeDetail(dr *collect.DefaultRoute) string {
	if dr.Gateway == "" {
		return dr.IfName
	}
	return dr.IfName + " · via " + dr.Gateway
}

func addrOnly(cidr string) string {
	if i := strings.IndexByte(cidr, '/'); i >= 0 {
		return cidr[:i]
	}
	return cidr
}

func publicIPKPI(name string, family int, ip wan.PublicIP, wanAddr string, enabled bool) demo.KPI {
	k := demo.KPI{Name: name, Value: "—", Detail: "Not checked", Status: "unknown"}
	if !enabled {
		return k
	}
	if ip.Addr == "" {
		k.Detail, k.Status = ip.Err, "warning"
		if family == 6 {
			k.Status = "info"
		}
		if k.Detail == "" {
			k.Detail = "No answer"
		}
		return k
	}
	k.Value, k.Status = ip.Addr, "ok"
	switch {
	case ip.Addr == wanAddr:
		k.Detail = ip.Source + " · matches WAN"
		if family == 4 {
			k.Detail += " (no NAT)"
		}
	case family == 4:
		k.Detail = ip.Source + " · upstream NAT"
	default:
		k.Detail = ip.Source + " · differs from WAN address"
	}
	return k
}

func formatLatency(ms float64) string {
	if ms >= 999.5 {
		return fmt.Sprintf("%.2f s", ms/1000)
	}
	return fmt.Sprintf("%.3g ms", ms)
}

// upstreamRank orders resolvers by how directly they reflect upstream DNS.
var upstreamRank = map[string]int{"Forwarder": 0, "System resolver": 1, "Router recursor": 2, "Zone forwarder": 3}

func dnsKPI(d wan.DNSSetup, enabled bool) demo.KPI {
	k := demo.KPI{Name: "DNS", Value: "—", Detail: "Not checked", Status: "unknown"}
	if !enabled {
		return k
	}
	if len(d.Resolvers) == 0 {
		k.Detail, k.Status = "No resolvers configured", "warning"
		return k
	}
	var best *wan.Resolver
	answered, total := 0, 0
	protocols := []string{}
	for i := range d.Resolvers {
		r := &d.Resolvers[i]
		if r.Role == "Zone forwarder" {
			continue
		}
		total++
		if !contains(protocols, r.Protocol) {
			protocols = append(protocols, r.Protocol)
		}
		if !r.Answered {
			continue
		}
		answered++
		if best == nil || upstreamRank[r.Role] < upstreamRank[best.Role] ||
			(upstreamRank[r.Role] == upstreamRank[best.Role] && r.LatencyMs < best.LatencyMs) {
			best = r
		}
	}
	k.Detail = strings.Join(append([]string{d.Mode}, protocols...), " · ")
	if total > 0 {
		k.Detail += fmt.Sprintf(" · %d of %d answered", answered, total)
	}
	switch {
	case best == nil:
		k.Status = "critical"
	case answered < total:
		k.Value, k.Status = formatLatency(best.LatencyMs), "warning"
	default:
		k.Value, k.Status = formatLatency(best.LatencyMs), "ok"
	}
	return k
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func dnsTable(d wan.DNSSetup, enabled bool) demo.VitalsTable {
	t := demo.VitalsTable{ID: "dns", Title: "DNS resolvers", Caption: d.Mode,
		Columns: []string{"Role", "Server", "Zone", "Protocol", "Latency", "State"}, Empty: "No resolvers configured."}
	if !enabled {
		t.Empty = "Not checked."
		return t
	}
	for _, r := range d.Resolvers {
		zone := r.Zone
		if zone == "" {
			zone = "—"
		}
		row := demo.VitalsRow{Cells: []string{r.Role, r.Server, zone, r.Protocol, "—"}}
		if r.Answered {
			row.Cells[4] = formatLatency(r.LatencyMs)
			if r.Probe == "TCP connect" {
				row.Cells[4] += " (TCP connect)"
			}
			row.State, row.Status = "Answered", "ok"
		} else {
			row.State, row.Status = r.Err, "warning"
			if row.State == "" {
				row.State = "No answer"
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func clockKPI(n wan.NTPStatus, enabled bool) demo.KPI {
	k := demo.KPI{Name: "Clock offset", Value: "—", Detail: "Not checked", Status: "unknown"}
	if !enabled {
		return k
	}
	tr := n.Tracking
	if tr == nil {
		k.Detail, k.Status = n.Err, "warning"
		return k
	}
	k.Value = wan.DescribeClockOffset(tr.OffsetMs)
	parts := []string{fmt.Sprintf("Stratum %d", tr.Stratum)}
	if tr.Reference != "" {
		parts = append(parts, tr.Reference)
	}
	parts = append(parts, wan.DescribeFrequency(tr.FreqPPM))
	k.Detail = strings.Join(parts, " · ")
	off := math.Abs(tr.OffsetMs)
	switch {
	case strings.EqualFold(tr.Leap, "Not synchronised"):
		k.Detail, k.Status = "Not synchronised · "+k.Detail, "critical"
	case off < 100:
		k.Status = "ok"
	case off < 1000:
		k.Status = "warning"
	default:
		k.Status = "critical"
	}
	return k
}

var sourceStatus = map[string]string{"Selected": "ok", "Combined": "ok", "Not combined": "info"}

func ntpTable(n wan.NTPStatus, enabled bool) demo.VitalsTable {
	t := demo.VitalsTable{ID: "ntp", Title: "Time sources", Caption: "chrony",
		Columns: []string{"Source", "Mode", "Stratum", "Poll", "Reach", "Last sample", "Offset", "Error"}, Empty: "chrony reports no sources."}
	if !enabled {
		t.Empty = "Not checked."
		return t
	}
	if n.Tracking == nil && n.Err != "" {
		t.Empty = n.Err + "."
	}
	if n.Tracking != nil && n.Tracking.Reference != "" {
		t.Caption = "chrony · reference " + n.Tracking.Reference
	}
	for _, s := range n.Sources {
		last, offset, errMs := "never", "—", "—"
		if s.LastRxSec >= 0 {
			last = fmt.Sprintf("%d s ago", s.LastRxSec)
			offset = fmt.Sprintf("%+.3f ms", s.OffsetMs)
			errMs = "±" + wan.FormatDuration(s.ErrorMs)
		}
		status := sourceStatus[s.State]
		if status == "" {
			status = "warning"
		}
		t.Rows = append(t.Rows, demo.VitalsRow{
			Cells: []string{s.Address, s.Mode, fmt.Sprint(s.Stratum), fmt.Sprintf("%d s", s.PollSec),
				fmt.Sprintf("%d/8", wan.ReachCount(s.Reach)), last, offset, errMs},
			State: s.State, Status: status,
		})
	}
	if len(t.Rows) > 0 {
		t.Columns = append(t.Columns, "State")
	}
	return t
}

func speedKPIs(s wan.SpeedStatus) (down, up demo.KPI) {
	down = demo.KPI{Name: "Download", Value: "—", Status: "info"}
	up = demo.KPI{Name: "Upload", Value: "—", Status: "info"}
	switch {
	case !s.Enabled:
		down.Detail, up.Detail = "Speed tests are turned off", "Speed tests are turned off"
		down.Status, up.Status = "unknown", "unknown"
	case !s.HasRun && s.Running != "":
		down.Detail = "First run in progress · " + s.Running
		up.Detail = down.Detail
	case !s.HasRun && s.Offline != "":
		down.Detail, up.Detail = "Waiting for an internet connection", "Waiting for an internet connection"
	case !s.HasRun:
		down.Detail = "First run at " + s.Next.UTC().Format("15:04") + " UTC"
		up.Detail = down.Detail
	default:
		d, u, _ := s.Latest.Medians()
		at := s.Latest.Done.UTC().Format("15:04") + " UTC"
		down = speedKPI("Download", d, countUsable(s.Latest, true), at)
		up = speedKPI("Upload", u, countUsable(s.Latest, false), at)
	}
	return down, up
}

func speedKPI(name string, bps float64, n int, at string) demo.KPI {
	if math.IsNaN(bps) || bps <= 0 {
		return demo.KPI{Name: name, Value: "—", Detail: "No provider measured it · " + at, Status: "warning"}
	}
	noun := "providers"
	if n == 1 {
		noun = "provider"
	}
	return demo.KPI{Name: name, Value: formatRate(bps), Detail: fmt.Sprintf("Median of %d %s · %s", n, noun, at), Status: "ok"}
}

func countUsable(run wan.SpeedRun, download bool) int {
	n := 0
	for _, r := range run.Results {
		if r.Usable() && ((download && r.DownBps > 0) || (!download && r.UpBps > 0)) {
			n++
		}
	}
	return n
}

func speedTable(s wan.SpeedStatus) demo.VitalsTable {
	t := demo.VitalsTable{ID: "speed", Title: "Bandwidth by provider",
		Columns: []string{"Provider", "Download", "Upload", "Latency", "Data", "Result"}}
	switch {
	case !s.Enabled:
		t.Empty = "Speed tests are turned off. The vyview log at startup gives the reason."
		return t
	case !s.HasRun:
		switch {
		case s.Running != "":
			t.Empty = "First run in progress: measuring " + s.Running + "."
		case s.Offline != "":
			t.Empty = "No run yet: waiting for an internet connection (" + s.Offline + "). Next check " + s.Next.UTC().Format("15:04") + " UTC."
		default:
			t.Empty = "No run yet. " + strings.TrimPrefix(speedNext(s), " · ")
		}
		return t
	}
	t.Caption = "Run at " + s.Latest.Done.UTC().Format("15:04") + " UTC"
	switch {
	case s.Running != "":
		t.Caption += speedNext(s) + " · measuring " + s.Running + " now"
	case s.Offline != "":
		t.Caption += " · waiting for an internet connection (" + s.Offline + ") · next check " + s.Next.UTC().Format("15:04") + " UTC"
	default:
		t.Caption += speedNext(s)
	}
	for _, r := range s.Latest.Results {
		row := demo.VitalsRow{Cells: []string{r.Provider, rateOrDash(r.DownBps), rateOrDash(r.UpBps), "—", "—"}}
		if r.LatencyMs > 0 {
			row.Cells[3] = wan.FormatDuration(r.LatencyMs)
		}
		if b := r.DownBytes + r.UpBytes; b > 0 {
			row.Cells[4] = formatBytes(uint64(b))
		}
		switch {
		case r.Status == "complete" && r.Usable():
			row.State, row.Status = "Complete", "ok"
		case r.Usable():
			row.State, row.Status = "Partial", "info"
			if r.StopReason != "" {
				row.State += " · " + r.StopReason
			}
		default:
			row.State, row.Status = "Failed", "warning"
			if r.Detail != "" {
				row.State += " · " + r.Detail
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func speedNext(s wan.SpeedStatus) string {
	if s.Next.IsZero() {
		return ""
	}
	return " · next " + s.Next.UTC().Format("15:04") + " UTC"
}

func rateOrDash(bps float64) string {
	if bps <= 0 {
		return "—"
	}
	return formatRate(bps)
}
