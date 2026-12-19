package mlab

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
	"github.com/m-lab/ndt7-client-go"
)

type config struct {
	list         bool
	downloadOnly bool
	uploadOnly   bool
	server       string
	country      string
	region       string
	sites        []string
	org          string
	machineType  string
	format       string
	progress     bool
	timeout      time.Duration
	ipVersion    string
	buildVersion string
}

func (c config) download() bool { return !c.uploadOnly }
func (c config) upload() bool   { return !c.downloadOnly }

func (c config) filters() Filters {
	return Filters{
		Country: strings.ToUpper(c.country), Region: strings.ToUpper(c.region),
		Sites: append([]string(nil), c.sites...), Org: c.org, MachineType: c.machineType,
	}
}

type dependencies struct {
	newClient  func(clientOptions) (measurementClient, error)
	newLocator func(locatorOptions) (ndt7.Locator, error)
	now        func() time.Time
}

func defaultDependencies() dependencies {
	return dependencies{newClient: newOfficialClient, newLocator: newOfficialLocator, now: time.Now}
}

// Options identifies the caller for one in-process M-Lab NDT7 measurement.
type Options struct {
	// ClientVersion identifies the caller to Locate and NDT7 servers.
	ClientVersion string
}

// Measure runs an official-client NDT7 download and upload against the
// nearest shared Locate target and reports scalar dashboard snapshots to sink.
// M-Lab publishes raw measurements, including the public IP address, under CC0.
func Measure(ctx context.Context, opts Options, sink output.Sink) error {
	return measure(ctx, opts, sink, defaultDependencies())
}

func measure(ctx context.Context, opts Options, sink output.Sink, deps dependencies) error {
	cfg := config{buildVersion: defaultBuildVersion, format: string(output.JSON), timeout: defaultTimeout, ipVersion: "auto"}
	if opts.ClientVersion != "" {
		cfg.buildVersion = opts.ClientVersion
	}
	writer, err := output.New(cfg.format, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	prepared := preparedRun{
		config: cfg, writer: writer,
		discovery: Discovery{
			Mode: "shared", Endpoint: sharedLocateEndpoint, Filters: cfg.filters(), Candidates: nil,
			SignedURLs: "redacted", AccessTokens: "redacted",
		},
	}
	return executePrepared(ctx, prepared, deps, sink)
}
