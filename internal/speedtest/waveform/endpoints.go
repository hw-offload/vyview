package waveform

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
)

// EndpointMap contains the complete fixed production endpoint map. Its fields
// are replaceable by in-package tests so no custom-server production flag is
// needed.
type EndpointMap struct {
	WebBase            string
	CloudflareTransfer string
	WaveformTransfer   [6]string
	CloudflareLatency  [6]string
	FastlyLatency      [6]string
}

// DefaultEndpoints returns the exact active production routes for this profile.
func DefaultEndpoints() EndpointMap {
	e := EndpointMap{
		WebBase:            webBaseURL,
		CloudflareTransfer: "https://speed.cloudflare.com",
	}
	for i := 0; i < 6; i++ {
		e.WaveformTransfer[i] = fmt.Sprintf("https://ping-cf-%d.waveform.com", i)
		e.CloudflareLatency[i] = fmt.Sprintf("https://latency-c%d.waveform.com", i)
		e.FastlyLatency[i] = fmt.Sprintf("https://waveform-speedtest-%d.global.ssl.fastly.net", i)
	}
	return e
}

// Validate checks injected or production endpoint syntax without network I/O.
func (e EndpointMap) Validate() error {
	if _, err := url.ParseRequestURI(e.WebBase); err != nil {
		return fmt.Errorf("web base: %w", err)
	}
	hosts := []string{e.CloudflareTransfer}
	hosts = append(hosts, e.WaveformTransfer[:]...)
	hosts = append(hosts, e.CloudflareLatency[:]...)
	hosts = append(hosts, e.FastlyLatency[:]...)
	for _, raw := range hosts {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("invalid endpoint %q", raw)
		}
	}
	return nil
}

// TransferURL constructs one exact throughput route. N is rounded only here.
func (e EndpointMap) TransferURL(d direction, stream int, block float64, id uint64) (string, int64, error) {
	if stream < 0 || stream >= 12 {
		return "", 0, fmt.Errorf("stream %d outside 0..11", stream)
	}
	if math.IsNaN(block) || math.IsInf(block, 0) || block < 0 || block > math.MaxInt64 {
		return "", 0, fmt.Errorf("invalid block size %v", block)
	}
	n := int64(math.Round(block))
	base := e.CloudflareTransfer
	path := "/__down"
	if stream >= 6 {
		base = e.WaveformTransfer[stream-6]
		path = "/down"
	}
	if d == upload {
		if stream < 6 {
			path = "/__up"
		} else {
			path = "/up"
		}
		return normalizeHost(base) + path, n, nil
	}
	return normalizeHost(base) + path + "?bytes=" + strconv.FormatInt(n, 10) + "&uuid=" + strconv.FormatUint(id, 10), n, nil
}

// LatencyURL constructs an active latency route; throughput UUIDs are absent.
func (e EndpointMap) LatencyURL(source latencySource, host int) (string, error) {
	if host < 0 || host >= 6 {
		return "", fmt.Errorf("latency host %d outside 0..5", host)
	}
	switch source {
	case sourceCloudflare:
		return normalizeHost(e.CloudflareLatency[host]) + "/down?bytes=0", nil
	case sourceFastly:
		return normalizeHost(e.FastlyLatency[host]) + "/", nil
	default:
		return "", fmt.Errorf("source %q has no direct latency route", source)
	}
}

// SameOriginURL resolves the private same-origin routes independently of the
// /tools/bufferbloat path prefix.
func (e EndpointMap) SameOriginURL(path string) (string, error) {
	u, err := url.Parse(e.WebBase)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid web base %q", e.WebBase)
	}
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// ShareURL creates the observed browser share URL only after ID validation.
func (e EndpointMap) ShareURL(id string) string {
	return e.WebBase + "?test-id=" + url.QueryEscape(id)
}

type requestCounter struct{ value atomic.Uint64 }

func (c *requestCounter) Next() uint64 { return c.value.Add(1) }

func endpointHost(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	if i := strings.Index(raw, "/"); i >= 0 {
		return raw[:i]
	}
	return raw
}
