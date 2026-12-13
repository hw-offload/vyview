package waveform

import (
	"math"
	"sort"
)

// Statistics uses the current unrounded MEAN reducer. Means95th is nil when
// the strict-below-q95 set is empty (notably for a singleton).
type Statistics struct {
	Count     int      `json:"count"`
	Mean      float64  `json:"mean"`
	Min       float64  `json:"min"`
	Max       float64  `json:"max"`
	Q1        float64  `json:"q1"`
	Median    float64  `json:"median"`
	Q3        float64  `json:"q3"`
	Q95       float64  `json:"q95"`
	Means95th *float64 `json:"means_95th"`
	Jitter    float64  `json:"jitter"`
}

func quantileSorted(sorted []float64, p float64) float64 {
	index := float64(len(sorted)-1) * p
	lo := int(math.Floor(index))
	hi := int(math.Ceil(index))
	return sorted[lo] + (index-float64(lo))*(sorted[hi]-sorted[lo])
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return math.NaN()
	}
	var total float64
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}

func calculateStatistics(values []float64) *Statistics {
	if len(values) == 0 {
		return nil
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	for _, value := range sorted {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil
		}
	}
	avg := mean(sorted)
	var below []float64
	q95 := quantileSorted(sorted, 0.95)
	var deviation float64
	for _, value := range sorted {
		deviation += math.Abs(value - avg)
		if value < q95 {
			below = append(below, value)
		}
	}
	result := &Statistics{
		Count:  len(sorted),
		Mean:   avg,
		Min:    sorted[0],
		Max:    sorted[len(sorted)-1],
		Q1:     quantileSorted(sorted, 0.25),
		Median: quantileSorted(sorted, 0.50),
		Q3:     quantileSorted(sorted, 0.75),
		Q95:    q95,
		Jitter: deviation / float64(len(sorted)),
	}
	if len(below) > 0 {
		value := mean(below)
		result.Means95th = &value
	}
	return result
}

func gradeForIncrease(increase float64) string {
	switch {
	case increase < 5:
		return "A+"
	case increase < 30:
		return "A"
	case increase < 60:
		return "B"
	case increase < 200:
		return "C"
	case increase < 400:
		return "D"
	default:
		return "F"
	}
}

func latencyValues(pairs []LatencyPair) []float64 {
	values := make([]float64, 0, len(pairs))
	for _, pair := range pairs {
		values = append(values, pair[0])
	}
	return values
}

func allLatencyExtrema(phases ...*PhaseResult) *[2]float64 {
	var low, high float64
	found := false
	for _, phase := range phases {
		if phase == nil {
			continue
		}
		for _, pair := range phase.LatencyPairs {
			if !found {
				low, high, found = pair[0], pair[0], true
				continue
			}
			low = math.Min(low, pair[0])
			high = math.Max(high, pair[0])
		}
	}
	if !found {
		return nil
	}
	return &[2]float64{low, high}
}
