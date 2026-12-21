package demo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hw-offload/vyview/internal/logs"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

type Fixtures struct{}

func Handler() (http.Handler, error) {
	return newHandler(Fixtures{}, Options{}, fixtureScenario)
}

func fixtureScenario(raw string) (string, ShellMeta, error) {
	meta := ShellMeta{Hostname: "demo-router", Footer: "Demonstration only · No router is connected · All data is simulated"}
	if raw == "" {
		raw = "warning"
	}
	switch raw {
	case "normal", "warning":
		meta.Config = fixtureTree
		meta.Interfaces = make(map[string]bool)
		for _, iface := range interfaceRecords() {
			meta.Interfaces[iface.Name] = true
		}
	case "unavailable":
	default:
		return "", ShellMeta{}, errors.New("unknown demo scenario")
	}
	meta.RootSections = make(map[string][]Section)
	for _, path := range []string{"/config", "/logs", "/clients", "/internet"} {
		page, err := (Fixtures{}).Page(context.Background(), path, "24h", raw)
		if err != nil {
			return "", ShellMeta{}, err
		}
		for _, sec := range page.Sections {
			meta.RootSections[path] = append(meta.RootSections[path], Section{ID: sec.ID, Title: sec.Title, Root: sec.Root})
		}
	}
	return raw, meta, nil
}

func shell(path, heading, scenario, rangeID, theme string) Shell {
	scenario, meta, _ := fixtureScenario(scenario)
	return shellWithMeta(path, heading, scenario, rangeID, theme, meta)
}

func (Fixtures) Overview(_ context.Context, rangeID, scenario string) (Overview, error) {
	return Fixture(rangeID, scenario)
}

var fixtureCountScans sync.Map

var fixtureImages = []logs.Image{
	{Name: "2026.09.01-0034-rolling", LastWrite: time.Date(2026, 10, 27, 20, 48, 0, 0, time.UTC)},
	{Name: "2026.06.24-0045-rolling", LastWrite: time.Date(2026, 6, 28, 17, 24, 0, 0, time.UTC)},
}

const fixtureCountScan = 800 * time.Millisecond

// LogsPage scales an hourly per-source profile to window and keeps the journal
// rows written by sources, matching live /logs.
func (f Fixtures) LogsPage(ctx context.Context, q logs.PageQuery, scenario string) (Page, error) {
	scale := map[string][2]int{"1m": {1, 60}, "10m": {1, 6}, "1h": {1, 1}, "24h": {24, 1}, "7d": {168, 1}}[q.Window]
	if scale[0] == 0 {
		return Page{}, ErrNotFound
	}
	page, err := f.Page(ctx, "/logs", "24h", scenario)
	if err != nil {
		return Page{}, err
	}
	n := func(perHour int) int { return perHour * scale[0] / scale[1] }
	summary := &LogSummary{Query: q}
	// The normal 7 d example mimics a live cold scan: counts arrive shortly
	// after the first request while the journal table renders immediately.
	if q.Window == "7d" && scenario == "normal" {
		started, _ := fixtureCountScans.LoadOrStore(q.Window, time.Now())
		summary.Pending = time.Since(started.(time.Time)) < fixtureCountScan
	}
	for _, src := range []logs.SourceCounts{
		{Name: "kea-dhcp4", Levels: [8]int{3: 1, 4: 2, 6: 40}},
		{Name: "kernel", Levels: [8]int{4: 8, 5: 12, 6: 96, 7: 540}},
		{Name: logs.KernelFirewallSource, Levels: [8]int{4: 302}},
		{Name: "wireguard", Levels: [8]int{4: 4, 6: 12}},
		{Name: "pdns-recursor", Levels: [8]int{6: 58, 7: 20}},
		{Name: "sshd", Levels: [8]int{6: 6}},
	} {
		for i, count := range src.Levels {
			src.Levels[i] = n(count)
		}
		if src.Total() > 0 && scenario != "unavailable" && !summary.Pending {
			summary.Sources = append(summary.Sources, LogSource{SourceCounts: src, Selectable: true})
		}
	}
	summary.Images = fixtureImages
	if q.Image != "" && !slices.ContainsFunc(fixtureImages, func(i logs.Image) bool { return i.Name == q.Image }) {
		return Page{}, ErrNotFound
	}
	page.LogSummary = summary
	journal := &page.Sections[0]
	records := slices.Clone(journal.Records)
	if scenario == "normal" {
		for i := range 203 {
			p := logs.Priorities[i%len(logs.Priorities)]
			message := fmt.Sprintf("Example journal entry %03d", i+1)
			records = append(records, row(fmt.Sprintf("log-%03d", i+1), "kernel", p.Label, message, "", "14:00", "kernel", message))
		}
		for i, message := range []string{
			"[ipv4-NAM-INT-LOC-99-D]IN=eth1 OUT= SRC=192.168.1.194 DST=255.255.255.255 PROTO=UDP DPT=59387",
			"[ipv4-NAM-EXT-LOC-40-A]IN=eth0 OUT= SRC=203.0.113.9 DST=198.51.100.2 PROTO=ICMP TYPE=8",
		} {
			records = append(records, row(fmt.Sprintf("fw-%d", i+1), "kernel", "Warning", message, "", "14:00", "kernel", message))
		}
	}
	records = slices.DeleteFunc(records, func(r Record) bool {
		source := r.Values[1]
		if strings.HasPrefix(r.Values[2], "[ipv") {
			source = logs.KernelFirewallSource
		}
		if len(q.Sources) > 0 && !slices.Contains(q.Sources, source) {
			return true
		}
		return !slices.ContainsFunc(logs.Priorities[:q.Priority+1], func(p struct{ Keyword, Label string }) bool { return p.Label == r.Status })
	})
	start := 0
	for _, cursor := range []string{q.Older, q.Newer} {
		if raw, ok := strings.CutPrefix(cursor, "i="); ok {
			if i, err := strconv.Atoi(raw); err == nil && i >= 0 && i < len(records) {
				start = i
			}
		}
	}
	end := min(start+logs.PageSize, len(records))
	journal.Records = records[start:end]
	if start > 0 {
		summary.Newer = fmt.Sprintf("i=%d", max(0, start-logs.PageSize))
	}
	if end < len(records) {
		summary.Older = fmt.Sprintf("i=%d", end)
	}
	scope := "all sources"
	if len(q.Sources) > 0 {
		scope = strings.Join(q.Sources, ", ")
	}
	if q.Image != "" {
		scope += " of image " + q.Image
	}
	summary.Scope = fmt.Sprintf("Newest %s from %s in this example journal.", CountNoun(len(journal.Records), "entry", "entries"), scope)
	return page, nil
}

