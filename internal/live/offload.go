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

// offloadPage builds /offload: the overview, one view per FDO port, and the
// views of the hardware all ports share. With block false it never waits for
// the probe, so the navigation can decide whether to list the page.
func (p *Provider) offloadPage(ctx context.Context, snap ring.Snapshot, hasSnap, block bool) demo.Page {
	page := demo.Page{
		Path:        "/offload",
		Title:       "Offload",
		Description: "What forwards the traffic of each port, and how much of it the hardware carries without the CPU.",
		Source:      "FDO generic netlink (ynl), fdo module parameters, dpaa_eth ethtool counters, /proc, debugfs, conntrack and the saved configuration",
		TabNotes:    map[string]string{},
		Summaries:   map[string][]demo.KPI{},
		Meters:      map[string][]demo.Meter{},
		SplitMeters: map[string]*demo.SplitMeter{},
		Offload:     map[string]*demo.OffloadView{},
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
	var root *vyosconfig.Node
	if cfg, ok := p.loadConfigCached(); ok {
		root = cfg.Root
	}

	ports := offloadPortModes(root, off)
	paged := map[string]bool{}
	if slices.ContainsFunc(ports, func(m portMode) bool { return m.mode == modeFDO || m.mode == modeVPP }) || off.Engine != nil {
		page.Sections = append(page.Sections, demo.Section{ID: "overview", Title: "Overview", Root: true})
		page.Offload["overview"] = offloadOverview(ports, off, prev, hasOff, dt, ct, hasCT)
		for _, m := range ports {
			if m.mode != modeFDO || !hasOff {
				continue
			}
			sec := demo.Section{ID: m.name, Title: m.name}
			if len(paged) == 0 {
				sec.Group = "FDO ports"
			}
			paged[m.name] = true
			page.Sections = append(page.Sections, sec)
			page.Offload[m.name] = offloadPortView(m, off, prev, dt)
		}
	}

	shared := "Shared hardware"
	add := func(id, title string, sections ...demo.Section) {
		sections = slices.DeleteFunc(sections, func(s demo.Section) bool { return len(s.Records) == 0 })
		if len(sections) == 0 {
			return
		}
		main := sections[0]
		note := page.TabNotes[main.ID]
		if main.ID != id {
			page.Meters[id], page.SplitMeters[id] = page.Meters[main.ID], page.SplitMeters[main.ID]
			delete(page.Meters, main.ID)
			delete(page.SplitMeters, main.ID)
		}
		var rest []demo.OffloadTable
		for _, s := range sections[1:] {
			rest = append(rest, offloadTable(s, page.TabNotes[s.ID]))
		}
		if len(rest) > 0 {
			page.Offload[id] = &demo.OffloadView{Tables: rest}
		}
		if note != "" {
			page.TabNotes[id] = note
		}
		main.ID, main.Title, main.Group = id, title, shared
		shared = ""
		page.Sections = append(page.Sections, main)
	}
	unpaged := off
	unpaged.DPAAPorts = slices.DeleteFunc(slices.Clone(off.DPAAPorts), func(d probe.DPAAPortDetail) bool { return paged[d.Port] })
	unpaged.NICs = slices.DeleteFunc(slices.Clone(off.NICs), func(n probe.NICFeatures) bool { return paged[n.Iface] })
	add("flows", "Flows", offloadFlows(&page, off), offloadFlowMix(off))
	add("engine", "Engine", offloadEngine(&page, off), offloadMemory(off), offloadPunt(off))
	add("cpu", "CPU path", p.offloadKernel(&page, snap, hasSnap, ct, hasCT), offloadSoftnet(off, prev, dt), offloadIRQs(&page, off, prev, dt),
		offloadQueues(unpaged, prev, dt), offloadNICs(unpaged))
	add("crypto", "Crypto", offloadCrypto(snap.System.CryptoEngines, off, prev, dt))
	return page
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
			Detail: fmt.Sprintf("%s flow %d from %s to %s; first seen %s ago, last hit %s ago.", fl.Family, fl.ID, in, out, flowAge(fl.AgeSec), flowAge(fl.IdleSec)),
			Values: []string{in + " → " + out, nat, formatBytes(fl.Bytes), formatCount(fl.Packets), flowAge(fl.AgeSec) + " / " + flowAge(fl.IdleSec), fmt.Sprintf("0x%02x", fl.PortID)}})
	}
	return sec
}

