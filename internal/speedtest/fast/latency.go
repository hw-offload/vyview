package fast

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

var errInsufficientLatency = errors.New("timeout_or_insufficient_samples")

func (r *runner) loadedPinger(ctx context.Context, direction budgetDirection, phase string, workerID int, stats *phaseStats, samples [][]float64, budgetSignal chan<- struct{}) {
	requester := &requester{transport: r.transport}
	for ctx.Err() == nil {
		if r.budget.actualExhausted(direction) {
			signalBudget(budgetSignal)
			return
		}
		if r.budget.exhausted(direction) {
			if !waitContext(ctx, 100*time.Millisecond) {
				return
			}
			continue
		}
		target, err := r.selector.acquire(ctx)
		if err != nil {
			stats.addError(phase+"_latency", nil, err)
			return
		}
		reserved := r.budget.reserveControl(maxControlBytes)
		if reserved == 0 {
			if r.budget.actualExhausted(direction) {
				signalBudget(budgetSignal)
				return
			}
			if !waitContext(ctx, 100*time.Millisecond) {
				return
			}
			continue
		}
		observation, err := requester.probe(ctx, target, reserved)
		r.budget.settleControl(reserved, observation.control)
		stats.observeTransport(observation.httpVersion, observation.ipVersion)
		delay := time.Second
		if err == nil {
			samples[workerID] = append(samples[workerID], observation.milliseconds)
			r.dashboard.observeLatency(observation.milliseconds)
			delay = time.Second - time.Duration(observation.milliseconds*float64(time.Millisecond))
			if delay < 0 {
				delay = 0
			}
		} else if ctx.Err() != nil {
			return
		} else {
			stats.addError(phase+"_latency", &target, err)
			if isRefusal(err) {
				r.selector.fail(target, err)
				return
			}
		}
		if r.budget.actualExhausted(direction) {
			signalBudget(budgetSignal)
			return
		}
		if r.budget.exhausted(direction) {
			if !waitContext(ctx, 100*time.Millisecond) {
				return
			}
			continue
		}
		if !waitContext(ctx, delay) {
			return
		}
	}
}

func (s *phaseStats) observeTransport(httpVersion, ipVersion string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if httpVersion != "" {
		s.httpVersions[httpVersion] = struct{}{}
	}
	if ipVersion != "" {
		s.ipVersions[ipVersion] = struct{}{}
	}
}

type unloadedProbe struct {
	workerID    int
	target      Target
	observation probeObservation
	err         error
	fatal       bool
}

func unloadedCompleteConfigured(elapsed time.Duration, total int, cfg options) bool {
	minimum := cfg.unloadedMinimum
	if minimum == 0 {
		minimum = 5 * time.Second
	}
	required := cfg.unloadedSamples
	if required == 0 {
		required = 51
	}
	return elapsed > minimum && total >= required
}

func unloadedProgress(elapsed time.Duration, total int, cfg options) float64 {
	minimum := cfg.unloadedMinimum
	if minimum == 0 {
		minimum = 5 * time.Second
	}
	required := cfg.unloadedSamples
	if required == 0 {
		required = 51
	}
	timeProgress := min(1.0, float64(elapsed)/float64(minimum))
	sampleProgress := min(1.0, float64(total)/float64(required))
	return min(timeProgress, sampleProgress)
}

