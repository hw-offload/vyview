package waveform

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type selector struct {
	prober latencyProber
	mu     sync.Mutex
}

func (s *selector) record(attempts *[]SelectionAttempt, attempt SelectionAttempt) {
	s.mu.Lock()
	*attempts = append(*attempts, attempt)
	s.mu.Unlock()
}

func selectionAttempt(kind string, source latencySource, host int, result probeResult) SelectionAttempt {
	attempt := SelectionAttempt{
		Kind: kind, Source: source, Host: host, DurationMS: result.DurationMS,
		Status: result.Status, CacheStatus: trimmedHeaderValue(result.CacheStatus), Protocol: result.Protocol,
		Error: classifyError(result.Err),
	}
	if result.Valid {
		value := result.ValueMS
		attempt.ValueMS = &value
	}
	return attempt
}

func cacheStatusContains(header, status string) bool {
	for _, value := range strings.Split(header, ",") {
		if strings.TrimSpace(value) == status {
			return true
		}
	}
	return false
}

func (s *selector) warmFastly(ctx context.Context, attempts *[]SelectionAttempt) error {
	var wg sync.WaitGroup
	errorsByHost := make([]error, 6)
	for host := 0; host < 6; host++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var lastErr error
			for attempt := 1; attempt <= 4; attempt++ {
				result := s.prober.Probe(ctx, sourceFastly, host)
				record := selectionAttempt("warmup", sourceFastly, host, result)
				record.Attempt = attempt
				s.record(attempts, record)
				if result.Err == nil && cacheStatusContains(result.CacheStatus, "HIT") {
					return
				}
				if result.Err != nil {
					lastErr = result.Err
				}
				if ctx.Err() != nil {
					errorsByHost[host] = ctx.Err()
					return
				}
			}
			if lastErr != nil {
				errorsByHost[host] = fmt.Errorf("Fastly host %d did not return X-Cache: HIT in four attempts: %w", host, lastErr)
				return
			}
			errorsByHost[host] = fmt.Errorf("Fastly host %d did not return X-Cache: HIT in four attempts", host)
		}()
	}
	wg.Wait()
	for _, err := range errorsByHost {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *selector) warmCloudflare(ctx context.Context, attempts *[]SelectionAttempt) bool {
	for batch := 1; batch <= 3; batch++ {
		results := make([]probeResult, 6)
		var wg sync.WaitGroup
		for host := 0; host < 6; host++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[host] = s.prober.Probe(ctx, sourceCloudflare, host)
			}()
		}
		wg.Wait()
		batchError := false
		succeeded := false
		for host, result := range results {
			record := selectionAttempt("warmup", sourceCloudflare, host, result)
			record.Attempt = batch
			s.record(attempts, record)
			if result.Err != nil {
				batchError = true
			}
			// This intentionally treats a missing header as non-DYNAMIC, exactly
			// like the literal observed predicate.
			if result.Err == nil && !cacheStatusContains(result.CacheStatus, "DYNAMIC") {
				succeeded = true
			}
		}
		if batchError {
			return false
		}
		if succeeded {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
	}
	return false
}

func (s *selector) compareSource(ctx context.Context, source latencySource, attempts *[]SelectionAttempt) (float64, error) {
	values := make([]float64, 0, 12)
	for round := 1; round <= 2; round++ {
		results := make([]probeResult, 6)
		var wg sync.WaitGroup
		for host := 0; host < 6; host++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[host] = s.prober.Probe(ctx, source, host)
			}()
		}
		wg.Wait()
		for host, result := range results {
			record := selectionAttempt("comparison", source, host, result)
			record.Round = round
			s.record(attempts, record)
			if result.Err != nil {
				return 0, fmt.Errorf("%s comparison host %d: %w", source, host, result.Err)
			}
			if !result.Valid {
				return 0, fmt.Errorf("%s comparison host %d returned no valid sample", source, host)
			}
			values = append(values, result.ValueMS)
		}
	}
	return mean(values), nil
}

func chooseLatencySource(cloudflareMean, fastlyMean float64) latencySource {
	if cloudflareMean < fastlyMean {
		return sourceCloudflare
	}
	return sourceFastly
}

func (s *selector) Select(ctx context.Context, requested latencySource) (SourceResult, error) {
	result := SourceResult{Requested: requested, SteadyHosts: []int{1, 2, 3, 4, 5}}
	if requested != sourceAuto {
		result.Selected = requested
		result.SelectionMode = "forced"
		result.Parity = "nonparity_forced_source"
		return result, nil
	}
	result.SelectionMode = "auto"
	result.Parity = "observed_algorithm_go_timing_approximation"
	warmup := &WarmupDiagnostics{
		FastlyMaxAttemptsPerHost: 4, CloudflareMaxBatches: 3, Attempts: make([]SelectionAttempt, 0),
	}
	comparison := &ComparisonDiagnostics{
		RoundsPerSource: 2, RequestsPerRound: 6, TieRule: "fastly", Attempts: make([]SelectionAttempt, 0),
	}
	result.Warmup = warmup
	result.Comparison = comparison

	var fastlyErr error
	var cloudflareOK bool
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		fastlyErr = s.warmFastly(ctx, &warmup.Attempts)
		warmup.FastlySuccess = fastlyErr == nil
	}()
	go func() {
		defer wg.Done()
		cloudflareOK = s.warmCloudflare(ctx, &warmup.Attempts)
		warmup.CloudflareSuccess = cloudflareOK
	}()
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if fastlyErr != nil {
		return result, fastlyErr
	}

	var cloudflareMean, fastlyMean float64
	var cloudflareErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		cloudflareMean, cloudflareErr = s.compareSource(ctx, sourceCloudflare, &comparison.Attempts)
	}()
	go func() {
		defer wg.Done()
		fastlyMean, fastlyErr = s.compareSource(ctx, sourceFastly, &comparison.Attempts)
	}()
	wg.Wait()
	if cloudflareErr != nil {
		return result, cloudflareErr
	}
	if fastlyErr != nil {
		return result, fastlyErr
	}
	result.Comparison.CloudflareMeanMS = &cloudflareMean
	result.Comparison.FastlyMeanMS = &fastlyMean
	result.Selected = chooseLatencySource(cloudflareMean, fastlyMean)
	return result, nil
}
