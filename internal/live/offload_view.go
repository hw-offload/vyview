package live

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

// Port modes of VyOS Frontier: S0 is the mainline kernel, S1 is FDO in FMan and
// S2 is VPP in user space. VyOS refuses FDO and VPP on the same port.
const (
	modeKernel  = "Kernel"
	modeFDO     = "FDO"
	modeVPP     = "VPP"
	modeUnknown = "Unknown"
)

// portMode is how one Ethernet port is set in the saved configuration and what
// the FMan armed-port list says it runs.
type portMode struct {
	name       string
	mode       string // configured mode; the running one when no configuration is readable
	ipv4, ipv6 bool
	configured bool
	running    string // modeFDO, modeKernel, or "" when the sources cannot tell
	armed      *probe.FDOArmedPort
}

func configChild(n *vyosconfig.Node, name string) *vyosconfig.Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// configTags lists the tag values under a node, such as eth0 for "ethernet eth0 {"
// or "interface eth0".
func configTags(n *vyosconfig.Node, name string) map[string]*vyosconfig.Node {
	tags := map[string]*vyosconfig.Node{}
	if n == nil {
		return tags
	}
	for _, c := range n.Children {
		if tag, ok := strings.CutPrefix(c.Name, name+" "); ok {
			tags[strings.Trim(tag, `"'`)] = c
		} else if c.Name == name && c.Value != "" {
			tags[strings.Trim(c.Value, `"'`)] = c
		}
	}
	return tags
}

// armedByIface names armed FMan ports from the flows that enter them. An idle
// port has no flows, so it stays in unnamed.
func armedByIface(off probe.OffloadSnapshot) (named map[string]probe.FDOArmedPort, unnamed []probe.FDOArmedPort) {
	ifaces := map[int]string{}
	if off.Flows != nil {
		for _, pf := range off.Flows.ByPort {
			if pf.Iface != "" {
				ifaces[pf.PortID] = pf.Iface
			}
		}
	}
	named = map[string]probe.FDOArmedPort{}
	for _, a := range off.ArmedPorts {
		if name := ifaces[a.PortID]; name != "" {
			named[name] = a
		} else {
			unnamed = append(unnamed, a)
		}
	}
	return named, unnamed
}

func offloadPortModes(root *vyosconfig.Node, off probe.OffloadSnapshot) []portMode {
	ethernet := configTags(configChild(root, "interfaces"), "ethernet")
	vpp := configTags(configChild(configChild(root, "vpp"), "settings"), "interface")
	armed, unnamed := armedByIface(off)

	names := map[string]bool{}
	for name := range ethernet {
		names[name] = true
	}
	if root == nil {
		for _, d := range off.DPAAPorts {
			names[d.Port] = true
		}
		for _, ps := range off.PortStats {
			names[ps.Ifname] = true
		}
	}
	for name := range armed {
		names[name] = true
	}

	var ports []portMode
	for _, name := range slices.SortedFunc(maps.Keys(names), comparePortNames) {
		m := portMode{name: name, mode: modeUnknown}
		if a, ok := armed[name]; ok {
			m.armed, m.running = &a, modeFDO
		} else if off.ArmedKnown && len(unnamed) == 0 {
			m.running = modeKernel
		}
		if node, ok := ethernet[name]; ok {
			m.configured = true
			offload := configChild(node, "offload")
			m.ipv4, m.ipv6 = configChild(offload, "ipv4") != nil, configChild(offload, "ipv6") != nil
			_, onVPP := vpp[name]
			switch {
			case onVPP:
				m.mode = modeVPP
				if m.running == modeKernel {
					m.running = "" // the backend does not read VPP
				}
			case m.ipv4 || m.ipv6:
				m.mode = modeFDO
			default:
				m.mode = modeKernel
			}
		} else if m.running == modeFDO {
			m.mode = modeFDO
		}
		ports = append(ports, m)
	}
	return ports
}

// comparePortNames keeps eth2 before eth10.
func comparePortNames(a, b string) int {
	split := func(s string) (string, int) {
		base := strings.TrimRight(s, "0123456789")
		n, _ := strconv.Atoi(s[len(base):])
		return base, n
	}
	an, ai := split(a)
	bn, bi := split(b)
	return cmp.Or(strings.Compare(an, bn), cmp.Compare(ai, bi), strings.Compare(a, b))
}

