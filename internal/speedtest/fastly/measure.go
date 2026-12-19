package fastly

import (
	"context"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

// Options bounds one in-process Fastly capacity measurement.
type Options struct {
	// MaxPayloadSize is the largest retained size class in bytes: 100000,
	// 1000000, 10000000, 25000000 or 100000000.
	MaxPayloadSize uint64
	// ClientVersion identifies the caller in the User-Agent header.
	ClientVersion string
}

// Measure measures idle latency and sustained aggregate goodput over eight
// separate connections. It uses HowFastly's bounded payload endpoints, not its
// small-file percentile profile. Reporting and sharing stay off.
func Measure(ctx context.Context, opts Options, sink shared.Sink) error {
	cfg := defaultConfig()
	cfg.Progress = "off"
	cfg.Timeout = 10 * time.Second
	if opts.MaxPayloadSize != 0 {
		cfg.MaxPayloadSize = opts.MaxPayloadSize
	}
	if opts.ClientVersion != "" {
		cfg.Version = opts.ClientVersion
	}
	derivePlans(&cfg, false, false)
	if err := normalizeAndValidate(&cfg, false); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return measureCapacity(ctx, cfg, sink, 10*time.Second)
}
