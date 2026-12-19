package waveform

import (
	"context"
	"errors"
	"sync"
	"time"
)

type latencyCompletion struct {
	host   int
	result probeResult
}

func rootStopReason(err error) string {
	if errors.Is(err, errMaxTotalBytes) {
		return "max_total_bytes"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "max_duration"
	}
	return "cancelled"
}

// sampleLatency issues without awaiting earlier requests. Unloaded timing starts
// at first valid completion; loaded timing starts on entry, which the runner
// invokes only after the first throughput emission.
func (r *runner) sampleLatency(ctx context.Context, source latencySource, phase *PhaseResult, duration time.Duration, waitFirstValid bool) {
	start := time.Now()
	if !phase.StartedAt.IsZero() {
		start = phase.StartedAt
	} else {
		phase.StartedAt = start.UTC()
	}
	phase.LatencyPairs = make([]LatencyPair, 0)
	phase.LatencyRequests = make([]LatencyRecord, 0)
	phase.StopReason = "no_progress"
	phaseCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	results := make(chan latencyCompletion, 256)
	probeSlots := make(chan struct{}, 8)
	invalid := 0
	host := 1
	issue := func() {
		select {
		case probeSlots <- struct{}{}:
		default:
			return
		}
		selectedHost := host
		host++
		if host > 5 {
			host = 1
		}
		if r.onLatencyIssue != nil {
			r.onLatencyIssue(source, selectedHost)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-probeSlots }()
			result := r.prober.Probe(phaseCtx, source, selectedHost)
			if phaseCtx.Err() != nil {
				return
			}
			select {
			case results <- latencyCompletion{host: selectedHost, result: result}:
			case <-phaseCtx.Done():
			}
		}()
	}

	issueTicker := time.NewTicker(r.config.timings.latencyInterval)
	defer issueTicker.Stop()
	var phaseTimer *time.Timer
	var phaseTimeout <-chan time.Time
	noProgressTimer := time.NewTimer(r.config.noProgress)
	var noProgressTimeout <-chan time.Time
	if waitFirstValid {
		noProgressTimeout = noProgressTimer.C
	} else {
		if !noProgressTimer.Stop() {
			select {
			case <-noProgressTimer.C:
			default:
			}
		}
		phaseTimer = time.NewTimer(duration)
		phaseTimeout = phaseTimer.C
	}
	defer func() {
		if phaseTimer != nil {
			phaseTimer.Stop()
		}
		if !noProgressTimer.Stop() && waitFirstValid && noProgressTimeout == nil {
			select {
			case <-noProgressTimer.C:
			default:
			}
		}
		cancel()
		wg.Wait()
	}()

	stopped := false
	if ctx.Err() != nil {
		phase.StopReason = rootStopReason(context.Cause(ctx))
		stopped = true
	} else {
		issue()
	}
	for !stopped {
		select {
		case <-ctx.Done():
			phase.StopReason = rootStopReason(context.Cause(ctx))
			stopped = true
		case <-issueTicker.C:
			if ctx.Err() != nil {
				phase.StopReason = rootStopReason(context.Cause(ctx))
				stopped = true
				continue
			}
			issue()
		case completion := <-results:
			if ctx.Err() != nil {
				phase.StopReason = rootStopReason(context.Cause(ctx))
				stopped = true
				continue
			}
			result := completion.result
			diagnostic := LatencyRecord{
				Host: completion.host, RequestStart: result.RequestStart, DurationMS: result.DurationMS,
				Status: result.Status, Protocol: result.Protocol, CacheStatus: result.CacheStatus,
				ServerTiming: result.ServerTiming, Trace: result.Trace, Error: classifyError(result.Err),
			}
			if result.Valid {
				value := result.ValueMS
				diagnostic.ValueMS = &value
			}
			phase.LatencyRequests = append(phase.LatencyRequests, diagnostic)
			if result.Err != nil {
				message := "latency request failed"
				var statusError latencyStatusError
				if errors.As(result.Err, &statusError) {
					message = statusError.Error()
				}
				r.errors.Add(ErrorRecord{Phase: phase.Name, Operation: "latency", Host: endpointHostForLatency(r.config.endpoints, source, completion.host), Class: classifyError(result.Err), Message: message})
				continue
			}
			if !result.Valid || !finite(result.ValueMS) {
				invalid++
				continue
			}
			pair := LatencyPair{result.ValueMS, float64(result.RequestStart.UnixMilli())}
			phase.LatencyPairs = append(phase.LatencyPairs, pair)
			r.dashboard.observeLatency(result.ValueMS)
			_ = r.sink.Event("latency", phase.Name, pair)
			if waitFirstValid && phaseTimer == nil {
				measurementStart := time.Now().UTC()
				phase.MeasurementStartedAt = &measurementStart
				phaseTimer = time.NewTimer(duration)
				phaseTimeout = phaseTimer.C
				if !noProgressTimer.Stop() {
					select {
					case <-noProgressTimer.C:
					default:
					}
				}
				noProgressTimeout = nil
			}
		case <-phaseTimeout:
			if ctx.Err() != nil {
				phase.StopReason = rootStopReason(context.Cause(ctx))
			} else {
				phase.StopReason = "completed"
			}
			stopped = true
		case <-noProgressTimeout:
			if ctx.Err() != nil {
				phase.StopReason = rootStopReason(context.Cause(ctx))
			} else {
				phase.StopReason = "no_progress"
			}
			stopped = true
		}
	}
	cancel()
	wg.Wait()
	phase.EndedAt = time.Now().UTC()
	phase.ElapsedMS = float64(phase.EndedAt.Sub(start)) / float64(time.Millisecond)
	phase.Statistics = calculateStatistics(latencyValues(phase.LatencyPairs))
	phase.Valid = phase.StopReason == "completed" && phase.Statistics != nil
	if phase.Valid {
		phase.Status = "complete"
	} else {
		phase.Status = "partial"
		if phase.StopReason == "completed" && phase.Statistics == nil {
			phase.StopReason = "invalid_samples"
		}
	}
	if invalid > 0 && phase.Statistics == nil {
		r.errors.Add(ErrorRecord{Phase: phase.Name, Operation: "latency", Class: "invalid_samples", Message: "no valid latency samples", Severity: "error"})
	}
	if phase.Name == "unloaded" {
		r.finishPhase(phase, start)
	}
}

func endpointHostForLatency(endpoints EndpointMap, source latencySource, host int) string {
	raw, err := endpoints.LatencyURL(source, host)
	if err != nil {
		return ""
	}
	return endpointHost(raw)
}
