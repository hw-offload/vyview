package cloudflare

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func compactServer(t *testing.T, metadataStatus int) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var downloads, uploads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__down":
			if r.URL.Query().Get("bytes") == "" {
				t.Error("missing bytes query")
			}
			if r.URL.Query().Get("during") != "" && r.URL.Query().Get("bytes") != "0" {
				t.Error("loaded side probe was not a zero GET")
			}
			downloads.Add(1)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Server-Timing", "cfReqDur;dur=0.02")
			size, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
			_, _ = w.Write(make([]byte, size))
		case "/__up":
			uploads.Add(1)
			if r.Header.Get("Content-Type") != "application/octet-stream" {
				t.Error("wrong upload content type")
			}
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		case "/meta":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(metadataStatus)
			if metadataStatus == http.StatusOK {
				_, _ = io.WriteString(w, `{"hostname":"speed.cloudflare.com","clientIp":"203.0.113.8","httpProtocol":"HTTP/2","asn":64500,"asOrganization":"Example","country":"XX","city":"secret-city","postalCode":"secret-postal","latitude":"1.2","longitude":"3.4","colo":{"iata":"AAA","lat":1,"lon":2},"unknown":true}`)
			}
		default:
			t.Errorf("unexpected telemetry or endpoint path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return server, &downloads, &uploads
}

func TestRateLimitBeyondRunDeadlineStopsAtOnce(t *testing.T) {
	inner, _, _ := compactServer(t, http.StatusOK)
	defer inner.Close()
	var limited atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__down" && r.URL.Query().Get("bytes") == "1000000" {
			limited.Add(1)
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Path == "/__down" && r.URL.Query().Get("bytes") == "100000" {
			time.Sleep(15 * time.Millisecond)
		}
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.MaxDuration = 30 * time.Second
	recorder := output.NewRecorder("cloudflare")
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	runner.instrumentation = recorder
	started := time.Now()
	result := runner.Run(context.Background())
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("a Retry-After past the run deadline must stop the run, waited %v", elapsed)
	}
	if limited.Load() != 1 || result.Status != "partial" || result.Stop.Reason != "rate_limited" {
		t.Fatalf("limited requests=%d status=%s stop=%+v", limited.Load(), result.Status, result.Stop)
	}
	final, ok := recorder.Final()
	if !ok || final.Status != output.StatusError || final.StopReason != "rate_limited" || final.DownloadBPS != nil || final.UploadBPS != nil {
		t.Fatalf("dashboard must not publish the refused warmup as throughput: %+v", final)
	}
	if result.Summary.Download == nil || result.Summary.Download.PayloadP90BPS == nil {
		t.Fatal("raw diagnostics must retain the successful warmup samples")
	}
}

func TestExhaustedRateLimitRetriesStopTheSchedule(t *testing.T) {
	inner, _, _ := compactServer(t, http.StatusOK)
	defer inner.Close()
	var limited atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__down" && r.URL.Query().Get("bytes") != "0" {
			limited.Add(1)
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.MaxDuration = time.Second
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if limited.Load() != 4 || result.Status != "partial" || result.Stop.Reason != "rate_limited" {
		t.Fatalf("exhausted rate limit must stop, not report a completed slow run: requests=%d status=%s stop=%+v",
			limited.Load(), result.Status, result.Stop)
	}
}

func TestCompactRunnerLocal(t *testing.T) {
	server, _, _ := compactServer(t, http.StatusOK)
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.MaxTotalBytes = 4_500_000
	cfg.Meta = true
	cfg.MetadataURL = server.URL + "/meta"
	cfg.AIM = true
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if result.Status != "complete" || result.Stop.Partial || result.Stop.Reason != "schedule_complete" {
		t.Fatalf("result status = %s, stop = %+v, errors = %+v", result.Status, result.Stop, result.Errors)
	}
	if result.Schedule.OfficialParity || !result.Schedule.Modified {
		t.Fatal("compact schedule must be explicitly non-parity")
	}
	if result.Budgets.AttemptedReservationBytes != 4_500_000 || result.Budgets.ObservedDownloadPayloadBytes != 2_300_000 || result.Budgets.ObservedUploadPayloadBytes != 2_200_000 {
		t.Fatalf("budgets = %+v", result.Budgets)
	}
	if result.Summary.Latency.P50MS == nil || result.Summary.Download == nil || result.Summary.Upload == nil {
		t.Fatalf("missing summaries: %+v", result.Summary)
	}
	if result.AIM == nil {
		t.Fatal("requested AIM result is missing")
	}
	if result.Metadata == nil || !result.Metadata.Redacted || result.Metadata.ColoIATA != "AAA" {
		t.Fatalf("metadata = %+v", result.Metadata)
	}
	encoded, _ := json.Marshal(result.Metadata)
	for _, forbidden := range []string{"203.0.113.8", "secret-city", "secret-postal", "latitude", "longitude"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("metadata leaked %q: %s", forbidden, encoded)
		}
	}
	if result.PacketLoss != nil || result.PacketLossStatus != "unsupported" || result.Telemetry.MeasurementLog || result.Telemetry.ResultUpload {
		t.Fatal("default packet-loss or telemetry contract changed")
	}
}

