package waveform

import (
	"encoding/json"
	"time"
)

// LatencyPair is [measurement milliseconds, request-start epoch milliseconds].
type LatencyPair [2]float64

// BytePair is [completion epoch milliseconds, cumulative bytes].
type BytePair [2]int64

// TraceTimings preserves the Go timing approximation without claiming browser
// Resource Timing equivalence.
type TraceTimings struct {
	Anchor            string     `json:"anchor"`
	GetConn           *time.Time `json:"get_conn,omitempty"`
	DNSStart          *time.Time `json:"dns_start,omitempty"`
	DNSDone           *time.Time `json:"dns_done,omitempty"`
	ConnectStart      *time.Time `json:"connect_start,omitempty"`
	ConnectDone       *time.Time `json:"connect_done,omitempty"`
	TLSStart          *time.Time `json:"tls_start,omitempty"`
	TLSDone           *time.Time `json:"tls_done,omitempty"`
	WroteRequest      *time.Time `json:"wrote_request,omitempty"`
	FirstResponseByte *time.Time `json:"first_response_byte,omitempty"`
	Reused            bool       `json:"reused"`
	WasIdle           bool       `json:"was_idle"`
}

// TransferRecord separates requested compatibility bytes from actual payload
// observed on request and response body streams.
type TransferRecord struct {
	Phase                string    `json:"phase"`
	Operation            string    `json:"operation"`
	Direction            direction `json:"direction"`
	Stream               int       `json:"stream"`
	Host                 string    `json:"host"`
	RequestUUID          *uint64   `json:"request_uuid,omitempty"`
	RequestedBytes       int64     `json:"requested_bytes"`
	ActualDownloadBytes  int64     `json:"actual_download_bytes"`
	ActualUploadBytes    int64     `json:"actual_upload_bytes"`
	StartedAt            time.Time `json:"started_at"`
	CompletedAt          time.Time `json:"completed_at"`
	DurationMS           float64   `json:"duration_ms"`
	Status               int       `json:"status"`
	Protocol             string    `json:"protocol"`
	RequestContentType   string    `json:"request_content_type"`
	RequestContentLength int64     `json:"request_content_length"`
	Error                string    `json:"error,omitempty"`
}

// ErrorRecord is sanitized and does not include response bodies or headers.
type ErrorRecord struct {
	Timestamp time.Time `json:"timestamp"`
	Phase     string    `json:"phase,omitempty"`
	Operation string    `json:"operation"`
	Stream    *int      `json:"stream,omitempty"`
	Host      string    `json:"host,omitempty"`
	Attempt   int       `json:"attempt,omitempty"`
	Class     string    `json:"class"`
	Message   string    `json:"message"`
	Severity  string    `json:"severity"`
}

// StopSnapshot records the phase-stop state.
type StopSnapshot struct {
	At                 time.Time `json:"at"`
	ElapsedMS          float64   `json:"elapsed_ms"`
	ActiveWorkers      int       `json:"active_workers"`
	InFlightRequests   int       `json:"in_flight_requests"`
	ActualPayloadBytes int64     `json:"actual_payload_bytes"`
	// RequestedReserved is planned/compat state, not observed payload.
	RequestedReserved int64 `json:"requested_bytes_reserved"`
}

// EstimationIteration makes every adaptive branch inspectable.
type EstimationIteration struct {
	Iteration          int     `json:"iteration"`
	Streams            int     `json:"streams"`
	TargetMS           float64 `json:"target_ms"`
	UpdateMS           float64 `json:"update_ms"`
	Ratio              float64 `json:"ratio"`
	ProposedBlock      float64 `json:"proposed_block"`
	RoundedBlock       int64   `json:"rounded_block"`
	WallDurationMS     float64 `json:"wall_duration_ms,omitempty"`
	AdjustedDurationMS float64 `json:"adjusted_duration_ms,omitempty"`
	Branch             string  `json:"branch"`
}

// ResizeRecord describes one ten-completion active resize batch.
type ResizeRecord struct {
	Completed      int64   `json:"completed"`
	MeanDurationMS float64 `json:"mean_duration_ms"`
	DesiredMS      float64 `json:"desired_ms"`
	Multiplier     float64 `json:"multiplier"`
	PreviousBlock  float64 `json:"previous_block"`
	Block          float64 `json:"block"`
	UpdateMS       float64 `json:"update_ms"`
	Streams        int     `json:"streams"`
	Error          string  `json:"error,omitempty"`
}

// AdaptiveDiagnostics contains baseline, estimation, and active resizes.
type AdaptiveDiagnostics struct {
	ZeroTimeMS        float64               `json:"zero_time_ms"`
	BaselineDurations []float64             `json:"baseline_durations_ms"`
	InitialBlock      float64               `json:"initial_block_bytes"`
	FinalBlock        float64               `json:"final_block_bytes"`
	Streams           int                   `json:"streams"`
	TargetMS          float64               `json:"target_ms"`
	UpdateMS          float64               `json:"update_ms"`
	FinalBranch       string                `json:"final_branch"`
	Iterations        []EstimationIteration `json:"iterations"`
	Resizes           []ResizeRecord        `json:"resizes"`
}

