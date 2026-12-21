package demo

import (
	"fmt"
	"time"
)

type fixtureRange struct {
	ID, Label string
	Points    []Point
}

// Fixture returns a fresh, deterministic snapshot; it never consults the host.
func Fixture(rangeID, scenario string) (Overview, error) {
	ranges := []fixtureRange{
		{ID: "1h", Label: "Last hour", Points: []Point{{"60 min ago", 220, 48}, {"50 min ago", 310, 55}, {"40 min ago", 280, 62}, {"30 min ago", 510, 85}, {"20 min ago", 630, 110}, {"10 min ago", 480, 90}, {"Now", 420, 72}}},
		{ID: "6h", Label: "Last 6 hours", Points: []Point{{"6 h ago", 180, 35}, {"5 h ago", 250, 45}, {"4 h ago", 310, 58}, {"3 h ago", 420, 78}, {"2 h ago", 650, 105}, {"1 h ago", 500, 90}, {"Now", 420, 72}}},
		{ID: "24h", Label: "Last 24 hours", Points: []Point{{"24 h ago", 150, 30}, {"20 h ago", 180, 45}, {"16 h ago", 200, 50}, {"12 h ago", 360, 70}, {"8 h ago", 690, 130}, {"4 h ago", 520, 95}, {"Now", 420, 72}}},
		{ID: "7d", Label: "Last 7 days", Points: []Point{{"7 days ago", 290, 40}, {"6 days ago", 440, 60}, {"5 days ago", 320, 80}, {"4 days ago", 610, 120}, {"3 days ago", 410, 75}, {"2 days ago", 720, 140}, {"Now", 420, 72}}},
	}
	if scenario != "normal" && scenario != "warning" && scenario != "unavailable" {
		return Overview{}, fmt.Errorf("unknown demo scenario %q", scenario)
	}
	var selected *fixtureRange
	var options []RangeOption
	for i := range ranges {
		r := &ranges[i]
		options = append(options, RangeOption{ID: r.ID, Label: r.Label, Selected: r.ID == rangeID})
		if r.ID == rangeID {
			selected = r
		}
	}
	if selected == nil {
		return Overview{}, fmt.Errorf("unknown range %q", rangeID)
	}
	o := Overview{
		PromptHost: "demo-router",
		Scenario:   scenario, RangeID: rangeID, RangeLabel: selected.Label, Points: selected.Points, Ranges: options,
		WANName: "eth0", WANState: "Up", WANAddress: "203.0.113.42", WANPrefix: "2001:db8:4f2a::/56", WANGateway: "203.0.113.1",
		Version: "VyOS 1.5 rolling", Uptime: "12 d 4 h", Refreshed: "2026-01-15 18:42:00 UTC", ConfigState: "Saved",
		ConfigDetail:  "Example state; running-versus-saved parity is simulated.",
		FirewallCount: "12,400", FirewallCountAvailable: true,
		WANLatency: "8.4 ms", WANLoss: "0.0%", WANLease: "21 h",
		CheckState:  "Scheduled sample · 2026-01-15 18:01:00 UTC",
		WANChecks:   []KPI{{Name: "DNS", Value: "2.4 ms"}},
		HostSummary: "47 clients · 31 wired · 16 Wi-Fi", HostSource: "Example accounting · last hour",
		ChartUnit: "Mb/s", ChartMax: 1000, AxisLabels: [5]string{"1,000", "500", "0", "500", "1,000"},
		RootDetails: map[string]string{
			"protocols": "BGP: 2 of 2 peers established",
			"firewall":  "WAN-IN · default drop",
			"nat":       "Source NAT 100 · masquerade",
			"qos":       "Bulk queue · peak delay 19 ms",
			"service":   "DNS 2.4 ms · NTP offset 0.5 ms",
		},
		Events: fixtureOverviewEvents(),
	}
	for _, r := range interfaceRecords() {
		if r.Category == "Loopback" {
			continue
		}
		l := Link{Name: r.Name, State: r.Status, Description: r.Detail, SL: r.SL, Fault: r.ErrorNote, Parent: r.Parent, Speed: r.Values[2], RX: r.RXLabel, TX: r.TXLabel}
		if len(r.Addresses) > 0 {
			l.Address = r.Addresses[0].CIDR
		}
		o.Links = append(o.Links, l)
	}
	for _, r := range fixturePages()["/clients"].Sections[0].Records {
		o.Talkers = append(o.Talkers, Talker{ID: r.ID, Name: r.Name, Address: r.Values[0], Received: r.Values[3], Sent: r.Values[4]})
	}
	switch scenario {
	case "warning":
		o.Alert = "2 example warnings: VPN peer handshake is stale; LAN DHCP pool is 91% allocated."
		o.Verdict = Verdict{"Degraded", "warning", "The LAN DHCP pool is nearly full.", []VerdictReason{{"233 of 256 leases allocated (91%).", "service dhcp-server · LAN", "/services", "2026-01-15 17:02:00 UTC"}}}
		o.RootDetails["service"] += " · LAN DHCP pool 91% allocated"
	case "normal":
		o.Verdict = Verdict{State: "Healthy", Status: "ok", Detail: "No active fixture health checks are reporting a fault."}
	case "unavailable":
		o.Alert = "Example data source unavailable. Some values cannot be displayed."
		o.Verdict = Verdict{State: "Unknown", Status: "unknown", Detail: "No current fixture sample is available.", Reasons: []VerdictReason{{Text: "No current fixture sample is available.", Object: "WAN diagnostics", Path: "/diagnostics"}}}
		o.Version, o.Uptime, o.Refreshed, o.ConfigState, o.ConfigDetail, o.CheckState, o.HostSummary, o.HostSource = "", "", "", "Unknown", "Fixture configuration parity is unavailable.", "Unavailable", "", ""
		o.FirewallCount, o.FirewallCountAvailable = "", false
		o.RootDetails, o.WANChecks = nil, nil
		o.EventsEmpty = "Event data unavailable"
		o.WANName, o.WANState, o.WANAddress = "", "Unknown", "Unavailable"
		o.WANPrefix, o.WANGateway, o.WANLatency, o.WANLoss, o.WANLease = "", "", "", "", ""
		o.Links = nil
		o.Points, o.Talkers, o.Events = nil, nil, nil
	}
	o.Health, o.Clusters = LiftVitals(fixtureClusters(o), "CPU", "Temperature", "Fans", "Power")
	if scenario != "unavailable" {
		o.Ports = physicalPorts()
	}
	if len(o.Points) > 0 {
		last := o.Points[len(o.Points)-1]
		o.WANRX, o.WANTX = fmt.Sprintf("%d %s", last.RX, o.ChartUnit), fmt.Sprintf("%d %s", last.TX, o.ChartUnit)
		o.RXPath = ChartPathWithMax(o.Points, true, o.ChartMax)
		o.TXPath = ChartPathWithMax(o.Points, false, o.ChartMax)
		for _, point := range o.Points {
			o.PeakRX = max(o.PeakRX, point.RX)
			o.PeakTX = max(o.PeakTX, point.TX)
		}
	}
	return o, nil
}