func TestTransferDurationFilterIsDeterministic(t *testing.T) {
	samples := []Sample{
		{Direction: Download, DurationMS: floatPointer(9.999), PayloadBPS: floatPointer(1_000), BrowserLikeAdjustedBPS: floatPointer(1_000)},
		{Direction: Download, DurationMS: floatPointer(10), PayloadBPS: floatPointer(2_000), BrowserLikeAdjustedBPS: floatPointer(2_000)},
	}
	summary := directionSummary(samples)
	if summary.PayloadP90BPS == nil || *summary.PayloadP90BPS != 2_000 {
		t.Fatalf("10 ms boundary filtering = %+v", summary)
	}
}

func TestMetadataFailureDoesNotBlockMeasurement(t *testing.T) {
	server, _, _ := compactServer(t, http.StatusServiceUnavailable)
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.MaxTotalBytes = 4_500_000
	cfg.Meta = true
	cfg.MetadataURL = server.URL + "/meta"
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if result.Status != "complete" || result.Metadata != nil || len(result.Errors) != 1 || result.Errors[0].Terminal {
		t.Fatalf("status = %s, metadata = %+v, errors = %+v", result.Status, result.Metadata, result.Errors)
	}
}

func TestDirectionFilter(t *testing.T) {
	server, _, uploads := compactServer(t, http.StatusOK)
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.DownloadOnly = true
	cfg.MaxTotalBytes = 2_300_000
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if result.Status != "complete" || result.Summary.Upload != nil || uploads.Load() != 0 {
		t.Fatalf("status = %s, upload = %+v, upload requests = %d", result.Status, result.Summary.Upload, uploads.Load())
	}
	if result.Schedule.NominalTotalBytes != 2_300_000 || result.Stop.Directions["upload"] != "not_requested" {
		t.Fatalf("filtered schedule = %+v", result.Schedule)
	}
}

func TestWholeRunDeadlineEmitsPartial(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.MaxTotalBytes = 4_500_000
	cfg.MaxDuration = 20 * time.Millisecond
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if result.Status != "partial" || result.Stop.Reason != "max_duration" || result.FinishedAt.IsZero() {
		t.Fatalf("result = status %s, stop %+v", result.Status, result.Stop)
	}
}

func TestQualifyingTransferProducesLoadedLatencyAndAIM(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__down":
			bytes, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
			if bytes == 0 {
				time.Sleep(2 * time.Millisecond)
				w.Header().Set("Server-Timing", "cfReqDur;dur=0.1")
				w.WriteHeader(http.StatusOK)
				return
			}
			time.Sleep(260 * time.Millisecond)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Server-Timing", "cfReqDur;dur=1")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytesOfSize(bytes))
		case "/__up":
			_, _ = io.Copy(io.Discard, r.Body)
			time.Sleep(260 * time.Millisecond)
			w.Header().Set("Server-Timing", "cfReqDur;dur=1")
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := testConfig(server)
	cfg.Schedule = "compact"
	cfg.AIM = true
	cfg.MaxTotalBytes = 4_500_000
	runner, err := NewRunner(cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	result := runner.Run(context.Background())
	if result.Status != "complete" {
		t.Fatalf("status=%s errors=%+v", result.Status, result.Errors)
	}
	if result.Summary.Download == nil || result.Summary.Download.LoadedP50MS == nil {
		t.Fatalf("missing download loaded latency for >=250ms bucket: %+v", result.Summary.Download)
	}
	if result.Summary.Upload == nil || result.Summary.Upload.LoadedP50MS == nil {
		t.Fatalf("missing upload loaded latency for >=250ms bucket: %+v", result.Summary.Upload)
	}
	if result.Summary.LoadedLatencyIncreaseMS == nil {
		t.Fatalf("missing loaded latency increase: %+v", result.Summary)
	}
	if result.AIM == nil || len(result.AIM.Experiences) != 3 {
		t.Fatalf("expected all 3 AIM experiences when loaded latency qualifies, got %+v", result.AIM)
	}
}

func bytesOfSize(n int) []byte {
	return make([]byte, n)
}
