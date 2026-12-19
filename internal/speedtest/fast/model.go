package fast

import "time"

type phaseRecord struct {
	Name      string    `json:"name"`
	StartTime time.Time `json:"start_time"`
	EndTime   time.Time `json:"end_time"`
	Status    string    `json:"status"`
}

type workerSummary struct {
	Initial       int `json:"initial"`
	Final         int `json:"final"`
	ConfiguredMin int `json:"configured_min"`
	ConfiguredMax int `json:"configured_max"`
}

type requestSummary struct {
	Started   int64 `json:"started"`
	Completed int64 `json:"completed"`
	Failed    int64 `json:"failed"`
}

type errorRecord struct {
	Phase    string `json:"phase,omitempty"`
	TargetID *int   `json:"target_id,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

type transferResult struct {
	BitsPerSecond     *float64          `json:"bits_per_second"`
	Bytes             *int64            `json:"bytes"`
	ElapsedMS         *int64            `json:"elapsed_ms"`
	ActiveTimeMS      *float64          `json:"active_time_ms"`
	Algorithm         string            `json:"algorithm,omitempty"`
	SnapshotAlgorithm string            `json:"snapshot_algorithm,omitempty"`
	RequestSizeMode   string            `json:"request_size_mode,omitempty"`
	StopReason        string            `json:"stop_reason"`
	Stable            bool              `json:"stable"`
	Reason            *string           `json:"reason,omitempty"`
	Workers           workerSummary     `json:"workers"`
	Targets           []SanitizedTarget `json:"targets"`
	Requests          requestSummary    `json:"requests"`
	HTTPVersions      []string          `json:"http_versions"`
	IPVersions        []string          `json:"ip_versions"`
	Accounting        string            `json:"accounting,omitempty"`
	PartialErrors     []errorRecord     `json:"partial_errors"`

	acknowledgedBytes int64
}

type uploadResult struct {
	transferResult
	AcknowledgedBytes *int64 `json:"acknowledged_bytes"`
}

type latencyResult struct {
	ValueMS         *float64 `json:"value_ms"`
	Samples         int      `json:"samples"`
	EligibleWorkers int      `json:"eligible_workers"`
	Reducer         string   `json:"reducer"`
	Timing          string   `json:"timing"`
	Reason          *string  `json:"reason"`
}

type latencySummary struct {
	Unloaded       latencyResult `json:"unloaded"`
	LoadedDownload latencyResult `json:"loaded_download"`
	LoadedUpload   latencyResult `json:"loaded_upload"`
}

type dataUsage struct {
	DownloadBytes int64 `json:"download_bytes"`
	UploadBytes   int64 `json:"upload_bytes"`
	ControlBytes  int64 `json:"control_bytes"`
	TotalBytes    int64 `json:"total_bytes"`
}

type result struct {
	SchemaVersion    string         `json:"schema_version"`
	Profile          string         `json:"profile"`
	ClientVersion    string         `json:"client_version"`
	Status           string         `json:"status"`
	Mode             string         `json:"mode"`
	StartTime        time.Time      `json:"start_time"`
	EndTime          time.Time      `json:"end_time"`
	Phases           []phaseRecord  `json:"phases"`
	Download         transferResult `json:"download"`
	Upload           uploadResult   `json:"upload"`
	Latency          latencySummary `json:"latency"`
	PacketLoss       any            `json:"packet_loss"`
	PacketLossStatus string         `json:"packet_loss_status"`
	DataUsage        dataUsage      `json:"data_usage"`
	ShareURL         any            `json:"share_url"`
	ShareURLReason   string         `json:"share_url_reason"`
	PartialErrors    []errorRecord  `json:"partial_errors"`

	outputHeader bool
}

func newResult(cfg options, started time.Time) result {
	mode := "basic"
	if cfg.Extended {
		mode = "extended"
	}
	notRequested := "not_requested"
	latency := latencySummary{
		Unloaded:       unavailableLatency("min-of-worker-p10-linear", notRequested),
		LoadedDownload: unavailableLatency("min-of-worker-p75-linear", notRequested),
		LoadedUpload:   unavailableLatency("min-of-worker-p75-linear", notRequested),
	}
	return result{
		SchemaVersion: schemaVersion,
		Profile:       profileVersion,
		ClientVersion: cfg.ClientVersion,
		Status:        "failed",
		Mode:          mode,
		StartTime:     started.UTC(),
		Phases:        make([]phaseRecord, 0),
		Download:      newTransferResult(cfg, budgetDownload),
		Upload: uploadResult{
			transferResult: func() transferResult {
				value := newTransferResult(cfg, budgetUpload)
				value.StopReason = notRequested
				value.Reason = &notRequested
				return value
			}(),
			AcknowledgedBytes: nil,
		},
		Latency:          latency,
		PacketLoss:       nil,
		PacketLossStatus: "unsupported",
		ShareURL:         nil,
		ShareURLReason:   "no_official_result_persistence_api",
		PartialErrors:    make([]errorRecord, 0),
		outputHeader:     cfg.OutputHeader,
	}
}

func newTransferResult(cfg options, direction budgetDirection) transferResult {
	accounting := "actual-response-body-bytes-v1"
	if direction == budgetUpload {
		accounting = "client-observed-request-body-v1"
	}
	sizing := "fastcom-web-0.3.12-2026-12-09"
	if cfg.RequestSize > 0 {
		sizing = "fixed-inclusive-v1"
	}
	return transferResult{
		Algorithm:         aggregateAlgorithm,
		SnapshotAlgorithm: snapshotAlgorithm,
		RequestSizeMode:   sizing,
		Workers: workerSummary{
			Initial:       cfg.MinConnections,
			Final:         0,
			ConfiguredMin: cfg.MinConnections,
			ConfiguredMax: cfg.MaxConnections,
		},
		Targets:       make([]SanitizedTarget, 0),
		HTTPVersions:  make([]string, 0),
		IPVersions:    make([]string, 0),
		Accounting:    accounting,
		PartialErrors: make([]errorRecord, 0),
	}
}

func unavailableLatency(reducer, reason string) latencyResult {
	return latencyResult{
		Reducer: reducer,
		Timing:  "httptrace-wrote-request-to-first-response-byte",
		Reason:  &reason,
	}
}

func stringPointer(value string) *string { return &value }

func floatPointer(value float64) *float64 { return &value }

func int64Pointer(value int64) *int64 { return &value }