func (Fixtures) Page(_ context.Context, path, rangeID, scenario string) (Page, error) {
	var page Page
	if strings.HasPrefix(path, "/interfaces/") {
		var found bool
		page, found = interfaceDetail(strings.TrimPrefix(path, "/interfaces/"), rangeID)
		if !found {
			return Page{}, ErrNotFound
		}
	} else {
		pages := fixturePages()
		if path == "/internet" {
			page = pages["/diagnostics"]
			page.Title, page.Description = "WAN", "Example uplink and scheduled reachability measurements."
			o, err := Fixture(rangeID, scenario)
			if err != nil {
				return Page{}, err
			}
			page.Sections = append(page.Sections, Section{ID: "link", Title: "WAN link", Columns: []string{"RX", "TX"}, Records: []Record{
				row("uplink", o.WANName, o.WANState, "Default-route interface in the example topology.", "/interfaces/"+o.WANName, o.WANRX, o.WANTX),
			}})
			bandwidth, note := demoBandwidth(scenario)
			page.Sections = append([]Section{{ID: "vitals", Title: "Vitals", Root: true}, bandwidth}, page.Sections...)
			page.TabNotes = map[string]string{"bandwidth": note}
			page.Vitals = WANVitalsPlaceholder()
		} else if name, ok := strings.CutPrefix(path, ContainersPath+"/"); ok {
			snap := fixtureContainers(scenario)
			if scenario == "unavailable" {
				snap = nil
			}
			page, _ = ContainerDetailPage(snap, fixtureTree, name, fixtureNow)
		} else if path == ContainersPath {
			snap := fixtureContainers(scenario)
			if scenario == "unavailable" {
				snap = nil
			}
			page, _ = ContainersPage(snap, fixtureTree, fixtureNow)
			if snap == nil {
				page.Source = "vyview-probe · Podman not answering"
			}
		} else {
			page = pages[path]
		}
	}
	if page.Title == "" {
		return Page{}, ErrNotFound
	}
	page.Path = path
	if path == "/clients" {
		in := exampleNetMapInput()
		flows := fixtureHostFlows()
		for _, f := range flows {
			in.Flows = append(in.Flows, NetMapFlow{Src: f.Src, Dst: f.Dst, Bytes: f.Bytes})
		}
		page.NetMap = BuildNetMap(in)
		page.NetMapTab = "map"
		page.Traffic = BuildHostTraffic(flows, len(flows), 4210)
		page.TrafficTab = "talkers"
		page.Leases = BuildHostLeases(fixtureLeaseInput())
		page.LeasesTab = "leases"
	}
	if path == "/interfaces" {
		page.PhysicalPorts = physicalPorts()
		page.Sections[0].Columns = []string{"Addresses", "VRF", "Link", "Throughput (1h)"}
		page.Sections[0].Records = interfaceRecords()
	}
	if scenario == "unavailable" && path != "/settings" {
		for i := range page.Sections {
			page.Sections[i].Records = nil
		}
		page.PhysicalPorts = nil
		page.InterfaceDetail = nil
		page.Series = nil
		page.ContainerMap = nil
		page.NetMap = nil
		page.Traffic = nil
		page.Leases = nil
		if path == ContainersPath || strings.HasPrefix(path, ContainersPath+"/") {
			page.Summaries = nil
		}
	}
	if scenario == "normal" && path == "/health" {
		page.Sections[0].Records = nil
	}
	if scenario != "unavailable" {
		enhancePage(&page, path, rangeID)
		if page.Leases != nil {
			if page.Summaries == nil {
				page.Summaries = map[string][]KPI{}
			}
			page.Summaries["leases"] = page.Leases.KPIs
		}
		switch {
		case path == "/config":
			page.ConfigTree = ConfigNodes(fixtureTree.Children, "")
			_, page.SetBlock = vyosconfig.Flatten(fixtureTree)
		case strings.HasPrefix(path, "/interfaces/") && path != "/interfaces/eth0" && path != "/interfaces/eth3" && path != "/interfaces/eth4":
			samples := map[string][]int{
				"eth3.10": {180, 240, 220, 340, 410, 330, 312, 460, 120},
				"pppoe10": {170, 228, 210, 322, 392, 315, 298, 440, 110},
				"eth4.20": {90, 120, 130, 165, 195, 155, 142, 210, 80},
				"wg0":     {11, 18, 19, 30, 25, 16, 22, 38, 12},
				"xfrm0":   {8, 12, 11, 19, 16, 13, 14, 21, 9},
			}[strings.TrimPrefix(path, "/interfaces/")]
			if len(samples) > 0 {
				page.Series = map[string]*Series{"overview": newSeries("Receive throughput", "Mb/s", rangeID, samples)}
			}
		case path == "/system/cpu":
			page.Series = map[string]*Series{"overview": newSeries("CPU utilization", "%", rangeID, []int{9, 22, 30, 13, 25, 16, 14, 53, 32})}
			page.Heatmaps = map[string]*Heatmap{"overview": fixtureHeatmap("Per-core CPU utilization", "%", 100, rangeID, []HeatmapRow{
				{"core0", "cpu", "Core 0", []int{7, 18, 30, 9, 28, 16, 12, 72, 39}},
				{"core1", "cpu", "Core 1", []int{9, 26, 34, 13, 32, 13, 17, 81, 33}},
				{"core2", "cpu", "Core 2", []int{12, 20, 33, 17, 20, 18, 15, 44, 31}},
				{"core3", "cpu", "Core 3", []int{8, 24, 23, 13, 20, 17, 12, 15, 25}},
			})}
		case path == "/system/memory":
			page.Meters = map[string][]Meter{"overview": {
				{"memory", "Memory used", "24%", 24, 100},
			}}
		case path == "/logs":
			page.Sections[1].Columns = []string{"Timestamp", "Object", "Detail"}
			page.Sections[1].Records = TimelineRecords(fixtureOverviewEvents())
		case path == "/vpn/wireguard":
			page.Series = map[string]*Series{"peers": newSeries("Phone peer handshake age", "min", rangeID, []int{1, 2, 3, 4, 5, 6, 7, 9, 12})}
		case path == "/qos":
			page.Series = map[string]*Series{"queues": newSeries("Bulk queue delay", "ms", rangeID, []int{4, 7, 8, 12, 19, 12, 10, 25, 21})}
			page.Meters = map[string][]Meter{"queues": {
				{"best-effort", "Best effort peak delay", "8 ms", 8, 25},
				{"bulk", "Bulk peak delay", "19 ms", 19, 25},
			}}
		case path == "/dataplane":
			page.Heatmaps = map[string]*Heatmap{"queues": fixtureHeatmap("CEETM occupancy", "descriptors", 128, rangeID, []HeatmapRow{
				{"queue0", "ceetm", "Queue 0", []int{4, 12, 33, 14, 25, 20, 18, 66, 35}},
				{"queue1", "ceetm-1", "Queue 1", []int{12, 39, 61, 110, 82, 43, 36, 124, 92}},
			})}
			page.SplitMeters = map[string]*SplitMeter{
				"offload": {
					Title:  "Offloaded vs. Software share",
					LeftID: "hardware", LeftLabel: "Hardware share", LeftReading: "93.8%", LeftDetail: "hardware path",
					RightID: "software", RightLabel: "Software share", RightReading: "6.2%", RightDetail: "kernel software",
					LeftPct: 93.8,
				},
			}
			page.Meters = map[string][]Meter{
				"queues": {{"ceetm", "CEETM occupancy", "18 of 128", 18, 128}, {"bman", "BMan occupancy", "112 of 512", 112, 512}, {"shunt", "Shunt occupancy", "160 of 1,024", 160, 1024}},
			}
		case path == "/clients":
			page.Meters = map[string][]Meter{"talkers": {
				{"nas", "nas-01 received", "41.2 GB", 412, 412},
				{"tv", "tv-livingroom received", "18.7 GB", 187, 412},
				{"phone", "phone received", "2.4 GB", 24, 412},
			}}
		}
	}
	return page, nil
}

