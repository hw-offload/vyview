package ring

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/smooth"
	"github.com/hw-offload/vyview/internal/storage"
)

const (
	speedMetric    = "wan:speedtest"
	speedDownKey   = "wan:speedtest:down_bps"
	speedUpKey     = "wan:speedtest:up_bps"
	speedLatKey    = "wan:speedtest:latency_ms"
	maxSpeedPoints = 90 * 24 // 90 days of hourly runs
	minSpeedWindow = 24 * time.Hour
)

// SpeedPoint is one completed bandwidth run (provider medians). NaN marks a missing value.
type SpeedPoint struct {
	At                        time.Time
	DownBps, UpBps, LatencyMs float64
	Providers                 []ProviderSpeed // usable results only
}

// ProviderSpeed is one provider's result in a run; NaN marks a value it did not report.
type ProviderSpeed struct {
	Name                                string
	DownBps, UpBps, LatencyMs, JitterMs float64
}

// SpeedSample is one provider's measurement at a time; NaN marks a value it did not report.
type SpeedSample struct {
	At                                  time.Time
	DownBps, UpBps, LatencyMs, JitterMs float64
}

// providerFields are the per-provider series kept in vyview.ring, as
// wan:speedtest:<provider>:<field>.
var providerFields = []string{"down_bps", "up_bps", "latency_ms", "jitter_ms"}

func (p *ProviderSpeed) field(name string) *float64 {
	switch name {
	case "down_bps":
		return &p.DownBps
	case "up_bps":
		return &p.UpBps
	case "latency_ms":
		return &p.LatencyMs
	default:
		return &p.JitterMs
	}
}

// HasSpeedMeasurements reports whether any retained run measured bandwidth.
// Failed runs and latency-only samples do not seed bandwidth history.
func (s *Store) HasSpeedMeasurements() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.speed {
		if speedValue(p.DownBps, "bps") || speedValue(p.UpBps, "bps") {
			return true
		}
		for _, provider := range p.Providers {
			if speedValue(provider.DownBps, "bps") || speedValue(provider.UpBps, "bps") {
				return true
			}
		}
	}
	return false
}

// NullableSeries is the /api/series shape for sparse metrics: JSON null marks a gap.
type NullableSeries struct {
	Metric     string         `json:"metric"`
	Range      string         `json:"range"`
	Unit       string         `json:"unit"`
	Mode       string         `json:"mode"`
	WindowSec  int            `json:"windowSec"`
	Points     bool           `json:"points,omitempty"`
	EmptyText  string         `json:"emptyText,omitempty"`
	Series     []ColumnarMeta `json:"series"`
	Timestamps []float64      `json:"timestamps"`
	Values     [][]*float64   `json:"values"`
	Thresholds []Threshold    `json:"thresholds,omitempty"`
}

// RecordSpeedtest keeps a bandwidth run in RAM and, with persistent storage attached,
// adds it to the active T2 minute bucket. Speed tests are the only WAN vitals kept as history.
func (s *Store) RecordSpeedtest(p SpeedPoint) {
	p.At = p.At.UTC()
	var flushRF *storage.RingFile
	var flushSec int64
	var flushAggs map[string]storage.Aggregate

	s.mu.Lock()
	s.speed = append(s.speed, p)
	if len(s.speed) > maxSpeedPoints {
		s.speed = append(s.speed[:0], s.speed[len(s.speed)-maxSpeedPoints:]...)
	}
	if s.persist != nil {
		// Same minute roll-over as Record; a run that finishes before the sampler
		// advances lands in the current bucket.
		bucketSec := p.At.Truncate(time.Minute).Unix()
		if s.minuteBucketSec > 0 && bucketSec > s.minuteBucketSec && len(s.minuteAcc) > 0 {
			flushRF, flushSec = s.persist, s.minuteBucketSec
			flushAggs = snapshotAggs(s.minuteAcc)
			s.minuteAcc = make(map[string]*bucketAcc)
		}
		if s.minuteBucketSec == 0 || bucketSec > s.minuteBucketSec {
			s.minuteBucketSec = bucketSec
		}
		rates := map[string]float64{speedDownKey: p.DownBps, speedUpKey: p.UpBps, speedLatKey: p.LatencyMs}
		for _, ps := range p.Providers {
			for _, f := range providerFields {
				rates[providerSpeedKey(ps.Name, f)] = *ps.field(f)
			}
		}
		for key, v := range rates {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				addAcc(s.minuteAcc, key, v)
			}
		}
	}
	s.mu.Unlock()
	if flushRF != nil {
		_ = flushRF.WriteT2Slot(flushSec, flushAggs)
	}
}

// speedField is one measured quantity of a speed test: its JMA average is a
// curve, each provider's value a dot.
type speedField struct {
	name, label, unit, scale, color string
	dash                            []float64
	get                             func(ProviderSpeed) float64
}

