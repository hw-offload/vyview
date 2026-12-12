package ring

import (
	"math"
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
		for key, v := range map[string]float64{speedDownKey: p.DownBps, speedUpKey: p.UpBps, speedLatKey: p.LatencyMs} {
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

func finitePtr(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