func fixtureSamples(rangeID string, samples []int) []int {
	points := append([]int(nil), samples[:7]...)
	switch rangeID {
	case "6h":
		points[1], points[2] = samples[8], samples[7]
	case "24h":
		points[1], points[3] = samples[7], samples[8]
	case "7d":
		points[0], points[2], points[4] = samples[8], samples[7], samples[8]
	}
	return points
}

func fixtureHeatmap(title, unit string, capacity int, rangeID string, rows []HeatmapRow) *Heatmap {
	buckets := map[string][]string{
		"1h":  {"60m ago", "50m ago", "40m ago", "30m ago", "20m ago", "10m ago", "Latest"},
		"6h":  {"6h ago", "5h ago", "4h ago", "3h ago", "2h ago", "1h ago", "Latest"},
		"24h": {"24h ago", "20h ago", "16h ago", "12h ago", "8h ago", "4h ago", "Latest"},
		"7d":  {"6d ago", "5d ago", "4d ago", "3d ago", "2d ago", "1d ago", "Latest"},
	}[rangeID]
	for i := range rows {
		rows[i].Samples = fixtureSamples(rangeID, rows[i].Samples)
	}
	return &Heatmap{Title: title, Unit: unit, Capacity: capacity, Buckets: buckets, Rows: rows}
}

