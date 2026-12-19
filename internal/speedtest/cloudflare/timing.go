package cloudflare

import (
	"errors"
	"math"
	"sort"
	"time"
)

func correctedPing(ttfbMS, reportedServerMS, estimatedServerMS, serverTimeDeltaMS float64) (ping, adjustment float64) {
	// Raw samples use -1 for unavailable Server-Timing. Only a positive,
	// finite observation participates; missing/zero values use the estimate.
	reported := reportedServerMS
	if reported <= 0 || math.IsNaN(reported) || math.IsInf(reported, 0) {
		reported = 0
	}
	base := reported
	if base == 0 {
		base = estimatedServerMS
	}
	ping = ttfbMS - base - serverTimeDeltaMS
	if ping <= 1 {
		ping = math.Max(0, ttfbMS-base)
	}
	return ping, ttfbMS - ping
}

func validMilliseconds(value float64) bool {
	return value > 0 && !math.IsInf(value, 0) && !math.IsNaN(value)
}

func finalHeaderTime(sample Sample) (time.Time, bool) {
	if sample.FinalHeaders != nil && !sample.FinalHeaders.IsZero() {
		return *sample.FinalHeaders, true
	}
	if sample.ResponseStart != nil && !sample.ResponseStart.IsZero() {
		return *sample.ResponseStart, true
	}
	return time.Time{}, false
}

func finalizeSample(sample *Sample, estimatedServerMS, serverTimeDeltaMS float64) error {
	finalStart, hasFinal := finalHeaderTime(*sample)
	if sample.RequestStart == nil || sample.RequestStart.IsZero() || !hasFinal || sample.ResponseEnd == nil || sample.ResponseEnd.IsZero() {
		sample.DiscardReason = "missing_timing"
		return errors.New("missing required Go httptrace timing events")
	}
	ttfb := milliseconds(finalStart.Sub(*sample.RequestStart))
	if !validMilliseconds(ttfb) {
		sample.DiscardReason = "invalid_ttfb"
		return errors.New("request-to-final-response duration must be positive and finite")
	}
	ping, adjustment := correctedPing(ttfb, sample.ServerTimeMS, estimatedServerMS, serverTimeDeltaMS)
	if math.IsNaN(ping) || math.IsInf(ping, 0) || ping < 0 {
		sample.DiscardReason = "invalid_ping"
		return errors.New("adjusted ping is not finite and non-negative")
	}
	sample.TTFBMS = floatPointer(ttfb)
	sample.PingMS = floatPointer(ping)
	sample.ServerAdjustmentMS = floatPointer(adjustment)
	if sample.Direction == Latency || sample.Bytes == 0 {
		return nil
	}
	var duration float64
	if sample.Direction == Download {
		duration = milliseconds(sample.ResponseEnd.Sub(*sample.RequestStart)) - adjustment
	} else {
		duration = milliseconds(finalStart.Sub(*sample.RequestStart))
	}
	if !validMilliseconds(duration) {
		sample.DiscardReason = "invalid_duration"
		return errors.New("adjusted transfer duration must be positive and finite")
	}
	sample.DurationMS = floatPointer(duration)
	var payloadDownloadTime float64
	if sample.Direction == Download {
		payloadDownloadTime = math.Max(0, duration-ping)
	} else {
		payloadDownloadTime = math.Max(0, milliseconds(sample.ResponseEnd.Sub(finalStart)))
	}
	sample.PayloadDownloadTimeMS = floatPointer(payloadDownloadTime)
	payload := 8 * float64(sample.ObservedBytes) / (duration / 1000)
	adjusted := 8 * float64(sample.Bytes) * 1.005 / (duration / 1000)
	if !validMilliseconds(payload) || !validMilliseconds(adjusted) {
		sample.DiscardReason = "invalid_speed"
		return errors.New("transfer speed must be positive and finite")
	}
	sample.PayloadBPS = floatPointer(payload)
	sample.BrowserLikeAdjustedBPS = floatPointer(adjusted)
	return nil
}

