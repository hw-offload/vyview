package ookla

import (
	"errors"
	"math"
	"sort"
	"sync"
)

// LatencyStats uses milliseconds throughout. Samples retain arrival order for
// jitter and a sorted copy for the native interpolated IQM.
type LatencyStats struct {
	Count  int     `json:"-"`
	IQM    float64 `json:"iqm"`
	Mean   float64 `json:"mean,omitempty"`
	Median float64 `json:"median,omitempty"`
	Low    float64 `json:"low"`
	High   float64 `json:"high"`
	Jitter float64 `json:"jitter"`
}

func interpolatedIQM(sorted []float64) float64 {
	n := len(sorted)
	switch n {
	case 0:
		return 0
	case 1:
		return sorted[0]
	case 2:
		return (sorted[0] + sorted[1]) / 2
	}
	lo := int(math.Ceil(float64(n) * 0.25))
	hi := int(math.Floor(float64(n) * 0.75))
	frac := math.Mod(float64(n)*0.75, 1.0)
	full := 0.0
	for _, value := range sorted[lo:hi] {
		full += value
	}
	return (full + frac*(sorted[lo-1]+sorted[hi])) / (float64(n) * 0.5)
}

func summarizeLatency(samples []float64) LatencyStats {
	var result LatencyStats
	result.Count = len(samples)
	if len(samples) == 0 {
		return result
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	result.Low = sorted[0]
	result.High = sorted[len(sorted)-1]
	for _, value := range sorted {
		result.Mean += value
	}
	result.Mean /= float64(len(sorted))
	switch {
	case len(sorted) < 3:
		result.Median = result.Mean
	case len(sorted)%2 == 1:
		result.Median = sorted[len(sorted)/2]
	default:
		result.Median = (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
	}
	if len(samples) > 1 {
		for i := 1; i < len(samples); i++ {
			result.Jitter += math.Abs(samples[i] - samples[i-1])
		}
		result.Jitter /= float64(len(samples) - 1)
	}
	result.IQM = interpolatedIQM(sorted)
	return result
}

func selectLatency(samples []float64, method string) (float64, error) {
	if len(samples) == 0 {
		return 0, errors.New("no latency samples")
	}
	stats := summarizeLatency(samples)
	// Native matching is case-insensitive; the reducer retains arrival order.
	switch {
	case equalFoldASCII(method, "min"):
		return stats.Low, nil
	case equalFoldASCII(method, "trimmedmean"):
		return stats.IQM, nil
	case equalFoldASCII(method, "mean"):
		return stats.Mean, nil
	case equalFoldASCII(method, "median"):
		return stats.Median, nil
	default:
		return 0, errors.New("unknown latency selection method")
	}
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

type stableStopConfig struct {
	Enabled       bool
	ReportEnabled bool
	FastPeriod    int
	SlowPeriod    int
	StopCount     int
	StopDelta     int
}

type stableStop struct {
	config      stableStopConfig
	fastAlpha   float32
	slowAlpha   float32
	fast        float32
	slow        float32
	sampleCount int
	stableCount int
	stopped     bool
}

func newStableStop(config stableStopConfig) (*stableStop, error) {
	if config.FastPeriod <= 0 || config.FastPeriod == math.MaxInt ||
		config.SlowPeriod <= 0 || config.SlowPeriod == math.MaxInt || config.StopCount < 0 {
		return nil, errors.New("invalid stable-stop periods or count")
	}
	return &stableStop{
		config:    config,
		fastAlpha: float32(2) / float32(config.FastPeriod+1),
		slowAlpha: float32(2) / float32(config.SlowPeriod+1),
	}, nil
}

// add implements the STATIC float32 seed and EMA order. Report-only analysis
// calculates stopped but the engine checks config.Enabled before acting on it.
func (s *stableStop) add(currentRate float64) bool {
	if s.stopped || !(s.config.Enabled || s.config.ReportEnabled) {
		return s.stopped
	}
	rate := float32(currentRate)
	if s.sampleCount < s.config.FastPeriod {
		s.fast += rate
		if s.sampleCount == s.config.FastPeriod-1 {
			s.fast /= float32(s.config.FastPeriod)
		}
	}
	if s.sampleCount < s.config.SlowPeriod {
		s.slow += rate
		if s.sampleCount == s.config.SlowPeriod-1 {
			s.slow /= float32(s.config.SlowPeriod)
		}
	}
	s.sampleCount++
	if s.sampleCount <= s.config.FastPeriod || s.sampleCount <= s.config.SlowPeriod {
		return false
	}
	s.fast = float32(s.fast + s.fastAlpha*(rate-s.fast))
	s.slow = float32(s.slow + s.slowAlpha*(rate-s.slow))
	difference := s.fast - s.slow
	if difference < 0 {
		difference = -difference
	}
	threshold := float32(s.config.StopDelta) * ((s.fast * 8) / 1e6)
	if s.stableCount >= s.config.StopCount {
		s.stableCount++
		s.stopped = true
	} else if threshold > difference {
		s.stableCount++
	} else {
		s.stableCount = 0
	}
	return s.stopped
}

type scalingConfig struct {
	Enabled        bool
	ScalingFactor  int64
	MaxConnections int
}

func targetConnections(config scalingConfig, currentRate, latencyUs int64, active int) int {
	if !config.Enabled || config.MaxConnections <= active || latencyUs <= 0 {
		return active
	}
	seconds := float64(latencyUs) / 1_000_000.0
	perConnectionRate := float64(config.ScalingFactor) / seconds
	target := config.MaxConnections
	if perConnectionRate > 0 {
		value := float64(currentRate) / perConnectionRate
		switch {
		case math.IsNaN(value) || value <= 0:
			target = 0
		case value >= float64(config.MaxConnections):
			target = config.MaxConnections
		default:
			target = int(value) // truncation toward zero, after the two divisions
		}
	}
	if target > config.MaxConnections {
		target = config.MaxConnections
	}
	if target < active {
		return active // scaling never removes connections
	}
	return target
}

func transferProgress(elapsedUs, totalBytes, durationUs, minimumUs, maxBytesPerConnection int64, activeConnections int) (float64, error) {
	if durationUs <= 0 || elapsedUs < 0 || totalBytes < 0 || activeConnections < 0 {
		return 0, errors.New("invalid transfer progress inputs")
	}
	byteCap := int64(0)
	if maxBytesPerConnection > 0 && activeConnections > 0 {
		if maxBytesPerConnection > math.MaxInt64/int64(activeConnections) {
			return 0, errors.New("transfer byte cap overflows int64")
		}
		byteCap = maxBytesPerConnection * int64(activeConnections)
	}
	timeProgress := float64(elapsedUs) / float64(durationUs)
	if byteCap <= 0 {
		return math.Min(timeProgress, 1), nil
	}
	minimumProgress := 1.0
	if minimumUs > 0 {
		minimumProgress = float64(elapsedUs) / float64(minimumUs)
	}
	byteProgress := float64(totalBytes) / float64(byteCap)
	return math.Min(1, math.Min(minimumProgress, math.Max(timeProgress, byteProgress))), nil
}

type throughputSample struct {
	ElapsedUs  int64
	TotalBytes int64
	Progress   float64
	RecentRate int64
}

func appendThroughputSample(samples []throughputSample, totalBytes, elapsedUs int64, progress float64) []throughputSample {
	rate := int64(0)
	if len(samples) > 0 && elapsedUs > samples[len(samples)-1].ElapsedUs {
		previous := samples[len(samples)-1]
		rate = int64(float64(totalBytes-previous.TotalBytes) / (float64(elapsedUs-previous.ElapsedUs) / 1e6))
	} else if len(samples) == 0 && elapsedUs > 0 {
		rate = int64(float64(totalBytes) / (float64(elapsedUs) / 1e6))
	}
	return append(samples, throughputSample{ElapsedUs: elapsedUs, TotalBytes: totalBytes, Progress: progress, RecentRate: rate})
}

func trimmedMeanRate(samples []throughputSample) int64 {
	if len(samples) <= 3 {
		return 0
	}
	ordered := append([]throughputSample(nil), samples...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].RecentRate == ordered[j].RecentRate {
			return ordered[i].ElapsedUs < ordered[j].ElapsedUs
		}
		return ordered[i].RecentRate < ordered[j].RecentRate
	})
	ordered = ordered[2:]
	k := 2 * len(ordered) / 3
	if k <= 0 {
		return 0
	}
	var sum int64
	for i := 0; i < k; i++ {
		sum += ordered[i].RecentRate
	}
	return sum / int64(k)
}

func maxWindowRate(samples []throughputSample) int64 {
	var best int64
	for i := 0; i < len(samples); i++ {
		for j := i + 1; j < len(samples); j++ {
			if samples[j].Progress-samples[i].Progress < 0.5 || samples[j].ElapsedUs <= samples[i].ElapsedUs {
				continue
			}
			rate := int64(float64(samples[j].TotalBytes-samples[i].TotalBytes) / (float64(samples[j].ElapsedUs-samples[i].ElapsedUs) / 1e6))
			if rate > best {
				best = rate
			}
		}
	}
	return best
}

func estimateThroughput(samples []throughputSample, totalBytes, elapsedUs int64, progress float64, simpleProgress bool) int64 {
	if totalBytes <= 0 || elapsedUs <= 0 {
		return 0
	}
	overall := float64(totalBytes) / (float64(elapsedUs) / 1e6)
	recent := overall
	if len(samples) > 3 {
		s := samples[2]
		if elapsedUs > s.ElapsedUs {
			recent = float64(totalBytes-s.TotalBytes) / (float64(elapsedUs-s.ElapsedUs) / 1e6)
		}
	}
	if progress <= 0.5 {
		recent = 2 * (progress*recent + (0.5-progress)*overall)
	}
	candidate := int64(recent)
	historical := trimmedMeanRate(samples)
	if !simpleProgress {
		historical = maxWindowRate(samples)
	}
	if candidate < historical {
		return int64((1-progress)*float64(candidate) + progress*float64(historical))
	}
	return candidate
}

type loadedSample struct {
	ID         int64
	SendTimeMs float64
	RTTMs      float64
	SendDelay  float64
}

type loadedBatch struct {
	StartMs float64
	Stats   LatencyStats
}

const (
	maxLoadedSamples = 10000
	maxLoadedBatches = 2000
	maxLoadedBurst   = 64
)

type loadedAggregator struct {
	mu         sync.Mutex
	raw        []loadedSample
	batches    []loadedBatch
	pending    []float64
	startMs    float64
	cached     LatencyStats
	dirty      bool
	recomputes int
}

func (a *loadedAggregator) add(sample loadedSample) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.raw) >= maxLoadedSamples {
		return false
	}
	a.raw = append(a.raw, sample)
	a.dirty = true
	if len(a.pending) == 0 {
		a.startMs = sample.SendTimeMs
	}
	if len(a.pending) > 0 && sample.SendTimeMs >= a.startMs+500 {
		a.flush()
		a.startMs = sample.SendTimeMs
	}
	a.pending = append(a.pending, sample.RTTMs)
	return true
}

func (a *loadedAggregator) flush() {
	if len(a.pending) == 0 {
		return
	}
	if len(a.batches) < maxLoadedBatches {
		a.batches = append(a.batches, loadedBatch{StartMs: a.startMs, Stats: summarizeLatency(a.pending)})
	}
	a.pending = a.pending[:0]
}

func (a *loadedAggregator) summaryLocked() LatencyStats {
	if !a.dirty {
		return a.cached
	}
	values := make([]float64, 0, len(a.raw))
	for _, sample := range a.raw {
		values = append(values, sample.RTTMs)
	}
	a.cached = summarizeLatency(values)
	a.dirty = false
	a.recomputes++
	return a.cached
}

func (a *loadedAggregator) finalStats() LatencyStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.flush()
	return a.summaryLocked()
}

func (a *loadedAggregator) currentStats() LatencyStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.summaryLocked()
}
