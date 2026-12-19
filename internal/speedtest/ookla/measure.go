package ookla

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type verboseValue int

type runOptions struct {
	format              string
	progress            bool
	serverID            int64
	host                string
	noDownload          bool
	noUpload            bool
	noPacketLoss        bool
	downloadDuration    time.Duration
	uploadDuration      time.Duration
	connections         int
	maxConnections      int
	downloadSize        int64
	uploadSize          int64
	maxDownloadBytes    int64
	maxUploadBytes      int64
	maxTotalBytes       int64
	timeout             time.Duration
	noSave              bool
	unit                string
	precision           int
	verbose             verboseValue
	outputHeader        bool
	progressInterval    int
	downloadDurationSet bool
	uploadDurationSet   bool
	buildVersion        string
}

func defaultRunOptions() runOptions {
	return runOptions{
		format: "human", downloadDuration: 5 * time.Second, uploadDuration: 5 * time.Second,
		connections: 1, maxConnections: 4, downloadSize: 32_000_000, uploadSize: 32_000_000,
		maxDownloadBytes: 64_000_000, maxUploadBytes: 64_000_000, maxTotalBytes: 128_000_000,
		timeout: 10 * time.Second, noSave: true, unit: "Mbps", precision: 2, progressInterval: 100,
		buildVersion: "dev",
	}
}

// dashboardStageBytes is the planned-byte cap per transfer stage: the native
// 15-second test duration at 5 Gb/s.
const dashboardStageBytes = 15 * 5_000_000_000 / 8

// Measure discovers the advertised servers, selects one by latency, runs the
// native TCP download, upload and UDP packet-loss stages with the profile's
// planned-byte caps, and reports scalar dashboard snapshots to sink.
func Measure(ctx context.Context, sink output.Sink) error {
	options := defaultRunOptions()
	options.format = string(output.JSON)
	// The 64 MB fixture defaults end a multi-gigabit stage within ~0.1 s,
	// before the server's test duration and stable stop can act. Bound each
	// stage to the native 15 s at 5 Gb/s instead.
	options.maxDownloadBytes, options.maxUploadBytes = dashboardStageBytes, dashboardStageBytes
	options.maxTotalBytes = 2 * dashboardStageBytes
	if err := validateOptions(options); err != nil {
		return err
	}
	writer, err := output.New(options.format, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	sink.Snapshot(output.Instrumentation{Phase: output.PhaseSelection, Status: output.StatusRunning})
	config, err := loadConfiguration(ctx, discoveryOptions{Timeout: options.timeout})
	if err != nil {
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseError, Status: output.StatusError, StopReason: instrumentationStopReason(err)})
		return err
	}
	server, selection, err := selectServer(ctx, config, 0, "", nil, options.timeout, false)
	if err != nil {
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseError, Status: output.StatusError, StopReason: instrumentationStopReason(err)})
		return err
	}
	run := &runner{options: options, writer: writer, stderr: io.Discard, config: config, server: server, selection: selection, instrumenter: sink}
	return run.run(ctx)
}

func validateOptions(options runOptions) error {
	if options.serverID < 0 {
		return fmt.Errorf("--server-id must be positive")
	}
	if options.serverID != 0 && options.host != "" {
		return fmt.Errorf("only one of --server-id and --host may be supplied")
	}
	if options.noDownload && options.noUpload {
		return fmt.Errorf("--no-download and --no-upload cannot both be set")
	}
	for name, duration := range map[string]time.Duration{"download": options.downloadDuration, "upload": options.uploadDuration} {
		if duration < time.Millisecond || duration > 60*time.Second {
			return fmt.Errorf("--%s-duration must be at least 1ms and at most 60s", name)
		}
	}
	if options.connections < 1 || options.connections > 64 || options.maxConnections < options.connections || options.maxConnections > 64 {
		return fmt.Errorf("connections must be in 1..64 and max-connections must be >= connections")
	}
	for name, size := range map[string]int64{"download-size": options.downloadSize, "upload-size": options.uploadSize} {
		if size <= 0 || size > maxTransferSize {
			return fmt.Errorf("--%s must be in 1..%d", name, maxTransferSize)
		}
	}
	for name, size := range map[string]int64{"max-download-bytes": options.maxDownloadBytes, "max-upload-bytes": options.maxUploadBytes, "max-total-bytes": options.maxTotalBytes} {
		if size < 0 || size > 2*maxTransferSize {
			return fmt.Errorf("--%s is outside local bounds", name)
		}
	}
	if options.timeout <= 0 || options.timeout > 2*time.Minute {
		return fmt.Errorf("--timeout must be greater than zero and at most 2m")
	}
	if options.progressInterval < 100 || options.progressInterval > 1000 {
		return fmt.Errorf("--progress-update-interval must be in 100..1000 milliseconds")
	}
	if options.precision < 0 || options.precision > 8 {
		return fmt.Errorf("--precision must be in 0..8")
	}
	if !validUnit(options.unit) {
		return fmt.Errorf("unsupported --unit %q", options.unit)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if equalFoldASCII(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
