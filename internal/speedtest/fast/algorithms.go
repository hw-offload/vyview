package fast

import (
	"math"
	"sort"
	"time"
)

const (
	aggregateAlgorithm = "stableMovingAverage(5)-peak-lock-cumulative-v1"
	snapshotAlgorithm  = "cross-worker-union-active-time-v1"
)

type interval struct {
	workerID int
	sequence uint64
	start    time.Duration
	end      time.Duration
	bytes    float64
}

type speedSnapshot struct {
	index         int
	cut           time.Duration
	bytes         float64
	activeTime    time.Duration
	activeTimeMS  float64
	bitsPerSecond float64
}

type workerIntervals struct {
	pending []interval
}

type snapshotBuilder struct {
	workers map[int]*workerIntervals
	lastCut time.Duration
	hasCut  bool
	index   int
}

func newSnapshotBuilder() *snapshotBuilder {
	return &snapshotBuilder{workers: make(map[int]*workerIntervals)}
}

func (b *snapshotBuilder) publish(value interval) {
	if value.end <= value.start || value.bytes <= 0 {
		return
	}
	worker := b.workers[value.workerID]
	if worker == nil {
		worker = &workerIntervals{}
		b.workers[value.workerID] = worker
	}
	worker.pending = append(worker.pending, value)
}

func (b *snapshotBuilder) snapshot() (speedSnapshot, bool) {
	return b.snapshotThrough(false)
}

func (b *snapshotBuilder) snapshotThrough(final bool) (speedSnapshot, bool) {
	if len(b.workers) == 0 {
		return speedSnapshot{}, false
	}
	cut := time.Duration(math.MaxInt64)
	if final {
		cut = 0
	}
	ids := make([]int, 0, len(b.workers))
	for id, worker := range b.workers {
		ids = append(ids, id)
		if len(worker.pending) == 0 {
			if final {
				continue
			}
			return speedSnapshot{}, false
		}
		latest := worker.pending[len(worker.pending)-1].end
		if final {
			cut = max(cut, latest)
		} else {
			cut = min(cut, latest)
		}
	}
	if cut <= 0 || b.hasCut && cut <= b.lastCut {
		return speedSnapshot{}, false
	}
	sort.Ints(ids)

	selected := make([]interval, 0)
	for _, id := range ids {
		worker := b.workers[id]
		overflow := make([]interval, 0)
		for _, current := range worker.pending {
			if b.hasCut && current.end <= b.lastCut {
				continue
			}
			if current.start >= cut {
				overflow = append(overflow, current)
				continue
			}
			clippedStart := current.start
			if b.hasCut && clippedStart < b.lastCut {
				clippedStart = b.lastCut
			}
			clippedEnd := current.end
			if clippedEnd > cut {
				clippedEnd = cut
			}
			duration := current.end - current.start
			if duration > 0 && clippedEnd > clippedStart {
				clipped := current
				clipped.start = clippedStart
				clipped.end = clippedEnd
				clipped.bytes = current.bytes * float64(clippedEnd-clippedStart) / float64(duration)
				if clipped.bytes > 0 {
					selected = append(selected, clipped)
				}
			}
			if current.end > cut && duration > 0 {
				tail := current
				tail.start = cut
				tail.bytes = current.bytes * float64(current.end-cut) / float64(duration)
				if tail.end > tail.start && tail.bytes > 0 {
					overflow = append(overflow, tail)
				}
			}
		}
		worker.pending = overflow
	}
	if len(selected) == 0 {
		return speedSnapshot{}, false
	}
	sort.SliceStable(selected, func(i, j int) bool {
		if selected[i].start != selected[j].start {
			return selected[i].start < selected[j].start
		}
		if selected[i].end != selected[j].end {
			return selected[i].end < selected[j].end
		}
		if selected[i].workerID != selected[j].workerID {
			return selected[i].workerID < selected[j].workerID
		}
		return selected[i].sequence < selected[j].sequence
	})
	active := unionDuration(selected)
	if active <= 0 {
		return speedSnapshot{}, false
	}
	bytes := 0.0
	for _, current := range selected {
		bytes += current.bytes
	}
	activeMS := float64(active) / float64(time.Millisecond)
	result := speedSnapshot{
		index:         b.index,
		cut:           cut,
		bytes:         bytes,
		activeTime:    active,
		activeTimeMS:  activeMS,
		bitsPerSecond: 1000 * 8 * bytes / activeMS,
	}
	b.index++
	b.lastCut = cut
	b.hasCut = true
	return result, true
}

func unionDuration(intervals []interval) time.Duration {
	if len(intervals) == 0 {
		return 0
	}
	var total time.Duration
	start, end := intervals[0].start, intervals[0].end
	for _, current := range intervals[1:] {
		if current.start <= end {
			if current.end > end {
				end = current.end
			}
			continue
		}
		total += end - start
		start, end = current.start, current.end
	}
	return total + end - start
}

type peakAggregator struct {
	history          []speedSnapshot
	locked           bool
	bestCandidate    float64
	accumulatorBytes float64
	accumulatorTime  float64
	consumedIndex    int
}

func newPeakAggregator() *peakAggregator {
	return &peakAggregator{bestCandidate: math.Inf(-1)}
}