func (m portMode) tile(hasOff bool) demo.OffloadPort {
	onOff := func(on bool) string {
		if on {
			return "On"
		}
		return "Off"
	}
	t := demo.OffloadPort{Name: m.name, Mode: m.mode, IPv4: onOff(m.ipv4), IPv6: onOff(m.ipv6), Running: cmp.Or(m.running, "Not known")}
	switch m.mode {
	case modeKernel:
		t.Code, t.Tone, t.Detail = "S0", "kernel", "No offload set. The CPU forwards everything."
	case modeFDO:
		t.Code, t.Tone, t.Detail = "S1", "fdo", "FMan forwards known flows. The rest goes to the kernel."
		if m.ipv4 && !m.ipv6 {
			t.Detail = "IPv4 only. IPv6 traffic stays on the kernel path."
		} else if m.ipv6 && !m.ipv4 {
			t.Detail = "IPv6 only. IPv4 traffic stays on the kernel path."
		}
		if hasOff {
			t.Tab = m.name
		}
	case modeVPP:
		t.Code, t.Tone, t.Detail = "S2", "vpp", "VPP forwards in user space. FDO stays off here."
	default:
		t.Tone, t.Detail = "unknown", "The saved configuration and the armed-port list do not name this port's mode."
	}
	if !m.configured {
		t.IPv4, t.IPv6 = "Not known", "Not known"
	} else if m.running != "" && m.running != m.mode {
		t.Warning = "Set to " + m.mode + ", running " + m.running
	}
	return t
}

// portTraffic is what FMan and the CPU carried on a set of FDO ports.
type portTraffic struct {
	hwPackets, cpuPackets, hwBytes, cpuBytes uint64
}

func (t *portTraffic) add(hwPackets, cpuPackets, hwBytes, cpuBytes uint64) {
	t.hwPackets += hwPackets
	t.cpuPackets += cpuPackets
	t.hwBytes += hwBytes
	t.cpuBytes += cpuBytes
}

func rxTraffic(ps probe.FDOPortStats) (t portTraffic) {
	t.add(ps.HWRxPackets, ps.CPURxPackets, ps.HWRxBytes, ps.CPURxBytes)
	return t
}

func txTraffic(ps probe.FDOPortStats) (t portTraffic) {
	t.add(ps.HWTxPackets, ps.CPUTxPackets, ps.HWTxBytes, ps.CPUTxBytes)
	return t
}

func allTraffic(ps probe.FDOPortStats) portTraffic {
	t, tx := rxTraffic(ps), txTraffic(ps)
	t.add(tx.hwPackets, tx.cpuPackets, tx.hwBytes, tx.cpuBytes)
	return t
}

// trafficShare is one share reading: rates over the last sample window when
// both samples count, otherwise totals since the module loaded.
type trafficShare struct {
	bytes, packets float64
	bytesOK, pktOK bool
	hw, cpu        string
	window         string
}

func shareOf(cur, old portTraffic, hasOld bool, dt float64) trafficShare {
	s := trafficShare{hw: formatBytes(cur.hwBytes), cpu: formatBytes(cur.cpuBytes), window: "since the FDO module loaded"}
	hp, cp, hb, cb := float64(cur.hwPackets), float64(cur.cpuPackets), float64(cur.hwBytes), float64(cur.cpuBytes)
	if hasOld {
		r1, ok1 := counterRate(cur.hwPackets, old.hwPackets, dt)
		r2, ok2 := counterRate(cur.cpuPackets, old.cpuPackets, dt)
		r3, ok3 := counterRate(cur.hwBytes, old.hwBytes, dt)
		r4, ok4 := counterRate(cur.cpuBytes, old.cpuBytes, dt)
		if ok1 && ok2 && ok3 && ok4 && r1+r2 > 0 {
			hp, cp, hb, cb = r1, r2, r3, r4
			s.hw, s.cpu = formatRate(r3*8), formatRate(r4*8)
			s.window = fmt.Sprintf("over the last %.0f s", dt)
		}
	}
	s.bytes, s.bytesOK = share(hb, hb+cb)
	s.packets, s.pktOK = share(hp, hp+cp)
	return s
}

func (s trafficShare) split(title string) demo.OffloadSplit {
	return demo.OffloadSplit{Title: title, Known: s.bytesOK, Pct: s.bytes, HardwarePct: pctText(s.bytes, s.bytesOK), Hardware: s.hw,
		CPUPct: pctText(100-s.bytes, s.bytesOK), CPU: s.cpu}
}

