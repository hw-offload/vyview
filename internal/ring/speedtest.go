package ring

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mihakralj/vyview/internal/storage"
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

// speedField is one measured quantity of a speed test: its 24 h mean is a
// curve, each provider's value a dot. Download and ping dots are filled,
// upload and jitter dots hollow.
type speedField struct {
	name, label, unit, scale, color string
	dash                            []float64
	hollow                          bool
	get                             func(ProviderSpeed) float64
}

var speedFields = []speedField{
	{"download", "Download", "bps", "", "--chart-rx", nil, false, func(p ProviderSpeed) float64 { return p.DownBps }},
	{"upload", "Upload", "bps", "", "--chart-tx", nil, true, func(p ProviderSpeed) float64 { return p.UpBps }},
	{"ping", "Ping", "ms", "ms", "--chart-10", nil, false, func(p ProviderSpeed) float64 { return p.LatencyMs }},
	{"jitter", "Jitter", "ms", "ms", "--chart-11", nil, true, func(p ProviderSpeed) float64 { return p.JitterMs }},
}

// speedMarks gives each known provider a fixed color and shape, so a dot
// keeps its identity across ranges and is never told apart by color alone.
var speedMarks = []struct{ name, color, shape string }{
	{"ookla", "--chart-1", "circle"},
	{"fast", "--chart-2", "square"},
	{"apple", "--chart-4", "diamond"},
	{"fastly", "--chart-3", "triangle"},
	{"cloudflare", "--chart-5", "triangle-down"},
	{"mlab", "--chart-12", "plus"},
	{"waveform", "--chart-16", "cross"},
}

// speedValue reports whether v is a measured value: rates must be positive,
// latencies non-negative.
func speedValue(v float64, unit string) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && (v > 0 || (unit == "ms" && v == 0))
}

// SpeedtestSeries is the joint speed-test chart for at least the last 24 h:
// one row per test, the trailing 24 h mean of download, upload, ping and
// jitter across all providers, and each provider's own values as dots.
func (s *Store) SpeedtestSeries(rangeID string) NullableSeries {
	dur := max(rangeDuration(rangeID), minSpeedWindow)
	now := time.Now().UTC()
	since := now.Add(-dur)

	s.mu.RLock()
	var pts []SpeedPoint
	for _, p := range s.speed {
		if p.At.After(since.Add(-minSpeedWindow)) && !p.At.After(now) {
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
		out.Series = append(out.Series, ColumnarMeta{Label: f.label + " mean", Color: f.color, Unit: f.unit, Scale: f.scale, Headline: true, Dash: f.dash})
		col := make([]*float64, len(rows))
		// Trailing window (t-24h, t] over pts, advanced with two cursors.
		var sum float64
		var n, lo, next int
		for i := range rows {
			hi := first + i
			for ; next <= hi; next++ {
				for _, ps := range pts[next].Providers {
					if v := f.get(ps); speedValue(v, f.unit) {
						sum, n = sum+v, n+1
					}
				}
			}
			for ; !pts[lo].At.After(pts[hi].At.Add(-minSpeedWindow)); lo++ {
				for _, ps := range pts[lo].Providers {
					if v := f.get(ps); speedValue(v, f.unit) {
						sum, n = sum-v, n-1
					}
				}
			}
			if n > 0 {
				mean := sum / float64(n)
				col[i] = &mean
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
		if i := slices.IndexFunc(speedMarks, func(m struct{ name, color, shape string }) bool { return m.name == name }); i >= 0 {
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
					Style: "markers", Shape: mark.shape, Hollow: f.hollow, Legend: name})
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
