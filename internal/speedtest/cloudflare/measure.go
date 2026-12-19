package cloudflare

import (
	"context"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

// Options bounds one in-process Cloudflare measurement.
type Options struct {
	// MaxTotalBytes is the required positive local reservation cap in bytes.
	MaxTotalBytes uint64
	// MaxDuration is an optional whole-run limit; 0 disables it.
	MaxDuration time.Duration
}

// Measure reports idle latency, then sustained download and upload goodput
// over separate HTTP/1.1 connections to the default target, as scalar
// dashboard snapshots to sink. Metadata, AIM scores and packet loss stay off.
func Measure(ctx context.Context, opts Options, sink output.Sink) error {
	cfg := DefaultConfig()
	cfg.MaxTotalBytes = opts.MaxTotalBytes
	cfg.MaxDuration = opts.MaxDuration
	cfg.HTTPVersion = "1"
	cfg.Parallel = capacityConnections
	if err := validateConfig(cfg); err != nil {
		return err
	}
	t, err := newTransport(cfg)
	if err != nil {
		return err
	}
	defer t.client.CloseIdleConnections()
	if cfg.MaxDuration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.MaxDuration)
		defer cancel()
	}
	return measureCapacity(ctx, t, sink, capacityWindow)
}