var speedFields = []speedField{
	{"download", "Download", "bps", "", "--chart-rx", nil, func(p ProviderSpeed) float64 { return p.DownBps }},
	{"upload", "Upload", "bps", "", "--chart-tx", nil, func(p ProviderSpeed) float64 { return p.UpBps }},
	{"ping", "Ping", "ms", "ms", "--chart-10", nil, func(p ProviderSpeed) float64 { return p.LatencyMs }},
	{"jitter", "Jitter", "ms", "ms", "--chart-11", nil, func(p ProviderSpeed) float64 { return p.JitterMs }},
}

// speedMarks gives each known provider a fixed color, so a dot keeps its
// identity across ranges; the legend and tooltip name the provider.
var speedMarks = []struct{ name, color string }{
	{"ookla", "--chart-1"},
	{"fast", "--chart-2"},
	{"apple", "--chart-4"},
	{"fastly", "--chart-3"},
	{"cloudflare", "--chart-5"},
	{"mlab", "--chart-12"},
	{"waveform", "--chart-16"},
}

// speedValue reports whether v is a measured value: rates must be positive,
// latencies non-negative.
func speedValue(v float64, unit string) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && (v > 0 || (unit == "ms" && v == 0))
}

// speedAveragePeriod is the JMA period, in provider readings, of every
// speed-test average curve.
const speedAveragePeriod = 10

// SpeedtestSeries is the joint speed-test chart for at least the last 24 h:
// one row per test, the JMA average of download, upload, ping and jitter
// across all providers, and each provider's own values as dots. The averages
// run over every held test, so a range starts with its history settled.
func (s *Store) SpeedtestSeries(rangeID string) NullableSeries {
	dur := max(RangeDuration(rangeID), minSpeedWindow)
	now := time.Now().UTC()
	since := now.Add(-dur)

	s.mu.RLock()
	var pts []SpeedPoint
	for _, p := range s.speed {
		if !p.At.After(now) {
			pts = append(pts, p)
		}
	}
	s.mu.RUnlock()

	out := NullableSeries{
		Metric:     speedMetric,
		Range:      rangeID,
		Unit:       "bps",
		Mode:       "speed",
		WindowSec:  int(dur.Seconds()),
		EmptyText:  "No speed tests in this range yet",
		Timestamps: []float64{},
	}
	first := slices.IndexFunc(pts, func(p SpeedPoint) bool { return !p.At.Before(since) })
	if first < 0 {
		first = len(pts)
	}
	rows := pts[first:]
	for _, p := range rows {
		out.Timestamps = append(out.Timestamps, float64(p.At.Unix()))
	}

	for _, f := range speedFields {
		out.Series = append(out.Series, ColumnarMeta{Label: f.label + " average", Color: f.color, Unit: f.unit, Scale: f.scale, Headline: true, Dash: f.dash})
		col := make([]*float64, len(rows))
		jma, _ := smooth.NewJMA(speedAveragePeriod, 0)
		var avg float64
		seeded := false
		for i, p := range pts {
			for _, ps := range p.Providers {
				if v := f.get(ps); speedValue(v, f.unit) {
					if got, err := jma.Update(v); err == nil {
						avg, seeded = got, true
					}
				}
			}
			if i >= first && seeded {
				// JMA can overshoot; every charted quantity is non-negative.
				shown := math.Max(avg, 0)
				col[i-first] = &shown
			}
		}
		out.Values = append(out.Values, col)
	}

	var names []string
	for _, p := range rows {
		for _, ps := range p.Providers {
			if !slices.Contains(names, ps.Name) {
				names = append(names, ps.Name)
			}
		}
	}
	rank := func(name string) int {
		if i := slices.IndexFunc(speedMarks, func(m struct{ name, color string }) bool { return m.name == name }); i >= 0 {
			return i
		}
		return len(speedMarks)
	}
	slices.SortStableFunc(names, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for k, name := range names {
		mark := speedMarks[k%len(speedMarks)]
		if i := rank(name); i < len(speedMarks) {
			mark = speedMarks[i]
		}
		for _, f := range speedFields {
			col := make([]*float64, len(rows))
			any := false
			for i, p := range rows {
				for _, ps := range p.Providers {
					if v := f.get(ps); ps.Name == name && speedValue(v, f.unit) {
						col[i], any = &v, true
					}
				}
			}
			if any {
				out.Series = append(out.Series, ColumnarMeta{Label: name + " " + f.name, Color: mark.color, Unit: f.unit, Scale: f.scale,
					Style: "markers", Legend: name})
				out.Values = append(out.Values, col)
			}
		}
	}
	return out
}

func providerSpeedKey(provider, field string) string {
	return speedMetric + ":" + provider + ":" + field
}

// LoadSpeedHistory restores the persisted runs of the last 90 days into RAM, so
// the last known results are there from the first page render and later reads
// never touch the file. Call it once at startup with the configured providers.
func (s *Store) LoadSpeedHistory(providers []string) int {
	s.mu.RLock()
	rf := s.persist
	s.mu.RUnlock()
	if rf == nil {
		return 0
	}
	keys := []string{speedDownKey, speedUpKey, speedLatKey}
	for _, name := range providers {
		for _, f := range providerFields {
			keys = append(keys, providerSpeedKey(name, f))
		}
	}
	now := time.Now().UTC()
	persisted := rf.ReadRange(keys, now.Add(-maxSpeedPoints*time.Hour), now, 0)

	nan := math.NaN()
	runs := map[int64]*SpeedPoint{}
	run := func(at time.Time) *SpeedPoint {
		p := runs[at.Unix()]
		if p == nil {
			p = &SpeedPoint{At: at.UTC(), DownBps: nan, UpBps: nan, LatencyMs: nan}
			runs[at.Unix()] = p
		}
		return p
	}
	for key, field := range map[string]func(*SpeedPoint) *float64{
		speedDownKey: func(p *SpeedPoint) *float64 { return &p.DownBps },
		speedUpKey:   func(p *SpeedPoint) *float64 { return &p.UpBps },
		speedLatKey:  func(p *SpeedPoint) *float64 { return &p.LatencyMs },
	} {
		for _, pt := range persisted[key] {
			*field(run(pt.Timestamp)) = float64(pt.Avg)
		}
	}
	for _, name := range providers {
		for _, f := range providerFields {
			for _, pt := range persisted[providerSpeedKey(name, f)] {
				p := run(pt.Timestamp)
				i := slices.IndexFunc(p.Providers, func(ps ProviderSpeed) bool { return ps.Name == name })
				if i < 0 {
					p.Providers = append(p.Providers, ProviderSpeed{Name: name, DownBps: nan, UpBps: nan, LatencyMs: nan, JitterMs: nan})
					i = len(p.Providers) - 1
				}
				*p.Providers[i].field(f) = float64(pt.Avg)
			}
		}
	}
	loaded := make([]SpeedPoint, 0, len(runs))
	for _, p := range runs {
		loaded = append(loaded, *p)
	}
	sort.Slice(loaded, func(i, j int) bool { return loaded[i].At.Before(loaded[j].At) })

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.speed) > 0 {
		first := s.speed[0].At
		loaded = slices.DeleteFunc(loaded, func(p SpeedPoint) bool { return !p.At.Before(first) })
	}
	s.speed = append(loaded, s.speed...)
	if len(s.speed) > maxSpeedPoints {
		s.speed = s.speed[len(s.speed)-maxSpeedPoints:]
	}
	return len(loaded)
}