func aggregateBatch(direction Direction, bytesPerRequest uint64, samples []Sample, estimatedServerMS, serverTimeDeltaMS float64) (Sample, error) {
	if len(samples) == 0 {
		return Sample{}, errors.New("empty parallel batch")
	}
	aggregate := Sample{
		Direction:     direction,
		Bytes:         bytesPerRequest * uint64(len(samples)),
		Parallel:      len(samples),
		ServerTimeMS:  -1,
		TargetIndices: make([]int, 0, len(samples)),
	}
	protocols := make(map[string]bool)
	for _, sample := range samples {
		aggregate.ObservedBytes += sample.ObservedBytes
		aggregate.TargetIndices = append(aggregate.TargetIndices, sample.TargetIndex)
		aggregate.TraceEvents = append(aggregate.TraceEvents, sample.TraceEvents...)
		if !sample.MeasTime.IsZero() && (aggregate.MeasTime.IsZero() || sample.MeasTime.Before(aggregate.MeasTime)) {
			aggregate.MeasTime = sample.MeasTime
		}
		if sample.Protocol != "" {
			protocols[sample.Protocol] = true
		}
	}
	if len(protocols) > 0 {
		names := make([]string, 0, len(protocols))
		for protocol := range protocols {
			names = append(names, protocol)
		}
		sort.Strings(names)
		aggregate.MemberProtocols = names
		if len(names) == 1 {
			aggregate.Protocol = names[0]
		} else {
			aggregate.Protocol = "mixed"
		}
	}
	start := time.Time{}
	lastResponse := time.Time{}
	lastFinal := time.Time{}
	minPing := math.Inf(1)
	minAdjustment := math.Inf(1)
	minTTFB := math.Inf(1)
	minServerTime := -1.0
	for _, sample := range samples {
		finalStart, hasFinal := finalHeaderTime(sample)
		if sample.RequestStart == nil || sample.RequestStart.IsZero() || !hasFinal || sample.ResponseEnd == nil || sample.ResponseEnd.IsZero() {
			aggregate.DiscardReason = "missing_timing"
			return aggregate, errors.New("parallel member is missing timing")
		}
		if start.IsZero() || sample.RequestStart.Before(start) {
			start = *sample.RequestStart
		}
		if sample.ResponseEnd.After(lastResponse) {
			lastResponse = *sample.ResponseEnd
		}
		if finalStart.After(lastFinal) {
			lastFinal = finalStart
		}
		ttfb := milliseconds(finalStart.Sub(*sample.RequestStart))
		ping, adjustment := correctedPing(ttfb, sample.ServerTimeMS, estimatedServerMS, serverTimeDeltaMS)
		if !validMilliseconds(ttfb) || math.IsNaN(ping) || math.IsInf(ping, 0) || ping < 0 {
			aggregate.DiscardReason = "invalid_member_timing"
			return aggregate, errors.New("parallel member has invalid timing")
		}
		minPing = math.Min(minPing, ping)
		minAdjustment = math.Min(minAdjustment, adjustment)
		minTTFB = math.Min(minTTFB, ttfb)
		if sample.ServerTimeMS > 0 && (minServerTime < 0 || sample.ServerTimeMS < minServerTime) {
			minServerTime = sample.ServerTimeMS
		}
	}
	aggregate.RequestStart = timePointer(start)
	aggregate.ResponseEnd = timePointer(lastResponse)
	aggregate.FinalHeaders = timePointer(lastFinal)
	aggregate.ServerTimeMS = minServerTime
	aggregate.PingMS = floatPointer(minPing)
	aggregate.ServerAdjustmentMS = floatPointer(minAdjustment)
	aggregate.TTFBMS = floatPointer(minTTFB)
	var duration float64
	if direction == Download {
		duration = milliseconds(lastResponse.Sub(start)) - minAdjustment
		aggregate.PayloadDownloadTimeMS = floatPointer(math.Max(0, duration-minPing))
	} else {
		duration = milliseconds(lastFinal.Sub(start))
		aggregate.PayloadDownloadTimeMS = floatPointer(math.Max(0, milliseconds(lastResponse.Sub(lastFinal))))
	}
	if !validMilliseconds(duration) {
		aggregate.DiscardReason = "invalid_duration"
		return aggregate, errors.New("parallel batch duration must be positive and finite")
	}
	aggregate.DurationMS = floatPointer(duration)
	payload := 8 * float64(aggregate.ObservedBytes) / (duration / 1000)
	adjusted := 8 * float64(aggregate.Bytes) * 1.005 / (duration / 1000)
	if !validMilliseconds(payload) || !validMilliseconds(adjusted) {
		aggregate.DiscardReason = "invalid_speed"
		return aggregate, errors.New("parallel batch speed must be positive and finite")
	}
	aggregate.PayloadBPS = floatPointer(payload)
	aggregate.BrowserLikeAdjustedBPS = floatPointer(adjusted)
	return aggregate, nil
}

func floatPointer(value float64) *float64 {
	return &value
}
