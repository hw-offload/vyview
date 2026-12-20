package demo

import (
	"cmp"
	"fmt"
	"net"
	"slices"
	"strings"
)

// TrafficFlow is one conntrack entry as the Top talkers tab sees it. Talker is
// the local end; Src opened the connection. Remote ends stay IP and port only.
type TrafficFlow struct {
	Talker, TalkerName string
	Src, Dst           string // host:port as opened
	SrcName, DstName   string // local names only, never reverse DNS
	Proto, State       string
	Bytes              uint64
	Inbound            bool // a remote end opened it (port forward); Talker is Dst
}

// HostTraffic is the live Sankey and the biggest active flows, drawn on the Top talkers tab.
type HostTraffic struct {
	Sankey  Sankey
	Biggest []TrafficFlowView
	Sample  string
}

type TrafficFlowView struct {
	Src, SrcName, SrcPort, Dst, DstName, DstPort, Proto, State, Bytes string
}

// Sankey is laid out by the server in a fixed viewBox; the browser only draws it.
type Sankey struct {
	W, H        float64
	Left, Right []SankeyNode
	Links       []SankeyLink
	Description string
}

type SankeyNode struct {
	Label, Class, Title string
	X, Y, H, LabelX     float64
	LabelY              float64
}

type SankeyLink struct {
	D, Class, Title string
}

const (
	sankeyTalkers = 6
	sankeyPeers   = 8
	biggestFlows  = 20
	sankeyW       = 560.0
	sankeyH       = 360.0
	sankeyBar     = 10.0
	sankeyGap     = 8.0
	sankeyMinH    = 14.0
)

// BuildHostTraffic returns nil when no flow carries a byte count to weigh.
func BuildHostTraffic(flows []TrafficFlow, sampled, total int) *HostTraffic {
	weighed := slices.DeleteFunc(slices.Clone(flows), func(f TrafficFlow) bool { return f.Bytes == 0 })
	if len(weighed) == 0 {
		return nil
	}
	tr := &HostTraffic{Sankey: buildSankey(weighed)}
	slices.SortStableFunc(weighed, func(a, b TrafficFlow) int { return cmp.Compare(b.Bytes, a.Bytes) })
	for _, f := range weighed[:min(len(weighed), biggestFlows)] {
		sh, sp := splitHostPort(f.Src)
		dh, dp := splitHostPort(f.Dst)
		tr.Biggest = append(tr.Biggest, TrafficFlowView{
			Src: sh, SrcName: f.SrcName, SrcPort: sp, Dst: dh, DstName: f.DstName, DstPort: dp,
			Proto: strings.ToUpper(f.Proto), State: f.State, Bytes: trafficBytes(f.Bytes),
		})
	}
	tr.Sample = fmt.Sprintf("Built from %s of %s active flows · live, no history", groupDigits(sampled), groupDigits(max(total, sampled)))
	return tr
}

func splitHostPort(s string) (string, string) {
	if h, p, err := net.SplitHostPort(s); err == nil {
		return h, p
	}
	return s, ""
}

// peerKey names the far end: ip:port for what a talker opened, the remote
// opener's address for inbound connections.
func peerKey(f TrafficFlow) string {
	if f.Inbound {
		h, _ := splitHostPort(f.Src)
		return h + " (inbound)"
	}
	return f.Dst
}

type weight struct {
	key   string
	bytes uint64
}

func ranked(sum map[string]uint64, keep int) ([]weight, map[string]bool) {
	var all []weight
	for k, v := range sum {
		all = append(all, weight{k, v})
	}
	slices.SortFunc(all, func(a, b weight) int {
		if c := cmp.Compare(b.bytes, a.bytes); c != 0 {
			return c
		}
		return strings.Compare(a.key, b.key)
	})
	top := map[string]bool{}
	for _, w := range all[:min(len(all), keep)] {
		top[w.key] = true
	}
	return all, top
}

const sankeyOther = "\x00other"