func fixtureOverviewEvents() []Event {
	at := func(h, m, s int) time.Time { return time.Date(2026, 1, 15, h, m, s, 0, time.UTC) }
	return RecentEvents([]Event{
		{at(18, 41, 0), "wg-stale", "WireGuard peer stale", "Handshake older than threshold.", "Warning", "warning", "interfaces wireguard wg0", "/vpn/wireguard"},
		{at(17, 2, 0), "dhcp-pool", "DHCP pool threshold", "LAN pool reached 91% allocation.", "Warning", "warning", "service dhcp-server", "/services"},
		{at(15, 12, 0), "r41", "Commit r41", "Update NTP source.", "Info", "info", "config r41", "/config"},
		{at(14, 58, 0), "link", "WAN link recovered", "Carrier returned after four seconds.", "Info", "ok", "interfaces ethernet eth0", "/interfaces/eth0"},
		{at(14, 57, 56), "wan-down", "WAN link down", "Carrier lost.", "Warning", "warning", "interfaces ethernet eth0", "/interfaces/eth0"},
	}, 5)
}

// fixtureClusters mirrors the live cluster cards; the warning scenario breaches
// one services card (DHCP pool) and one tunnels card (stale WireGuard peer).
func fixtureClusters(o Overview) []VitalGroup {
	if o.Scenario == "unavailable" {
		return Clusters(map[string][]Vital{ClusterWAN: {{ID: CardWANLink, Title: "WAN link", Icon: "icon-internet", Value: "Unknown", Status: "unknown",
			Detail: "No current default route identifies the WAN.", Path: "/internet"}}})
	}
	dhcp := Vital{ID: CardDHCPPools, Title: "DHCP pools", Icon: "icon-records", Value: "78\u00a0%", Detail: "LAN 200 / 256 · fullest of 2 · IPv6 3 · 6 EUI-64", Status: "ok", Path: "/clients?tab=leases", Fallback: "/services"}
	wg := Vital{ID: CardWireGuard, Title: "WireGuard", Icon: "icon-vpn", Value: "6 / 6", Detail: "peers with a handshake in the last 3\u00a0min", Status: "ok", Path: "/vpn/wireguard", Fallback: "/interfaces"}
	if o.Scenario == "warning" {
		dhcp.Value, dhcp.Detail, dhcp.Status = "91\u00a0%", "LAN 233 / 256 · fullest of 2 · IPv6 3 · 6 EUI-64", "warning"
		wg.Value, wg.Detail, wg.Status = "5 / 6", "1 peer stale · no handshake for 3\u00a0min", "warning"
	}
	security := []Vital{
		{ID: CardFirewall, Title: "Firewall", Icon: "icon-firewall", Value: "184 rules", Detail: "filter and NAT rulesets loaded · 3 NAT rules", Status: "ok", Path: "/firewall"},
		{ID: CardFirewallDrops, Title: "Firewall drops", Icon: "icon-shield", Value: "3 /s", Detail: "1.2M dropped since the ruleset loaded", Status: "ok", Path: "/firewall"},
		{ID: CardConntrack, Title: "Conntrack", Icon: "icon-connections", Value: "4.7\u00a0%", Detail: "12.4k of 262k entries · 2.1k NAT", Status: "ok", Path: "/conntrack", Fallback: "/system"},
		{ID: CardOffload, Title: "Offload", Icon: "icon-acceleration", Value: "93.8\u00a0%", Detail: "ASK2 fast path · 9.9k flows", Status: "ok", Path: "/dataplane", Fallback: "/conntrack"},
	}
	if v, ok := FirewallLogVital(o); ok {
		security = append(security, v)
	}
	lan := []Vital{
		{ID: CardErrorsDrops, Title: "Errors & drops", Icon: "icon-counters", Value: "0 errors", Detail: "12 drops · last hour", Status: "ok", Path: "/interfaces"},
		{ID: CardLANHosts, Title: "LAN hosts", Icon: "icon-topology", Value: "47", Detail: "41 reachable · ARP/NDP", Status: "ok", Path: "/clients"},
	}
	if len(o.Talkers) > 0 {
		t := o.Talkers[0]
		lan = append(lan, Vital{ID: CardTopTalker, Title: "Top talker", Icon: "icon-clients", Value: t.Name, Detail: t.Address + " · RX " + t.Received + " · TX " + t.Sent, Status: "ok", Link: "host:" + t.ID})
	}
	return Clusters(map[string][]Vital{
		ClusterWAN: {
			{ID: CardWANLink, Title: "WAN link", Icon: "icon-internet", Value: "Up", Detail: "eth0 · 1G", Status: "ok", Path: "/internet"},
			{ID: CardWANIdentity, Title: "WAN identity", Icon: "icon-internet", Value: "203.0.113.42", Detail: "matches eth0 · no NAT · checked 4m ago · unchanged ≥\u00a03h · IPv6 2001:db8::42", Status: "ok", Path: "/internet"},
			{ID: CardDHCPLease, Title: "DHCP lease", Icon: "icon-clock", Value: "Renews in 9h", Detail: "rebind in 18h · expires in 21h · 1d lease obtained 2h ago", Status: "ok", Link: "iface:eth0"},
			{ID: CardDefaultRoute, Title: "Default route", Icon: "icon-routing", Value: "IPv4 + IPv6", Detail: "eth0 via 203.0.113.1 · IPv6 via fe80::1", Status: "ok", Path: "/routing", Fallback: "/internet"},
			{ID: CardReachability, Title: "Reachability", Icon: "icon-diagnostics", Value: "8.4\u00a0ms", Detail: "upstream · loss 0\u00a0% · range 7.9–9.6\u00a0ms", Status: "ok", Path: "/diagnostics"},
			{ID: CardWANLoad, Title: "WAN load", Icon: "icon-bandwidth", Value: "42\u00a0%", Detail: "RX 420\u00a0Mb/s · TX 72\u00a0Mb/s · 10\u00a0s of 1G link", Status: "ok", Path: "/internet"},
			{ID: CardSpeedTest, Title: "Speed test", Icon: "icon-history", Value: "938 / 412", Detail: "Mb/s down / up · 47\u00a0min ago · −2\u00a0% vs median", Status: "ok", Path: "/internet"},
		},
		ClusterLAN: lan,
		ClusterServices: {
			{ID: CardDNS, Title: "DNS", Icon: "icon-tree", Value: "2.4\u00a0ms", Detail: "scheduled lookup answered", Status: "ok", Path: "/internet"},
			dhcp,
			{ID: CardNTP, Title: "NTP", Icon: "icon-clock", Value: "Synced", Detail: "stratum 2 · offset 0.5\u00a0ms", Status: "ok", Path: "/services"},
			{ID: CardDaemons, Title: "Daemons", Icon: "icon-services", Value: "All 9 up", Detail: "no failed service units", Status: "ok", Path: "/services"},
			{ID: CardContainers, Title: "Containers", Icon: "icon-container", Value: "2 / 2", Detail: "running", Status: "ok", Path: ContainersPath},
		},
		ClusterSecurity: security,
		ClusterTunnels: {
			wg,
			{ID: CardRoutingPeers, Title: "Routing peers", Icon: "icon-routing", Value: "2 / 2", Detail: "BGP established · 14 routes", Status: "ok", Path: "/routing"},
			{ID: CardQoS, Title: "QoS", Icon: "icon-qos", Value: "No drops", Detail: "cake on eth0", Status: "ok", Path: "/qos"},
		},
		ClusterSystem: {
			{ID: CardCPU, Title: "CPU", Icon: "icon-resources", Value: "14\u00a0%", Detail: "hottest core 31\u00a0% · softirq 9\u00a0%", Status: "ok", Path: "/system"},
			{ID: CardMemory, Title: "Memory", Icon: "icon-resources", Value: "24\u00a0%", Detail: "1.9 of 8\u00a0GiB · no swap", Status: "ok", Path: "/system"},
			{ID: CardDisk, Title: "Disk", Icon: "icon-storage", Value: "41\u00a0%", Detail: "/ fullest · eMMC wear 10–20\u00a0%", Status: "ok", Path: "/system"},
			{ID: CardTemperature, Title: "Temperature", Icon: "icon-system", Value: "58\u00a0°C", Detail: "SoC · crit 95\u00a0°C", Status: "ok", Path: "/system"},
			{ID: CardFans, Title: "Fans", Icon: "icon-system", Value: "605\u00a0rpm", Detail: "fan1", Status: "ok", Path: "/system"},
			{ID: CardPower, Title: "Power", Icon: "icon-plug", Value: "9.4\u00a0W", Detail: "USB Power Delivery", Status: "info", Path: "/system"},
		},
	})
}
