package fast

import (
	"context"
	"errors"
	"io"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }
func (e *exitError) ExitCode() int { return e.code }

// Options bounds one in-process Fast.com measurement. Zero values keep the
// profile defaults.
type Options struct {
	// Extended adds dedicated unloaded latency and an upload phase with
	// loaded-upload latency after the download.
	Extended bool
	// MaxTotalBytes caps aggregate observed HTTP payload bytes; 0 is uncapped.
	MaxTotalBytes int64
	// ClientVersion identifies the caller in the User-Agent header.
	ClientVersion string
}

// Measure runs the Fast.com profile (discovery, then download with loaded
// latency, then upload when Extended) and reports scalar dashboard snapshots to
// sink. Discovery URLs, tokens and client metadata never reach the sink.
func Measure(ctx context.Context, opts Options, sink output.Sink) error {
	cfg := defaultOptions()
	cfg.Format = string(output.JSON)
	cfg.Progress = "no"
	cfg.Extended = opts.Extended
	cfg.MaxTotalBytes = opts.MaxTotalBytes
	if opts.ClientVersion != "" {
		cfg.ClientVersion = opts.ClientVersion
	}
	if err := validateOptions(cfg); err != nil {
		return err
	}
	writer, err := output.New(cfg.Format, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	dashboard := newDashboard(sink)
	transport, err := newHTTPTransport(cfg)
	if err != nil {
		dashboard.snapshot(instrumentationState{phase: output.PhaseError, status: output.StatusError, stopReason: output.StopReasonMeasurementError})
		return err
	}
	defer transport.client.CloseIdleConnections()
	run := &runner{cfg: cfg, transport: transport, budget: newByteBudget(cfg), writer: writer, dashboard: dashboard}
	_, err = run.run(ctx)
	return err
}

func contextExitError(err error) (*exitError, bool) {
	switch {
	case errors.Is(err, context.Canceled):
		return &exitError{code: 130, err: err}, true
	case errors.Is(err, context.DeadlineExceeded):
		return &exitError{code: 124, err: err}, true
	default:
		return nil, false
	}
}

func newContextExitError(err error) *exitError {
	exit, _ := contextExitError(err)
	return exit
}
