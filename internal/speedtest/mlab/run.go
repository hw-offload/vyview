package mlab

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
	"github.com/m-lab/ndt7-client-go"
	"github.com/m-lab/ndt7-client-go/spec"
)

const (
	warningHiddenErrors    = "official ndt7-client-go discards post-start transport errors; degradation is inferred from samples and outer context"
	warningReadLimit       = "official ndt7-client-go has a 1 MiB receive limit; NDT7 messages above 1 MiB through 16 MiB are unsupported"
	cancellationDrainLimit = 100 * time.Millisecond
)

type preparedRun struct {
	config     config
	writer     *output.Writer
	serviceURL *url.URL
	sourceIP   netip.Addr
	token      string
	discovery  Discovery
}

func executePrepared(ctx context.Context, prepared preparedRun, deps dependencies, sink output.Sink) error {
	stderr := output.Synchronize(prepared.writer.Err)
	prepared.writer.Err = stderr
	instrumentation := &runInstrumentation{instrumenter: sink}
	instrumentation.discoveryStarted()

	emitter := newEventEmitter(prepared.writer, prepared.config.progress)
	started := deps.now().UTC()
	result := newResult(started, prepared.discovery, prepared.config.buildVersion)
	emitter.event("run_started", "", map[string]any{
		"schema_version": schemaVersion,
		"provider":       "mlab",
		"protocol":       "ndt7",
	})

	runCtx, cancel := context.WithTimeout(ctx, prepared.config.timeout)
	defer cancel()

	code := 0
	if prepared.config.list {
		code = runList(runCtx, prepared, deps, result, emitter, instrumentation)
	} else {
		result.Warnings = append(result.Warnings, warningHiddenErrors, warningReadLimit)
		code = runMeasurement(runCtx, prepared, deps, result, emitter, instrumentation)
	}
	result.EndedAt = deps.now().UTC()
	switch code {
	case 124:
		instrumentation.failed(output.StopReasonTimeout)
	case 130:
		instrumentation.failed(output.StopReasonCanceled)
	default:
		instrumentation.complete(result.Status)
	}
	emitter.event("run_completed", "", map[string]any{"status": result.Status})

	if err := emitter.close(); err != nil {
		instrumentation.failed(output.StopReasonOutputError)
		return exitError(1, "write provider event: %s", Redact(err.Error()))
	}
	if err := renderResult(prepared.writer, result); err != nil {
		instrumentation.failed(output.StopReasonRenderFailed)
		return exitError(1, "write result: %s", Redact(err.Error()))
	}
	if code != 0 {
		err := fmt.Errorf("mlab operation ended with status %s", result.Status)
		if len(result.Errors) > 0 {
			err = fmt.Errorf("%w: %s", err, result.Errors[0].Message)
		}
		return &ExitError{code: code, err: err}
	}
	return nil
}

func discoveryFailureExitCode(ctx context.Context, result *Result, err error) int {
	result.Status = "failed"
	result.Errors = append(result.Errors, discoveryIssue("", err))
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return 124
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		result.Status = "canceled"
		return 130
	}
	return 4
}

func runList(ctx context.Context, prepared preparedRun, deps dependencies, result *Result, emitter *eventEmitter, instrumentation *runInstrumentation) int {
	locator, err := deps.newLocator(locatorOptions{
		priorityToken: prepared.token,
		filters:       prepared.config.filters(),
		ipVersion:     prepared.config.ipVersion,
		sourceIP:      prepared.sourceIP,
		version:       prepared.config.buildVersion,
	})
	if err != nil {
		result.Status = "failed"
		result.Errors = append(result.Errors, Issue{Code: "configuration_failed", Message: Redact(err.Error())})
		instrumentation.failed(output.StopReasonMeasurementError)
		return 2
	}
	observer := newRunObserver(result, emitter, instrumentation)
	recording := &recordingLocator{base: locator, observer: observer, download: true, upload: true, version: prepared.config.buildVersion}
	_, err = recording.Nearest(ctx, "ndt/ndt7")
	if err != nil {
		return discoveryFailureExitCode(ctx, result, err)
	}
	result.Status = "complete"
	return 0
}

