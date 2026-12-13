package waveform

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const timingAnchor = "go_client_do_start_to_httptrace_first_response_byte"

type probeResult struct {
	ValueMS      float64
	Valid        bool
	RequestStart time.Time
	DurationMS   float64
	Status       int
	Protocol     string
	CacheStatus  string
	ServerTiming string
	Trace        TraceTimings
	Err          error
}

type latencyProber interface {
	Probe(context.Context, latencySource, int) probeResult
}

type httpProber struct {
	client         *http.Client
	endpoints      EndpointMap
	requestTimeout time.Duration
}

var serverTimingDuration = regexp.MustCompile(`dur=([0-9.]+)`)

func parseServerTiming(header string) (float64, bool) {
	match := serverTimingDuration.FindStringSubmatch(header)
	if len(match) != 2 {
		return 0, false
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil || value == 0 || !finite(value) {
		return 0, false
	}
	return value, true
}

func timePointer(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	copy := value.UTC()
	return &copy
}

type latencyTrace struct {
	mu sync.Mutex
	TraceTimings
}

func (t *latencyTrace) snapshot() TraceTimings {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.TraceTimings
}

type latencyStatusError int

func (e latencyStatusError) Error() string {
	return fmt.Sprintf("latency response HTTP status %d (expected 2xx)", int(e))
}

func (p *httpProber) Probe(parent context.Context, source latencySource, host int) (result probeResult) {
	timings := latencyTrace{TraceTimings: TraceTimings{Anchor: timingAnchor}}
	defer func() { result.Trace = timings.snapshot() }()
	rawURL, err := p.endpoints.LatencyURL(source, host)
	if err != nil {
		result.Err = err
		return result
	}
	ctx, cancel := context.WithTimeout(parent, p.requestTimeout)
	defer cancel()
	start := time.Now().UTC()
	result.RequestStart = start
	recordTime := func(field **time.Time) {
		timings.mu.Lock()
		*field = timePointer(time.Now().UTC())
		timings.mu.Unlock()
	}
	trace := &httptrace.ClientTrace{
		GetConn:           func(string) { recordTime(&timings.GetConn) },
		DNSStart:          func(httptrace.DNSStartInfo) { recordTime(&timings.DNSStart) },
		DNSDone:           func(httptrace.DNSDoneInfo) { recordTime(&timings.DNSDone) },
		ConnectStart:      func(_, _ string) { recordTime(&timings.ConnectStart) },
		ConnectDone:       func(_, _ string, _ error) { recordTime(&timings.ConnectDone) },
		TLSHandshakeStart: func() { recordTime(&timings.TLSStart) },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { recordTime(&timings.TLSDone) },
		WroteRequest:      func(httptrace.WroteRequestInfo) { recordTime(&timings.WroteRequest) },
		GotFirstResponseByte: func() {
			timings.mu.Lock()
			if timings.FirstResponseByte == nil {
				timings.FirstResponseByte = timePointer(time.Now().UTC())
			}
			timings.mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			timings.mu.Lock()
			timings.Reused = info.Reused
			timings.WasIdle = info.WasIdle
			timings.mu.Unlock()
		},
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, rawURL, nil)
	if err != nil {
		result.Err = err
		return result
	}
	req.Header.Set("Cache-Control", "no-cache")
	response, err := p.client.Do(req)
	result.DurationMS = float64(time.Since(start)) / float64(time.Millisecond)
	if err != nil {
		result.Err = err
		return result
	}
	result.Status = response.StatusCode
	result.Protocol = response.Proto
	result.ServerTiming = strings.Join(response.Header.Values("Server-Timing"), ", ")
	cacheHeader := "X-Cache"
	if source == sourceCloudflare {
		cacheHeader = "CF-Cache-Status"
	}
	result.CacheStatus = strings.Join(response.Header.Values(cacheHeader), ", ")
	if result.Status < 200 || result.Status >= 300 {
		result.Err = latencyStatusError(result.Status)
		_ = response.Body.Close()
		return result
	}

	first := timings.snapshot().FirstResponseByte
	if first == nil {
		result.Err = fmt.Errorf("missing first-response-byte trace")
		_ = response.Body.Close()
		return result
	}
	ttfb := float64(first.Sub(start)) / float64(time.Millisecond)
	// Latency bodies are bounded; throughput accounting never includes them.
	n, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, (1<<20)+1))
	closeErr := response.Body.Close()
	result.DurationMS = float64(time.Since(start)) / float64(time.Millisecond)
	if readErr != nil {
		result.Err = readErr
		return result
	}
	if closeErr != nil {
		result.Err = closeErr
		return result
	}
	if n > 1<<20 {
		result.Err = fmt.Errorf("latency response exceeds 1 MiB")
		return result
	}
	if source == sourceCloudflare {
		duration, ok := parseServerTiming(result.ServerTiming)
		if !ok {
			return result
		}
		result.ValueMS = ttfb - duration
	} else {
		result.ValueMS = ttfb
	}
	if !finite(result.ValueMS) || math.IsNaN(result.ValueMS) {
		return result
	}
	result.Valid = true
	return result
}

func trimmedHeaderValue(value string) string {
	return strings.TrimSpace(value)
}
