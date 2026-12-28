package live

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/services"
)

// vrrpSeriesStep is the bucket width per range; the listener keeps one hour of arrivals.
var vrrpSeriesStep = map[string]time.Duration{"live": time.Second, "1h": 5 * time.Second}

type vrrpChartLine struct {
	addr netip.Addr
	ad   probe.VRRPAdvertiser
}

// vrrpChartTarget resolves a vrrp:<group>:<4|6> metric to its configured group and heartbeat senders.
func (p *Provider) vrrpChartTarget(metric string, snap probe.VRRPSnapshot) (services.VRRPGroup, []vrrpChartLine, bool) {
	parts := strings.Split(metric, ":")
	if len(parts) != 3 || parts[0] != "vrrp" || parts[2] != "4" && parts[2] != "6" {
		return services.VRRPGroup{}, nil, false
	}
	cfg, _ := p.loadConfigCached()
	latest, _ := p.store.Latest()
	ifaces := latest.Interfaces.Interfaces
	for _, vip := range interfaceVIPs(cfg.Root, ifaces) {
		if vip.metric() != metric {
			continue
		}
		var lines []vrrpChartLine
		for addr, ad := range vrrpAdvertisers(vip.group, parts[2] == "6", snap, localAddrs(ifaces)) {
			lines = append(lines, vrrpChartLine{addr, ad})
		}
		slices.SortFunc(lines, func(a, b vrrpChartLine) int { return a.addr.Compare(b.addr) })
		return vip.group, lines, true
	}
	return services.VRRPGroup{}, nil, false
}

// vrrpAgeCap keeps a silent sender's line just above the takeover threshold instead of
// climbing without bound and flattening every live heartbeat.
func vrrpAgeCap(ad probe.VRRPAdvertiser, priority int) float64 {
	return float64(2 * vrrpDownInterval(ad, priority) / time.Millisecond)
}

func (p *Provider) vrrpSeries(ctx context.Context, metric, rangeID string) (any, bool) {
	step, ok := vrrpSeriesStep[rangeID]
	fetch := p.vrrpLiveFn()
	if !ok || fetch == nil {
		return nil, false
	}
	window := ring.RangeDuration(rangeID)
	now := time.Now()
	start := now.Add(-window).Truncate(step)
	snap, err := fetch(ctx, start.Add(-time.Minute))
	if err != nil {
		return nil, false
	}
	group, lines, ok := p.vrrpChartTarget(metric, snap)
	if !ok {
		return nil, false
	}
	out := ring.NullableSeries{
		Metric: metric, Range: rangeID, Unit: "ms", Mode: "line", WindowSec: int(window.Seconds()),
		EmptyText: "No heartbeat heard · only BACKUP routers hear the ACTIVE router",
	}
	end := snap.Now
	if end.IsZero() {
		end = now
	}
	for t := start.Add(step); !t.After(end); t = t.Add(step) {
		out.Timestamps = append(out.Timestamps, float64(t.Unix()))
	}
	for i, line := range lines {
		out.Series = append(out.Series, ring.ColumnarMeta{Label: line.addr.String(), Color: chartColor(i)})
		out.Values = append(out.Values, vrrpHeartbeatAges(line.ad, vrrpPriority(group), out.Timestamps, step))
		if i == 0 {
			out.Thresholds = []ring.Threshold{{Value: float64(vrrpDownInterval(line.ad, vrrpPriority(group)) / time.Millisecond), Label: "Takeover after"}}
		}
	}
	if len(out.Series) == 0 {
		out.Series = []ring.ColumnarMeta{{Label: "Heartbeat", Color: chartColor(0)}}
		out.Values = [][]*float64{make([]*float64, len(out.Timestamps))}
	}
	return out, true
}

func chartColor(i int) string {
	colors := []string{"--chart-1", "--chart-6", "--chart-3", "--chart-2", "--chart-4", "--chart-5"}
	return colors[i%len(colors)]
}

// vrrpHeartbeatAges reports, per bucket ending at each timestamp, the longest time without a
// heartbeat: the largest inter-arrival gap closed inside the bucket or the age at its end.
func vrrpHeartbeatAges(ad probe.VRRPAdvertiser, priority int, timestamps []float64, step time.Duration) []*float64 {
	ceiling := vrrpAgeCap(ad, priority)
	out := make([]*float64, len(timestamps))
	arrivals := ad.Arrivals
	next := 0
	last := int64(-1)
	for i, ts := range timestamps {
		bucketEnd := int64(ts * 1000)
		worst := -1.0
		for next < len(arrivals) && arrivals[next] <= bucketEnd {
			if last >= 0 && arrivals[next] > bucketEnd-step.Milliseconds() {
				worst = max(worst, float64(arrivals[next]-last))
			}
			last = arrivals[next]
			next++
		}
		if last < 0 {
			continue
		}
		age := min(max(worst, float64(bucketEnd-last)), ceiling)
		out[i] = &age
	}
	return out
}

// vrrpTickMetrics returns the current heartbeat age per sender for every chartable VRRP metric.
func (p *Provider) vrrpTickMetrics(ctx context.Context) map[string][]float64 {
	cfg, _ := p.loadConfigCached()
	latest, _ := p.store.Latest()
	vips := interfaceVIPs(cfg.Root, latest.Interfaces.Interfaces)
	if len(vips) == 0 {
		return nil
	}
	snap, ok := p.loadVRRPLive(ctx)
	if !ok {
		return nil
	}
	out := make(map[string][]float64)
	for _, vip := range vips {
		metric := vip.metric()
		if metric == "" || out[metric] != nil {
			continue
		}
		group, lines, _ := p.vrrpChartTarget(metric, snap)
		values := make([]float64, 0, len(lines))
		for _, line := range lines {
			values = append(values, min(float64(snap.Now.Sub(line.ad.LastSeen).Milliseconds()), vrrpAgeCap(line.ad, vrrpPriority(group))))
		}
		if len(values) > 0 {
			out[metric] = values
		}
	}
	return out
}
