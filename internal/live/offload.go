package live

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

const offloadCacheTTL = 10 * time.Second

// loadOffloadCached returns the latest FDO / DPAA snapshot and the one before
// it, for rates. A stale snapshot is served while a refresh runs in the
// background; only the first request with block set waits for the probe.
func (p *Provider) loadOffloadCached(ctx context.Context, block bool) (cur, prev probe.OffloadSnapshot, ok bool) {
	if p.Probe == nil {
		return cur, prev, false
	}
	p.cacheMu.Lock()
	cur, prev, ok, at := p.offCache, p.offPrev, p.hasOffCache, p.offCachedAt
	p.cacheMu.Unlock()
	if !at.IsZero() {
		age := time.Since(at)
		if (ok && age >= offloadCacheTTL) || (!ok && age >= negativeCacheTTL) {
			go p.refreshOffload(context.WithoutCancel(ctx))
		}
		return cur, prev, ok
	}
	if !block {
		go p.refreshOffload(context.WithoutCancel(ctx))
		return cur, prev, false
	}
	p.refreshOffload(ctx)
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	return p.offCache, p.offPrev, p.hasOffCache
}

func (p *Provider) refreshOffload(ctx context.Context) {
	_, _, _ = p.sfGroup.Do("probe:offload", func() (any, error) {
		snap, err := p.Probe.Offload(ctx)
		p.cacheMu.Lock()
		defer p.cacheMu.Unlock()
		p.offCachedAt = time.Now()
		if err != nil {
			p.hasOffCache = false
			return nil, nil //nolint:nilerr // availability is signalled through hasOffCache
		}
		if p.hasOffCache && !p.offCache.CollectedAt.Equal(snap.CollectedAt) {
			p.offPrev = p.offCache
		}
		p.offCache, p.hasOffCache = snap, true
		return nil, nil
	})
}

// counterRate is the per-second change of a monotonic counter, or false when
// there is no earlier sample or the counter went backwards (module reload).
func counterRate(cur, prev uint64, dt float64) (float64, bool) {
	if dt <= 0 || cur < prev {
		return 0, false
	}
	return float64(cur-prev) / dt, true
}

func share(part, total float64) (float64, bool) {
	if total <= 0 {
		return 0, false
	}
	return 100 * part / total, true
}

func pctText(v float64, ok bool) string {
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", v)
}

var fdoCapabilities = []string{"IPv4", "IPv6", "NAT", "PAT", "Bridge", "Multicast", "VLAN", "ESP offload", "Policer"}