func runMeasurement(ctx context.Context, prepared preparedRun, deps dependencies, result *Result, emitter *eventEmitter, instrumentation *runInstrumentation) int {
	observer := newRunObserver(result, emitter, instrumentation)
	options := clientOptions{
		download:   prepared.config.download(),
		upload:     prepared.config.upload(),
		server:     prepared.config.server,
		serviceURL: prepared.serviceURL,
		ipVersion:  prepared.config.ipVersion,
		sourceIP:   prepared.sourceIP,
		version:    prepared.config.buildVersion,
	}
	if prepared.discovery.Mode == "shared" || prepared.discovery.Mode == "priority" {
		locator, err := deps.newLocator(locatorOptions{
			priorityToken: prepared.token,
			filters:       prepared.config.filters(),
			ipVersion:     prepared.config.ipVersion,
			sourceIP:      prepared.sourceIP,
			version:       prepared.config.buildVersion,
		})
		if err != nil {
			result.Status = "failed"
			result.Errors = append(result.Errors, Issue{Code: "configuration_failed", Message: Redact(err.Error())})
			instrumentation.failed(output.StopReasonMeasurementError)
			return 2
		}
		recording := &recordingLocator{
			base: locator, observer: observer, download: options.download, upload: options.upload, version: options.version,
		}
		targets, err := recording.Nearest(ctx, "ndt/ndt7")
		if err != nil {
			return discoveryFailureExitCode(ctx, result, err)
		}
		options.locator = &cachedLocator{targets: targets}
	}
	client, err := deps.newClient(options)
	if err != nil {
		result.Status = "failed"
		result.Errors = append(result.Errors, Issue{Code: "configuration_failed", Message: Redact(err.Error())})
		instrumentation.failed(output.StopReasonMeasurementError)
		return 2
	}
	if options.locator == nil {
		observer.discoveryStarted()
		instrumentation.discoveryCompleted()
		emitter.event("discovery_completed", "", map[string]any{
			"candidate_count": 1,
			"mode":            prepared.discovery.Mode,
			"signed_urls":     "redacted",
		})
	}

	primaryCount := 0
	interrupted := false
	targetExhausted := false
	for _, name := range []string{output.PhaseDownload, output.PhaseUpload} {
		if (name == "download" && !options.download) || (name == "upload" && !options.upload) {
			continue
		}
		if ctx.Err() != nil {
			interrupted = true
			direction, issues := summarizeUnstartedDirection(name, ctx.Err())
			result.Directions[name] = direction
			result.Errors = append(result.Errors, issues...)
			for _, issue := range issues {
				emitter.event("error", name, issue)
			}
			continue
		}

		samples := latestSamples{}
		var channel <-chan spec.Measurement
		var startErr, drainErr error
		instrumentation.directionStarted(name)
		emitter.event("direction_started", name, map[string]any{"direction": name})
		emitter.progressf("%s started", name)

		directionCtx, cancelDirection := context.WithCancel(ctx)
		if name == "download" {
			channel, startErr = client.StartDownload(directionCtx)
		} else {
			channel, startErr = client.StartUpload(directionCtx)
		}
		if ctx.Err() == nil && errors.Is(startErr, ndt7.ErrNoTargets) {
			targetExhausted = true
		}
		if startErr == nil {
			observer.selectFQDN(client.ServerFQDN())
			drainErr = drainDirection(directionCtx, channel, name, &samples, emitter, instrumentation)
			if drainErr != nil {
				interrupted = true
			}
		}
		cancelDirection()

		direction, warnings, issues, primary := summarizeDirection(name, samples, startErr, drainErr)
		for index := range issues {
			if issues[index].Code != "start_failed" {
				continue
			}
			if observer.discoveryError() != nil {
				issues[index] = discoveryIssue(name, startErr)
			} else if ctxErr := ctx.Err(); ctxErr != nil {
				if errors.Is(ctxErr, context.DeadlineExceeded) {
					issues[index].Code = "deadline_exceeded"
				} else if errors.Is(ctxErr, context.Canceled) {
					issues[index].Code = "canceled"
					direction.Status = "canceled"
				}
				if errors.Is(startErr, ndt7.ErrNoTargets) {
					issues[index].Message = Redact(ctxErr.Error())
				}
			} else if errors.Is(startErr, ndt7.ErrNoTargets) {
				issues[index].Code = "no_usable_candidate"
			}
		}
		result.Directions[name] = direction
		result.Warnings = append(result.Warnings, warnings...)
		result.Errors = append(result.Errors, issues...)
		if primary {
			primaryCount++
		}
		instrumentation.directionCompleted(name, direction, errors.Join(startErr, drainErr, ctx.Err()))
		for _, issue := range issues {
			emitter.event("error", name, issue)
		}
		emitter.event("direction_completed", name, direction)
		emitter.progressf("%s ended with status %s", name, direction.Status)
	}

	requested := 1
	if options.download && options.upload {
		requested = 2
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		result.Status = "failed"
		return 124
	case errors.Is(ctx.Err(), context.Canceled):
		result.Status = "canceled"
		result.Warnings = append(result.Warnings, "cancellation cannot delete already-created M-Lab server records; they remain public indefinitely under CC0")
		return 130
	case primaryCount == requested && !interrupted && ctx.Err() == nil:
		result.Status = "complete"
		return 0
	case primaryCount > 0:
		result.Status = "partial"
		return 6
	case observer.discoveryError() != nil || targetExhausted:
		result.Status = "failed"
		return 4
	default:
		result.Status = "failed"
		return 5
	}
}

