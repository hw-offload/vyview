package waveform

import (
	"fmt"
	"math"
	"time"
)

// ThroughputReducer deliberately preserves the first-sample reference caused
// by the observed slice(-0, 1) behavior. The four-second gate does not remove
// raw samples from that reference window.
type ThroughputReducer struct {
	filter         time.Duration
	pairs          []BytePair
	firstMonotonic time.Time
	emitted        []float64
	last           *float64
}

func newThroughputReducer(filter time.Duration) *ThroughputReducer {
	return &ThroughputReducer{filter: filter, pairs: make([]BytePair, 0), emitted: make([]float64, 0)}
}

// AddAt records wall-clock persistence separately from the monotonic
// four-second gate. The wall timestamp still feeds the compatibility reducer.
func (r *ThroughputReducer) AddAt(completion, monotonicCompletion time.Time, cumulative int64) (*float64, error) {
	if monotonicCompletion.IsZero() {
		monotonicCompletion = completion
	}
	if r.firstMonotonic.IsZero() {
		r.firstMonotonic = monotonicCompletion
	}
	r.pairs = append(r.pairs, BytePair{completion.UnixMilli(), cumulative})
	if monotonicCompletion.Sub(r.firstMonotonic) < r.filter || len(r.pairs) < 3 {
		return nil, nil
	}
	reference := r.pairs[0]
	current := r.pairs[len(r.pairs)-1]
	deltaMS := current[0] - reference[0]
	if deltaMS <= 0 {
		return nil, fmt.Errorf("nonpositive throughput time delta %dms", deltaMS)
	}
	value := 8000 * float64(current[1]-reference[1]) / float64(deltaMS)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, fmt.Errorf("non-finite throughput emission")
	}
	r.emitted = append(r.emitted, value)
	r.last = &value
	return &value, nil
}

func (r *ThroughputReducer) Emitted() []float64 { return append([]float64(nil), r.emitted...) }
func (r *ThroughputReducer) Last() *float64 {
	if r.last == nil {
		return nil
	}
	value := *r.last
	return &value
}
