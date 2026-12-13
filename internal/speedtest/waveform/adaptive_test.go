package waveform

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestAdaptiveTargetBranches(t *testing.T) {
	target, update := adaptiveTarget(100, 6, 300)
	if target != 1800 || update != 300 {
		t.Fatalf("normal target=(%v,%v), want (1800,300)", target, update)
	}
	target, update = adaptiveTarget(3000, 6, 300)
	if target != 6000 || update != 1500 {
		t.Fatalf("high-zero target=(%v,%v), want (6000,1500)", target, update)
	}
	target, update = adaptiveTarget(1800, 6, 300)
	if target != 1800 || update != 300 {
		t.Fatalf("equality must retain normal branch: (%v,%v)", target, update)
	}
}

func staticBaseline(value float64) baselineFunc {
	return func(context.Context) (float64, []float64, error) {
		return value, []float64{value, value, value, value}, nil
	}
}

func TestEstimationInitialRatioAndOvershoot(t *testing.T) {
	var probes []int64
	diagnostics, err := runEstimation(context.Background(), 300*time.Millisecond, staticBaseline(100), func(_ context.Context, streams int, n int64) (float64, error) {
		if streams != 6 {
			t.Fatalf("streams=%d, want 6", streams)
		}
		probes = append(probes, n)
		return 1900, nil // wall-zero = target, so return final estimate
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(probes, []int64{18000}) {
		t.Fatalf("first effective 10000 block must grow by 1.8: %v", probes)
	}
	if diagnostics.FinalBlock != 18000 || diagnostics.FinalBranch != "target_overshoot_final_estimate" || diagnostics.Iterations[0].Ratio != 1.8 {
		t.Fatalf("unexpected estimation: %+v", diagnostics)
	}
}

func TestEstimationRatioBelowThresholdDoesNotProbeAgain(t *testing.T) {
	calls := 0
	diagnostics, err := runEstimation(context.Background(), 300*time.Millisecond, staticBaseline(100), func(_ context.Context, _ int, n int64) (float64, error) {
		calls++
		if n != 18000 {
			t.Fatalf("N=%d", n)
		}
		return 1600, nil // adjusted 1500, next ratio 1.2
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || diagnostics.FinalBranch != "ratio_below_growth_threshold" || diagnostics.FinalBlock != 21600 {
		t.Fatalf("ratio termination mismatch: calls=%d diagnostics=%+v", calls, diagnostics)
	}
	if len(diagnostics.Iterations) != 2 || diagnostics.Iterations[0].AdjustedDurationMS != 1500 {
		t.Fatalf("missing adjusted duration: %+v", diagnostics.Iterations)
	}
}

func TestEstimationNonpositiveSubtractionFallsBackToWall(t *testing.T) {
	diagnostics, err := runEstimation(context.Background(), 300*time.Millisecond, staticBaseline(100), func(_ context.Context, _ int, _ int64) (float64, error) {
		return 50, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if diagnostics.Iterations[0].AdjustedDurationMS != 50 {
		t.Fatalf("fallback duration=%v, want full wall 50", diagnostics.Iterations[0].AdjustedDurationMS)
	}
}

func TestEstimationTransitionKeepsObservedAggregate(t *testing.T) {
	var probes []int64
	diagnostics, err := runEstimation(context.Background(), 300*time.Millisecond, staticBaseline(100), func(_ context.Context, streams int, n int64) (float64, error) {
		probes = append(probes, n)
		if len(probes) == 1 {
			return 100.1, nil // very small adjusted duration grows the next block
		}
		if streams != 12 || n != 162000000 {
			t.Fatalf("transition probe streams=%d N=%d, want 12 and 162000000", streams, n)
		}
		return 100.1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if diagnostics.Streams != 12 || diagnostics.FinalBlock != adaptiveBlockCap {
		t.Fatalf("transition/cap mismatch: %+v", diagnostics)
	}
	if len(probes) != 2 {
		t.Fatalf("probes=%v", probes)
	}
}

func TestEstimationFailuresAreNotInventedAsZero(t *testing.T) {
	want := errors.New("baseline failed")
	_, err := runEstimation(context.Background(), 300*time.Millisecond, func(context.Context) (float64, []float64, error) {
		return 0, nil, want
	}, func(context.Context, int, int64) (float64, error) { return 0, nil })
	if !errors.Is(err, want) {
		t.Fatalf("error=%v, want baseline failure", err)
	}
}

func TestActiveResizeCadenceMultiplierAndCaps(t *testing.T) {
	diagnostics := &AdaptiveDiagnostics{FinalBlock: 10000, Streams: 6, UpdateMS: 300, ZeroTimeMS: 100, Resizes: make([]ResizeRecord, 0)}
	state := newAdaptiveState(diagnostics)
	for i := 0; i < 9; i++ {
		state.RecordResize(200)
	}
	if state.Block() != 10000 || len(diagnostics.Resizes) != 0 {
		t.Fatal("resize occurred before ten completions")
	}
	state.RecordResize(200)
	if len(diagnostics.Resizes) != 1 || diagnostics.Resizes[0].Multiplier != 3 || state.Block() != 30000 {
		t.Fatalf("ten-request resize mismatch: block=%v record=%+v", state.Block(), diagnostics.Resizes[0])
	}
	for i := 0; i < 10; i++ {
		state.RecordResize(200)
	}
	if state.Block() != 90000 || len(state.batch) != 0 {
		t.Fatalf("second cadence/reset mismatch: block=%v batch=%d", state.Block(), len(state.batch))
	}
}

func TestActiveResizeLargeUpdateUsesTwoThirdsAndInvalidMeanSuspendsGrowth(t *testing.T) {
	diagnostics := &AdaptiveDiagnostics{FinalBlock: 1000, Streams: 12, UpdateMS: 301, ZeroTimeMS: 100, Resizes: make([]ResizeRecord, 0)}
	state := newAdaptiveState(diagnostics)
	for i := 0; i < 10; i++ {
		state.RecordResize(1100) // adjusted mean 1000; desired 2408
	}
	if diagnostics.Resizes[0].DesiredMS != 2408 || state.Block() != 2408 {
		t.Fatalf("two-thirds rule mismatch: %+v block=%v", diagnostics.Resizes[0], state.Block())
	}
	for i := 0; i < 10; i++ {
		state.RecordResize(50) // adjusted -50: no nonpositive fallback here
	}
	last := diagnostics.Resizes[len(diagnostics.Resizes)-1]
	if last.Error == "" || state.Block() != 2408 {
		t.Fatalf("invalid mean must suspend growth: %+v block=%v", last, state.Block())
	}
}