// LatencyRecord preserves transport diagnostics separately from the raw pair
// consumed by the compatibility reducer.
type LatencyRecord struct {
	Host         int          `json:"host"`
	RequestStart time.Time    `json:"request_start"`
	DurationMS   float64      `json:"duration_ms"`
	ValueMS      *float64     `json:"value_ms"`
	Status       int          `json:"status"`
	Protocol     string       `json:"protocol"`
	CacheStatus  string       `json:"cache_status,omitempty"`
	ServerTiming string       `json:"server_timing,omitempty"`
	Trace        TraceTimings `json:"trace"`
	Error        string       `json:"error,omitempty"`
}

// ThroughputEmission associates each rate with the transfer sample that
// triggered it, including the requested/actual cumulative counters.
type ThroughputEmission struct {
	CompletionEpochMS        int64   `json:"completion_epoch_ms"`
	CumulativeRequestedBytes int64   `json:"cumulative_requested_bytes"`
	CumulativeActualBytes    int64   `json:"cumulative_actual_bytes"`
	BitsPerSecond            float64 `json:"bits_per_second"`
}

// PhaseResult retains raw samples, records, timing, and stop provenance.
type PhaseResult struct {
	monotonicStart           time.Time
	Name                     string               `json:"-"`
	Status                   string               `json:"status"`
	StopReason               string               `json:"stop_reason"`
	StartedAt                time.Time            `json:"started_at"`
	MeasurementStartedAt     *time.Time           `json:"measurement_started_at,omitempty"`
	EndedAt                  time.Time            `json:"ended_at"`
	ElapsedMS                float64              `json:"elapsed_ms"`
	Valid                    bool                 `json:"valid"`
	LatencyPairs             []LatencyPair        `json:"latency_pairs"`
	LatencyRequests          []LatencyRecord      `json:"latency_requests"`
	Statistics               *Statistics          `json:"statistics"`
	LatencyIncreaseMS        *float64             `json:"latency_increase_ms,omitempty"`
	RequestedBytePairs       []BytePair           `json:"requested_byte_pairs,omitempty"`
	ActualBytePairs          []BytePair           `json:"actual_byte_pairs,omitempty"`
	EmittedBitsPerSecond     []float64            `json:"emitted_bits_per_second,omitempty"`
	ThroughputEmissions      []ThroughputEmission `json:"throughput_emissions,omitempty"`
	LastEmittedBitsPerSecond *float64             `json:"last_emitted_bits_per_second,omitempty"`
	Adaptive                 *AdaptiveDiagnostics `json:"adaptive,omitempty"`
	Transfers                []TransferRecord     `json:"transfers,omitempty"`
	Stop                     StopSnapshot         `json:"stop"`
}

// SelectionAttempt records warmup and comparison traffic separately from phase
// samples.
type SelectionAttempt struct {
	Kind        string        `json:"kind"`
	Source      latencySource `json:"source"`
	Host        int           `json:"host"`
	Attempt     int           `json:"attempt,omitempty"`
	Round       int           `json:"round,omitempty"`
	DurationMS  float64       `json:"duration_ms"`
	ValueMS     *float64      `json:"value_ms,omitempty"`
	Status      int           `json:"status"`
	CacheStatus string        `json:"cache_status,omitempty"`
	Protocol    string        `json:"protocol,omitempty"`
	Error       string        `json:"error,omitempty"`
}

// WarmupDiagnostics describes fixed warmup bounds and outcomes.
type WarmupDiagnostics struct {
	FastlyMaxAttemptsPerHost int                `json:"fastly_max_attempts_per_host"`
	CloudflareMaxBatches     int                `json:"cloudflare_max_batches"`
	FastlySuccess            bool               `json:"fastly_success"`
	CloudflareSuccess        bool               `json:"cloudflare_success"`
	Attempts                 []SelectionAttempt `json:"attempts"`
}

// ComparisonDiagnostics describes two sequential six-host rounds per source.
type ComparisonDiagnostics struct {
	RoundsPerSource  int                `json:"rounds_per_source"`
	RequestsPerRound int                `json:"requests_per_round"`
	CloudflareMeanMS *float64           `json:"cloudflare_mean_ms"`
	FastlyMeanMS     *float64           `json:"fastly_mean_ms"`
	TieRule          string             `json:"tie_rule"`
	Attempts         []SelectionAttempt `json:"attempts"`
}

// SourceResult identifies selection and parity state.
type SourceResult struct {
	Requested     latencySource          `json:"requested"`
	Selected      latencySource          `json:"selected,omitempty"`
	SelectionMode string                 `json:"selection_mode"`
	Parity        string                 `json:"parity"`
	Warmup        *WarmupDiagnostics     `json:"warmup,omitempty"`
	Comparison    *ComparisonDiagnostics `json:"comparison,omitempty"`
	SteadyHosts   []int                  `json:"steady_hosts"`
}