func portStatsByName(stats []probe.FDOPortStats) map[string]probe.FDOPortStats {
	by := make(map[string]probe.FDOPortStats, len(stats))
	for _, ps := range stats {
		by[ps.Ifname] = ps
	}
	return by
}

func engineState(off probe.OffloadSnapshot) (state, tone string) {
	if off.Engine == nil {
		return "Engine not answering", "warning"
	}
	label, status, _ := revokeState(off.Engine.RevokeState)
	switch status {
	case "Healthy":
		return "Engine healthy", "ok"
	case "Warning":
		return "Engine: " + strings.ToLower(label), "warning"
	case "Critical":
		return "Engine: " + strings.ToLower(label), "critical"
	}
	return "Engine running, policy state " + strings.ToLower(label), "info"
}

// modeSentence counts the ports per mode, e.g. "3 ports use FDO, 1 uses VPP".
func modeSentence(ports []portMode) string {
	count := map[string]int{}
	for _, m := range ports {
		count[m.mode]++
	}
	var parts []string
	for _, mode := range []string{modeFDO, modeVPP, modeKernel} {
		n := count[mode]
		if n == 0 {
			continue
		}
		verb := "use"
		if n == 1 {
			verb = "uses"
		}
		noun := ""
		if len(parts) == 0 {
			noun = " port"
			if n > 1 {
				noun = " ports"
			}
		}
		parts = append(parts, fmt.Sprintf("%d%s %s %s", n, noun, verb, mode))
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0] + "."
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1] + "."
}

func offloadOverview(ports []portMode, off, prev probe.OffloadSnapshot, hasOff bool, dt float64, ct probe.ConntrackSnapshot, hasCT bool) *demo.OffloadView {
	v := &demo.OffloadView{Whole: true, Lead: modeSentence(ports)}
	fdo := map[string]bool{}
	named, unnamed := armedByIface(off)
	for _, m := range ports {
		v.Ports = append(v.Ports, m.tile(hasOff))
		fdo[m.name] = m.mode == modeFDO || m.mode == modeUnknown
	}
	if len(ports) > 0 {
		v.PortsNote = "Kernel, FDO or VPP comes from the saved configuration. Running comes from the ports FMan has armed."
		if len(unnamed) > 0 {
			ids := make([]string, len(unnamed))
			for i, a := range unnamed {
				ids[i] = fmt.Sprintf("0x%02x", a.PortID)
			}
			noun := "FMan ports " + strings.Join(ids, ", ") + " are"
			if len(ids) == 1 {
				noun = "FMan port " + ids[0] + " is"
			}
			v.PortsNote += " " + noun + " armed, but no current flow tells which interface that is."
		}
	}
	missing := func(name, detail string) {
		v.Missing = append(v.Missing, demo.OffloadMissing{Name: name, Detail: detail})
	}
	if slices.ContainsFunc(ports, func(m portMode) bool { return m.mode == modeVPP }) {
		missing("VPP running state", "The backend does not read VPP, so a VPP port shows its configuration only.")
	}
	if !hasOff {
		missing("FDO readings", "vyview-probe did not answer, so traffic, flow and engine readings are not shown.")
		return v
	}
	if off.Engine != nil || len(off.Params) > 0 || slices.ContainsFunc(ports, func(m portMode) bool { return m.mode == modeFDO }) {
		v.State, v.StateTone = engineState(off)
	}

	old := portStatsByName(prev.PortStats)
	var cur, before portTraffic
	hasBefore, counted := true, false
	table := demo.OffloadTable{ID: "fdo-ports", Title: "FDO ports", Columns: []string{"Port", "Bytes in hardware", "Hardware", "CPU", "Hardware flows", "Queues and errors"}}
	details := map[string]probe.DPAAPortDetail{}
	for _, d := range off.DPAAPorts {
		details[d.Port] = d
	}
	flows := map[string]int{}
	allNamed := off.Flows != nil && !off.Flows.Truncated
	if off.Flows != nil {
		for _, pf := range off.Flows.ByPort {
			flows[pf.Iface] += pf.Flows
			allNamed = allNamed && pf.Iface != ""
		}
	}
	stats := slices.SortedFunc(slices.Values(off.PortStats), func(a, b probe.FDOPortStats) int { return comparePortNames(a.Ifname, b.Ifname) })
	for _, ps := range stats {
		if isFDO, known := fdo[ps.Ifname]; known && !isFDO {
			continue // S0 and S2 ports are not part of the FDO share
		}
		counted = true
		t := allTraffic(ps)
		cur.add(t.hwPackets, t.cpuPackets, t.hwBytes, t.cpuBytes)
		o, ok := old[ps.Ifname]
		ot := allTraffic(o)
		before.add(ot.hwPackets, ot.cpuPackets, ot.hwBytes, ot.cpuBytes)
		hasBefore = hasBefore && ok
		s := shareOf(t, ot, ok, dt)
		row := demo.OffloadRow{Name: ps.Ifname}
		if fdo[ps.Ifname] && slices.ContainsFunc(v.Ports, func(tile demo.OffloadPort) bool { return tile.Tab == ps.Ifname }) {
			row.Tab = ps.Ifname
		}
		flowText := "—"
		if n, ok := flows[ps.Ifname]; ok || allNamed {
			flowText = strconv.Itoa(n)
		}
		queues := "—"
		if d, ok := details[ps.Ifname]; ok && len(d.Totals)+len(d.Counters) > 0 {
			q := readPortQueues(d, probe.DPAAPortDetail{}, false, 0)
			queues = q.congestion
			if n := q.rejects + q.rxErrors; n > 0 {
				queues, row.Status = formatCount(n)+" errors", q.status
				if q.congestion != "Clear" {
					queues += ", " + q.congestion
				}
			} else if q.status == "Warning" {
				row.Status = q.status
			}
		}
		row.Values = []string{pctText(s.bytes, s.bytesOK), s.hw, s.cpu, flowText, queues}
		if s.bytesOK {
			bar := s.split("")
			row.Bar = &bar
		}
		table.Rows = append(table.Rows, row)
	}
	if counted {
		s := shareOf(cur, before, hasBefore, dt)
		v.Splits = []demo.OffloadSplit{s.split("")}
		v.SplitNote = "Share of bytes, received plus sent, " + s.window + ". By packets it is " + pctText(s.packets, s.pktOK) + "."
		if s.bytesOK {
			v.Lead += " On the FDO ports, hardware forwards " + pctText(s.bytes, true) + " of the traffic."
		}
		v.Tables = append(v.Tables, table)
	}
	if t := fallbackTable(off, prev, dt); len(t.Rows) > 0 {
		v.Tables = append(v.Tables, t)
	}
	v.Meters, v.MeterNote = sharedMeters(off, ct, hasCT)
	if len(named)+len(unnamed) > 0 || counted {
		missing("Throughput history", "The backend does not store the hardware and CPU split over time.")
	}
	v.Lead = strings.TrimSpace(v.Lead)
	return v
}

