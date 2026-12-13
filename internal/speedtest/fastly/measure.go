package fastly

import (
	"context"
	"io"
	"time"

	shared "github.com/mihakralj/vyview/internal/speedtest/output"
)

// Options bounds one in-process HowFastly measurement. Zero values keep the
// profile defaults.
type Options struct {
	// MaxPayloadSize is the largest retained size class in bytes: 100000,
	// 1000000, 10000000, 25000000 or 100000000.
	MaxPayloadSize uint64
	// ClientVersion identifies the caller in the User-Agent header.
	ClientVersion string
}

// Measure runs the HowFastly-compatible latency, download and upload plan and
// reports scalar dashboard snapshots to sink. Reporting and sharing stay off.
func Measure(ctx context.Context, opts Options, sink shared.Sink) error {
	cfg := defaultConfig()
	cfg.Progress = "off"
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
	client, err := newProtocolClient(cfg, cfg.Version)
	if err != nil {
		return err
	}
	defer client.client.CloseIdleConnections()
	writer, err := shared.New(string(shared.JSON), io.Discard, io.Discard)
	if err != nil {
		return err
	}
	dashboard := newRunInstrumentation(cfg, sink)
	dashboard.setPhase(shared.PhaseMetadata)
	events := newEventOutput(writer)
	run := newRunner(cfg, client, events, cfg.Version, "native", time.Now())
	run.instrumentation = dashboard
	state := run.run(ctx)
	if err := events.Error(); err != nil {
		dashboard.fail(shared.StopReasonOutputError)
		return err
	}
	return state.runErr
}
