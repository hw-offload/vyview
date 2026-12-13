package cloudflare

import (
	"time"
)

type TraceEvent struct {
	Name       string     `json:"name"`
	At         time.Time  `json:"at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	DurationMS *float64   `json:"duration_ms,omitempty"`
	Reused     bool       `json:"reused,omitempty"`
	WasIdle    bool       `json:"was_idle,omitempty"`
	Code       int        `json:"code,omitempty"`
}

type TimingSemantics struct {
	Semantics                   string `json:"semantics"`
	RequestStartProxy           string `json:"request_start_proxy"`
	FinalHeadersProxy           string `json:"final_headers_proxy"`
	ResponseEndProxy            string `json:"response_end_proxy"`
	ServerTimeDeltaStatus       string `json:"server_time_delta_status"`
	BrowserResourceTimingParity bool   `json:"browser_resource_timing_parity"`
	BandwidthPercentile         string `json:"bandwidth_percentile"`
}

type Sample struct {
	RunID                  string       `json:"run_id"`
	Phase                  int          `json:"phase"`
	Direction              Direction    `json:"direction"`
	SampleIndex            int          `json:"sample_index"`
	Attempt                int          `json:"attempt"`
	Bytes                  uint64       `json:"bytes_requested"`
	ObservedBytes          uint64       `json:"bytes_observed"`
	Parallel               int          `json:"parallel"`
	TargetIndex            int          `json:"target_index"`
	TargetIndices          []int        `json:"target_indices,omitempty"`
	Protocol               string       `json:"protocol,omitempty"`
	MemberProtocols        []string     `json:"member_protocols,omitempty"`
	ConnectionReused       bool         `json:"connection_reused,omitempty"`
	MeasTime               time.Time    `json:"meas_time"`
	RequestStart           *time.Time   `json:"request_start,omitempty"`
	ResponseStart          *time.Time   `json:"response_start,omitempty"`
	FinalHeaders           *time.Time   `json:"final_headers,omitempty"`
	ResponseEnd            *time.Time   `json:"response_end,omitempty"`
	TTFBMS                 *float64     `json:"ttfb_ms,omitempty"`
	DurationMS             *float64     `json:"duration_ms,omitempty"`
	PingMS                 *float64     `json:"ping_ms,omitempty"`
	PayloadDownloadTimeMS  *float64     `json:"payload_download_time_ms,omitempty"`
	ServerTimeMS           float64      `json:"server_time_ms"`
	ServerAdjustmentMS     *float64     `json:"server_adjustment_ms,omitempty"`
	TransferSize           *uint64      `json:"transfer_size"`
	PayloadBPS             *float64     `json:"payload_bps,omitempty"`
	BrowserLikeAdjustedBPS *float64     `json:"browser_like_adjusted_bps,omitempty"`
	Loaded                 bool         `json:"loaded,omitempty"`
	During                 string       `json:"during,omitempty"`
	DiscardReason          string       `json:"discard_reason,omitempty"`
	TraceEvents            []TraceEvent `json:"trace_events,omitempty"`

	BucketBytes    uint64 `json:"bucket_bytes,omitempty"`
	BucketPhase    int    `json:"bucket_phase,omitempty"`
	BucketParallel int    `json:"bucket_parallel,omitempty"`
}

type Error struct {
	Time       time.Time `json:"time"`
	Code       string    `json:"code"`
	Message    string    `json:"message"`
	Phase      int       `json:"phase,omitempty"`
	Direction  Direction `json:"direction,omitempty"`
	Status     int       `json:"status,omitempty"`
	RetryAfter string    `json:"retry_after,omitempty"`
	Terminal   bool      `json:"terminal"`
}

type ExecutedPhase struct {
	Order           int       `json:"order"`
	Type            Direction `json:"type"`
	BytesPerRequest uint64    `json:"bytes_per_request"`
	PlannedCount    int       `json:"planned_count"`
	Parallel        int       `json:"parallel"`
	Started         int       `json:"started"`
	Usable          int       `json:"usable"`
	Status          string    `json:"status"`
	StopReason      string    `json:"stop_reason,omitempty"`
}

type ScheduleResult struct {
	Name                 string          `json:"name"`
	OfficialParity       bool            `json:"official_parity"`
	Modified             bool            `json:"modified"`
	Selected             []Measurement   `json:"selected"`
	Executed             []ExecutedPhase `json:"executed"`
	NominalDownloadBytes uint64          `json:"nominal_download_bytes"`
	NominalUploadBytes   uint64          `json:"nominal_upload_bytes"`
	NominalTotalBytes    uint64          `json:"nominal_total_bytes"`
	IdleProbes           int             `json:"idle_probes"`
	DownloadRequests     int             `json:"download_requests"`
	UploadRequests       int             `json:"upload_requests"`
}

type BudgetResult struct {
	MaxTotalBytes                uint64 `json:"max_total_bytes"`
	AttemptedReservationBytes    uint64 `json:"attempted_reservation_bytes"`
	RemainingLocalAllowanceBytes uint64 `json:"remaining_local_allowance_bytes"`
	ObservedDownloadPayloadBytes uint64 `json:"observed_download_payload_bytes"`
	ObservedUploadPayloadBytes   uint64 `json:"observed_upload_payload_bytes"`
	HTTPOverheadIncluded         bool   `json:"http_overhead_included"`
}

type LatencySummary struct {
	P50MS       *float64 `json:"p50_ms"`
	JitterMS    *float64 `json:"jitter_ms"`
	SampleCount int      `json:"sample_count"`
}

type DirectionSummary struct {
	PayloadP90BPS             *float64 `json:"payload_p90_bps"`
	BrowserLikeAdjustedP90BPS *float64 `json:"browser_like_adjusted_p90_bps"`
	LoadedP50MS               *float64 `json:"loaded_p50_ms"`
	LoadedJitterMS            *float64 `json:"loaded_jitter_ms"`
	SampleCount               int      `json:"sample_count"`
}

type Summary struct {
	Latency                 LatencySummary    `json:"latency"`
	Download                *DirectionSummary `json:"download,omitempty"`
	Upload                  *DirectionSummary `json:"upload,omitempty"`
	LoadedLatencyIncreaseMS *float64          `json:"loaded_latency_increase_ms,omitempty"`
	TotalDurationMS         float64           `json:"total_duration_ms"`
}

type RawSampleSummary struct {
	IdlePingMS           []float64 `json:"idle_ping_ms"`
	Download             []Sample  `json:"download"`
	Upload               []Sample  `json:"upload"`
	LoadedDownloadPingMS []float64 `json:"loaded_download_ping_ms"`
	LoadedUploadPingMS   []float64 `json:"loaded_upload_ping_ms"`
}

// PacketLossResult retains the public result shape for explicitly unsupported
// packet loss; the standard core intentionally has no measurement abstraction.
type PacketLossResult struct {
	TotalMessages   int     `json:"total_messages"`
	NumMessagesSent int     `json:"num_messages_sent"`
	LostMessages    []int   `json:"lost_messages"`
	PacketLoss      float64 `json:"packet_loss"`
}

type AIMScore struct {
	Points              int    `json:"points"`
	ClassificationIndex int    `json:"classification_idx"`
	ClassificationName  string `json:"classification_name"`
}

type AIMResult struct {
	Experiences     map[string]AIMScore `json:"experiences"`
	BandwidthSeries string              `json:"bandwidth_series"`
	PacketLossInput string              `json:"packet_loss_input"`
}

type Metadata struct {
	Source         string `json:"source"`
	Hostname       string `json:"hostname,omitempty"`
	HTTPProtocol   string `json:"http_protocol,omitempty"`
	ASN            int64  `json:"asn,omitempty"`
	ASOrganization string `json:"as_organization,omitempty"`
	Country        string `json:"country,omitempty"`
	ColoIATA       string `json:"colo_iata,omitempty"`
	Redacted       bool   `json:"redacted"`
}

type Stop struct {
	Reason     string            `json:"reason"`
	Partial    bool              `json:"partial"`
	Directions map[string]string `json:"directions,omitempty"`
}

type Telemetry struct {
	MeasurementLog bool `json:"measurement_log"`
	ResultUpload   bool `json:"result_upload"`
}

type Result struct {
	SchemaVersion    string            `json:"schema_version"`
	Profile          string            `json:"profile"`
	Version          string            `json:"version"`
	EngineCommit     string            `json:"engine_commit"`
	Mode             string            `json:"mode"`
	RunID            string            `json:"run_id"`
	Status           string            `json:"status"`
	StartedAt        time.Time         `json:"started_at"`
	FinishedAt       time.Time         `json:"finished_at"`
	ActualProtocols  []string          `json:"actual_protocols"`
	Timing           TimingSemantics   `json:"timing"`
	Schedule         ScheduleResult    `json:"schedule"`
	Budgets          BudgetResult      `json:"budgets"`
	RequestTimeoutMS int64             `json:"request_timeout_ms"`
	MaxDurationMS    int64             `json:"max_duration_ms,omitempty"`
	Samples          []Sample          `json:"samples"`
	Summary          Summary           `json:"summary"`
	RawSampleSummary RawSampleSummary  `json:"raw_sample_summary"`
	PacketLoss       *PacketLossResult `json:"packet_loss"`
	PacketLossStatus string            `json:"packet_loss_status"`
	AIM              *AIMResult        `json:"aim"`
	Metadata         *Metadata         `json:"metadata"`
	Errors           []Error           `json:"errors"`
	Stop             Stop              `json:"stop"`
	Telemetry        Telemetry         `json:"telemetry"`

	terminalErr error `json:"-"`
}

func defaultTimingSemantics() TimingSemantics {
	return TimingSemantics{
		Semantics:                   "go_httptrace_application_observed",
		RequestStartProxy:           "WroteHeaders",
		FinalHeadersProxy:           "ClientDoReturn",
		ResponseEndProxy:            "BodyEOFAndClose",
		ServerTimeDeltaStatus:       "disabled_go_boundary",
		BrowserResourceTimingParity: false,
		BandwidthPercentile:         "browser_like_adjusted_bps_p90",
	}
}
