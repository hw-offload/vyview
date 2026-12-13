package ring

import (
	"math"
	"slices"
	"sort"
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

// SpeedtestSeries returns upload (above zero) and download (below zero) medians for
// rangeID, never narrower than one day so hourly runs stay visible in short ranges.
func (s *Store) SpeedtestSeries(rangeID string) NullableSeries {
	dur := rangeDuration(rangeID)
	if dur < minSpeedWindow {
		dur = minSpeedWindow
	}
	now := time.Now().UTC()
	since := now.Add(-dur)

	s.mu.RLock()
	rf := s.persist
	ram := make([]SpeedPoint, 0, len(s.speed))
	for _, p := range s.speed {
		if !p.At.Before(since) {
			ram = append(ram, p)
		}
	}
	s.mu.RUnlock()

	type row struct{ up, down *float64 }
	rows := map[int64]*row{}
	get := func(sec int64) *row {
		r := rows[sec]
		if r == nil {
			r = &row{}
			rows[sec] = r
		}
		return r
	}
	if rf != nil {
		cutoff := now.Add(time.Minute)
		if len(ram) > 0 {
			cutoff = ram[0].At.Truncate(time.Minute)
		}
		persisted := rf.ReadRange([]string{speedDownKey, speedUpKey}, since, now, 0)
		for _, pt := range persisted[speedUpKey] {
			if pt.Timestamp.Before(cutoff) {
				v := float64(pt.Avg)
				get(pt.Timestamp.Unix()).up = &v
			}
		}
		for _, pt := range persisted[speedDownKey] {
			if pt.Timestamp.Before(cutoff) {
				v := float64(pt.Avg)
				get(pt.Timestamp.Unix()).down = &v
			}
		}
	}
	for _, p := range ram {
		r := get(p.At.Unix())
		r.up, r.down = finitePtr(p.UpBps), finitePtr(p.DownBps)
	}

	out := NullableSeries{
		Metric:    speedMetric,
		Range:     rangeID,
		Unit:      "bps",
		Mode:      "btop",
		WindowSec: int(dur.Seconds()),
		Points:    true,
		EmptyText: "No speed tests in this range yet",
		Series: []ColumnarMeta{
			{Label: "Upload", Color: "--chart-6"},
			{Label: "Download", Color: "--chart-15"},
		},
		Timestamps: []float64{},
		Values:     [][]*float64{{}, {}},
	}
	secs := make([]int64, 0, len(rows))
	for sec := range rows {
		secs = append(secs, sec)
	}
	sort.Slice(secs, func(i, j int) bool { return secs[i] < secs[j] })
	for _, sec := range secs {
		out.Timestamps = append(out.Timestamps, float64(sec))
		out.Values[0] = append(out.Values[0], rows[sec].up)
		out.Values[1] = append(out.Values[1], rows[sec].down)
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

func finitePtr(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
