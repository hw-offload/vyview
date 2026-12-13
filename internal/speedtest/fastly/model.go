package fastly

import "time"

// Coordinates are WGS 84 degrees.
type Coordinates struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// POP describes only the serving POP from one metadata response.
type POP struct {
	Code        string       `json:"code"`
	Name        string       `json:"name"`
	Group       string       `json:"group"`
	Coordinates *Coordinates `json:"coordinates"`
}

// MetaResponse is the native HowFastly metadata schema.
type MetaResponse struct {
	IP          string       `json:"ip"`
	ASN         uint32       `json:"asn"`
	Org         string       `json:"org"`
	City        string       `json:"city"`
	Country     string       `json:"country"`
	Coordinates *Coordinates `json:"coordinates"`
	POP         POP          `json:"pop"`
	Protocol    string       `json:"protocol"`
	Version     string       `json:"version"`
	Cargo       string       `json:"cargo"`
	Store       string       `json:"store,omitempty"`
}

func (m MetaResponse) redacted() MetaResponse {
	m.IP = ""
	m.ASN = 0
	m.Org = ""
	m.City = ""
	m.Country = ""
	m.Coordinates = nil
	m.Store = ""
	return m
}

// LatencySummary contains corrected HTTP request milliseconds.
type LatencySummary struct {
	Min    float64 `json:"min"`
	Avg    float64 `json:"avg"`
	Median float64 `json:"median"`
	Jitter float64 `json:"jitter"`
}

// SizeSummary is native-compatible per-size output.
type SizeSummary struct {
	Bytes   uint64   `json:"bytes"`
	Samples int      `json:"samples"`
	Median  *float64 `json:"median"`
	Skipped bool     `json:"skipped"`
}

// DirectionSummary retains native paths and adds successful active time.
type DirectionSummary struct {
	P90      *float64        `json:"p90"`
	ActiveMS float64         `json:"active_ms"`
	Sizes    []SizeSummary   `json:"sizes"`
	Loaded   *LatencySummary `json:"loaded"`
}

// ResultError is deliberately sanitized; raw URLs and metadata are never copied.
type ResultError struct {
	Phase     string `json:"phase"`
	Operation string `json:"operation"`
	Kind      string `json:"kind"`
	Message   string `json:"message"`
}

func (e *ResultError) Error() string {
	return e.Message
}

// Stop describes native completion or the exact local hardening stop.
type Stop struct {
	Reason             string  `json:"reason"`
	HardeningTriggered bool    `json:"hardening_triggered"`
	Phase              *string `json:"phase"`
	Direction          string  `json:"direction,omitempty"`
	Bytes              uint64  `json:"bytes,omitempty"`
	ElapsedMS          float64 `json:"elapsed_ms"`
	ActiveMS           float64 `json:"active_ms"`
}

// ByteCounters partition payload accounting by direction.
type ByteCounters struct {
	Download uint64 `json:"download"`
	Upload   uint64 `json:"upload"`
	Combined uint64 `json:"combined"`
}

// TransferCounters count selected, successful, and failed whole requests.
type TransferCounters struct {
	Planned   int `json:"planned"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
}

// PingCounters separate unloaded and direction-loaded attempts.
type PingCounters struct {
	UnloadedSent      int `json:"unloaded_sent"`
	UnloadedSucceeded int `json:"unloaded_succeeded"`
	UnloadedFailed    int `json:"unloaded_failed"`
	LoadedSent        int `json:"loaded_sent"`
	LoadedSucceeded   int `json:"loaded_succeeded"`
	LoadedFailed      int `json:"loaded_failed"`
}

// Counters contains all planned, reserved, and actually transferred payload counts.
type Counters struct {
	PlannedBytes   ByteCounters     `json:"planned_bytes"`
	AttemptedBytes ByteCounters     `json:"attempted_bytes"`
	ActualBytes    ByteCounters     `json:"actual_bytes"`
	Transfers      TransferCounters `json:"transfers"`
	Pings          PingCounters     `json:"pings"`
}

// Privacy records explicit metadata retention or redaction.
type Privacy struct {
	ClientMetadata string   `json:"client_metadata"`
	Redactions     []string `json:"redactions"`
}

// Result is the self-describing envelope with native-compatible nested paths.
type Result struct {
	SchemaVersion    string            `json:"schema_version"`
	Profile          string            `json:"profile"`
	Provider         string            `json:"provider"`
	NetspeedVersion  string            `json:"netspeed_version"`
	UpstreamRelease  string            `json:"upstream_release"`
	UpstreamCommit   string            `json:"upstream_commit"`
	Status           string            `json:"status"`
	StartedAt        time.Time         `json:"started_at"`
	FinishedAt       time.Time         `json:"finished_at"`
	DurationMS       float64           `json:"duration_ms"`
	Config           ResultConfig      `json:"config"`
	Stop             Stop              `json:"stop"`
	Error            *ResultError      `json:"error"`
	Canceled         bool              `json:"canceled"`
	Counters         Counters          `json:"counters"`
	Privacy          Privacy           `json:"privacy"`
	PacketLoss       any               `json:"packet_loss"`
	PacketLossStatus string            `json:"packet_loss_status"`
	Meta             *MetaResponse     `json:"meta"`
	Latency          *LatencySummary   `json:"latency"`
	Download         *DirectionSummary `json:"download"`
	Upload           *DirectionSummary `json:"upload"`
}

// ResultConfig describes the actual selected schedule and all independent limits.
type ResultConfig struct {
	BaseURL               string     `json:"base_url"`
	Directions            []string   `json:"directions"`
	Iterations            *int       `json:"iterations"`
	LatencySamples        int        `json:"latency_samples"`
	MaxPayloadSize        uint64     `json:"max_payload_size"`
	TimeBudgetSecs        float64    `json:"time_budget_secs"`
	TimeoutSecs           float64    `json:"timeout_secs"`
	MaxDurationSecs       float64    `json:"max_duration_secs"`
	MaxTotalBytes         uint64     `json:"max_total_bytes"`
	MaxFailures           int        `json:"max_failures"`
	Download              []SizePlan `json:"download"`
	Upload                []SizePlan `json:"upload"`
	HTTPVersion           string     `json:"http_version"`
	IPVersion             string     `json:"ip_version"`
	SourceIPSet           bool       `json:"source_ip_set"`
	Interface             string     `json:"interface,omitempty"`
	IncludeClientMetadata bool       `json:"include_client_metadata"`
}

// LatencySample retains one attempt for diagnostics and JSONL/rich CSV.
type LatencySample struct {
	Kind      string       `json:"kind"`
	Direction string       `json:"direction,omitempty"`
	Index     int          `json:"index"`
	LatencyMS *float64     `json:"latency_ms"`
	ElapsedMS float64      `json:"elapsed_ms"`
	AppMS     float64      `json:"app_ms"`
	Error     *ResultError `json:"error,omitempty"`
}

// TransferSample records a whole-request measurement or rejected attempt.
type TransferSample struct {
	Direction   string       `json:"direction"`
	Bytes       uint64       `json:"bytes"`
	Index       int          `json:"index"`
	Status      string       `json:"status"`
	ActualBytes uint64       `json:"actual_bytes"`
	ElapsedMS   float64      `json:"elapsed_ms"`
	AppMS       float64      `json:"app_ms"`
	Mbps        *float64     `json:"mbps"`
	Error       *ResultError `json:"error,omitempty"`
	cause       error
}