func (r *runner) runUnloaded(parent context.Context) (result latencyResult, errorsSeen []errorRecord, runErr error) {
	result = unavailableLatency("min-of-worker-p10-linear", "timeout_or_insufficient_samples")
	ctx, cancel := context.WithTimeout(parent, r.cfg.unloadedMaximum)
	defer cancel()
	started := time.Now()
	workerCount := r.cfg.MaxConnections
	if workerCount > 5 {
		workerCount = 5
	}
	r.dashboard.snapshot(instrumentationState{phase: output.PhaseLatency, status: output.StatusRunning, progress: floatPointer(0), workers: workerCount})
	defer func() {
		status, stopReason := output.StatusComplete, ""
		if runErr != nil {
			status, stopReason = output.StatusPartial, output.StopReasonMeasurementError
		}
		if errors.Is(runErr, context.Canceled) {
			status, stopReason = output.StatusError, output.StopReasonCanceled
		}
		if errors.Is(runErr, context.DeadlineExceeded) {
			status, stopReason = output.StatusError, output.StopReasonTimeout
		}
		r.dashboard.snapshot(instrumentationState{phase: output.PhaseLatency, status: status, progress: floatPointer(1), latencyMS: result.ValueMS, stopReason: stopReason})
	}()
	samples := make([][]float64, workerCount)
	results := make(chan unloadedProbe, workerCount*32)
	var workers sync.WaitGroup
	for workerID := 0; workerID < workerCount; workerID++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			requester := &requester{transport: r.transport}
			for ctx.Err() == nil && !r.budget.totalExhausted() {
				target, err := r.selector.acquire(ctx)
				if err != nil {
					message := unloadedProbe{workerID: workerID, err: err, fatal: true}
					select {
					case results <- message:
					case <-ctx.Done():
					}
					return
				}
				reserved := r.budget.reserveControl(maxControlBytes)
				if reserved == 0 {
					return
				}
				observation, err := requester.probe(ctx, target, reserved)
				r.budget.settleControl(reserved, observation.control)
				refused := isRefusal(err)
				if refused {
					r.selector.fail(target, err)
				}
				message := unloadedProbe{workerID: workerID, target: target, observation: observation, err: err, fatal: refused}
				select {
				case results <- message:
				case <-ctx.Done():
					return
				}
				if refused {
					return
				}
				if err != nil && !waitContext(ctx, 150*time.Millisecond) {
					return
				}
			}
		}()
	}

	go func() {
		workers.Wait()
		close(results)
	}()

	total := 0
	errorsSeen = make([]errorRecord, 0)
	var phaseErr error
	recordProbe := func(probe unloadedProbe) {
		if probe.fatal && probe.err != nil && phaseErr == nil {
			phaseErr = probe.err
			cancel()
		}
		if probe.err == nil {
			samples[probe.workerID] = append(samples[probe.workerID], probe.observation.milliseconds)
			r.dashboard.observeLatency(probe.observation.milliseconds)
			total++
		} else if len(errorsSeen) < 100 {
			id := probe.target.ID
			errorsSeen = append(errorsSeen, errorRecord{Phase: "unloaded_latency", TargetID: &id, Code: errorCode(probe.err), Message: sanitizedMeasurementMessage(probe.err)})
		}
	}
	complete, closed := false, false
	ticker := time.NewTicker(10 * time.Millisecond)
	for !complete && !closed && phaseErr == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case probe, ok := <-results:
			if ok {
				recordProbe(probe)
			} else {
				closed = true
				complete = unloadedCompleteConfigured(time.Since(started), total, r.cfg)
			}
		case <-ticker.C:
			elapsed := time.Since(started)
			complete = unloadedCompleteConfigured(elapsed, total, r.cfg)
			r.dashboard.snapshot(instrumentationState{phase: output.PhaseLatency, status: output.StatusRunning, progress: floatPointer(unloadedProgress(elapsed, total, r.cfg)), workers: workerCount})
		}
	}
	ticker.Stop()
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	cancel()
	for probe := range results {
		recordProbe(probe)
	}

	result.Samples = total
	if parentErr := parent.Err(); parentErr != nil {
		result.Reason = stringPointer("cancelled")
		return result, errorsSeen, parentErr
	}
	if phaseErr != nil {
		result.Reason = stringPointer(errorCode(phaseErr))
		return result, errorsSeen, phaseErr
	}
	if !complete || timedOut {
		if r.budget.totalExhausted() {
			result.Reason = stringPointer("byte_budget")
		} else if total == 0 {
			result.Reason = stringPointer("no_successful_samples")
		}
		return result, errorsSeen, errInsufficientLatency
	}
	value, successful, ok := reduceUnloaded(samples)
	result.Samples = successful
	for _, workerSamples := range samples {
		if len(finiteSamples(workerSamples)) > 0 {
			result.EligibleWorkers++
		}
	}
	if !ok {
		result.Reason = stringPointer("no_successful_samples")
		return result, errorsSeen, errInsufficientLatency
	}
	result.ValueMS = floatPointer(value)
	result.Reason = nil
	return result, errorsSeen, nil
}
