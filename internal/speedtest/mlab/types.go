package mlab

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/m-lab/ndt7-client-go"
)

const (
	defaultBuildVersion        = "dev"
	schemaVersion              = "1.0"
	protocolVersion            = "0.11.0"
	archivalVersion            = "0.3.0"
	defaultNDT7ClientGoVersion = "0.10.1"
	applicationName            = "vyview"
	defaultTimeout             = 55 * time.Second
	sharedLocateEndpoint       = "https://locate.measurementlab.net/v2/nearest/ndt/ndt7"
	priorityLocateBase         = "https://locate.measurementlab.net/v2/priority/nearest/"
	privacyPolicyURL           = "https://www.measurementlab.net/privacy/"
	acceptableUseURL           = "https://www.measurementlab.net/aup/"
)

var (
	ndt7ClientGoVersion    = detectNDT7ClientGoVersion()
	ndt7WireLibraryVersion = parseNDT7WireLibraryVersion(ndt7.MakeUserAgent("", ""))
)

func detectNDT7ClientGoVersion() string {
	info, ok := debug.ReadBuildInfo()
	return detectNDT7ClientGoVersionFromBuildInfo(info, ok)
}

func detectNDT7ClientGoVersionFromBuildInfo(info *debug.BuildInfo, ok bool) string {
	if !ok || info == nil {
		return defaultNDT7ClientGoVersion
	}
	for _, dep := range info.Deps {
		if dep == nil || dep.Path != "github.com/m-lab/ndt7-client-go" {
			continue
		}
		version := dep.Version
		if dep.Replace != nil {
			version = dep.Replace.Version
		}
		version = strings.TrimSpace(version)
		if version == "" || version == "(devel)" {
			return defaultNDT7ClientGoVersion
		}
		return strings.TrimPrefix(version, "v")
	}
	return defaultNDT7ClientGoVersion
}

func parseNDT7WireLibraryVersion(userAgent string) string {
	const prefix = "ndt7-client-go/"
	for _, field := range strings.Fields(userAgent) {
		if version, ok := strings.CutPrefix(field, prefix); ok && version != "" {
			return version
		}
	}
	return ndt7ClientGoVersion
}

// Protocol describes the immutable wire profile used by this provider.
type Protocol struct {
	Name           string `json:"name"`
	SpecVersion    string `json:"spec_version"`
	ArchivalFormat string `json:"archival_format_version"`
	Transport      string `json:"transport"`
	Subprotocol    string `json:"subprotocol"`
}

// Client identifies public application and library metadata, never a user or device.
type Client struct {
	Name                string `json:"name"`
	Version             string `json:"version"`
	GoVersion           string `json:"go_version"`
	NDT7ClientGoVersion string `json:"ndt7_client_go_version"`
}

// Filters contains coarse Locate selectors. Precise location is deliberately unsupported.
type Filters struct {
	Country     string   `json:"country,omitempty"`
	Region      string   `json:"region,omitempty"`
	Sites       []string `json:"sites,omitempty"`
	Org         string   `json:"org,omitempty"`
	MachineType string   `json:"machine_type,omitempty"`
}

