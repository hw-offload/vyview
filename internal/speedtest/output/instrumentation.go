package output

import (
	"math"
	"sync"
	"time"
)

// Canonical netspeed.instrumentation.v1 vocabulary constants.
const (
	InstrumentationSchemaVersion = "netspeed.instrumentation.v1"

	PhaseDiscovery  = "discovery"
	PhaseSelection  = "selection"
	PhaseMetadata   = "metadata"
	PhaseLatency    = "latency"
	PhaseDownload   = "download"
	PhaseUpload     = "upload"
	PhasePacketLoss = "packet_loss"
	PhaseComplete   = "complete"
	PhaseError      = "error"

	StatusRunning  = "running"
	StatusComplete = "complete"
	StatusPartial  = "partial"
	StatusError    = "error"

	StopReasonCanceled         = "canceled"
	StopReasonTimeout          = "timeout"
	StopReasonOutputError      = "output_error"
	StopReasonRenderFailed     = "render_failed"
	StopReasonMeasurementError = "measurement_error"
)

// Instrumentation is the common, provider-neutral dashboard event. A nil
// pointer means the current provider or phase cannot supply that measurement;
// it never means zero. Rates are decimal bits per second.
type Instrumentation struct {
	SchemaVersion string    `json:"schema_version"`
	Type          string    `json:"type"`
	Timestamp     time.Time `json:"timestamp"`
	Provider      string    `json:"provider"`
	Phase         string    `json:"phase"`
	ElapsedMS     int64     `json:"elapsed_ms"`
	Sequence      uint64    `json:"sequence"`
	Progress      *float64  `json:"progress,omitempty"`
	DownloadBPS   *float64  `json:"download_bps,omitempty"`
	UploadBPS     *float64  `json:"upload_bps,omitempty"`
	LatencyMS     *float64  `json:"latency_ms,omitempty"`
	JitterMS      *float64  `json:"jitter_ms,omitempty"`
	DownloadRPM   *float64  `json:"download_rpm,omitempty"`
	UploadRPM     *float64  `json:"upload_rpm,omitempty"`
	DownloadBytes *uint64   `json:"download_bytes,omitempty"`
	UploadBytes   *uint64   `json:"upload_bytes,omitempty"`
	Workers       *int      `json:"workers,omitempty"`
	Requests      *uint64   `json:"requests,omitempty"`
	Status        string    `json:"status"`
	StopReason    string    `json:"stop_reason,omitempty"`
}

// Sink receives provider snapshots. Providers call Snapshot whenever their
// measured state changes; implementations must be safe for concurrent use.
type Sink interface {
	Snapshot(Instrumentation)
}

// Recorder is the in-process Sink. It keeps only the newest snapshot that
// names a phase, stamped with the schema, provider, sequence and elapsed time,
// so a caller can read the final state once the measurement returns.
type Recorder struct {
	provider string
	start    time.Time

	mu       sync.Mutex
	latest   Instrumentation
	sequence uint64
}

// NewRecorder starts the elapsed-time clock for one provider run.
func NewRecorder(provider string) *Recorder {
	return &Recorder{provider: provider, start: time.Now()}
}

// Snapshot replaces the newest state. Pointer fields are defensively copied
// and non-finite floating-point values are sanitized to nil. Snapshots
// without a phase carry no displayable state and are ignored.
func (r *Recorder) Snapshot(snapshot Instrumentation) {
	if snapshot.Phase == "" {
		return
	}
	copied := cloneInstrumentation(snapshot)
	copied.SchemaVersion = InstrumentationSchemaVersion
	copied.Type = "instrumentation"
	copied.Provider = r.provider

	r.mu.Lock()
	defer r.mu.Unlock()
	r.sequence++
	copied.Sequence = r.sequence
	copied.Timestamp = time.Now().UTC()
	copied.ElapsedMS = time.Since(r.start).Milliseconds()
	r.latest = copied
}

// Final returns a copy of the newest snapshot and whether one was recorded.
func (r *Recorder) Final() (Instrumentation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneInstrumentation(r.latest), r.sequence > 0
}

func cloneInstrumentation(src Instrumentation) Instrumentation {
	dst := src
	dst.Progress = cloneFiniteFloat(src.Progress)
	dst.DownloadBPS = cloneFiniteFloat(src.DownloadBPS)
	dst.UploadBPS = cloneFiniteFloat(src.UploadBPS)
	dst.LatencyMS = cloneFiniteFloat(src.LatencyMS)
	dst.JitterMS = cloneFiniteFloat(src.JitterMS)
	dst.DownloadRPM = cloneFiniteFloat(src.DownloadRPM)
	dst.UploadRPM = cloneFiniteFloat(src.UploadRPM)
	dst.DownloadBytes = cloneUint64(src.DownloadBytes)
	dst.UploadBytes = cloneUint64(src.UploadBytes)
	dst.Workers = cloneInt(src.Workers)
	dst.Requests = cloneUint64(src.Requests)
	return dst
}

func cloneFiniteFloat(p *float64) *float64 {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return nil
	}
	v := *p
	return &v
}

func cloneUint64(p *uint64) *uint64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneInt(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