func fallbackTable(off, prev probe.OffloadSnapshot, dt float64) demo.OffloadTable {
	t := demo.OffloadTable{ID: "fallbacks", Title: "Why flows stay on the CPU", Columns: []string{"Reason", "Since load", "Now"},
		Note: "Counted by the engine for all ports together. The driver does not split these per interface."}
	if off.Engine == nil {
		return t
	}
	for _, r := range fallbackReasons {
		n, rate := r.get(off.Engine.Fallbacks), "—"
		if prev.Engine != nil {
			if x, ok := counterRate(n, r.get(prev.Engine.Fallbacks), dt); ok {
				rate = fmt.Sprintf("%.1f/s", x)
			}
		}
		row := demo.OffloadRow{Name: r.name, Detail: r.doc, Values: []string{formatCount(n), rate}}
		if r.warn && n > 0 {
			row.Status = "Warning"
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func sharedMeters(off probe.OffloadSnapshot, ct probe.ConntrackSnapshot, hasCT bool) (meters []demo.OffloadMeter, note string) {
	if e := off.Engine; e != nil {
		m := demo.OffloadMeter{Meter: demo.Meter{ID: "flows", Label: "Hardware flow table", Reading: formatCount(e.NumFlows) + ", no limit set"}}
		if e.MaxFlows > 0 {
			m.Reading = formatCount(e.NumFlows) + " of " + formatCount(e.MaxFlows)
			m.Value, m.Capacity = clampUint64ToInt(e.NumFlows), clampUint64ToInt(e.MaxFlows)
		}
		if f := off.Flows; f != nil && !f.Truncated {
			m.Detail = fmt.Sprintf("%s installed, %s pending. %s with NAT.", formatCount(uint64(max(f.Offloaded, 0))), formatCount(uint64(max(f.Total-f.Offloaded, 0))), formatCount(uint64(max(f.NAT, 0))))
		}
		meters = append(meters, m)
		if e.MURAMTotal > 0 {
			used := e.MURAMTotal - min(e.MURAMFree, e.MURAMTotal)
			meters = append(meters, demo.OffloadMeter{
				Meter:  demo.Meter{ID: "muram", Label: "FMan memory (MURAM)", Reading: formatBytes(used) + " of " + formatBytes(e.MURAMTotal), Value: clampUint64ToInt(used), Capacity: clampUint64ToInt(e.MURAMTotal)},
				Detail: formatBytes(e.MURAMFlowBytes) + " of it holds the flow table.",
			})
		}
		note = fmt.Sprintf("Driver %s, microcode %s", e.DriverVersion, e.UcodeVersion)
	}
	if hasCT && ct.Total > 0 {
		meters = append(meters, demo.OffloadMeter{
			Meter:  demo.Meter{ID: "conntrack", Label: "Connections offloaded", Reading: formatCount(uint64(max(ct.Offloaded, 0))) + " of " + formatCount(uint64(ct.Total)), Value: ct.Offloaded, Capacity: ct.Total},
			Detail: "Tracked connections, which is not the same as flows.",
		})
	}
	return meters, note
}

// offloadPortView is the page of one FDO port.
func offloadPortView(m portMode, off, prev probe.OffloadSnapshot, dt float64) *demo.OffloadView {
	v := &demo.OffloadView{Whole: true, Heading: m.name + " offload", Mode: modeFDO, ModeTone: "fdo"}
	var facts []string
	switch {
	case m.ipv4 && m.ipv6:
		facts = append(facts, "IPv4 and IPv6")
	case m.ipv4:
		facts = append(facts, "IPv4 only")
	case m.ipv6:
		facts = append(facts, "IPv6 only")
	}
	switch m.running {
	case modeFDO:
		v.State, v.StateTone = "Armed", "ok"
		facts = append(facts, fmt.Sprintf("FMan port 0x%02x", m.armed.PortID))
	case modeKernel:
		v.State, v.StateTone = "Set to FDO, running Kernel", "warning"
	default:
		v.State, v.StateTone = "Running state not known", "unknown"
	}
	v.Facts = strings.Join(facts, ", ")

	if ps, ok := portStatsByName(off.PortStats)[m.name]; ok {
		old, hasOld := portStatsByName(prev.PortStats)[m.name]
		all := shareOf(allTraffic(ps), allTraffic(old), hasOld, dt)
		rx, tx := shareOf(rxTraffic(ps), rxTraffic(old), hasOld, dt), shareOf(txTraffic(ps), txTraffic(old), hasOld, dt)
		v.Splits = []demo.OffloadSplit{rx.split("Received"), tx.split("Sent")}
		if all.bytesOK {
			v.Lead = "The hardware forwards " + pctText(all.bytes, true) + " of the bytes on this port, " + all.window + "."
		}
		if rx.window == tx.window {
			v.SplitNote = "Share of bytes " + rx.window + "."
		} else {
			v.SplitNote = "Share of bytes: received " + rx.window + ", sent " + tx.window + "."
		}
	}

	flows := demo.OffloadTable{ID: "port-flows", Title: "Largest hardware flows", Columns: []string{"Flow", "NAT", "Bytes", "Age / idle"},
		Note:  "The backend keeps only the 20 largest flows for the whole router, so a quiet port can show none.",
		Empty: "None of the router's largest flows enters this port."}
	switch {
	case off.FlowsError != "":
		flows.Empty = "The last flow dump failed."
	case off.Flows == nil:
		flows.Empty = "No flow dump is available."
	case off.Flows.Truncated:
		flows.Empty = "The flow table is larger than the backend can list."
	default:
		for _, fl := range off.Flows.Top {
			if fl.In == m.name {
				flows.Rows = append(flows.Rows, demo.OffloadRow{Name: fmt.Sprintf("%s %s → %s", fl.Proto, fl.Src, fl.Dst),
					Values: []string{cmp.Or(fl.NAT, "—"), formatBytes(fl.Bytes), flowAge(fl.AgeSec) + " / " + flowAge(fl.IdleSec)}})
			}
		}
	}
	v.Tables = append(v.Tables, flows)
	if t := portQueueTable(m, off, prev, dt); len(t.Rows) > 0 {
		v.Tables = append(v.Tables, t)
	}
	for _, n := range off.NICs {
		if n.Iface == m.name {
			v.Tables = append(v.Tables, portFeatureTable(n))
		}
	}
	v.Missing = []demo.OffloadMissing{
		{Name: "Throughput history", Detail: "The backend does not store the hardware and CPU split over time."},
		{Name: "MAC and pause counters", Detail: "The backend does not read the port's frame errors or pause frames."},
		{Name: "Hardware shaper and policer drops", Detail: "The backend does not read the traffic-control counters."},
	}
	return v
}

func portQueueTable(m portMode, off, prev probe.OffloadSnapshot, dt float64) demo.OffloadTable {
	t := demo.OffloadTable{ID: "port-queues", Title: "Queues and errors", Columns: []string{"Counter", "Reading"}}
	row := func(name, value, detail string, warn bool) {
		r := demo.OffloadRow{Name: name, Detail: detail, Values: []string{value}}
		if warn {
			r.Status = "Warning"
		}
		t.Rows = append(t.Rows, r)
	}
	for _, d := range off.DPAAPorts {
		if d.Port != m.name || len(d.Totals)+len(d.Counters) == 0 {
			continue
		}
		var old probe.DPAAPortDetail
		i := slices.IndexFunc(prev.DPAAPorts, func(o probe.DPAAPortDetail) bool { return o.Port == m.name })
		if i >= 0 {
			old = prev.DPAAPorts[i]
		}
		q := readPortQueues(d, old, i >= 0, dt)
		row("Congestion", q.congestion, "", q.congestion == "Congested")
		row("Rejected by queue manager", formatCount(q.rejects), strings.Join(q.causes, ", "), q.rejects > 0)
		row("Receive errors", formatCount(q.rxErrors), "", q.rxErrors > 0)
		row("Drops", formatCount(q.drops), "", false)
		row("Buffers seeded by the driver", formatCount(d.Totals["bpool"]), fmt.Sprintf("BMan pool %s. This is not the hardware free count.", cmp.Or(d.BPID, "not named")), false)
		if q.interrupts != "—" {
			row("Interrupts", q.interrupts+"/s", "", false)
		}
		if v, ok := d.Counters["hw_offload_unavailable"]; ok {
			row("Hardware offload unavailable", formatCount(v), "", false)
		}
		for _, k := range slices.Sorted(maps.Keys(d.Counters)) {
			if strings.HasPrefix(k, "xsk") && d.Counters[k] > 0 {
				row(k, formatCount(d.Counters[k]), "AF_XDP counter of the driver.", false)
			}
		}
		if fqs := frameQueueRanges(d.FQIDs); len(fqs) > 0 {
			row("Frame queues", formatCount(uint64(len(fqs)))+" ranges", strings.Join(fqs, "; "), false)
		}
	}
	if m.armed != nil {
		if n := m.armed.PoolBytes + m.armed.MgmtBytes; n > 0 {
			row("FMan memory reserved", formatBytes(n), "", false)
		}
		for _, kv := range off.PuntStats {
			if id, err := strconv.ParseUint(kv["port"], 0, 8); err == nil && int(id) == m.armed.PortID && kv["red_total"] != "" {
				row("Dropped by the CPU policer", kv["red_total"], "Frames FMan dropped before they reached the CPU.", false)
			}
		}
	}
	return t
}

func portFeatureTable(n probe.NICFeatures) demo.OffloadTable {
	var on, offs, fixed []string
	for _, f := range n.Features {
		if f.On {
			on = append(on, f.Name)
		} else {
			offs = append(offs, f.Name)
		}
		if f.Fixed {
			fixed = append(fixed, f.Name)
		}
	}
	t := demo.OffloadTable{ID: "port-settings", Title: "Port settings", Columns: []string{"Features", "Count"}, Note: "Driver " + cmp.Or(n.Driver, "not named") + "."}
	for _, g := range []struct {
		name  string
		items []string
	}{{"On", on}, {"Off", offs}, {"Fixed by the driver", fixed}} {
		t.Rows = append(t.Rows, demo.OffloadRow{Name: g.name, Detail: cmp.Or(strings.Join(g.items, ", "), "None"), Values: []string{strconv.Itoa(len(g.items))}})
	}
	return t
}

// offloadTable turns a section into a table below another section's records.
func offloadTable(s demo.Section, note string) demo.OffloadTable {
	t := demo.OffloadTable{ID: s.ID, Title: s.Title, Note: note, Columns: append([]string{"Name"}, s.Columns...)}
	for _, r := range s.Records {
		t.Rows = append(t.Rows, demo.OffloadRow{Name: r.Name, Detail: r.Detail, Status: r.Status, Related: r.Related, Values: r.Values})
	}
	return t
}