func newSeries(title, unit, rangeID string, samples []int) *Series {
	ceiling := 1
	for _, point := range samples {
		ceiling = max(ceiling, point)
	}
	return &Series{Title: title, Unit: unit, Max: ceiling, Points: fixtureSamples(rangeID, samples)}
}
func interfacePage(name string) Page {
	type sample struct{ kind, address, state, rx, tx, speed string }
	data := map[string]sample{
		"eth0":   {"WAN ethernet", "203.0.113.42/24", "Up", "420 Mb/s", "72 Mb/s", "10 Gbps"},
		"eth3":   {"Lab SFP+", "198.51.100.17/24", "Up", "1.2 Mb/s", "0.4 Mb/s", "10 Gbps"},
		"br0":    {"LAN bridge", "192.0.2.1/24", "Up", "58 Mb/s", "690 Mb/s", "Virtual"},
		"wg0":    {"WireGuard", "192.0.2.129/27", "Up", "22 Mb/s", "9 Mb/s", "Virtual"},
		"pppoe0": {"Backup WAN", "Unavailable", "Standby", "Unavailable", "Unavailable", "Virtual"},
	}[name]
	sections := []Section{
		{ID: "overview", Title: "Overview", Columns: []string{"RX", "TX", "Speed"}, Records: []Record{row("rate", "Throughput snapshot", data.state, "Receive and transmit rates from the latest fixture sample.", "/interfaces", data.rx, data.tx, data.speed)}},
		{ID: "counters", Title: "Counters", Columns: []string{"Errors", "Drops"}, Records: []Record{
			row("rx", "Receive counters", "OK", "Example receive errors and drops since boot.", "", "0", "0"),
			row("tx", "Transmit counters", "OK", "Example transmit errors and drops since boot.", "", "0", "0"),
		}},
		{ID: "addresses", Title: "Addresses", Columns: []string{"Prefix"}, Records: []Record{row("ipv4", "IPv4 address", data.state, "Interface addressing uses documentation ranges.", "/routing", data.address)}},
	}
	if name == "eth0" || name == "eth3" {
		sections = append(sections, Section{ID: "optics", Title: "Optics", Columns: []string{"Reading", "Threshold"}, Records: []Record{
			row("rx-power", "Receive power", "OK", "Optical module diagnostic sample.", "", "-5.86 dBm", "-14 dBm"),
			row("temp", "Module temperature", "OK", "Example module temperature.", "", "47.2 °C", "85 °C"),
		}})
	}
	return Page{Title: name, Description: data.kind + " · interface detail", Source: "Link statistics and optical diagnostics", Sections: sections}
}

