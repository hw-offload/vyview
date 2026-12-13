package cloudflare

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/mihakralj/vyview/internal/speedtest/output"
)

// Options bounds one in-process Cloudflare measurement.
type Options struct {
	// MaxTotalBytes is the required positive local reservation cap in bytes.
	MaxTotalBytes uint64
	// MaxDuration is an optional whole-run limit; 0 disables it.
	MaxDuration time.Duration
}

// Measure runs the pinned full public schedule against the default target and
// reports scalar dashboard snapshots to sink. Metadata, AIM scores and packet
// loss stay off.
func Measure(ctx context.Context, opts Options, sink output.Sink) error {
	cfg := DefaultConfig()
	cfg.MaxTotalBytes = opts.MaxTotalBytes
	cfg.MaxDuration = opts.MaxDuration
	if err := validateConfig(cfg); err != nil {
		return err
	}
	writer, err := output.New(string(output.JSON), io.Discard, io.Discard)
	if err != nil {
		return err
	}
	runner, err := NewRunner(cfg, writer, false)
	if err != nil {
		return err
	}
	defer runner.transport.client.CloseIdleConnections()
	runner.instrumentation = sink
	result := runner.Run(ctx)
	if err := runner.writerError(); err != nil {
		runner.snapshotInstrumentationTerminal(output.StopReasonOutputError)
		return fmt.Errorf("write output event: %w", err)
	}
	return terminalResultError(result)
}