// Schedule exposes both web constants and effective test-injected timing.
type Schedule struct {
	Phases                       []string `json:"phases"`
	UnloadedAfterFirstValidMS    int64    `json:"unloaded_after_first_valid_ms"`
	LoadedAfterFirstThroughputMS int64    `json:"loaded_after_first_throughput_ms"`
	LatencyIssueIntervalMS       int64    `json:"latency_issue_interval_ms"`
	ThroughputSuppressionMS      int64    `json:"throughput_suppression_ms"`
	ThroughputMinimumSamples     int      `json:"throughput_minimum_samples"`
	InitialStreams               int      `json:"initial_streams"`
	MaximumStreams               int      `json:"maximum_streams"`
	InitialUpdateMS              int64    `json:"initial_update_ms"`
	InitialEffectiveBlockBytes   int64    `json:"initial_effective_block_bytes"`
	GrowthThreshold              float64  `json:"growth_threshold"`
	TransitionAggregateBytes     int64    `json:"transition_aggregate_bytes"`
	BlockCapBytes                int64    `json:"block_cap_bytes"`
	ResizeCompletedRequests      int      `json:"resize_completed_requests"`
	ResizeMultiplierCap          float64  `json:"resize_multiplier_cap"`
	ThroughputReference          string   `json:"throughput_reference"`
}

// Budgets documents local safety policy and the dual payload ledger.
type Budgets struct {
	MaxDurationMS       int64 `json:"max_duration_ms"`
	RequestTimeoutMS    int64 `json:"request_timeout_ms"`
	NoProgressTimeoutMS int64 `json:"no_progress_timeout_ms"`
	MaxTotalBytes       int64 `json:"max_total_bytes"`
	ActualPayloadBytes  int64 `json:"actual_payload_bytes"`
	ActualDownloadBytes int64 `json:"actual_download_bytes"`
	ActualUploadBytes   int64 `json:"actual_upload_bytes"`
	// RequestedBytesReserved is planned/compat state, never actual payload.
	RequestedBytesReserved int64 `json:"requested_bytes_reserved"`
	OverheadIncluded       bool  `json:"overhead_included"`
}

// BufferbloatResult uses unrounded means and the larger directional increase.
type BufferbloatResult struct {
	IdleMeanMS             *float64 `json:"idle_mean_ms"`
	DownloadIncreaseMS     *float64 `json:"download_increase_ms"`
	UploadIncreaseMS       *float64 `json:"upload_increase_ms"`
	SelectedIncreaseMS     *float64 `json:"selected_increase_ms"`
	SelectedDirection      string   `json:"selected_direction,omitempty"`
	Grade                  *string  `json:"grade"`
	GradeUnavailableReason *string  `json:"grade_unavailable_reason"`
}

// MetadataResult makes collection opt-in and explicit.
type MetadataResult struct {
	Included   bool            `json:"included"`
	Fields     []string        `json:"fields,omitempty"`
	SystemInfo *systemMetadata `json:"system_info"`
	GeoIPInfo  json.RawMessage `json:"geoip_info"`
}

// ShareResult is disabled by default and contains no fabricated URL.
type ShareResult struct {
	Requested           bool     `json:"requested"`
	Status              string   `json:"status"`
	DisclosedCategories []string `json:"disclosed_categories,omitempty"`
	ID                  *string  `json:"id"`
	URL                 *string  `json:"url"`
	Error               string   `json:"error,omitempty"`
}

// PhaseSet preserves insertion order through explicit fields.
type PhaseSet struct {
	Unloaded *PhaseResult `json:"unloaded"`
	Downlink *PhaseResult `json:"downlink,omitempty"`
	Uplink   *PhaseResult `json:"uplink,omitempty"`
}

// RunResult is the independent, self-describing local schema.
type RunResult struct {
	Schema            string            `json:"schema"`
	Command           string            `json:"command"`
	Profile           string            `json:"profile"`
	WebVersion        string            `json:"web_version"`
	BufferbloatMethod string            `json:"bufferbloat_method"`
	Status            string            `json:"status"`
	StartedAt         time.Time         `json:"started_at"`
	EndedAt           time.Time         `json:"ended_at"`
	ElapsedMS         float64           `json:"elapsed_ms"`
	Timing            TraceTimings      `json:"timing"`
	Source            SourceResult      `json:"source"`
	Schedule          Schedule          `json:"schedule"`
	Budgets           Budgets           `json:"budgets"`
	Phases            PhaseSet          `json:"phases"`
	BoxPlotScale      *[2]float64       `json:"box_plot_scale"`
	Bufferbloat       BufferbloatResult `json:"bufferbloat"`
	PacketLoss        *float64          `json:"packet_loss"`
	PacketLossStatus  string            `json:"packet_loss_status"`
	Errors            []ErrorRecord     `json:"errors"`
	Metadata          MetadataResult    `json:"metadata"`
	Share             ShareResult       `json:"share"`
}
