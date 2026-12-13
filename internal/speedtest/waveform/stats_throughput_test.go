package waveform

import (
	"math"
	"testing"
	"time"
)

func almostEqual(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestStatisticsKnownAnswers(t *testing.T) {
	stats := calculateStatistics([]float64{4, 1, 3, 2})
	if stats == nil || stats.Count != 4 || stats.Mean != 2.5 || stats.Min != 1 || stats.Max != 4 {
		t.Fatalf("unexpected basic statistics: %+v", stats)
	}
	for name, got := range map[string]float64{"q1": stats.Q1, "median": stats.Median, "q3": stats.Q3, "q95": stats.Q95} {
		want := map[string]float64{"q1": 1.75, "median": 2.5, "q3": 3.25, "q95": 3.85}[name]
		if !almostEqual(got, want) {
			t.Errorf("%s=%v, want %v", name, got, want)
		}
	}
	if stats.Means95th == nil || *stats.Means95th != 2 {
		t.Fatalf("strict below-q95 mean = %v, want 2", stats.Means95th)
	}
	if stats.Jitter != 1 {
		t.Fatalf("MAD jitter=%v, want 1", stats.Jitter)
	}

	odd := calculateStatistics([]float64{9, 1, 5})
	if odd.Median != 5 || odd.Q1 != 3 || odd.Q3 != 7 {
		t.Fatalf("odd quantiles: %+v", odd)
	}
	singleton := calculateStatistics([]float64{10})
	if singleton.Means95th != nil || singleton.Q95 != 10 || singleton.Jitter != 0 {
		t.Fatalf("singleton strict-below-q95 behavior: %+v", singleton)
	}
	if calculateStatistics(nil) != nil || calculateStatistics([]float64{math.NaN()}) != nil {
		t.Fatal("empty and non-finite samples must be unavailable")
	}
}

func TestGradeStrictBoundaries(t *testing.T) {
	tests := []struct {
		value float64
		want  string
	}{
		{-100, "A+"}, {0, "A+"}, {4.999999, "A+"}, {5, "A"},
		{29.999999, "A"}, {30, "B"}, {59.999999, "B"}, {60, "C"},
		{199.999999, "C"}, {200, "D"}, {399.999999, "D"}, {400, "F"}, {1000, "F"},
	}
	for _, test := range tests {
		if got := gradeForIncrease(test.value); got != test.want {
			t.Errorf("gradeForIncrease(%v)=%s, want %s", test.value, got, test.want)
		}
	}
}

func completePhase(name string, values ...float64) *PhaseResult {
	phase := newPhase(name)
	phase.Status = "complete"
	phase.StopReason = "completed"
	phase.Valid = true
	for _, value := range values {
		phase.LatencyPairs = append(phase.LatencyPairs, LatencyPair{value, 1})
	}
	phase.Statistics = calculateStatistics(latencyValues(phase.LatencyPairs))
	return phase
}

func TestAssessmentCompleteToPartialClearsComputedSelection(t *testing.T) {
	result := syntheticResult()
	if result.Bufferbloat.Grade == nil || result.Bufferbloat.SelectedIncreaseMS == nil {
		t.Fatal("complete fixture was not graded")
	}
	stale := 999.0
	result.Phases.Uplink.LatencyIncreaseMS = &stale
	result.Phases.Uplink.Status = "partial"
	result.Phases.Uplink.Statistics = nil
	assessBufferbloat(result, defaultConfig())
	if result.Bufferbloat.Grade != nil || result.Bufferbloat.SelectedIncreaseMS != nil || result.Bufferbloat.SelectedDirection != "" || result.Bufferbloat.UploadIncreaseMS != nil {
		t.Fatalf("partial reassessment retained overall selection: %+v", result.Bufferbloat)
	}
	if result.Phases.Uplink.LatencyIncreaseMS != nil {
		t.Fatalf("stale directional increase retained: %v", *result.Phases.Uplink.LatencyIncreaseMS)
	}
	if result.Bufferbloat.DownloadIncreaseMS == nil || *result.Bufferbloat.DownloadIncreaseMS != 10 {
		t.Fatalf("valid directional statistic was not retained: %+v", result.Bufferbloat)
	}
}

func TestDirectionOnlyGradeUnavailable(t *testing.T) {
	config := defaultConfig()
	config.downloadOnly = true
	result := &RunResult{Phases: PhaseSet{Unloaded: completePhase("unloaded", 10), Downlink: completePhase("downlink", 50)}}
	assessBufferbloat(result, config)
	if result.Bufferbloat.Grade != nil || result.Bufferbloat.GradeUnavailableReason == nil || result.Bufferbloat.SelectedIncreaseMS != nil || result.Bufferbloat.SelectedDirection != "" {
		t.Fatalf("direction-only run must not receive a normal grade or overall selection: %+v", result.Bufferbloat)
	}
	if result.Bufferbloat.DownloadIncreaseMS == nil || *result.Bufferbloat.DownloadIncreaseMS != 40 {
		t.Fatal("available directional statistics must be retained")
	}
}

func TestThroughputMonotonicGateIndependentOfWallClock(t *testing.T) {
	reducer := newThroughputReducer(4 * time.Second)
	wall := time.UnixMilli(10_000)
	monotonic := time.Now()
	steps := []struct {
		wallAdvance time.Duration
		monoAdvance time.Duration
		cumulative  int64
		shouldEmit  bool
	}{
		{0, 0, 100, false},
		{time.Hour, time.Second, 200, false},
		{2 * time.Hour, 2 * time.Second, 300, false},
		{3 * time.Hour, 4 * time.Second, 400, true},
	}
	for _, step := range steps {
		value, err := reducer.AddAt(wall.Add(step.wallAdvance), monotonic.Add(step.monoAdvance), step.cumulative)
		if err != nil {
			t.Fatal(err)
		}
		if (value != nil) != step.shouldEmit {
			t.Fatalf("wall advance %s monotonic advance %s emitted=%v", step.wallAdvance, step.monoAdvance, value)
		}
	}
	if got := reducer.pairs[len(reducer.pairs)-1][0]; got != wall.Add(3*time.Hour).UnixMilli() {
		t.Fatalf("wall BytePair timestamp=%d", got)
	}
	if reducer.Last() == nil {
		t.Fatal("monotonic gate did not emit after four seconds")
	}
}

func TestAssessmentUsesLargerUnroundedIncrease(t *testing.T) {
	result := &RunResult{Phases: PhaseSet{
		Unloaded: completePhase("unloaded", 10),
		Downlink: completePhase("downlink", 39.999),
		Uplink:   completePhase("uplink", 20),
	}}
	assessBufferbloat(result, defaultConfig())
	if result.Bufferbloat.Grade == nil || *result.Bufferbloat.Grade != "A" {
		t.Fatalf("unrounded 29.999 increase must be A: %+v", result.Bufferbloat)
	}
	if result.Bufferbloat.SelectedDirection != "download" || !almostEqual(*result.Bufferbloat.SelectedIncreaseMS, 29.999) {
		t.Fatalf("larger direction not selected: %+v", result.Bufferbloat)
	}

	negative := &RunResult{Phases: PhaseSet{
		Unloaded: completePhase("unloaded", 20), Downlink: completePhase("downlink", 10), Uplink: completePhase("uplink", 15),
	}}
	assessBufferbloat(negative, defaultConfig())
	if *negative.Bufferbloat.SelectedIncreaseMS != -5 || *negative.Bufferbloat.Grade != "A+" {
		t.Fatalf("negative increase was clamped or graded incorrectly: %+v", negative.Bufferbloat)
	}
}