func drainDirection(ctx context.Context, channel <-chan spec.Measurement, name string, samples *latestSamples, emitter *eventEmitter, instrumentation *runInstrumentation) error {
	for {
		select {
		case measurement, ok := <-channel:
			if !ok {
				// The producer also closes the channel when the run is cancelled;
				// a cancelled run must report that, not success.
				return ctx.Err()
			}
			samples.add(measurement)
			instrumentation.measurement(name, measurement)
			emitMeasurement(emitter, name, measurement)
		case <-ctx.Done():
			// Keep collecting so the official unbuffered producer is not blocked on
			// channel writes while officialClient closes its tracked net.Conn via
			// context.AfterFunc. Keep a bounded join for non-closing test channels.
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				for range channel {
				}
			}()
			timer := time.NewTimer(cancellationDrainLimit)
			defer timer.Stop()
			select {
			case <-drained:
			case <-timer.C:
			}
			return ctx.Err()
		}
	}
}

func emitMeasurement(emitter *eventEmitter, name string, measurement spec.Measurement) {
	if name == "download" && measurement.Origin == spec.OriginClient && measurement.AppInfo != nil {
		appInfo := measurement.AppInfo
		throughput := rateMbps(appInfo.NumBytes, appInfo.ElapsedTime)
		emitter.measurement("measurement", name, map[string]any{
			"direction": name, "source": "client_app_info", "elapsed_us": appInfo.ElapsedTime,
			"bytes": appInfo.NumBytes, "throughput_mbps": throughput,
		})
		if throughput != nil {
			emitter.progressf("download: %.3f Mbit/s (client AppInfo)", *throughput)
		}
	}
	if name == "upload" && measurement.Origin == spec.OriginServer && measurement.TCPInfo != nil {
		tcpInfo := measurement.TCPInfo
		throughput := rateMbps(tcpInfo.BytesReceived, tcpInfo.ElapsedTime)
		emitter.measurement("measurement", name, map[string]any{
			"direction": name, "source": "server_tcp_info", "elapsed_us": tcpInfo.ElapsedTime,
			"bytes_received": tcpInfo.BytesReceived, "throughput_mbps": throughput,
		})
		if throughput != nil {
			emitter.progressf("upload: %.3f Mbit/s (server TCPInfo.BytesReceived)", *throughput)
		}
	}
}