func (a *peakAggregator) add(snapshot speedSnapshot) (float64, bool) {
	if snapshot.activeTimeMS <= 0 {
		return 0, false
	}
	a.history = append(a.history, snapshot)
	if len(a.history) < 5 {
		a.locked = false
		a.bestCandidate = math.Inf(-1)
		a.accumulatorBytes = 0
		a.accumulatorTime = 0
		a.consumedIndex = 0
	}
	if !a.locked {
		start := len(a.history) - 5
		if start < 0 {
			start = 0
		}
		bytes, milliseconds := 0.0, 0.0
		for _, current := range a.history[start:] {
			bytes += current.bytes
			milliseconds += current.activeTimeMS
		}
		candidate := math.Inf(-1)
		if milliseconds > 0 {
			candidate = bytes / milliseconds
		}
		if candidate >= a.bestCandidate {
			a.bestCandidate = candidate
			a.accumulatorBytes = bytes
			a.accumulatorTime = milliseconds
			a.consumedIndex = len(a.history)
		} else {
			a.locked = true
		}
	}
	for a.consumedIndex < len(a.history) {
		a.accumulatorBytes += a.history[a.consumedIndex].bytes
		a.accumulatorTime += a.history[a.consumedIndex].activeTimeMS
		a.consumedIndex++
	}
	if a.accumulatorTime <= 0 {
		return 0, false
	}
	return 1000 * 8 * a.accumulatorBytes / a.accumulatorTime, true
}

func desiredConnections(bitsPerSecond float64, current, configuredMaximum int) int {
	desired := current
	if bitsPerSecond > 0.5e6 && current < 2 {
		desired = 3
	}
	if bitsPerSecond > 1e6 && current < 3 {
		desired = 3
	}
	if bitsPerSecond > 10e6 && current < 5 {
		desired = 5
	}
	if bitsPerSecond > 50e6 {
		desired = configuredMaximum
	}
	if desired < current {
		desired = current
	}
	if desired > configuredMaximum {
		desired = configuredMaximum
	}
	return desired
}

func stableStop(previous []float64, current float64, phaseElapsed, stopperElapsed time.Duration, outerMinimum time.Duration) bool {
	if phaseElapsed <= outerMinimum || stopperElapsed < 7*time.Second || len(previous) < 6 || current <= 0 || math.IsNaN(current) || math.IsInf(current, 0) {
		return false
	}
	start := len(previous) - 6
	for _, sample := range previous[start:] {
		if math.IsNaN(sample) || math.IsInf(sample, 0) || 100*math.Abs(sample-current)/current > 2 {
			return false
		}
	}
	history := make([]float64, 0, len(previous)+1)
	history = append(history, previous...)
	history = append(history, current)
	maximum := math.Inf(-1)
	for _, sample := range history {
		if sample > maximum {
			maximum = sample
		}
	}
	recentStart := len(history) - 3
	if recentStart < 0 {
		recentStart = 0
	}
	for _, sample := range history[recentStart:] {
		if sample == maximum {
			return false
		}
	}
	return true
}

func percentile(samples []float64, p float64) (float64, bool) {
	valid := make([]float64, 0, len(samples))
	for _, sample := range samples {
		if sample >= 0 && !math.IsNaN(sample) && !math.IsInf(sample, 0) {
			valid = append(valid, sample)
		}
	}
	if len(valid) == 0 || p < 0 || p > 1 || math.IsNaN(p) {
		return 0, false
	}
	sort.Float64s(valid)
	position := float64(len(valid)-1) * p
	low := int(math.Floor(position))
	high := int(math.Ceil(position))
	return valid[low] + (position-float64(low))*(valid[high]-valid[low]), true
}

func finiteSamples(samples []float64) []float64 {
	valid := make([]float64, 0, len(samples))
	for _, sample := range samples {
		if sample >= 0 && !math.IsNaN(sample) && !math.IsInf(sample, 0) {
			valid = append(valid, sample)
		}
	}
	return valid
}

func reduceUnloaded(workers [][]float64) (float64, int, bool) {
	total := 0
	minimum := math.Inf(1)
	found := false
	for _, samples := range workers {
		samples = finiteSamples(samples)
		total += len(samples)
		if value, ok := percentile(samples, 0.10); ok {
			found = true
			if value < minimum {
				minimum = value
			}
		}
	}
	return minimum, total, found
}

func reduceLoaded(workers [][]float64) (float64, int, int, bool) {
	total := 0
	eligible := make([][]float64, 0, len(workers))
	nonempty := make([][]float64, 0, len(workers))
	for _, samples := range workers {
		samples = finiteSamples(samples)
		total += len(samples)
		if len(samples) > 0 {
			nonempty = append(nonempty, samples)
		}
		if len(samples) > 4 {
			eligible = append(eligible, samples)
		}
	}
	selected := eligible
	if len(selected) == 0 {
		selected = nonempty
	}
	minimum := math.Inf(1)
	found := false
	for _, samples := range selected {
		if value, ok := percentile(samples, 0.75); ok {
			found = true
			if value < minimum {
				minimum = value
			}
		}
	}
	return minimum, total, len(eligible), found
}