func capabilityNames(caps uint64) string {
	var names []string
	for i, name := range fdoCapabilities {
		if caps&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	if rest := caps &^ (1<<len(fdoCapabilities) - 1); rest != 0 {
		names = append(names, fmt.Sprintf("0x%x", rest))
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// revokeState maps enum fdo_revoke_state to a status and an explanation.
func revokeState(state *int) (label, status, detail string) {
	if state == nil {
		return "Not reported", "Unknown", "This offload module predates policy revocation reporting."
	}
	switch *state {
	case 0:
		return "Idle", "Healthy", "No policy revocation is in progress and no hardware state is unresolved."
	case 1:
		return "Fenced", "Warning", "A policy change fenced admission; offloaded flows are being withdrawn from hardware."
	case 2:
		return "Retired", "Healthy", "The last revocation settled in both directions, including in-flight work."
	case 3:
		return "Contained", "Warning", "Hardware state is quarantined after a revocation."
	case 4:
		return "Unresolved", "Critical", "Hardware or orphaned state could not be settled; admission stays fenced until it is."
	}
	return fmt.Sprintf("State %d", *state), "Unknown", "Revocation state not known to this vyview version."
}

var fallbackReasons = []struct {
	id, name, doc string
	get           func(probe.ASK2Fallbacks) uint64
	warn          bool
}{
	{"admission-gate", "Admission gate", "Waiting for offload_delay_ms or the minimum packet/byte volume before offload.", func(f probe.ASK2Fallbacks) uint64 { return f.AdmissionGate }, false},
	{"policy-fenced", "Policy fenced", "A policy revocation fence, a stale policy epoch, or a retained owner.", func(f probe.ASK2Fallbacks) uint64 { return f.PolicyFenced }, false},
	{"unsupported-proto", "Unsupported protocol", "The L3/L4 protocol match is not supported in hardware.", func(f probe.ASK2Fallbacks) uint64 { return f.UnsupportedProto }, false},
	{"unsupported-action", "Unsupported action", "An unsupported flow action, a disabled NAT/VLAN/PPPoE gate, or an unresolved ingress VLAN.", func(f probe.ASK2Fallbacks) uint64 { return f.UnsupportedAction }, false},
	{"neigh-unresolved", "Neighbor unresolved", "The next hop's ARP/ND entry is unresolved, or the destination MAC is multicast or invalid.", func(f probe.ASK2Fallbacks) uint64 { return f.NeighUnresolved }, false},
	{"port-unengaged", "Port not engaged", "The ingress or egress port is not engaged, its family is disabled, or the pipeline is busy.", func(f probe.ASK2Fallbacks) uint64 { return f.PortUnengaged }, false},
	{"max-flows", "Flow limit reached", "The fdo.max_flows admission ceiling was reached.", func(f probe.ASK2Fallbacks) uint64 { return f.MaxFlows }, true},
	{"hw-error", "Hardware error", "A hardware preflight or install error, a full pending queue, or a failed memory allocation.", func(f probe.ASK2Fallbacks) uint64 { return f.HWError }, true},
}

var fdoParamDocs = map[string]string{
	"max_flows":           "Admission ceiling for offloaded flows; 0 means only the hardware table limits it.",
	"offload_delay_ms":    "How long a flow must live before it is offered to hardware.",
	"offload_min_packets": "Packets a flow must carry before offload.",
	"offload_min_bytes":   "Bytes a flow must carry before offload.",
	"offload_flood_rate":  "Rate limit on new offload requests per second.",
	"nat44_offload":       "IPv4 NAT/PAT flows may be offloaded.",
	"nat66_offload":       "IPv6 NPT/NAT flows may be offloaded.",
	"vlan_offload":        "VLAN-tagged flows may be offloaded.",
	"bridge_offload":      "Bridged (L2) flows may be offloaded.",
	"pppoe_offload":       "PPPoE-encapsulated flows may be offloaded.",
	"ipsec":               "IPsec ESP SAs may be installed in hardware.",
	"ipsec_steer_errors":  "Frames the IPsec steering path failed to deliver.",
	"egress_fqs":          "Dedicated egress frame queues per port.",
	"punt_rate_enable":    "A policer limits traffic punted from FMan to the CPU.",
	"sec_rate":            "A policer limits traffic sent to the SEC/CAAM engine.",
}

// offloadPage builds /offload. With block false it never waits for the probe,
// so the navigation can decide whether to list the page.
func (p *Provider) offloadPage(ctx context.Context, snap ring.Snapshot, hasSnap, block bool) demo.Page {
	page := demo.Page{
		Path:        "/offload",
		Title:       "HW Offload",
		Description: "How much traffic the hardware forwards without the CPU, and the state of every offload engine that reports it.",
		Source:      "FDO generic netlink (ynl), fdo module parameters, dpaa_eth ethtool counters, /proc, debugfs and conntrack",
		TabNotes:    map[string]string{},
		Summaries:   map[string][]demo.KPI{},
		Meters:      map[string][]demo.Meter{},
		SplitMeters: map[string]*demo.SplitMeter{},
	}
	off, prev, hasOff := p.loadOffloadCached(ctx, block)
	dt := 0.0
	if hasOff && !prev.CollectedAt.IsZero() {
		dt = off.CollectedAt.Sub(prev.CollectedAt).Seconds()
	}
	if hasOff {
		page.Source += " · snapshot " + off.CollectedAt.UTC().Format("15:04:05 UTC")
	}
	ct, hasCT := p.loadConntrackCached(ctx)

	sections := []demo.Section{
		offloadSummary(&page, off, prev, hasOff, dt, ct, hasCT),
	}
	if hasOff {
		sections = append(sections,
			offloadEngine(&page, off),
			offloadPorts(&page, off, prev, dt),
			offloadFlows(&page, off),
			offloadFlowMix(off),
			offloadFallbacks(&page, off, prev, dt),
			offloadMemory(&page, off),
			offloadPunt(off),
			offloadQueues(off, prev, dt),
			offloadIRQs(&page, off, prev, dt),
			offloadSoftnet(off, prev, dt),
		)
	}
	sections = append(sections, offloadCrypto(snap.System.CryptoEngines, off, prev, dt))
	if hasOff {
		sections = append(sections, offloadNICs(off))
	}
	sections = append(sections, p.offloadKernel(&page, snap, hasSnap, ct, hasCT))
	for _, s := range sections {
		if len(s.Records) > 0 {
			page.Sections = append(page.Sections, s)
		}
	}
	return page
}

func offloadSummary(page *demo.Page, off, prev probe.OffloadSnapshot, hasOff bool, dt float64, ct probe.ConntrackSnapshot, hasCT bool) demo.Section {
	sec := demo.Section{ID: "summary", Title: "Summary", Columns: []string{"Reading", "Detail"}}
	var kpis []demo.KPI

	if hasOff && len(off.PortStats) > 0 {
		var hwP, cpuP, hwB, cpuB, pHwP, pCpuP, pHwB, pCpuB uint64
		for _, ps := range off.PortStats {
			hwP += ps.HWRxPackets + ps.HWTxPackets
			cpuP += ps.CPURxPackets + ps.CPUTxPackets
			hwB += ps.HWRxBytes + ps.HWTxBytes
			cpuB += ps.CPURxBytes + ps.CPUTxBytes
		}
		for _, ps := range prev.PortStats {
			pHwP += ps.HWRxPackets + ps.HWTxPackets
			pCpuP += ps.CPURxPackets + ps.CPUTxPackets
			pHwB += ps.HWRxBytes + ps.HWTxBytes
			pCpuB += ps.CPURxBytes + ps.CPUTxBytes
		}
		window := "since the offload module loaded"
		curHwP, curCpuP, curHwB, curCpuB := float64(hwP), float64(cpuP), float64(hwB), float64(cpuB)
		if r1, ok1 := counterRate(hwP, pHwP, dt); ok1 {
			r2, ok2 := counterRate(cpuP, pCpuP, dt)
			r3, ok3 := counterRate(hwB, pHwB, dt)
			r4, ok4 := counterRate(cpuB, pCpuB, dt)
			if ok2 && ok3 && ok4 && r1+r2 > 0 {
				curHwP, curCpuP, curHwB, curCpuB = r1, r2, r3, r4
				window = fmt.Sprintf("over the last %.0f s", dt)
			}
		}
		pktPct, pktOK := share(curHwP, curHwP+curCpuP)
		bytePct, byteOK := share(curHwB, curHwB+curCpuB)
		kpis = append(kpis,
			demo.KPI{Name: "Packets in hardware", Value: pctText(pktPct, pktOK), Detail: "of port packets " + window, Status: "info"},
			demo.KPI{Name: "Bytes in hardware", Value: pctText(bytePct, byteOK), Detail: "of port bytes " + window, Status: "info"},
		)
		sec.Records = append(sec.Records,
			demo.Record{ID: "packets", Name: "Packets forwarded in hardware", Status: "Measured", Related: "/system/offload?tab=ports",
				Detail: fmt.Sprintf("FMan forwarded %s of the packets seen on FDO ports %s; the rest reached or left the CPU. Totals: %s in hardware, %s through the CPU.", pctText(pktPct, pktOK), window, formatCount(hwP), formatCount(cpuP)),
				Values: []string{pctText(pktPct, pktOK), formatCount(hwP) + " HW · " + formatCount(cpuP) + " CPU"}},
			demo.Record{ID: "bytes", Name: "Bytes forwarded in hardware", Status: "Measured", Related: "/system/offload?tab=ports",
				Detail: fmt.Sprintf("Byte share forwarded by FMan %s.", window),
				Values: []string{pctText(bytePct, byteOK), formatBytes(hwB) + " HW · " + formatBytes(cpuB) + " CPU"}},
		)
		if pktOK {
			page.SplitMeters["summary"] = &demo.SplitMeter{
				Title:  "Packets: hardware vs. CPU (" + window + ")",
				LeftID: "packets", LeftLabel: "Hardware (FMan)", LeftReading: pctText(pktPct, true), LeftDetail: "forwarded without the CPU",
				RightID: "packets", RightLabel: "CPU (kernel)", RightReading: pctText(100-pktPct, true), RightDetail: "received or sent by the CPU",
				LeftPct: pktPct,
			}
		}
	}

	if hasOff && off.Engine != nil {
		e := off.Engine
		limit := "unlimited"
		if e.MaxFlows > 0 {
			limit = formatCount(e.MaxFlows)
		}
		label, st, detail := revokeState(e.RevokeState)
		kst := "ok"
		switch st {
		case "Warning":
			kst = "warning"
		case "Critical":
			kst = "critical"
		}
		kpis = append(kpis, demo.KPI{Name: "Offload engine", Value: label, Detail: engineName(off) + " · " + detail, Status: kst})
		kpis = append(kpis, demo.KPI{Name: "Hardware flows", Value: formatCount(e.NumFlows), Detail: "of " + limit + " allowed", Status: "info"})
		sec.Records = append(sec.Records, demo.Record{ID: "engine", Name: engineName(off), Status: st, Related: "/system/offload?tab=engine",
			Detail: fmt.Sprintf("Driver %s, microcode %s, %d FMan. %s", e.DriverVersion, e.UcodeVersion, e.NumFMan, detail),
			Values: []string{label, formatCount(e.NumFlows) + " flows of " + limit}})
		if f := off.Flows; f != nil && f.Total > 0 && !f.Truncated {
			pct, _ := share(float64(f.Offloaded), float64(f.Total))
			sec.Records = append(sec.Records, demo.Record{ID: "flow-share", Name: "FDO flows installed in silicon", Status: "Measured", Related: "/system/offload?tab=flows",
				Detail: fmt.Sprintf("%d of %d flows FDO tracks are programmed in FMan; the others are pending admission or install.", f.Offloaded, f.Total),
				Values: []string{fmt.Sprintf("%.1f%%", pct), fmt.Sprintf("%d of %d", f.Offloaded, f.Total)}})
		}
		var total uint64
		for _, r := range fallbackReasons {
			total += r.get(e.Fallbacks)
		}
		sec.Records = append(sec.Records, demo.Record{ID: "fallbacks", Name: "Flows kept in software", Status: "Measured", Related: "/system/offload?tab=fallbacks",
			Detail: "Flows FDO declined to offload since it loaded, summed over every reason.", Values: []string{formatCount(total), "see Fallbacks"}})
		if e.MURAMTotal > 0 {
			used := e.MURAMTotal - min(e.MURAMFree, e.MURAMTotal)
			pct, _ := share(float64(used), float64(e.MURAMTotal))
			mst := "ok"
			if pct >= 85 {
				mst = "warning"
			}
			kpis = append(kpis, demo.KPI{Name: "FMan MURAM", Value: fmt.Sprintf("%.1f%%", pct), Detail: formatBytes(e.MURAMFree) + " free of " + formatBytes(e.MURAMTotal), Status: mst})
		}
	} else if hasOff && len(off.Params) > 0 {
		sec.Records = append(sec.Records, demo.Record{ID: "engine", Name: "FDO engine", Status: "Warning", Related: "/system/offload?tab=engine",
			Detail: "The fdo module is loaded but did not answer its generic netlink query, so flow, port and MURAM figures are unavailable.",
			Values: []string{"Not answering", "module parameters only"}})
	}

	if hasCT && ct.Total > 0 {
		pct, _ := share(float64(ct.Offloaded), float64(ct.Total))
		kpis = append(kpis, demo.KPI{Name: "Offloaded connections", Value: fmt.Sprintf("%.1f%%", pct),
			Detail: fmt.Sprintf("%s HW · %s flowtable · %s kernel", formatCount(uint64(max(ct.HardwareOffload, 0))), formatCount(uint64(max(ct.Offloaded-ct.HardwareOffload, 0))), formatCount(uint64(max(ct.Software, 0)))), Status: "info"})
		sec.Records = append(sec.Records, demo.Record{ID: "conntrack", Name: "Connections offloaded", Status: "Measured", Related: "/system/offload?tab=kernel",
			Detail: fmt.Sprintf("%d of %d tracked connections are offloaded: %d to hardware and %d to the kernel flowtable fast path.", ct.Offloaded, ct.Total, ct.HardwareOffload, ct.Offloaded-ct.HardwareOffload),
			Values: []string{fmt.Sprintf("%.1f%%", pct), fmt.Sprintf("%d of %d", ct.Offloaded, ct.Total)}})
	}
	if len(kpis) > 0 {
		page.Summaries["summary"] = kpis
	}
	return sec
}

func engineName(off probe.OffloadSnapshot) string {
	if off.Family == "ask" {
		return "ASK2 offload engine"
	}
	return "FDO offload engine"
}

func offloadEngine(page *demo.Page, off probe.OffloadSnapshot) demo.Section {
	sec := demo.Section{ID: "engine", Title: "Engine", Columns: []string{"Value", "Detail"}}
	if e := off.Engine; e != nil {
		label, st, detail := revokeState(e.RevokeState)
		limit := "unlimited"
		if e.MaxFlows > 0 {
			limit = formatCount(e.MaxFlows)
		}
		genl := "—"
		if e.GenlVersion > 0 {
			genl = "v" + strconv.FormatUint(uint64(e.GenlVersion), 10)
		}
		unresolved := "Healthy"
		if e.UnresolvedFlows > 0 {
			unresolved = "Warning"
		}
		sec.Records = append(sec.Records,
			demo.Record{ID: "driver", Name: "Driver", Status: "Active", Detail: "Offload module version and the generic netlink family that answered.", Values: []string{e.DriverVersion, "family " + off.Family + " " + genl}},
			demo.Record{ID: "ucode", Name: "FMan microcode", Status: "Active", Detail: "Version of the FMan microcode the offload engine runs against.", Values: []string{e.UcodeVersion, fmt.Sprintf("%d FMan", e.NumFMan)}},
			demo.Record{ID: "capabilities", Name: "Capabilities", Status: "Active", Detail: "Features this engine can offload.", Values: []string{fmt.Sprintf("0x%x", e.Capabilities), capabilityNames(e.Capabilities)}},
			demo.Record{ID: "flows", Name: "Flow table", Status: "Measured", Detail: "Flows tracked by FDO against the max_flows admission ceiling.", Values: []string{formatCount(e.NumFlows), "of " + limit}},
			demo.Record{ID: "epoch", Name: "Policy epoch", Status: "Measured", Detail: "Bumped whenever firewall or routing policy invalidates offloaded flows.", Values: []string{formatCount(e.PolicyEpoch), "policy generation"}},
			demo.Record{ID: "revoke", Name: "Policy revocation", Status: st, Detail: detail, Values: []string{label, "revoke state"}},
			demo.Record{ID: "unresolved", Name: "Unresolved flows", Status: unresolved, Detail: "Flows whose hardware state could not be settled after a revocation.", Values: []string{formatCount(e.UnresolvedFlows), "should be 0"}},
		)
		if e.MaxFlows > 0 {
			page.Meters["engine"] = append(page.Meters["engine"], demo.Meter{ID: "flows", Label: "Flow table use",
				Reading: formatCount(e.NumFlows) + " / " + formatCount(e.MaxFlows), Value: clampUint64ToInt(e.NumFlows), Capacity: clampUint64ToInt(e.MaxFlows)})
		}
	}
	for _, prm := range off.Params {
		doc := fdoParamDocs[prm.Name]
		if doc == "" {
			doc = "fdo module parameter, read from /sys/module."
		}
		sec.Records = append(sec.Records, demo.Record{ID: "param-" + prm.Name, Name: prm.Name, Status: "Configured", Category: "Parameter", Detail: doc, Values: []string{prm.Value, "module parameter"}})
	}
	return sec
}

func offloadPorts(page *demo.Page, off, prev probe.OffloadSnapshot, dt float64) demo.Section {
	sec := demo.Section{ID: "ports", Title: "Ports", Columns: []string{"HW packets", "HW bytes", "HW rate", "CPU rate", "Armed"}}
	prevBy := map[string]probe.FDOPortStats{}
	for _, ps := range prev.PortStats {
		prevBy[ps.Ifname] = ps
	}
	armedBy := map[string]probe.FDOArmedPort{}
	portIface := map[int]string{}
	if off.Flows != nil {
		for _, pf := range off.Flows.ByPort {
			if pf.Iface != "" {
				portIface[pf.PortID] = pf.Iface
			}
		}
	}
	var unnamed []probe.FDOArmedPort
	for _, a := range off.ArmedPorts {
		if name := portIface[a.PortID]; name != "" {
			armedBy[name] = a
		} else {
			unnamed = append(unnamed, a)
		}
	}
	for _, ps := range off.PortStats {
		hwP, cpuP := ps.HWRxPackets+ps.HWTxPackets, ps.CPURxPackets+ps.CPUTxPackets
		hwB, cpuB := ps.HWRxBytes+ps.HWTxBytes, ps.CPURxBytes+ps.CPUTxBytes
		pp, ppOK := share(float64(hwP), float64(hwP+cpuP))
		bp, bpOK := share(float64(hwB), float64(hwB+cpuB))
		hwRate, cpuRate := "—", "—"
		if old, ok := prevBy[ps.Ifname]; ok {
			if r, ok := counterRate(hwB, old.HWRxBytes+old.HWTxBytes, dt); ok {
				hwRate = formatRate(r * 8)
			}
			if r, ok := counterRate(cpuB, old.CPURxBytes+old.CPUTxBytes, dt); ok {
				cpuRate = formatRate(r * 8)
			}
		}
		armed := "—"
		if a, ok := armedBy[ps.Ifname]; ok {
			armed = fmt.Sprintf("port 0x%02x", a.PortID)
		} else if off.ArmedKnown && len(unnamed) == 0 {
			armed = "Not armed"
		}
		sec.Records = append(sec.Records, demo.Record{ID: "port-" + ps.Ifname, Name: ps.Ifname, Status: "Measured", Related: "/interfaces/" + ps.Ifname,
			Detail: fmt.Sprintf("Cumulative since load. RX: %s packets in hardware, %s to the CPU. TX: %s packets in hardware, %s from the CPU.",
				formatCount(ps.HWRxPackets), formatCount(ps.CPURxPackets), formatCount(ps.HWTxPackets), formatCount(ps.CPUTxPackets)),
			Values: []string{pctText(pp, ppOK), pctText(bp, bpOK), hwRate, cpuRate, armed}})
	}
	for _, a := range unnamed {
		sec.Records = append(sec.Records, demo.Record{ID: fmt.Sprintf("armed-%02x", a.PortID), Name: fmt.Sprintf("FMan port 0x%02x", a.PortID), Status: "Armed",
			Detail: "RX port armed for offload in fman_pcd; no current flow names its interface.",
			Values: []string{"—", "—", "—", "—", fmt.Sprintf("port 0x%02x", a.PortID)}})
	}
	if off.ArmedKnown {
		page.TabNotes["ports"] = fmt.Sprintf("%d FMan RX ports armed for offload.", len(off.ArmedPorts))
	}
	return sec
}

func offloadFlows(page *demo.Page, off probe.OffloadSnapshot) demo.Section {
	sec := demo.Section{ID: "flows", Title: "Top flows", Columns: []string{"Path", "NAT", "Bytes", "Packets", "Age / idle", "FMan port"}}
	f := off.Flows
	switch {
	case off.FlowsError != "":
		page.TabNotes["flows"] = "The last flow dump failed; flows are unavailable until the next dump."
	case f == nil:
		return sec
	case f.Truncated:
		page.TabNotes["flows"] = fmt.Sprintf("The flow table (%s flows) is larger than the probe's output limit, so individual flows are not listed.", formatCount(uint64(max(f.Total, 0))))
	default:
		page.TabNotes["flows"] = fmt.Sprintf("Largest %d of %d flows by bytes, dumped at %s; flow dumps refresh about every 15 s.", len(f.Top), f.Total, off.FlowsAt.UTC().Format("15:04:05 UTC"))
	}
	if f == nil {
		return sec
	}
	age := func(s int64) string {
		if s < 0 {
			return "—"
		}
		return (time.Duration(s) * time.Second).String()
	}
	for _, fl := range f.Top {
		st := "Offloaded"
		if !fl.Offloaded {
			st = "Pending"
		}
		nat := fl.NAT
		if nat == "" {
			nat = "—"
		}
		in, out := cmp.Or(fl.In, "?"), cmp.Or(fl.Out, "?")
		sec.Records = append(sec.Records, demo.Record{ID: "flow-" + strconv.FormatUint(fl.ID, 10), Name: fmt.Sprintf("%s %s → %s", fl.Proto, fl.Src, fl.Dst), Status: st,
			Detail: fmt.Sprintf("%s flow %d from %s to %s; first seen %s ago, last hit %s ago.", fl.Family, fl.ID, in, out, age(fl.AgeSec), age(fl.IdleSec)),
			Values: []string{in + " → " + out, nat, formatBytes(fl.Bytes), formatCount(fl.Packets), age(fl.AgeSec) + " / " + age(fl.IdleSec), fmt.Sprintf("0x%02x", fl.PortID)}})
	}
	return sec
}

func offloadFlowMix(off probe.OffloadSnapshot) demo.Section {
	sec := demo.Section{ID: "mix", Title: "Flow mix", Columns: []string{"Flows", "Share"}}
	f := off.Flows
	if f == nil || f.Total == 0 || f.Truncated {
		return sec
	}
	add := func(id, name, cat string, n int, detail string) {
		pct, _ := share(float64(n), float64(f.Total))
		sec.Records = append(sec.Records, demo.Record{ID: id, Name: name, Status: "Measured", Category: cat, Detail: detail, Values: []string{strconv.Itoa(n), fmt.Sprintf("%.1f%%", pct)}})
	}
	add("installed", "Installed in silicon", "State", f.Offloaded, "Flows programmed in FMan.")
	add("pending", "Pending install", "State", f.Total-f.Offloaded, "Flows FDO tracks but has not yet programmed in FMan.")
	add("ipv4", "IPv4", "Family", f.IPv4, "IPv4 flows.")
	add("ipv6", "IPv6", "Family", f.IPv6, "IPv6 flows.")
	add("nat", "With NAT", "Family", f.NAT, "Flows whose addresses or ports FMan rewrites.")
	protos := make([]string, 0, len(f.ByProto))
	for p := range f.ByProto {
		protos = append(protos, p)
	}
	slices.Sort(protos)
	for _, p := range protos {
		add("proto-"+strings.ToLower(strings.ReplaceAll(p, " ", "-")), p, "Protocol", f.ByProto[p], p+" flows.")
	}
	for _, pf := range f.ByPort {
		name := fmt.Sprintf("FMan port 0x%02x", pf.PortID)
		if pf.Iface != "" {
			name += " (" + pf.Iface + ")"
		}
		add(fmt.Sprintf("fport-%02x", pf.PortID), name, "Port", pf.Flows, fmt.Sprintf("Flows on this FMan port, %s in total.", formatBytes(pf.Bytes)))
	}
	return sec
}

func offloadFallbacks(page *demo.Page, off, prev probe.OffloadSnapshot, dt float64) demo.Section {
	sec := demo.Section{ID: "fallbacks", Title: "Fallbacks", Columns: []string{"Since load", "Rate"}}
	if off.Engine == nil {
		return sec
	}
	for _, r := range fallbackReasons {
		v := r.get(off.Engine.Fallbacks)
		rate := "—"
		if prev.Engine != nil {
			if x, ok := counterRate(v, r.get(prev.Engine.Fallbacks), dt); ok {
				rate = fmt.Sprintf("%.1f/s", x)
			}
		}
		st := "OK"
		if v > 0 {
			st = "Observed"
			if r.warn {
				st = "Warning"
			}
		}
		sec.Records = append(sec.Records, demo.Record{ID: "fb-" + r.id, Name: r.name, Status: st, Detail: r.doc, Related: "/system/offload?tab=kernel", Values: []string{formatCount(v), rate}})
	}
	page.TabNotes["fallbacks"] = "Why FDO kept flows in software. Admission-gate counts are expected; hardware errors and flow-limit hits are not."
	return sec
}

func offloadMemory(page *demo.Page, off probe.OffloadSnapshot) demo.Section {
	sec := demo.Section{ID: "muram", Title: "MURAM", Columns: []string{"Bytes", "Share"}}
	e := off.Engine
	if e == nil || e.MURAMTotal == 0 {
		return sec
	}
	used := e.MURAMTotal - min(e.MURAMFree, e.MURAMTotal)
	other := used - min(e.MURAMFlowBytes, used)
	pctOf := func(v uint64) string {
		p, _ := share(float64(v), float64(e.MURAMTotal))
		return fmt.Sprintf("%.1f%%", p)
	}
	st := "Healthy"
	if p, _ := share(float64(used), float64(e.MURAMTotal)); p >= 85 {
		st = "Warning"
	}
	sec.Records = append(sec.Records,
		demo.Record{ID: "used", Name: "Used", Status: st, Detail: "FMan internal MURAM in use: microcode tables, port buffers and the offload flow table.", Values: []string{formatBytes(used), pctOf(used)}},
		demo.Record{ID: "flow-table", Name: "Flow table", Status: "Measured", Detail: "MURAM holding offloaded flow entries.", Values: []string{formatBytes(e.MURAMFlowBytes), pctOf(e.MURAMFlowBytes)}},
		demo.Record{ID: "other", Name: "Other allocations", Status: "Measured", Detail: "Port pools, parser and KeyGen state and other MURAM users.", Values: []string{formatBytes(other), pctOf(other)}},
		demo.Record{ID: "free", Name: "Free", Status: "Measured", Detail: "MURAM still available.", Values: []string{formatBytes(e.MURAMFree), pctOf(e.MURAMFree)}},
	)
	for _, a := range off.ArmedPorts {
		if a.PoolBytes+a.MgmtBytes == 0 {
			continue
		}
		sec.Records = append(sec.Records, demo.Record{ID: fmt.Sprintf("port-%02x", a.PortID), Name: fmt.Sprintf("FMan port 0x%02x", a.PortID), Status: "Armed", Category: "Per port",
			Detail: fmt.Sprintf("Flow pool %s and management block %s reserved for this armed port.", formatBytes(a.PoolBytes), formatBytes(a.MgmtBytes)),
			Values: []string{formatBytes(a.PoolBytes + a.MgmtBytes), pctOf(a.PoolBytes + a.MgmtBytes)}})
	}
	page.Meters["muram"] = []demo.Meter{
		{ID: "used", Label: "MURAM used", Reading: formatBytes(used) + " / " + formatBytes(e.MURAMTotal), Value: clampUint64ToInt(used), Capacity: clampUint64ToInt(e.MURAMTotal)},
		{ID: "flow-table", Label: "Flow table", Reading: formatBytes(e.MURAMFlowBytes), Value: clampUint64ToInt(e.MURAMFlowBytes), Capacity: clampUint64ToInt(e.MURAMTotal)},
	}
	return sec
}

func offloadPunt(off probe.OffloadSnapshot) demo.Section {
	sec := demo.Section{ID: "punt", Title: "Punt & classes", Columns: []string{"Reading", "Detail"}}
	for _, kv := range off.PuntStats {
		if _, ok := kv["error"]; ok {
			sec.Records = append(sec.Records, demo.Record{ID: "punt-" + kv["port"], Name: "Punt policer port " + kv["port"], Status: "Warning",
				Detail: "The punt policer counters could not be read for this port.", Values: []string{"error " + kv["error"], "profile " + kv["profile"]}})
			continue
		}
		st := "Healthy"
		if kv["red_total"] != "" && kv["red_total"] != "0" {
			st = "Observed"
		}
		sec.Records = append(sec.Records, demo.Record{ID: "punt-" + kv["port"], Name: "Punt policer port " + kv["port"], Status: st,
			Detail: "Traffic FMan sends to the CPU passes this policer. Red frames were dropped before reaching the CPU.",
			Values: []string{kv["red_total"] + " dropped", fmt.Sprintf("green %s · yellow %s · red %s", kv["green"], kv["yellow"], kv["red"])}})
	}
	for _, kv := range off.ClassStats {
		sec.Records = append(sec.Records, demo.Record{ID: "class-" + kv["port"], Name: "Classifier port " + kv["port"], Status: "Measured",
			Detail: "FMan KeyGen classes on this port: UDP, ESP and L2 class IDs with their scheme and profile counters.",
			Values: []string{"udp " + kv["udp_cls"] + " · esp " + kv["esp_cls"] + " · l2 " + kv["l2_cls"],
				fmt.Sprintf("udp %s/%s · esp %s/%s · l2 %s/%s", kv["udp_sid"], kv["udp_spc"], kv["esp_sid"], kv["esp_spc"], kv["l2_sid"], kv["l2_spc"])}})
	}
	return sec
}

var qmanRejects = []string{"qman cg_tdrop", "qman wred", "qman error cond", "qman early window", "qman late window", "qman fq tdrop", "qman fq retired", "qman orp disabled"}

func offloadQueues(off, prev probe.OffloadSnapshot, dt float64) demo.Section {
	sec := demo.Section{ID: "queues", Title: "QMan & BMan", Columns: []string{"Buffers", "Congestion", "QMan rejects", "RX errors", "Drops", "Interrupts/s"}}
	prevBy := map[string]probe.DPAAPortDetail{}
	for _, d := range prev.DPAAPorts {
		prevBy[d.Port] = d
	}
	for _, d := range off.DPAAPorts {
		if len(d.Totals)+len(d.Counters) == 0 {
			continue
		}
		var rejects uint64
		var parts []string
		for _, k := range qmanRejects {
			rejects += d.Counters[k]
			if d.Counters[k] > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", strings.TrimPrefix(k, "qman "), d.Counters[k]))
			}
		}
		rxErr := d.Counters["rx dma error"] + d.Counters["rx frame physical error"] + d.Counters["rx frame size error"] + d.Counters["rx header error"] + d.Totals["rx error"]
		drops := d.Totals["rx dropped"] + d.Totals["tx dropped"] + d.Totals["tx error"]
		cong := "Clear"
		st := "Healthy"
		if d.Counters["congested (0/1)"] != 0 {
			cong, st = "Congested", "Warning"
		} else if n := d.Counters["entered congestion"]; n > 0 {
			cong = fmt.Sprintf("%d episodes, %d ms", n, d.Counters["congestion time (ms)"])
		}
		if rejects+rxErr > 0 {
			st = "Warning"
		}
		irq := "—"
		if old, ok := prevBy[d.Port]; ok {
			if r, ok := counterRate(d.Totals["interrupts"], old.Totals["interrupts"], dt); ok {
				irq = fmt.Sprintf("%.0f", r)
			}
		}
		var extra []string
		if v, ok := d.Counters["hw_offload_unavailable"]; ok {
			extra = append(extra, fmt.Sprintf("hardware offload unavailable %d", v))
		}
		for k, v := range d.Counters {
			if strings.HasPrefix(k, "xsk") && v > 0 {
				extra = append(extra, fmt.Sprintf("%s %d", k, v))
			}
		}
		slices.Sort(extra)
		var fqs []string
		for _, fq := range d.FQIDs {
			if fq.First == fq.Last {
				fqs = append(fqs, fmt.Sprintf("%s %d", fq.Type, fq.First))
			} else {
				fqs = append(fqs, fmt.Sprintf("%s %d-%d", fq.Type, fq.First, fq.Last))
			}
		}
		detail := fmt.Sprintf("dpaa_eth %s (%s). Buffers counts what the driver seeded into its BMan pool %s, per CPU %v; it is not the hardware free count.", d.Port, cmp.Or(d.Driver, "driver unknown"), cmp.Or(d.BPID, "?"), d.PerCPU["bpool"])
		if len(parts) > 0 {
			detail += " QMan enqueue rejects: " + strings.Join(parts, ", ") + "."
		}
		if len(extra) > 0 {
			detail += " " + strings.Join(extra, ", ") + "."
		}
		if len(fqs) > 0 {
			detail += " Frame queues: " + strings.Join(fqs, "; ") + "."
		}
		sec.Records = append(sec.Records, demo.Record{ID: "dpaa-" + d.Port, Name: d.Port, Status: st, Related: "/interfaces/" + d.Port, Detail: detail,
			Values: []string{formatCount(d.Totals["bpool"]), cong, formatCount(rejects), formatCount(rxErr), formatCount(drops), irq}})
	}
	return sec
}

func offloadIRQs(page *demo.Page, off, prev probe.OffloadSnapshot, dt float64) demo.Section {
	sec := demo.Section{ID: "portals", Title: "Portals & IRQs", Columns: []string{"Total", "Per CPU", "Rate"}}
	prevBy := map[string]uint64{}
	for _, irq := range prev.IRQs {
		prevBy[irq.Name] = irq.Total
	}
	for _, irq := range off.IRQs {
		per := make([]string, len(irq.PerCPU))
		for i, v := range irq.PerCPU {
			per[i] = fmt.Sprintf("%d:%s", i, formatCompact(v))
		}
		rate := "—"
		if old, ok := prevBy[irq.Name]; ok {
			if r, ok := counterRate(irq.Total, old, dt); ok {
				rate = fmt.Sprintf("%.0f/s", r)
			}
		}
		st, detail := "Measured", "CAAM job ring completions."
		switch {
		case strings.HasPrefix(irq.Name, "QMan portal"):
			detail = "QMan software portal: dequeue and enqueue-rejection notifications for the CPU it is affine to."
		case strings.HasPrefix(irq.Name, "BMan portal"):
			detail = "BMan software portal: buffer pool depletion notifications."
		case strings.HasSuffix(irq.Name, "-err"):
			detail = "Error interrupt; any count means the block reported a hardware error."
			if irq.Total > 0 {
				st = "Warning"
			}
		case irq.Name == "fman":
			detail = "FMan event interrupt."
		}
		sec.Records = append(sec.Records, demo.Record{ID: "irq-" + strings.ReplaceAll(strings.ToLower(irq.Name), " ", "-"), Name: irq.Name, Status: st, Detail: detail,
			Values: []string{formatCount(irq.Total), strings.Join(per, " "), rate}})
	}
	if len(sec.Records) > 0 {
		page.TabNotes["portals"] = "QMan/BMan portal and FMan/QMan/BMan error interrupts from /proc/interrupts. NXP's qbman driver exposes no PFDR, FBPR or depletion counters."
	}
	return sec
}

func offloadSoftnet(off, prev probe.OffloadSnapshot, dt float64) demo.Section {
	sec := demo.Section{ID: "softnet", Title: "Softnet", Columns: []string{"Processed", "Rate", "Dropped", "Squeezed", "RPS", "Flow limit"}}
	prevBy := map[int]probe.SoftnetCPU{}
	for _, s := range prev.Softnet {
		prevBy[s.CPU] = s
	}
	for _, s := range off.Softnet {
		st := "Healthy"
		if s.Dropped > 0 || s.FlowLimit > 0 {
			st = "Warning"
		} else if s.TimeSqueeze > 0 {
			st = "Observed"
		}
		rate := "—"
		if old, ok := prevBy[s.CPU]; ok {
			if r, ok := counterRate(s.Processed, old.Processed, dt); ok {
				rate = formatPps(r)
			}
		}
		sec.Records = append(sec.Records, demo.Record{ID: "cpu" + strconv.Itoa(s.CPU), Name: "CPU " + strconv.Itoa(s.CPU), Status: st,
			Detail: "Packets the kernel handled on this CPU. Drops mean its backlog overflowed; squeezes mean NAPI ran out of budget or time.",
			Values: []string{formatCount(s.Processed), rate, formatCount(s.Dropped), formatCount(s.TimeSqueeze), formatCount(s.ReceivedRPS), formatCount(s.FlowLimit)}})
	}
	return sec
}

func offloadCrypto(engines []system.CryptoEngine, off, prev probe.OffloadSnapshot, dt float64) demo.Section {
	sec := demo.Section{ID: "crypto", Title: "Crypto", Columns: []string{"Reading", "Detail"}}
	for _, engine := range engines {
		var id, name, path string
		switch engine.Kind {
		case system.CryptoSoftware:
			id, name, path = "software", "Generic kernel crypto", "Software"
		case system.CryptoX86:
			id, name, path = "x86", "x86 AES-NI / VAES", "CPU instructions (Intel or AMD)"
		case system.CryptoARM:
			id, name, path = "arm", "Arm Cryptography Extensions", "CPU instructions"
		case system.CryptoCCP:
			id, name, path = "ccp", "AMD CCP", "Dedicated hardware"
		case system.CryptoQAT:
			id, name, path = "qat", "Intel QuickAssist (QAT)", "Dedicated hardware"
		case system.CryptoCAAM:
			if off.CAAM != nil && len(off.CAAM.Algorithms) > 0 {
				continue
			}
			id, name, path = "caam", "NXP SEC / CAAM", "Dedicated hardware"
		default:
			continue
		}
		sec.Records = append(sec.Records, demo.Record{
			ID: "crypto-" + id, Name: name, Status: "Registered",
			Detail: "/proc/crypto lists registered kernel drivers. Workload use is not measured.",
			Values: []string{path, fmt.Sprintf("Registered drivers: %d", engine.Drivers)},
		})
	}
	if c := off.CAAM; c != nil {
		prevCtl := map[string]map[string]uint64{}
		if prev.CAAM != nil {
			for _, ctl := range prev.CAAM.Controllers {
				prevCtl[ctl.Name] = ctl.Counters
			}
		}
		for _, ctl := range c.Controllers {
			n := ctl.Counters
			rate := ""
			if old, ok := prevCtl[ctl.Name]; ok {
				if r, ok := counterRate(n["ob_bytes_encrypted"]+n["ib_bytes_decrypted"], old["ob_bytes_encrypted"]+old["ib_bytes_decrypted"], dt); ok {
					rate = " · " + formatRate(r*8)
				}
			}
			st := "Active"
			if n["fault_status"] != 0 {
				st = "Warning"
			}
			sec.Records = append(sec.Records, demo.Record{ID: "caam-" + ctl.Name, Name: "CAAM " + ctl.Name, Status: st,
				Detail: fmt.Sprintf("Requests dequeued %s; outbound %s encrypted, %s protected; inbound %s decrypted, %s validated; QI congested %d; fault status 0x%x. Key blobs are never read.",
					formatCount(n["rq_dequeued"]), formatBytes(n["ob_bytes_encrypted"]), formatBytes(n["ob_bytes_protected"]), formatBytes(n["ib_bytes_decrypted"]), formatBytes(n["ib_bytes_validated"]), n["qi_congested"], n["fault_status"]),
				Values: []string{formatCount(n["rq_dequeued"]) + " requests", formatBytes(n["ob_bytes_encrypted"]+n["ib_bytes_decrypted"]) + " processed" + rate}})
		}
		if len(c.Algorithms) > 0 {
			var qi int
			names := make([]string, 0, len(c.Algorithms))
			for _, a := range c.Algorithms {
				if strings.Contains(a.Driver, "caam-qi") {
					qi++
				}
				names = append(names, a.Name)
			}
			slices.Sort(names)
			names = slices.Compact(names)
			sec.Records = append(sec.Records, demo.Record{ID: "caam-algs", Name: "NXP SEC / CAAM", Status: "Registered",
				Detail: "Kernel algorithms registered by CAAM drivers: " + strings.Join(names, ", ") + ". Registration does not establish workload use.",
				Values: []string{"Dedicated hardware", fmt.Sprintf("%d registrations (%d via the QMan interface)", len(c.Algorithms), qi)}})
		}
	}
	for _, sa := range off.SAs {
		sec.Records = append(sec.Records, demo.Record{ID: fmt.Sprintf("sa-%d", sa.ID), Name: fmt.Sprintf("ESP SA 0x%08x (%s)", sa.SPI, sa.Dir), Status: "Offloaded", Category: "IPsec SA",
			Detail: fmt.Sprintf("%s SA %d to %s, reqid %d, installed in hardware. FDO never exports key material.", sa.Family, sa.ID, sa.Dst, sa.ReqID),
			Values: []string{formatBytes(sa.Bytes), formatCount(sa.Packets) + " packets"}})
	}
	if off.SAsTotal > len(off.SAs) {
		sec.Records = append(sec.Records, demo.Record{ID: "sa-more", Name: "More SAs", Status: "Measured", Detail: "Only the busiest SAs are listed.", Values: []string{strconv.Itoa(off.SAsTotal-len(off.SAs)) + " not shown", fmt.Sprintf("%d total", off.SAsTotal)}})
	}
	if w := off.WGFP; w != nil {
		st := "Active"
		if w.XmitFail+w.PoolFailed > 0 {
			st = "Warning"
		}
		mode := "direct"
		if w.Threaded {
			mode = fmt.Sprintf("threaded, batch %d", w.TxBatch)
		}
		sec.Records = append(sec.Records, demo.Record{ID: "wgfp", Name: "WireGuard DPAA fast path", Status: st, Related: "/vpn/wireguard",
			Detail: fmt.Sprintf("dpaa_wgfp (%s): %s transmitted, %d transmit failures, %d buffer pool failures, %d enqueue rejections on receive.", mode, formatCount(w.XmitOK), w.XmitFail, w.PoolFailed, w.RxERN),
			Values: []string{formatCount(w.XmitOK) + " sent", fmt.Sprintf("%d failed", w.XmitFail+w.PoolFailed)}})
	}
	return sec
}

func offloadNICs(off probe.OffloadSnapshot) demo.Section {
	sec := demo.Section{ID: "nic", Title: "NIC offloads", Columns: []string{"Driver", "On", "Off"}}
	for _, n := range off.NICs {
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
		detail := "Enabled: " + cmp.Or(strings.Join(on, ", "), "none") + ". Disabled: " + cmp.Or(strings.Join(offs, ", "), "none") + "."
		if len(fixed) > 0 {
			detail += " Fixed by the driver: " + strings.Join(fixed, ", ") + "."
		}
		sec.Records = append(sec.Records, demo.Record{ID: "nic-" + n.Iface, Name: n.Iface, Status: "Measured", Related: "/interfaces/" + n.Iface, Detail: detail,
			Values: []string{cmp.Or(n.Driver, "—"), strconv.Itoa(len(on)), strconv.Itoa(len(offs))}})
	}
	return sec
}

func (p *Provider) offloadKernel(page *demo.Page, snap ring.Snapshot, hasSnap bool, ct probe.ConntrackSnapshot, hasCT bool) demo.Section {
	sec := demo.Section{ID: "kernel", Title: "Kernel offload", Columns: []string{"Reading", "Detail"}}
	if hasCT && ct.Total > 0 {
		ft := ct.Offloaded - ct.HardwareOffload
		pct := func(n int) string { v, _ := share(float64(n), float64(ct.Total)); return fmt.Sprintf("%.1f%%", v) }
		sec.Records = append(sec.Records,
			demo.Record{ID: "ct-hw", Name: "Hardware offloaded", Status: "Measured", Related: "/conntrack", Detail: "Connections marked HW_OFFLOAD: forwarded by the NIC or FMan.", Values: []string{pct(ct.HardwareOffload), formatCount(uint64(max(ct.HardwareOffload, 0))) + " connections"}},
			demo.Record{ID: "ct-ft", Name: "Flowtable fast path", Status: "Measured", Related: "/conntrack", Detail: "Connections in a netfilter flowtable: forwarded by the kernel without the full stack.", Values: []string{pct(ft), formatCount(uint64(max(ft, 0))) + " connections"}},
			demo.Record{ID: "ct-sw", Name: "Kernel slow path", Status: "Measured", Related: "/conntrack", Detail: "Connections that traverse the full kernel stack.", Values: []string{pct(ct.Software), formatCount(uint64(max(ct.Software, 0))) + " connections"}},
		)
		offPct, _ := share(float64(ct.Offloaded), float64(ct.Total))
		page.SplitMeters["kernel"] = &demo.SplitMeter{
			Title:  "Connections: offloaded vs. kernel",
			LeftID: "ct-hw", LeftLabel: "Offloaded", LeftReading: fmt.Sprintf("%.1f%%", offPct), LeftDetail: fmt.Sprintf("%d hardware + flowtable", ct.Offloaded),
			RightID: "ct-sw", RightLabel: "Kernel", RightReading: fmt.Sprintf("%.1f%%", 100-offPct), RightDetail: fmt.Sprintf("%d slow path", ct.Software),
			LeftPct: offPct,
		}
	}
	if cfg, ok := p.loadConfigCached(); ok {
		_, tables, delay := vyosconfig.ExtractFirewall(cfg.Root)
		for _, ft := range tables {
			det := "Devices: " + strings.Join(ft.Interfaces, ", ")
			if delay != "" {
				det += " · offload delay " + delay + " ms"
			}
			sec.Records = append(sec.Records, demo.Record{ID: "ft-" + ft.Name, Name: "Flowtable " + ft.Name, Status: "Configured", Related: "/firewall",
				Detail: "Netfilter flowtable from the VyOS firewall configuration.", Values: []string{cmp.Or(ft.Offload, "software") + " offload", det}})
		}
	}
	if hasSnap && snap.System.Conntrack != nil && snap.System.Conntrack.Max > 0 {
		c := snap.System.Conntrack
		v, _ := share(float64(c.Count), float64(c.Max))
		sec.Records = append(sec.Records, demo.Record{ID: "ct-table", Name: "Conntrack table", Status: "Measured", Related: "/conntrack",
			Detail: "Tracked connections against nf_conntrack_max.", Values: []string{fmt.Sprintf("%.1f%%", v), formatCount(c.Count) + " of " + formatCount(c.Max)}})
		page.Meters["kernel"] = []demo.Meter{{ID: "ct-table", Label: "Conntrack table", Reading: formatCount(c.Count) + " / " + formatCount(c.Max), Value: clampUint64ToInt(c.Count), Capacity: clampUint64ToInt(c.Max)}}
	}
	return sec
}

// offloadAvailable lists /offload when the probe reports offload state or the
// VyOS configuration defines a flowtable. It never blocks unless block is set.
func (p *Provider) offloadAvailable(ctx context.Context, block bool) bool {
	if off, _, ok := p.loadOffloadCached(ctx, block); ok && (off.Engine != nil || off.WGFP != nil || off.CAAM != nil ||
		off.Flows != nil || off.FlowsError != "" || len(off.Params)+len(off.ArmedPorts)+len(off.PortStats)+
		len(off.SAs)+len(off.PuntStats)+len(off.ClassStats)+len(off.DPAAPorts)+len(off.IRQs)+len(off.Softnet)+len(off.NICs) > 0) {
		return true
	}
	if cfg, ok := p.loadConfigCached(); ok {
		_, tables, _ := vyosconfig.ExtractFirewall(cfg.Root)
		return len(tables) > 0
	}
	return false
}
