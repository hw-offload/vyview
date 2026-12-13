package waveform

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

const (
	adaptiveInitialStreams   = 6
	adaptiveMaximumStreams   = 12
	adaptiveInitialBlock     = 10000.0
	adaptiveGrowthThreshold  = 1.8
	adaptiveTransitionBytes  = 15000000 * 6
	adaptiveBlockCap         = 25000000.0
	adaptiveResizeEvery      = 10
	adaptiveResizeMultiplier = 3.0
)

func adaptiveTarget(zeroTimeMS float64, streams int, updateMS float64) (target, update float64) {
	if float64(streams)*updateMS < zeroTimeMS {
		return 2 * zeroTimeMS, 3 * zeroTimeMS / float64(streams)
	}
	return float64(streams) * updateMS, updateMS
}

type baselineFunc func(context.Context) (float64, []float64, error)
type estimationProbeFunc func(context.Context, int, int64) (float64, error)

// runEstimation implements the observed branch order. The probe receives the
// rounded N while block arithmetic remains unrounded.
func runEstimation(ctx context.Context, initialUpdate time.Duration, baseline baselineFunc, probe estimationProbeFunc) (*AdaptiveDiagnostics, error) {
	zeroTime, baselineValues, err := baseline(ctx)
	if err != nil {
		return nil, fmt.Errorf("zero-request baseline: %w", err)
	}
	if zeroTime <= 0 || math.IsNaN(zeroTime) || math.IsInf(zeroTime, 0) {
		return nil, fmt.Errorf("invalid zero-request baseline %.6fms", zeroTime)
	}
	streams := adaptiveInitialStreams
	updateMS := float64(initialUpdate) / float64(time.Millisecond)
	targetMS, updateMS := adaptiveTarget(zeroTime, streams, updateMS)
	block := adaptiveInitialBlock
	previousDuration := targetMS / adaptiveGrowthThreshold
	diagnostics := &AdaptiveDiagnostics{
		ZeroTimeMS:        zeroTime,
		BaselineDurations: baselineValues,
		InitialBlock:      block,
		Streams:           streams,
		TargetMS:          targetMS,
		UpdateMS:          updateMS,
		Iterations:        make([]EstimationIteration, 0),
		Resizes:           make([]ResizeRecord, 0),
	}

	for iteration := 1; ; iteration++ {
		if err := ctx.Err(); err != nil {
			return diagnostics, err
		}
		if iteration > 128 {
			return diagnostics, fmt.Errorf("adaptive estimation exceeded 128 iterations")
		}
		ratio := targetMS / previousDuration
		block *= ratio
		entry := EstimationIteration{
			Iteration:     iteration,
			Streams:       streams,
			TargetMS:      targetMS,
			UpdateMS:      updateMS,
			Ratio:         ratio,
			ProposedBlock: block,
			RoundedBlock:  int64(math.Round(block)),
			Branch:        "probe",
		}
		if streams == adaptiveMaximumStreams && block*float64(streams) > adaptiveBlockCap*adaptiveMaximumStreams {
			block = adaptiveBlockCap
			entry.ProposedBlock = block
			entry.RoundedBlock = adaptiveBlockCap
			entry.Branch = "block_cap"
			diagnostics.Iterations = append(diagnostics.Iterations, entry)
			diagnostics.FinalBranch = entry.Branch
			break
		}
		if block*float64(streams) > adaptiveTransitionBytes {
			block *= float64(streams) / adaptiveMaximumStreams
			streams = adaptiveMaximumStreams
			targetMS, updateMS = adaptiveTarget(zeroTime, streams, updateMS)
			entry.Streams = streams
			entry.TargetMS = targetMS
			entry.UpdateMS = updateMS
			entry.ProposedBlock = block
			entry.RoundedBlock = int64(math.Round(block))
			entry.Branch = "transition_12_streams"
		}
		if ratio < adaptiveGrowthThreshold {
			if entry.Branch != "transition_12_streams" {
				entry.Branch = "ratio_below_growth_threshold"
			}
			diagnostics.Iterations = append(diagnostics.Iterations, entry)
			diagnostics.FinalBranch = entry.Branch
			break
		}
		if block < 0 || math.IsNaN(block) || math.IsInf(block, 0) || block > math.MaxInt64 {
			return diagnostics, fmt.Errorf("invalid adaptive block %.6f", block)
		}
		n := int64(math.Round(block))
		entry.RoundedBlock = n
		wallMS, err := probe(ctx, streams, n)
		entry.WallDurationMS = wallMS
		if err != nil {
			diagnostics.Iterations = append(diagnostics.Iterations, entry)
			return diagnostics, fmt.Errorf("adaptive probe: %w", err)
		}
		measured := wallMS - zeroTime
		if measured <= 0 {
			measured = wallMS
		}
		entry.AdjustedDurationMS = measured
		if measured <= 0 || math.IsNaN(measured) || math.IsInf(measured, 0) {
			diagnostics.Iterations = append(diagnostics.Iterations, entry)
			return diagnostics, fmt.Errorf("invalid adaptive duration %.6fms", measured)
		}
		if measured < targetMS {
			diagnostics.Iterations = append(diagnostics.Iterations, entry)
			previousDuration = measured
			continue
		}
		block = block * targetMS / measured
		if block > adaptiveBlockCap {
			block = adaptiveBlockCap
		}
		entry.Branch = "target_overshoot_final_estimate"
		entry.ProposedBlock = block
		diagnostics.Iterations = append(diagnostics.Iterations, entry)
		diagnostics.FinalBranch = entry.Branch
		break
	}
	diagnostics.FinalBlock = block
	diagnostics.Streams = streams
	diagnostics.TargetMS = targetMS
	diagnostics.UpdateMS = updateMS
	return diagnostics, nil
}