// LatestSpeed returns the newest run in RAM, restored or measured.
func (s *Store) LatestSpeed() (SpeedPoint, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.speed) == 0 {
		return SpeedPoint{}, false
	}
	p := s.speed[len(s.speed)-1]
	p.Providers = slices.Clone(p.Providers)
	return p, true
}

// ProviderSpeedHistory returns up to limit of each provider's newest results from
// RAM, oldest first. Runs where a provider produced no usable result are skipped.
func (s *Store) ProviderSpeedHistory(providers []string, limit int) map[string][]SpeedSample {
	out := make(map[string][]SpeedSample, len(providers))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, name := range providers {
		var newest []SpeedSample
		for i := len(s.speed) - 1; i >= 0 && len(newest) < limit; i-- {
			for _, ps := range s.speed[i].Providers {
				if ps.Name == name {
					newest = append(newest, SpeedSample{At: s.speed[i].At, DownBps: ps.DownBps, UpBps: ps.UpBps, LatencyMs: ps.LatencyMs, JitterMs: ps.JitterMs})
					break
				}
			}
		}
		slices.Reverse(newest)
		out[name] = newest
	}
	return out
}

// SpeedBaseline returns the median download and upload of up to limit runs before
// the newest one, so the newest run can be compared against it.
func (s *Store) SpeedBaseline(limit int) (downBps, upBps float64, runs int) {
	s.mu.RLock()
	var down, up []float64
	for i := len(s.speed) - 2; i >= 0 && (len(down) < limit || len(up) < limit); i-- {
		if d := s.speed[i].DownBps; !math.IsNaN(d) && !math.IsInf(d, 0) && d > 0 && len(down) < limit {
			down = append(down, d)
		}
		if u := s.speed[i].UpBps; !math.IsNaN(u) && !math.IsInf(u, 0) && u > 0 && len(up) < limit {
			up = append(up, u)
		}
	}
	s.mu.RUnlock()
	runs = max(len(down), len(up))
	if runs == 0 {
		return 0, 0, 0
	}
	if len(down) > 0 {
		downBps = median(down)
	}
	if len(up) > 0 {
		upBps = median(up)
	}
	return downBps, upBps, runs
}

func median(v []float64) float64 {
	slices.Sort(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}