func fixturePages() map[string]Page {
	pages := map[string]Page{
		"/health": {Title: "Health & Alerts", Description: "Active checks and recent health changes.", Source: "Health checks", Sections: []Section{
			{ID: "active", Title: "Active", Columns: []string{"Observed", "Threshold"}, Records: []Record{
				row("vpn", "VPN handshake stale", "Warning", "The phone peer has not exchanged a handshake in 7 minutes.", "/vpn/wireguard", "7 min", "3 min"),
				row("dhcp", "LAN DHCP pool", "Warning", "The LAN pool is close to exhaustion.", "/services", "91%", "90%"),
			}},
			{ID: "history", Title: "History", Columns: []string{"Time"}, Records: []Record{row("link-flap", "WAN link recovered", "OK", "eth0 was down for 4 seconds.", "/interfaces/eth0", "14:58")}},
		}},
		"/interfaces": {Title: "Interfaces", Description: "Link inventory, rates, and errors.", Source: "Link statistics", Sections: []Section{
			{ID: "links", Title: "All interfaces", Columns: []string{"Type", "Address", "Speed", "RX", "TX", "Errors"}, Records: []Record{
				row("eth0", "eth0", "Up", "Primary WAN on a 10 Gbps optical link.", "/interfaces/eth0", "Ethernet · WAN", "203.0.113.42/24", "10G", "420 Mb/s", "72 Mb/s", "0"),
				row("br0", "br0", "Up", "Bridge for the example LAN.", "/interfaces/br0", "Bridge · LAN", "192.0.2.1/24", "—", "58 Mb/s", "690 Mb/s", "0"),
				row("eth3", "eth3", "Up", "Lab SFP+ uplink.", "/interfaces/eth3", "Ethernet · Lab", "198.51.100.17/24", "10G", "1.2 Mb/s", "0.4 Mb/s", "2"),
				row("wg0", "wg0", "Up", "Remote access tunnel.", "/interfaces/wg0", "WireGuard", "192.0.2.129/27", "—", "22 Mb/s", "9 Mb/s", "0"),
				row("pppoe0", "pppoe0", "Standby", "Backup WAN is not carrying traffic.", "/interfaces/pppoe0", "PPPoE", "—", "—", "—", "—", "—"),
			}},
		}},
		"/clients": {Title: "Traffic & Clients", Description: "Bandwidth consumers and identity evidence.", Source: "Flow accounting and DHCP leases", Sections: []Section{
			{ID: "talkers", Title: "Top talkers", Columns: []string{"Address", "Segment", "Identity", "Received", "Sent", "Last seen"}, Records: []Record{
				row("nas", "nas-01", "Wired", "Identity from a static DHCP lease; traffic is aggregated over the last hour.", "/conntrack", "192.0.2.20", "LAN", "Static lease", "41.2 GB", "3.1 GB", "Now"),
				row("tv", "tv-livingroom", "Wired", "Identity from a DHCP hostname.", "/conntrack", "192.0.2.41", "IoT", "DHCP hostname", "18.7 GB", "0.2 GB", "Now"),
				row("phone", "phone", "Wi-Fi", "Randomized MAC address hidden; identity from a mock lease.", "", "192.0.2.12", "LAN", "Private MAC", "2.4 GB", "0.4 GB", "2 min ago"),
			}},
			{ID: "map", Title: "Host map"},
			{ID: "leases", Title: "Leases"},
			{ID: "paths", Title: "Traffic paths", Columns: []string{"From", "To", "Volume"}, Records: []Record{
				row("wan-lan", "Internet to LAN", "Observed", "Aggregate downstream path through the primary WAN.", "/interfaces/eth0", "eth0", "br0", "72 GB"),
				row("lan-wan", "LAN to Internet", "Observed", "Aggregate upstream path through the primary WAN.", "/topology", "br0", "eth0", "9 GB"),
			}},
		}},
		"/firewall": {Title: "Firewall", Description: "Zones, rules grouped by chain, groups and flowtables.", Source: "Firewall counters", Sections: []Section{
			{ID: "zones", Title: "Zones", Columns: []string{"Interfaces", "Default action", "From zones"}, Records: []Record{
				row("zone-lan", "LAN", "Drop", "LAN zone.", "", "br0", "drop", "WAN, VPN"),
				row("zone-wan", "WAN", "Drop", "WAN zone.", "", "eth0", "drop", "LAN"),
			}},
			{ID: "rules", Title: "Rules", Columns: []string{"Match", "Verdict", "Packets", "Bytes"}, Records: []Record{
				inGroup("IPv4 WAN-IN", row("wan-10", "Rule 10", "Accept", "Accept established and related packets.", "/conntrack", "state established, related", "accept", "1.28M", "1.3 GB")),
				inGroup("IPv4 WAN-IN", row("wan-90", "Rule 90", "Drop", "Default drop for unmatched input.", "/logs", "any", "drop", "407", "38 KiB")),
				inGroup("IPv4 LAN-OUT", row("lan-20", "Rule 20", "Accept", "Permit LAN forwarding to the WAN.", "/topology", "source LAN", "accept", "813k", "900 MiB")),
			}},
			{ID: "groups", Title: "Groups", Columns: []string{"Members", "Description"}, Records: []Record{
				inGroup("Network groups", row("grp-lan", "LAN-V4", "2 members", "Internal networks.", "", "192.0.2.0/25, 192.0.2.128/25", "Internal networks")),
				inGroup("Port groups", row("grp-web", "WEB", "2 members", "Web ports.", "", "80, 443", "Web ports")),
			}},
		}},
		"/conntrack": {Title: "conntrack", Description: "Example connection state and hardware path.", Source: "Connection-tracking snapshot", Sections: []Section{
			{ID: "flows", Title: "Flows", Columns: []string{"Protocol", "Source", "Destination", "Path"}, Records: []Record{
				row("flow-41", "Flow 41", "Established", "Original 192.0.2.20:52646 → 198.51.100.80:443; reply 198.51.100.80:443 → 203.0.113.42:52646. Source NAT translates 192.0.2.20 to 203.0.113.42. Example hardware path.", "/dataplane", "TCP", "192.0.2.20:52646", "198.51.100.80:443", "Hardware"),
				row("flow-42", "Flow 42", "Replied", "Original 192.0.2.12:50253 → 198.51.100.53:53; reply 198.51.100.53:53 → 203.0.113.42:50253. Example DNS query tracked in software.", "/services", "UDP", "192.0.2.12:50253", "198.51.100.53:53", "Software"),
			}},
		}},
		"/nat": {Title: "nat", Description: "Example NAT rules and address translations observed in connection-tracking entries.", Source: "Saved configuration and connection-tracking snapshot", Sections: []Section{
			{ID: "rules", Title: "Rules", Columns: []string{"Interface", "Protocol", "Source", "Destination", "Translation", "Description"}, Records: []Record{
				inGroup("Destination NAT44", row("nat-destination-20", "Rule 20", "Configured", "Example port forward to a LAN server.", "", "eth0", "tcp", "any", "port 443", "192.0.2.20 port 8443", "Web to nas-01")),
				inGroup("Source NAT44", row("nat-source-100", "Rule 100", "Configured", "Example masquerade for LAN clients.", "", "eth0", "all", "192.0.2.0/24", "any", "masquerade", "LAN to internet")),
				inGroup("Source NAT44", row("nat-source-110", "Rule 110", "Disabled", "Example disabled rule.", "", "pppoe0", "all", "any", "any", "masquerade", "Backup WAN")),
				inGroup("Source NAT64", row("nat64-source-100", "Rule 100", "Configured", "Example IPv6-only clients reaching IPv4 hosts.", "", "any", "tcp, udp", "64:ff9b::/96", "any", "203.0.113.42 port 1-32767", "IPv6-only LAN")),
			}},
			{ID: "translations", Title: "Translations", Columns: []string{"Type", "Protocol", "Source", "Destination", "Translation", "Path"}, Records: []Record{
				row("nat-flow-41", "SNAT", "Established", "Source address translation observed in the example conntrack entry.", "/conntrack", "SNAT", "TCP", "192.0.2.20:52646", "198.51.100.80:443", "203.0.113.42:52646", "Hardware"),
			}},
		}},
		"/routing": {Title: "Routing", Description: "BGP/BFD neighbor state and route inventory. Filter routes by prefix.", Source: "FRR routing snapshot", Sections: []Section{
			{ID: "neighbors", Title: "Neighbors", Columns: []string{"Peer", "ASN", "BFD"}, Records: []Record{
				row("edge-a", "edge-a", "Established", "Peer is exchanging prefixes and BFD is up.", "/interfaces/eth0", "198.51.100.9", "64512", "Up"),
				row("edge-b", "edge-b", "Idle", "Backup neighbor has no active transport session.", "/interfaces/pppoe0", "198.51.100.10", "64513", "Down"),
			}},
			{ID: "routes", Title: "RIB / FIB", Columns: []string{"Next hop", "Protocol", "Interface"}, Records: []Record{
				row("default", "0.0.0.0/0", "Installed", "Default IPv4 route selected from BGP.", "/interfaces/eth0", "203.0.113.1", "BGP", "eth0"),
				row("lan", "192.0.2.0/24", "Installed", "Connected route for LAN clients.", "/interfaces/eth4.20", "On-link", "Connected", "eth4.20"),
			}},
		}},
		"/vpn/wireguard": {Title: "WireGuard", Description: "Tunnel inventory, public identities, and handshake health.", Source: "WireGuard peer snapshot", Sections: []Section{
			{ID: "peers", Title: "Peers", Columns: []string{"Tunnel", "Public identity", "Endpoint", "Allowed IPs", "Handshake", "RX / TX", "Keepalive"}, Records: []Record{
				row("laptop", "laptop-peer", "Healthy", "Example public identity only. No private key is present.", "/interfaces/wg0", "wg0", "laptop-peer-demo", "198.51.100.20:51820", "192.0.2.130/32", "25 sec ago", "1.2 GB / 340 MB", "25 s"),
				row("phone", "phone-peer", "Stale", "Example public identity only. Warning after 3 minutes; no private key is present.", "/health", "wg0", "phone-peer-demo", "198.51.100.21:51820", "192.0.2.131/32", "7 min ago", "280 MB / 88 MB", "25 s"),
			}},
			{ID: "tunnels", Title: "Tunnels", Columns: []string{"Listen port", "Peers"}, Records: []Record{row("wg0", "wg0", "Up", "Remote access tunnel; no private key is present.", "/interfaces/wg0", "51820", "2 illustrated")}},
		}},
		"/qos": {Title: "QoS", Description: "Queue delay, CAKE tins, and scheduled probe comparisons.", Source: "Queue and probe snapshots", Sections: []Section{
			{ID: "queues", Title: "CAKE tins", Columns: []string{"Backlog", "Drops", "Peak delay"}, Records: []Record{
				row("best-effort", "Best effort", "Healthy", "WAN egress queue, best effort tin.", "/interfaces/eth0", "24 KiB", "15", "8 ms"),
				row("bulk", "Bulk", "Warning", "Bulk traffic added queueing delay during the sample.", "/diagnostics", "61 KiB", "72", "19 ms"),
			}},
			{ID: "probes", Title: "Probe comparison", Columns: []string{"Idle", "Loaded", "Grade"}, Records: []Record{row("wan-latency", "WAN latency", "Healthy", "Example bufferbloat grade is based on the difference between idle and loaded RTT.", "/diagnostics", "8.4 ms", "16.2 ms", "A")}},
		}},
		"/dataplane": {Title: "Dataplane", Description: "Simulated optional acceleration module; no hardware is attached.", Source: "ASK2 capability snapshot", Sections: []Section{
			{ID: "offload", Title: "Offload", Columns: []string{"Flows", "Share"}, Records: []Record{
				row("hardware", "Hardware path", "Active", "Example traffic handled by the accelerated path.", "/conntrack", "9.9k", "93.8%"),
				row("software", "Software path", "Active", "Example flows handled by the kernel.", "/conntrack", "654", "6.2%"),
			}},
			{ID: "queues", Title: "Queues & pools", Columns: []string{"Used", "Capacity"}, Records: []Record{
				row("ceetm", "CEETM queue 0", "Healthy", "Illustrative egress scheduling queue.", "/qos", "18", "128"),
				row("ceetm-1", "CEETM queue 1", "Healthy", "Illustrative bulk egress scheduling queue.", "/qos", "36", "128"),
				row("bman", "BMan buffer pool", "Healthy", "Example buffer allocation.", "", "112", "512"),
				row("shunt", "Suricata shunt", "Active", "Example inspected-versus-shunted dataplane snapshot.", "", "160", "1,024"),
			}},
		}},
		"/offload": {Title: "HW Offload", Description: "Simulated FDO hardware offload snapshot; no hardware is attached.", Source: "FDO generic netlink and dpaa_eth counters", Sections: []Section{
			{ID: "summary", Title: "Summary", Columns: []string{"Reading", "Detail"}, Records: []Record{
				row("packets", "Packets forwarded in hardware", "Measured", "Example share of port packets FMan forwarded without the CPU.", "/offload?tab=ports", "91.2%", "8.1M HW · 784k CPU"),
				row("engine", "FDO offload engine", "Healthy", "Example engine state with no policy revocation in progress.", "/offload?tab=engine", "Idle", "1,204 flows of unlimited"),
			}},
			{ID: "muram", Title: "MURAM", Columns: []string{"Bytes", "Share"}, Records: []Record{
				row("used", "Used", "Healthy", "Example FMan MURAM use.", "", "214.0 KiB", "55.7%"),
			}},
		}},
		"/config": {Title: "Configuration", Description: "Read-only fixture tree, set commands, redacted diff, and history.", Source: "Redacted configuration archive", Sections: []Section{
			{ID: "tree", Title: "Tree", Columns: []string{"Value"}, Records: []Record{
				row("wan", "interfaces / ethernet / eth0", "Configured", "Primary WAN address and interface description.", "/interfaces/eth0", "203.0.113.42/24"),
				row("auth", "system / login / authentication", "Redacted", "No original secret exists in the demo data.", "", "[REDACTED]"),
			}},
			{ID: "set", Title: "Set commands"},
			{ID: "diff", Title: "Diff", Columns: []string{"Before", "After"}, Records: []Record{
				row("ntp", "NTP source", "Changed", "Compare r40 with r41: example time source changed.", "/services", "198.51.100.123", "192.0.2.123"),
				row("auth", "Authentication value", "Redacted", "Change detected without revealing the old or new value.", "", "[REDACTED]", "[REDACTED]"),
			}},
			{ID: "history", Title: "History", Columns: []string{"When", "Summary"}, Records: []Record{
				row("r41", "Revision r41", "Current", "Example commit by demo-admin.", "/logs", "15:12", "Update NTP source"),
				row("r40", "Revision r40", "Previous", "Example prior revision.", "", "Yesterday", "Set backup WAN"),
			}},
		}},
		"/logs": {Title: "Logs & Events", Description: "Filter the captured example journal or browse correlated events. No live stream.", Source: "Journal and event fixtures", Sections: []Section{
			{ID: "journal", Title: "Journal snapshot", Root: true, Columns: []string{"Time", "Unit", "Message"}, Records: []Record{
				row("wg-stale", "WireGuard peer stale", "Warning", "Example handshake warning for phone-peer.", "/vpn/wireguard", "18:41", "wireguard", "Handshake older than threshold"),
				row("dhcp-pool", "DHCP pool threshold", "Warning", "Example lease pool utilization exceeded 90%.", "/services", "17:02", "kea-dhcp4", "91% allocated"),
				row("wan-link", "WAN link recovered", "Info", "Example link returned after 4 seconds.", "/interfaces/eth0", "14:58", "kernel", "eth0 carrier restored"),
			}},
			{ID: "events", Title: "Timeline", Columns: []string{"Time", "Category"}, Records: []Record{
				row("r41", "Commit r41", "Info", "A fixture configuration revision was recorded.", "/config", "15:12", "Configuration"),
				row("link", "WAN link flap", "Recovered", "The primary WAN recovered without intervention.", "/interfaces/eth0", "14:58", "Link"),
			}},
		}},
		"/topology": {Title: "Topology", Description: "Example network links and peers. Select a node to inspect its evidence.", Source: "Link, LLDP and BGP snapshots", Sections: []Section{
			{ID: "nodes", Title: "Nodes", Columns: []string{"Via", "Utilization"}, Records: []Record{
				row("wan", "WAN uplink", "Up", "Primary physical WAN connection.", "/interfaces/eth0", "eth0 · 10G", "4.2%"),
				row("lan", "LAN bridge", "Up", "Local bridge connected to the example switch.", "/interfaces/br0", "br0", "6.9%"),
				row("vpn", "Remote peers", "Warning", "Logical WireGuard tunnel with a stale peer.", "/vpn/wireguard", "wg0 · tunnel", "2 peers"),
				row("bgp", "BGP upstream", "Established", "BGP neighbor 198.51.100.9.", "/routing", "eth0", "BFD up"),
			}},
		}},
		"/services": {Title: "Services", Description: "Read-only service health and evidence.", Source: "Service status snapshots", TabNotes: map[string]string{"dns": "The router's DNS forwarder also answers these names for its clients."}, Sections: []Section{
			{ID: "status", Title: "Status", Columns: []string{"Reading"}, Records: []Record{
				row("dhcp", "DHCP", "Warning", "Example LAN pool exceeds its warning threshold.", "/health", "233 / 256 leases"),
				row("dns", "DNS", "Healthy", "Example resolver is responding.", "/logs", "2.4 ms median"),
				row("ntp", "NTP", "Healthy", "Example synchronized clock; upstream 192.0.2.123.", "/config", "0.5 ms offset"),
			}},
			{ID: "leases", Title: "leases", Columns: []string{"Pool", "Address"}, Records: []Record{
				{ID: "lan-nas", Name: "nas-01", Status: "Active", Category: "LAN", Values: []string{"LAN", "192.0.2.20"}},
				{ID: "iot-tv", Name: "tv-livingroom", Status: "Active", Category: "IoT", Values: []string{"IoT", "192.0.2.41"}},
			}},
			{ID: "dns", Title: "Local DNS", Columns: []string{"Addresses", "Aliases"}, Records: []Record{
				row("host-nas-01", "nas-01", "Configured", "Example static host mapping.", "", "192.0.2.20, 2001:db8:4f2a::20", "files"),
				row("host-printer", "printer", "Configured", "Example static host mapping.", "", "192.0.2.60", "—"),
			}},
		}},
		"/diagnostics": {Title: "Diagnostics", Description: "Recorded example probes only; no commands or probes can be triggered.", Source: "Scheduled probe results", Sections: []Section{
			{ID: "results", Title: "Probe results", Columns: []string{"When", "Result"}, Records: []Record{
				row("latency", "WAN latency", "Healthy", "Read-only result from an example scheduled probe.", "/qos", "18:00", "8.4 ms RTT"),
				row("dns", "DNS resolution", "Healthy", "Example DNS probe result.", "/services", "18:01", "2.4 ms"),
			}},
		}},
		"/settings": {Title: "Settings", Description: "Appearance and fixture scenario are URL preferences for this demo.", Source: "Local demo options", Sections: []Section{
			{ID: "display", Title: "Display", Columns: nil, Records: nil},
		}, DataStore: &DataStore{Path: "/usr/lib/live/mount/persistence/vyview/vyview.ring", Profile: "lean", Size: "64.0 MiB",
			Retention:    "1-minute for 14 d · 5-minute for 90 d · hourly for 2 y",
			ResetCommand: "sudo bash /config/user-data/vyview/install.sh --reset-data --data-dir '/usr/lib/live/mount/persistence/vyview'"}},
	}
	for _, spec := range []struct {
		id, title, value, detail string
		records                  []Record
	}{
		{"cpu", "CPU", "14%", "4 × Cortex-A72", []Record{row("cpu", "CPU utilization", "Healthy", "Example core utilization.", "", "14%", "4 × Cortex-A72")}},
		{"memory", "Memory", "1.9 GiB used", "8 GiB total", []Record{row("memory", "Physical memory", "Healthy", "Example memory headroom.", "", "1.9 GiB used", "6.1 GiB available")}},
		{"storage", "Storage", "41% used", "Root filesystem", []Record{row("emmc", "eMMC wear", "Healthy", "Example EXT_CSD wear indicator.", "", "0x03", "20–30% used")}},
		{"os", "OS", "VyOS 1.5 rolling", "12 d 4 h uptime", []Record{row("boot", "Operating system", "Running", "Example active image.", "/logs", "VyOS 1.5 rolling", "12 d 4 h uptime")}},
		{"thermals", "Thermals", "58 °C", "SoC temperature", []Record{row("thermal", "SoC temperature", "Measured", "Critical threshold is 95 °C.", "", "58 °C", "Fan 1,650 rpm")}},
		{"offload", "Offload", "91.2% hardware", "FMan port packets", nil},
	} {
		path := "/system/" + spec.id
		root := pages["/system"]
		if len(root.Sections) == 0 {
			root = Page{Title: "System", Description: "Router health at a glance.", Source: "System resource snapshots", Sections: []Section{
				{ID: "overview", Title: "System", Root: true, Columns: []string{"Reading", "Detail"}},
			}}
		}
		card := row(spec.id, spec.title, "Measured", spec.detail, path, spec.value, spec.detail)
		switch spec.id {
		case "cpu":
			card.SummaryLabel, card.Status = "Load average", "Idle"
			card.Values = []string{"0.40 / 0.32 / 0.21", "1 / 5 / 15 minutes"}
		case "storage":
			card.Status = ""
			card.SummaryRows = []SummaryReading{
				{Label: "nvme0n1:nvme0n1p3", Value: "9% full", Detail: "43.31 GiB used of 468.13 GiB · 31.20M of 31.24M inodes free"},
				{Label: "nvme0n1:nvme0n1p4", Value: "7% full", Detail: "4.20 GiB used of 60.00 GiB"},
			}
		case "os":
			card.Status = ""
			card.SummaryRows = []SummaryReading{
				{Label: "VyOS", Value: "2026.12.18-2236-rolling"}, {Label: "Kernel", Value: "6.18.68-vyos"}, {Label: "Uptime", Value: "12 d 4 h"},
			}
		case "thermals":
			card.SummaryLabel, card.ThermalAveragesC = "Temp average", &[3]float64{58, 57, 56}
			card.Values = []string{"", "1 / 5 / 15 minutes"}
		}
		root.Sections[0].Records = append(root.Sections[0].Records, card)
		pages["/system"] = root
		if spec.id == "offload" {
			page := pages["/offload"]
			page.Title = spec.title
			pages[path] = page
		} else {
			page := Page{Title: spec.title, Description: "Example component details.", Source: "System resource snapshots", Sections: []Section{
				{ID: "overview", Title: spec.title, Root: true, Columns: []string{"Reading", "Detail"}, Records: spec.records},
			}}
			if spec.id == "storage" {
				page.Sections[0].Records = append([]Record{
					row("disk-persistence", "/run/live/persistence", "Measured", "Example filesystem usage.", "", "41% used"),
					row("disk-config", "/config", "Measured", "Example configuration volume.", "", "7% used"),
					row("device-mmcblk0", "/dev/mmcblk0", "Measured", "Example eMMC device.", "", "32 GiB"),
					row("partition-mmcblk0p1", "/dev/mmcblk0p1", "Measured", "Example boot partition.", "", "512 MiB"),
					row("partition-mmcblk0p2", "/dev/mmcblk0p2", "Measured", "Example persistence partition.", "", "28 GiB"),
					row("partition-mmcblk0p3", "/dev/mmcblk0p3", "Measured", "Example configuration partition.", "", "3.5 GiB"),
					row("device-io-mmcblk0", "I/O · /dev/mmcblk0", "Measured", "Example block-device activity.", "", "1 MiB/s read", "40 KiB/s written"),
					row("disk-backup", "/mnt/backup", "Warning", "Example backup volume nearing capacity.", "", "90% used"),
				}, page.Sections[0].Records...)
				page.StorageFiles = &StorageFiles{
					Status: "Complete", Inspected: "12 entries inspected", Elapsed: "8 ms", CheckedAt: "18:00 UTC",
					Note:  "Example allocated size in known locations.",
					Files: []StorageFile{{Category: "VyOS images", Path: "/opt/vyatta/images/example.squashfs", Allocated: "1.0 GiB", FilesystemShare: "12.5%"}},
				}
			}
			pages[path] = page
		}
	}
	return pages
}