// adaptiveState serializes the shared block and every ten-request resize.
type adaptiveState struct {
	mu          sync.Mutex
	block       float64
	streams     int
	updateMS    float64
	zeroMS      float64
	completed   int64
	batch       []float64
	diagnostics *AdaptiveDiagnostics
}

func newAdaptiveState(d *AdaptiveDiagnostics) *adaptiveState {
	return &adaptiveState{
		block: d.FinalBlock, streams: d.Streams, updateMS: d.UpdateMS, zeroMS: d.ZeroTimeMS,
		batch: make([]float64, 0, adaptiveResizeEvery), diagnostics: d,
	}
}

func (s *adaptiveState) Block() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.block
}

// RecordResize is called only for successfully drained requests.
func sanitizeAdaptiveDiagnostics(d *AdaptiveDiagnostics) {
	if d == nil {
		return
	}
	for _, value := range []*float64{&d.ZeroTimeMS, &d.InitialBlock, &d.FinalBlock, &d.TargetMS, &d.UpdateMS} {
		if !finite(*value) {
			*value = 0
			d.FinalBranch = "invalid_nonfinite_diagnostic"
		}
	}
	for i := range d.Iterations {
		iteration := &d.Iterations[i]
		invalid := false
		for _, value := range []*float64{&iteration.TargetMS, &iteration.UpdateMS, &iteration.Ratio, &iteration.ProposedBlock, &iteration.WallDurationMS, &iteration.AdjustedDurationMS} {
			if !finite(*value) {
				*value = 0
				invalid = true
			}
		}
		if invalid {
			iteration.Branch = "invalid_nonfinite_diagnostic"
		}
	}
	for i := range d.Resizes {
		resize := &d.Resizes[i]
		invalid := false
		for _, value := range []*float64{&resize.MeanDurationMS, &resize.DesiredMS, &resize.Multiplier, &resize.PreviousBlock, &resize.Block, &resize.UpdateMS} {
			if !finite(*value) {
				*value = 0
				invalid = true
			}
		}
		if invalid {
			resize.Error = "invalid_nonfinite_diagnostic"
		}
	}
	for i, value := range d.BaselineDurations {
		if !finite(value) {
			d.BaselineDurations[i] = 0
			d.FinalBranch = "invalid_nonfinite_diagnostic"
		}
	}
}

func (s *adaptiveState) RecordResize(durationMS float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batch = append(s.batch, durationMS-s.zeroMS)
	if len(s.batch) < adaptiveResizeEvery {
		return
	}
	adjusted := append([]float64(nil), s.batch...)
	s.batch = s.batch[:0]
	s.completed += adaptiveResizeEvery
	meanDuration := mean(adjusted)
	desired := s.updateMS * float64(s.streams)
	if s.updateMS > 300 {
		desired = desired * 2 / 3
	}
	record := ResizeRecord{
		Completed: s.completed, MeanDurationMS: meanDuration, DesiredMS: desired,
		PreviousBlock: s.block, Block: s.block, UpdateMS: s.updateMS, Streams: s.streams,
	}
	if meanDuration <= 0 || math.IsNaN(meanDuration) || math.IsInf(meanDuration, 0) {
		record.Error = "invalid_nonpositive_resize_mean"
		s.diagnostics.Resizes = append(s.diagnostics.Resizes, record)
		return
	}
	multiplier := math.Min(desired/meanDuration, adaptiveResizeMultiplier)
	if multiplier <= 0 || math.IsNaN(multiplier) || math.IsInf(multiplier, 0) {
		record.Error = "invalid_resize_multiplier"
		s.diagnostics.Resizes = append(s.diagnostics.Resizes, record)
		return
	}
	s.block = math.Min(s.block*multiplier, adaptiveBlockCap)
	record.Multiplier = multiplier
	record.Block = s.block
	s.diagnostics.Resizes = append(s.diagnostics.Resizes, record)
}
