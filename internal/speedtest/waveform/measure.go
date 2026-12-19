package waveform

import (
	"context"
	"io"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

// Options bounds one in-process Waveform measurement. Zero values keep the
// profile defaults.
type Options struct {
	// MaxDuration is the global wall-clock limit including selection, drains
	// and metadata.
	MaxDuration time.Duration
}

// Measure runs the unloaded, download-loaded and upload-loaded phases and
// reports scalar dashboard snapshots to sink. Result sharing stays off.
func Measure(ctx context.Context, opts Options, sink shared.Sink) error {
	c := defaultConfig()
	c.format = string(shared.JSON)
	// Bound per-run transfer volume on embedded routers so high-speed links
	// cannot transfer unbounded data or trigger cgroup memory pressure.
	if c.maxTotalBytes == 0 {
		c.maxTotalBytes = 512 << 20
	}
	if opts.MaxDuration != 0 {
		c.maxDuration = opts.MaxDuration
	}
	if err := c.validate(); err != nil {
		return err
	}
	writer, err := shared.New(c.format, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	runner, err := newRunner(c, newEventSink(writer, false))
	if err != nil {
		return err
	}
	runner.dashboard = newDashboardInstrumentation(sink, runner.budget, runner.engine)
	_, err = runner.Run(ctx)
	return err
}