func inGroup(group string, r Record) Record {
	r.Group = group
	return r
}

// fixtureHostFlows are conntrack entries between the example map's hosts.
func fixtureHostFlows() []TrafficFlow {
	const mb = 1 << 20
	f := func(talker, name, src, dst, dstName, proto string, bytes uint64) TrafficFlow {
		return TrafficFlow{Talker: talker, TalkerName: name, Src: src, Dst: dst, DstName: dstName, Proto: proto, State: "ESTABLISHED", Bytes: bytes}
	}
	return []TrafficFlow{
		f("10.10.0.21", "laptop-01", "10.10.0.21:51544", "203.0.113.80:443", "", "tcp", 48*mb),
		f("10.10.0.21", "laptop-01", "10.10.0.21:51562", "198.51.100.30:443", "", "tcp", 31*mb),
		f("10.10.0.21", "laptop-01", "10.10.0.21:49822", "10.10.0.5:445", "nas-01", "tcp", 22*mb),
		f("10.10.0.5", "nas-01", "10.10.0.5:40112", "10.21.0.31:8007", "desk-3-01", "tcp", 40*mb),
		f("10.10.0.5", "nas-01", "10.10.0.5:5353", "224.0.0.251:5353", "", "udp", 40_000),
		f("10.10.0.21", "laptop-01", "10.10.0.21:53122", "10.10.0.1:53", "", "udp", 90_000),
		f("10.40.0.20", "pos-01", "10.40.0.20:41022", "10.10.0.5:443", "nas-01", "tcp", 6*mb),
		f("10.99.0.10", "wg-roam-01", "10.99.0.10:60110", "10.10.0.21:22", "laptop-01", "tcp", 3*mb),
		{Talker: "10.10.0.5", TalkerName: "nas-01", Src: "198.51.100.77:61000", Dst: "10.10.0.5:443", DstName: "nas-01", Proto: "tcp", State: "ESTABLISHED", Bytes: 2 * mb, Inbound: true},
	}
}