// Candidate is safe Locate metadata. Signed service URLs and access tokens are excluded.
type Candidate struct {
	Machine  string `json:"machine,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	City     string `json:"city,omitempty"`
	Country  string `json:"country,omitempty"`
}

// Discovery describes the discovery mode and redacted candidate metadata.
type Discovery struct {
	Mode         string          `json:"mode"`
	Endpoint     string          `json:"endpoint"`
	Filters      Filters         `json:"filters,omitempty"`
	Candidates   []Candidate     `json:"candidates,omitempty"`
	Selected     *Candidate      `json:"selected,omitempty"`
	NextRequest  *LocateSchedule `json:"next_request,omitempty"`
	SignedURLs   string          `json:"signed_urls"`
	AccessTokens string          `json:"access_tokens"`
}

// Direction uses pointers for unavailable metrics; missing measurements are never zeroed.
type Direction struct {
	Status                  string   `json:"status"`
	UUID                    *string  `json:"uuid"`
	ThroughputMbps          *float64 `json:"throughput_mbps"`
	ThroughputUnit          string   `json:"throughput_unit"`
	ThroughputSource        string   `json:"throughput_source"`
	MeasurementPlane        string   `json:"measurement_plane"`
	ElapsedUS               *int64   `json:"elapsed_us"`
	Bytes                   *int64   `json:"bytes"`
	MinRTTMs                *float64 `json:"min_rtt_ms"`
	SmoothedRTTMs           *float64 `json:"smoothed_rtt_ms"`
	RetransmissionPercent   *float64 `json:"retransmission_percent"`
	ServerBytesAcked        *int64   `json:"server_bytes_acked"`
	ServerDiagnosticMbps    *float64 `json:"server_diagnostic_mbps"`
	BytesSent               *int64   `json:"bytes_sent"`
	BytesRetrans            *int64   `json:"bytes_retrans"`
	ClientApplicationMbps   *float64 `json:"client_application_mbps,omitempty"`
	ClientApplicationSource string   `json:"client_application_source,omitempty"`
}

// PacketLoss makes the unsupported metric explicit.
type PacketLoss struct {
	Supported bool     `json:"supported"`
	Value     *float64 `json:"value"`
}

// Publication describes remote public retention, not local output behavior.
type Publication struct {
	RawDataPublic               bool    `json:"raw_data_public"`
	License                     string  `json:"license"`
	Retention                   string  `json:"retention"`
	ExpectedArchiveAvailability string  `json:"expected_archive_availability"`
	ResultURL                   *string `json:"result_url"`
	ResultURLStatus             string  `json:"result_url_status"`
}

// Issue is a sanitized structured error.
type Issue struct {
	Code       string `json:"code"`
	Direction  string `json:"direction,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Message    string `json:"message"`
}

// Result is the provider's final self-describing aggregate.
type Result struct {
	SchemaVersion string                `json:"schema_version"`
	Profile       string                `json:"profile"`
	Provider      string                `json:"provider"`
	Status        string                `json:"status"`
	Protocol      Protocol              `json:"protocol"`
	Client        Client                `json:"client"`
	Discovery     Discovery             `json:"discovery"`
	StartedAt     time.Time             `json:"started_at"`
	EndedAt       time.Time             `json:"ended_at"`
	Directions    map[string]*Direction `json:"directions"`
	PacketLoss    PacketLoss            `json:"packet_loss"`
	Publication   Publication           `json:"publication"`
	Warnings      []string              `json:"warnings"`
	Errors        []Issue               `json:"errors"`
}

func newResult(started time.Time, discovery Discovery, version string) *Result {
	return &Result{
		SchemaVersion: schemaVersion,
		Profile:       "default",
		Provider:      "mlab",
		Status:        "running",
		Protocol: Protocol{
			Name:           "ndt7",
			SpecVersion:    protocolVersion,
			ArchivalFormat: archivalVersion,
			Transport:      "wss",
			Subprotocol:    "net.measurementlab.ndt.v7",
		},
		Client: Client{
			Name:                applicationName,
			Version:             version,
			GoVersion:           runtime.Version(),
			NDT7ClientGoVersion: ndt7ClientGoVersion,
		},
		Discovery:  discovery,
		StartedAt:  started.UTC(),
		Directions: make(map[string]*Direction),
		PacketLoss: PacketLoss{Supported: false, Value: nil},
		Publication: Publication{
			RawDataPublic:               true,
			License:                     "CC0",
			Retention:                   "indefinite",
			ExpectedArchiveAvailability: "approximately_24_hours",
			ResultURL:                   nil,
			ResultURLStatus:             "unsupported",
		},
		Warnings: []string{},
		Errors:   []Issue{},
	}
}

// ExitError carries the provider exit contract without printing secrets.
type ExitError struct {
	code int
	err  error
}

func (e *ExitError) Error() string { return Redact(e.err.Error()) }
func (e *ExitError) Unwrap() error { return e.err }

// Code returns the specified M-Lab provider process status.
func (e *ExitError) Code() int { return e.code }

// ExitCode allows an embedding application to honor the provider exit contract.
func (e *ExitError) ExitCode() int { return e.code }

func exitError(code int, format string, args ...any) *ExitError {
	return &ExitError{code: code, err: fmt.Errorf(format, args...)}
}
