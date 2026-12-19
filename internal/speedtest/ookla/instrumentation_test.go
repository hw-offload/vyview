package ookla

import (
	"bytes"
	"context"
	"io"
	"math"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestTransferInstrumentationClearsUnavailableLatency(t *testing.T) {
	previous := 12.5
	previousJitter := 1.5
	snapshot := output.Instrumentation{LatencyMS: &previous, JitterMS: &previousJitter}
	setTransferInstrumentation(&snapshot, "download", 100, 10, 0.5, 1, nil, nil)
	if snapshot.LatencyMS != nil || snapshot.JitterMS != nil {
		t.Fatalf("stale latency/jitter were retained: %v/%v", snapshot.LatencyMS, snapshot.JitterMS)
	}
	latency, jitter := 20.0, 2.5
	setTransferInstrumentation(&snapshot, "upload", 100, 10, 0.5, 1, &latency, &jitter)
	if snapshot.LatencyMS == nil || *snapshot.LatencyMS != 20 || snapshot.JitterMS == nil || *snapshot.JitterMS != 2.5 {
		t.Fatalf("latency/jitter = %v/%v, want 20/2.5", snapshot.LatencyMS, snapshot.JitterMS)
	}
}

// directLoopbackRunner builds the runner the CLI used for a direct --host
// target: default engine settings with the option sizes, durations and
// connection counts applied, and its result written as JSON to stdout.
func directLoopbackRunner(t *testing.T, server *mockNativeServer, options runOptions, sink output.Sink) (*runner, *bytes.Buffer) {
	t.Helper()
	var stdout bytes.Buffer
	writer, err := output.New("json", &stdout, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	cfg := configuration{Engine: defaultEngineSettings()}
	engine := &cfg.Engine
	seconds := func(d time.Duration) int { return max(1, int((d+time.Second-1)/time.Second)) }
	engine.Download.DurationSeconds, engine.Upload.DurationSeconds = seconds(options.downloadDuration), seconds(options.uploadDuration)
	engine.Download.MinDurationSeconds = min(engine.Download.MinDurationSeconds, int(options.downloadDuration/time.Second))
	engine.Upload.MinDurationSeconds = min(engine.Upload.MinDurationSeconds, int(options.uploadDuration/time.Second))
	engine.Download.ThreadCount, engine.Upload.ThreadCount = options.connections, options.connections
	engine.Download.Scaling.MaxConnections, engine.Upload.Scaling.MaxConnections = options.maxConnections, options.maxConnections
	engine.Download.Scaling.Enabled = options.maxConnections > options.connections
	engine.Upload.Scaling.Enabled = options.maxConnections > options.connections
	engine.Download.PacketSizeBytes, engine.Upload.PacketSizeBytes = options.downloadSize, options.uploadSize
	host, portText, _ := net.SplitHostPort(server.address())
	port, _ := strconv.Atoi(portText)
	return &runner{options: options, writer: writer, stderr: io.Discard, config: cfg, server: Server{Host: host, Port: port}, instrumenter: sink}, &stdout
}

func TestInstrumentationCompleteRestoresIdleLatency(t *testing.T) {
	t.Run("restores idle latency when no loaded latency was recorded", func(t *testing.T) {
		server := newMockNativeServer(t)
		options := defaultRunOptions()
		options.format = "json"
		options.host = server.address()
		options.downloadDuration, options.uploadDuration = 20*time.Millisecond, 20*time.Millisecond
		options.downloadDurationSet, options.uploadDurationSet = true, true
		options.connections, options.maxConnections = 1, 1
		options.downloadSize, options.uploadSize = 4096, 8192
		options.maxDownloadBytes, options.maxUploadBytes, options.maxTotalBytes = 4096, 8192, 12288
		options.timeout = time.Second
		options.noPacketLoss = true
		recorder := output.NewRecorder("ookla")
		r, _ := directLoopbackRunner(t, server, options, recorder)
		if err := r.run(context.Background()); err != nil {
			t.Fatalf("runner.run: %v", err)
		}
		last, ok := recorder.Final()
		if !ok || last.Phase != output.PhaseComplete || last.LatencyMS == nil {
			t.Fatalf("PhaseComplete snapshot missing restored idle latency: %+v", last)
		}
		if math.Abs(*last.LatencyMS-r.result.Ping.Latency) > 1e-3 {
			t.Fatalf("PhaseComplete LatencyMS=%v, want idle latency %v", *last.LatencyMS, r.result.Ping.Latency)
		}
		if last.JitterMS == nil || math.Abs(*last.JitterMS-r.result.Ping.Jitter) > 1e-9 {
			t.Fatalf("PhaseComplete JitterMS=%v, want idle jitter %v", last.JitterMS, r.result.Ping.Jitter)
		}
	})

	t.Run("omits idle jitter for a single ping", func(t *testing.T) {
		server := newMockNativeServer(t)
		options := defaultRunOptions()
		options.format = "json"
		options.host = server.address()
		options.downloadDuration, options.uploadDuration = 20*time.Millisecond, 20*time.Millisecond
		options.downloadDurationSet, options.uploadDurationSet = true, true
		options.connections, options.maxConnections = 1, 1
		options.downloadSize, options.uploadSize = 4096, 8192
		options.maxDownloadBytes, options.maxUploadBytes, options.maxTotalBytes = 4096, 8192, 12288
		options.timeout = time.Second
		options.noPacketLoss = true
		recorder := output.NewRecorder("ookla")
		r, _ := directLoopbackRunner(t, server, options, recorder)
		r.config.Engine.IdlePingCount = 1
		if err := r.run(context.Background()); err != nil {
			t.Fatalf("runner.run: %v", err)
		}
		last, _ := recorder.Final()
		if last.Phase != output.PhaseComplete || last.LatencyMS == nil || last.JitterMS != nil {
			t.Fatalf("PhaseComplete latency/jitter=%v/%v, want latency without jitter", last.LatencyMS, last.JitterMS)
		}
	})

	t.Run("preserves loaded latency when recorded", func(t *testing.T) {
		server := newMockNativeServer(t)
		server.downloadDelay = 2 * time.Millisecond
		options := defaultRunOptions()
		options.format = "json"
		options.noUpload = true
		options.noPacketLoss = true
		options.downloadDuration = 120 * time.Millisecond
		options.downloadDurationSet = true
		options.connections, options.maxConnections = 1, 1
		options.maxDownloadBytes, options.maxTotalBytes = 0, 0
		recorder := output.NewRecorder("ookla")
		r, _ := directLoopbackRunner(t, server, options, recorder)
		r.config.Engine.Download.MinDurationSeconds = 0
		r.config.Engine.Download.PacketSizeBytes = 256
		r.config.Engine.Loaded.TCP = true
		r.config.Engine.Loaded.MinDelayMicros = 1000
		r.config.Engine.Loaded.MaxDelayMicros = 1000
		if err := r.run(context.Background()); err != nil {
			t.Fatalf("runner.run: %v", err)
		}
		if r.result.Download.Latency == nil {
			t.Fatal("expected loaded download latency to be recorded")
		}
		last, _ := recorder.Final()
		if last.Phase != output.PhaseComplete || last.LatencyMS == nil || math.Abs(*last.LatencyMS-r.result.Download.Latency.IQM) > 1e-6 {
			t.Fatalf("PhaseComplete LatencyMS=%v, want loaded IQM=%v", last.LatencyMS, r.result.Download.Latency.IQM)
		}
		if r.result.Download.Latency.Count < 2 {
			t.Fatalf("loaded latency samples = %d, want at least 2", r.result.Download.Latency.Count)
		}
		if last.JitterMS == nil || math.Abs(*last.JitterMS-r.result.Download.Latency.Jitter) > 1e-9 {
			t.Fatalf("PhaseComplete JitterMS=%v, want loaded jitter %v", last.JitterMS, r.result.Download.Latency.Jitter)
		}
	})
}
