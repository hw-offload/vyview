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

	"github.com/mihakralj/vyview/internal/speedtest/output"
)

func TestTransferInstrumentationClearsUnavailableLatency(t *testing.T) {
	previous := 12.5
	snapshot := output.Instrumentation{LatencyMS: &previous}
	setTransferInstrumentation(&snapshot, "download", 100, 10, 0.5, 1, nil)
	if snapshot.LatencyMS != nil {
		t.Fatalf("stale latency was retained: %v", *snapshot.LatencyMS)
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
	})
}