func buildSankey(flows []TrafficFlow) Sankey {
	talkerSum, peerSum, names := map[string]uint64{}, map[string]uint64{}, map[string]string{}
	for _, f := range flows {
		talkerSum[f.Talker] += f.Bytes
		peerSum[peerKey(f)] += f.Bytes
		if f.TalkerName != "" {
			names[f.Talker] = f.TalkerName
		}
	}
	talkers, topT := ranked(talkerSum, sankeyTalkers)
	peers, topP := ranked(peerSum, sankeyPeers)
	leftKey := func(f TrafficFlow) string {
		if topT[f.Talker] {
			return f.Talker
		}
		return sankeyOther
	}
	rightKey := func(f TrafficFlow) string {
		if k := peerKey(f); topP[k] {
			return k
		}
		return sankeyOther
	}
	links := map[[2]string]uint64{}
	var total uint64
	for _, f := range flows {
		links[[2]string{leftKey(f), rightKey(f)}] += f.Bytes
		total += f.Bytes
	}
	column := func(all []weight, top map[string]bool, label func(string) string) ([]string, map[string]uint64, map[string]string) {
		var keys []string
		sum, labels := map[string]uint64{}, map[string]string{}
		rest := 0
		for _, w := range all {
			if top[w.key] {
				keys = append(keys, w.key)
				sum[w.key] = w.bytes
				labels[w.key] = label(w.key)
				continue
			}
			rest++
			sum[sankeyOther] += w.bytes
		}
		if rest > 0 {
			keys = append(keys, sankeyOther)
			labels[sankeyOther] = fmt.Sprintf("other (%d)", rest)
		}
		return keys, sum, labels
	}
	lk, lsum, llabel := column(talkers, topT, func(k string) string { return cmp.Or(names[k], k) })
	rk, rsum, rlabel := column(peers, topP, func(k string) string { return k })

	s := Sankey{W: sankeyW, H: sankeyH}
	place := func(keys []string, sum map[string]uint64) map[string][3]float64 { // y, h, used
		avail := sankeyH - sankeyGap*float64(len(keys)-1) - sankeyMinH*float64(len(keys))
		out := map[string][3]float64{}
		y := 0.0
		for _, k := range keys {
			h := sankeyMinH + max(avail, 0)*float64(sum[k])/float64(total)
			out[k] = [3]float64{y, h, 0}
			y += h + sankeyGap
		}
		return out
	}
	lp, rp := place(lk, lsum), place(rk, rsum)
	slot := map[string]string{}
	for i, k := range lk {
		slot[k] = fmt.Sprintf("sankey-c%d", i+1)
		if k == sankeyOther {
			slot[k] = "sankey-other"
		}
		p := lp[k]
		s.Left = append(s.Left, SankeyNode{Label: llabel[k], Class: slot[k], X: 0, Y: round1(p[0]), H: round1(p[1]),
			LabelX: sankeyBar + 6, LabelY: round1(p[0] + p[1]/2 + 4), Title: llabel[k] + " · " + trafficBytes(lsum[k])})
	}
	for _, k := range rk {
		p := rp[k]
		class := "sankey-remote"
		if k == sankeyOther {
			class = "sankey-other"
		} else if h, _ := splitHostPort(strings.TrimSuffix(k, " (inbound)")); isPrivate(h) {
			class = "sankey-local"
		}
		s.Right = append(s.Right, SankeyNode{Label: rlabel[k], Class: class, X: sankeyW - sankeyBar, Y: round1(p[0]), H: round1(p[1]),
			LabelX: sankeyW - sankeyBar - 6, LabelY: round1(p[0] + p[1]/2 + 4), Title: rlabel[k] + " · " + trafficBytes(rsum[k])})
	}
	// Links in column order so bands stack without crossing inside a bar.
	type link struct {
		l, r  string
		bytes uint64
	}
	var ordered []link
	for k, v := range links {
		ordered = append(ordered, link{k[0], k[1], v})
	}
	li, ri := map[string]int{}, map[string]int{}
	for i, k := range lk {
		li[k] = i
	}
	for i, k := range rk {
		ri[k] = i
	}
	slices.SortFunc(ordered, func(a, b link) int {
		if c := cmp.Compare(li[a.l], li[b.l]); c != 0 {
			return c
		}
		return cmp.Compare(ri[a.r], ri[b.r])
	})
	lUsed, rUsed := map[string]float64{}, map[string]float64{}
	x1, x2 := sankeyBar, sankeyW-sankeyBar
	mx := (x1 + x2) / 2
	for _, l := range ordered {
		h1 := lp[l.l][1] * float64(l.bytes) / float64(lsum[l.l])
		h2 := rp[l.r][1] * float64(l.bytes) / float64(rsum[l.r])
		y1 := lp[l.l][0] + lUsed[l.l]
		y2 := rp[l.r][0] + rUsed[l.r]
		lUsed[l.l] += h1
		rUsed[l.r] += h2
		d := fmt.Sprintf("M%g %g C%g %g %g %g %g %gL%g %gC%g %g %g %g %g %gZ",
			x1, round1(y1), mx, round1(y1), mx, round1(y2), x2, round1(y2),
			x2, round1(y2+h2), mx, round1(y2+h2), mx, round1(y1+h1), x1, round1(y1+h1))
		s.Links = append(s.Links, SankeyLink{D: d, Class: slot[l.l], Title: llabel[l.l] + " → " + rlabel[l.r] + ": " + trafficBytes(l.bytes)})
	}
	s.Description = fmt.Sprintf("Bytes of the active flows from the top %d local talkers to their top %d destinations; band width is bytes.", sankeyTalkers, sankeyPeers)
	return s
}

func isPrivate(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback())
}

func trafficBytes(b uint64) string {
	const kb, mb, gb = 1024.0, 1024.0 * 1024, 1024.0 * 1024 * 1024
	f := float64(b)
	switch {
	case f >= gb:
		return fmt.Sprintf("%.2f GiB", f/gb)
	case f >= mb:
		return fmt.Sprintf("%.1f MiB", f/mb)
	case f >= kb:
		return fmt.Sprintf("%.1f KiB", f/kb)
	}
	return fmt.Sprintf("%d B", b)
}
