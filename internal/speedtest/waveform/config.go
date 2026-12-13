package waveform

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	shared "github.com/mihakralj/vyview/internal/speedtest/output"
)

const (
	defaultMaxDuration    = 5 * time.Minute
	defaultRequestTimeout = 30 * time.Second
	defaultNoProgress     = 30 * time.Second
	defaultMaxTotalBytes  = int64(8 << 30) // actual payload; zero disables the cap
)

type config struct {
	downloadOnly    bool
	uploadOnly      bool
	latencySource   latencySource
	maxDuration     time.Duration
	maxTotalBytes   int64
	requestTimeout  time.Duration
	noProgress      time.Duration
	format          string
	ipVersion       string
	sourceIP        string
	interfaceName   string
	caCertificate   string
	providerVersion string

	endpoints EndpointMap
	timings   scheduleTimings
}

type scheduleTimings struct {
	unloaded         time.Duration
	loaded           time.Duration
	latencyInterval  time.Duration
	throughputFilter time.Duration
	initialUpdate    time.Duration
}

func defaultScheduleTimings() scheduleTimings {
	return scheduleTimings{
		unloaded:         8 * time.Second,
		loaded:           20 * time.Second,
		latencyInterval:  100 * time.Millisecond,
		throughputFilter: 4 * time.Second,
		initialUpdate:    300 * time.Millisecond,
	}
}

func defaultConfig() config {
	return config{
		latencySource:   sourceAuto,
		maxDuration:     defaultMaxDuration,
		maxTotalBytes:   defaultMaxTotalBytes,
		requestTimeout:  defaultRequestTimeout,
		noProgress:      defaultNoProgress,
		format:          "human",
		ipVersion:       "auto",
		providerVersion: defaultProviderVersion,
		endpoints:       DefaultEndpoints(),
		timings:         defaultScheduleTimings(),
	}
}

func (c *config) validate() error {
	if c.downloadOnly && c.uploadOnly {
		return fmt.Errorf("--download-only and --upload-only are mutually exclusive")
	}
	switch c.latencySource {
	case sourceAuto, sourceCloudflare, sourceFastly:
	default:
		return fmt.Errorf("invalid --latency-source %q (want auto, cloudflare, or fastly)", c.latencySource)
	}
	if c.maxDuration <= 0 {
		return fmt.Errorf("--max-duration must be positive")
	}
	if c.maxTotalBytes < 0 {
		return fmt.Errorf("--max-total-bytes must be nonnegative (0 disables the cap)")
	}
	if c.requestTimeout <= 0 {
		return fmt.Errorf("--request-timeout must be positive")
	}
	if c.noProgress <= 0 {
		return fmt.Errorf("no-progress timeout must be positive")
	}
	format, err := shared.ParseFormat(c.format)
	if err != nil || format == shared.TSV {
		return fmt.Errorf("unsupported --format %q (want human, json, json-pretty, jsonl, or csv)", c.format)
	}
	c.format = string(format)
	switch c.ipVersion {
	case "auto", "4", "6":
	default:
		return fmt.Errorf("invalid --ip-version %q (want auto, 4, or 6)", c.ipVersion)
	}
	if c.sourceIP != "" {
		ip := net.ParseIP(c.sourceIP)
		if ip == nil {
			return fmt.Errorf("invalid --source-ip %q", c.sourceIP)
		}
		if c.ipVersion == "4" && ip.To4() == nil {
			return fmt.Errorf("--source-ip %q is not IPv4", c.sourceIP)
		}
		if c.ipVersion == "6" && ip.To4() != nil {
			return fmt.Errorf("--source-ip %q is not IPv6", c.sourceIP)
		}
	}
	if err := c.endpoints.Validate(); err != nil {
		return fmt.Errorf("invalid endpoint configuration: %w", err)
	}
	return nil
}

func (c config) requestedDirections() []direction {
	if c.downloadOnly {
		return []direction{download}
	}
	if c.uploadOnly {
		return []direction{upload}
	}
	return []direction{download, upload}
}

func (c config) httpClient() (*http.Client, error) {
	dialer := &net.Dialer{Timeout: c.requestTimeout, KeepAlive: 30 * time.Second}
	network := "tcp"
	if c.sourceIP != "" {
		ip := net.ParseIP(c.sourceIP)
		dialer.LocalAddr = &net.TCPAddr{IP: ip}
		if ip.To4() != nil {
			network = "tcp4"
		} else {
			network = "tcp6"
		}
	}
	if c.ipVersion == "4" {
		network = "tcp4"
	} else if c.ipVersion == "6" {
		network = "tcp6"
	}
	if c.interfaceName != "" {
		control, err := interfaceControl(c.interfaceName)
		if err != nil {
			return nil, err
		}
		dialer.Control = control
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.caCertificate != "" {
		pem, err := os.ReadFile(c.caCertificate)
		if err != nil {
			return nil, fmt.Errorf("read CA certificate: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("CA certificate %q contains no valid PEM certificates", c.caCertificate)
		}
		tlsConfig.RootCAs = roots
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, address)
		},
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   c.requestTimeout,
		ResponseHeaderTimeout: c.requestTimeout,
		ExpectContinueTimeout: time.Second,
		TLSClientConfig:       tlsConfig,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

type systemMetadata struct {
	ProviderVersion string `json:"provider_version"`
	Profile         string `json:"profile"`
	GoVersion       string `json:"go_version"`
	OS              string `json:"os"`
	Architecture    string `json:"architecture"`
}

func normalizeHost(raw string) string {
	return strings.TrimRight(raw, "/")
}
