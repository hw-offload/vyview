package fast

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type recordingSnapshotter struct {
	mu                 sync.Mutex
	events             []output.Instrumentation
	closeCount         int
	human              bool
	snapshotAfterClose bool
}

func (r *recordingSnapshotter) Snapshot(event output.Instrumentation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closeCount > 0 {
		r.snapshotAfterClose = true
	}
	r.events = append(r.events, event)
}

func (r *recordingSnapshotter) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeCount++
	return nil
}

func (r *recordingSnapshotter) state() ([]output.Instrumentation, int, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]output.Instrumentation(nil), r.events...), r.closeCount, r.human, r.snapshotAfterClose
}

func TestInstrumentationDiscoveryError(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	cfg := defaultOptions()
	cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
	recorder := &recordingSnapshotter{}
	writer, _ := output.New("json", io.Discard, io.Discard)
	run := &runner{cfg: cfg, transport: testTransport(t, server), budget: newByteBudget(cfg), writer: writer, dashboard: newDashboard(recorder)}
	_, err := run.run(context.Background())
	if err == nil {
		t.Fatal("discovery error was not returned")
	}
	if len(recorder.events) != 2 {
		t.Fatalf("snapshots=%d, want discovery and error", len(recorder.events))
	}
	last := recorder.events[len(recorder.events)-1]
	if last.Phase != output.PhaseError || last.Status != output.StatusError || last.StopReason != output.StopReasonMeasurementError || *last.DownloadBytes != 0 || *last.UploadBytes != 0 || *last.Requests != 0 {
		t.Fatalf("error snapshot=%+v", last)
	}
}

func TestInstrumentationExtendedSnapshotsAndCounters(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/netflix/speedtest/v2" {
			fmt.Fprintf(writer, `{"client":{"ip":"198.51.100.8","isp":"private-isp"},"targets":[{"url":%q,"location":{}}]}`, server.URL+"/speedtest?"+testSignedQuery)
			return
		}
		switch request.Method {
		case http.MethodGet:
			_, _ = writer.Write(bytes.Repeat([]byte{1}, 64))
		case http.MethodPost:
			if request.ContentLength > 0 {
				_, _ = io.Copy(io.Discard, request.Body)
			}
			writer.WriteHeader(http.StatusOK)
		default:
			writer.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	cfg := defaultOptions()
	cfg.Extended = true
	cfg.RequestSize = 64
	cfg.MaxDownloadBytes = 64
	cfg.MaxUploadBytes = 64
	cfg.discoveryEndpoint = server.URL + "/netflix/speedtest/v2"
	cfg.MinDuration = time.Second
	cfg.MaxDuration = time.Second
	cfg.unloadedMinimum = time.Nanosecond
	cfg.unloadedMaximum = time.Second
	cfg.unloadedSamples = 1
	recorder := &recordingSnapshotter{}
	var stdout bytes.Buffer
	writer, _ := output.New("jsonl", &stdout, io.Discard)
	run := &runner{
		cfg:       cfg,
		transport: testTransport(t, server),
		budget:    newByteBudget(cfg),
		writer:    writer,
		dashboard: newDashboard(recorder),
	}
	final, err := run.run(context.Background())
	if err != nil {
		t.Fatalf("extended run: %v", err)
	}
	if len(recorder.events) == 0 {
		t.Fatal("no instrumentation snapshots")
	}

	initial := recorder.events[0]
	if initial.Phase != "discovery" || initial.Status != "running" || initial.Progress == nil || *initial.Progress != 0 {
		t.Fatalf("initial snapshot=%+v", initial)
	}
	if initial.DownloadBytes == nil || *initial.DownloadBytes != 0 || initial.UploadBytes == nil || *initial.UploadBytes != 0 || initial.Requests == nil || *initial.Requests != 0 {
		t.Fatalf("initial counters=%+v", initial)
	}

	wantOrder := []string{"discovery", "download", "latency", "upload", "complete"}
	seen := make(map[string]bool)
	var order []string
	var previousDownload, previousUpload, previousRequests uint64
	for index, event := range recorder.events {
		if !seen[event.Phase] {
			seen[event.Phase] = true
			order = append(order, event.Phase)
		}
		if event.Progress == nil || *event.Progress < 0 || *event.Progress > 1 || event.Workers == nil || event.Requests == nil || event.DownloadBytes == nil || event.UploadBytes == nil {
			t.Fatalf("snapshot %d lacks common fields: %+v", index, event)
		}
		if *event.DownloadBytes < previousDownload || *event.UploadBytes < previousUpload || *event.Requests < previousRequests {
			t.Fatalf("snapshot %d counters regressed: %+v", index, event)
		}
		previousDownload = *event.DownloadBytes
		previousUpload = *event.UploadBytes
		previousRequests = *event.Requests
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("phase order=%v, want %v", order, wantOrder)
	}

	complete := recorder.events[len(recorder.events)-1]
	if complete.Phase != "complete" || complete.Status != final.Status || complete.Progress == nil || *complete.Progress != 1 {
		t.Fatalf("complete snapshot=%+v result status=%s", complete, final.Status)
	}
	if *complete.DownloadBytes != 64 || *complete.UploadBytes != 64 || *complete.Requests != 2 || *complete.Workers != 0 {
		t.Fatalf("complete counters=%+v", complete)
	}
	if complete.DownloadBPS == nil || *complete.DownloadBPS <= 0 || complete.UploadBPS == nil || *complete.UploadBPS <= 0 || complete.LatencyMS == nil || *complete.LatencyMS < 0 {
		t.Fatalf("complete measurements=%+v", complete)
	}
	if complete.StopReason != "byte_budget" || uint64(final.DataUsage.DownloadBytes) != *complete.DownloadBytes || uint64(final.DataUsage.UploadBytes) != *complete.UploadBytes {
		t.Fatalf("complete does not match result: snapshot=%+v usage=%+v", complete, final.DataUsage)
	}

	encoded, err := json.Marshal(recorder.events)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testSignedQuery, "198.51.100.8", "private-isp", cfg.Token} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("instrumentation leaked %q: %s", secret, encoded)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		var event map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("provider JSONL changed: %v", err)
		}
		if string(event["type"]) == `"instrumentation"` {
			t.Fatal("instrumentation was written to provider stdout")
		}
	}
}