// flowAge formats an age in seconds; -1 means unknown.
func flowAge(s int64) string {
	if s < 0 {
		return "—"
	}
	return (time.Duration(s) * time.Second).String()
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

func offloadMemory(off probe.OffloadSnapshot) demo.Section {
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

// portQueues is one dpaa_eth port's queue health, read from ethtool -S.
type portQueues struct {
	congestion, status, interrupts string
	rejects, rxErrors, drops       uint64
	causes                         []string // non-zero QMan reject counters
}

func readPortQueues(d, old probe.DPAAPortDetail, hasOld bool, dt float64) portQueues {
	q := portQueues{congestion: "Clear", status: "Healthy", interrupts: "—"}
	for _, k := range qmanRejects {
		q.rejects += d.Counters[k]
		if d.Counters[k] > 0 {
			q.causes = append(q.causes, fmt.Sprintf("%s %d", strings.TrimPrefix(k, "qman "), d.Counters[k]))
		}
	}
	q.rxErrors = d.Counters["rx dma error"] + d.Counters["rx frame physical error"] + d.Counters["rx frame size error"] + d.Counters["rx header error"] + d.Totals["rx error"]
	q.drops = d.Totals["rx dropped"] + d.Totals["tx dropped"] + d.Totals["tx error"]
	if d.Counters["congested (0/1)"] != 0 {
		q.congestion, q.status = "Congested", "Warning"
	} else if n := d.Counters["entered congestion"]; n > 0 {
		q.congestion = fmt.Sprintf("%d episodes, %d ms", n, d.Counters["congestion time (ms)"])
	}
	if q.rejects+q.rxErrors > 0 {
		q.status = "Warning"
	}
	if hasOld {
		if r, ok := counterRate(d.Totals["interrupts"], old.Totals["interrupts"], dt); ok {
			q.interrupts = fmt.Sprintf("%.0f", r)
		}
	}
	return q
}

func frameQueueRanges(ranges []probe.FQRange) []string {
	var fqs []string
	for _, fq := range ranges {
		if fq.First == fq.Last {
			fqs = append(fqs, fmt.Sprintf("%s %d", fq.Type, fq.First))
		} else {
			fqs = append(fqs, fmt.Sprintf("%s %d-%d", fq.Type, fq.First, fq.Last))
		}
	}
	return fqs
}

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
		old, hasOld := prevBy[d.Port]
		q := readPortQueues(d, old, hasOld, dt)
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
		fqs := frameQueueRanges(d.FQIDs)
		detail := fmt.Sprintf("dpaa_eth %s (%s). Buffers counts what the driver seeded into its BMan pool %s, per CPU %v; it is not the hardware free count.", d.Port, cmp.Or(d.Driver, "driver unknown"), cmp.Or(d.BPID, "?"), d.PerCPU["bpool"])
		if len(q.causes) > 0 {
			detail += " QMan enqueue rejects: " + strings.Join(q.causes, ", ") + "."
		}
		if len(extra) > 0 {
			detail += " " + strings.Join(extra, ", ") + "."
		}
		if len(fqs) > 0 {
			detail += " Frame queues: " + strings.Join(fqs, "; ") + "."
		}
		sec.Records = append(sec.Records, demo.Record{ID: "dpaa-" + d.Port, Name: d.Port, Status: q.status, Related: "/interfaces/" + d.Port, Detail: detail,
			Values: []string{formatCount(d.Totals["bpool"]), q.congestion, formatCount(q.rejects), formatCount(q.rxErrors), formatCount(q.drops), q.interrupts}})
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
