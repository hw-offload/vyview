package fastly

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

const capacityConnections = 8

func measureCapacity(ctx context.Context, cfg Config, sink shared.Sink, window time.Duration) (err error) {
	snapshot := shared.Instrumentation{Phase: shared.PhaseLatency, Status: shared.StatusRunning}
	emit := func() {
		if sink != nil {
			sink.Snapshot(snapshot)
		}
	}
	defer func() {
		snapshot.Phase, snapshot.Status = shared.PhaseComplete, shared.StatusComplete
		snapshot.Workers = nil
		if err != nil {
			snapshot.Phase, snapshot.Status = shared.PhaseError, shared.StatusError
			snapshot.StopReason = shared.StopReasonMeasurementError
			snapshot.DownloadBPS, snapshot.UploadBPS = nil, nil
			if status := refusalStatus(err); status != nil && status.Status == http.StatusTooManyRequests {
				snapshot.StopReason = "rate_limited"
			} else if errors.Is(err, context.Canceled) {
				snapshot.StopReason = shared.StopReasonCanceled
			} else if errors.Is(err, context.DeadlineExceeded) {
				snapshot.StopReason = shared.StopReasonTimeout
			}
		}
		emit()
	}()
	emit()
	var clients []*protocolClient
	for range capacityConnections {
		client, clientErr := newProtocolClient(cfg, cfg.Version)
		if clientErr != nil {
			return clientErr
		}
		if transport, ok := client.client.Transport.(*http.Transport); ok {
			transport = transport.Clone()
			transport.HTTP2 = &http.HTTP2Config{
				MaxReceiveBufferPerStream:     4 << 20,
				MaxReceiveBufferPerConnection: 4 << 20,
			}
			client.client.Transport = transport
		}
		defer client.client.CloseIdleConnections()
		clients = append(clients, client)
	}
	var pings []float64
	var requests uint64
	for i := range 6 {
		_, _, value, pingErr := clients[0].ping(ctx)
		requests++
		if pingErr != nil {
			return pingErr
		}
		if i > 0 {
			pings = append(pings, value)
		}
	}
	latency := latencySummary(pings)
	snapshot.LatencyMS, snapshot.JitterMS = floatPointer(latency.Median), floatPointer(latency.Jitter)
	for _, up := range []bool{false, true} {
		snapshot.Phase = shared.PhaseDownload
		size := min(cfg.MaxPayloadSize, uint64(100_000_000))
		if up {
			snapshot.Phase = shared.PhaseUpload
			size = min(size, uint64(50_000_000))
		}
		workers := len(clients)
		snapshot.Workers = &workers
		progress := func(bytes, count uint64) {
			current := requests + count
			snapshot.Requests = &current
			if up {
				snapshot.UploadBytes = &bytes
			} else {
				snapshot.DownloadBytes = &bytes
			}
			emit()
		}
		progress(0, 0)
		result, directionErr := capacityDirection(ctx, clients, up, size, window, progress)
		requests += result.requests
		progress(result.bytes, 0)
		if directionErr != nil {
			return directionErr
		}
		if up {
			snapshot.UploadBPS = floatPointer(result.bps)
		} else {
			snapshot.DownloadBPS = floatPointer(result.bps)
		}
		emit()
	}
	return nil
}

type capacityResult struct {
	bps           float64
	bytes         uint64
	measuredBytes uint64
	requests      uint64
}

// Count only transfers acknowledged inside the common measurement window.
// Drain the in-flight requests, but never credit late bytes or extend the
// denominator into a tail where most workers are already idle. A request still
// in flight when the window closes gets a bounded grace and is then canceled;
// that, or its own timeout after the close, ends the worker without voiding
// the bytes the other connections acknowledged in time.
func capacityDirection(parent context.Context, clients []*protocolClient, up bool, size uint64, window time.Duration, progress func(uint64, uint64)) (capacityResult, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	start := time.Now()
	until := start.Add(window)
	drainCtx, stopDrain := context.WithDeadline(ctx, until.Add(min(window, 2*time.Second)))
	defer stopDrain()
	var failed atomic.Bool
	var bytes, acknowledged, requests atomic.Uint64
	done := make(chan error, len(clients))
	for _, client := range clients {
		go func() {
			payload := min(size, uint64(100_000))
			for time.Now().Before(until) && ctx.Err() == nil {
				requests.Add(1)
				started := time.Now()
				var sample TransferSample
				if up {
					sample = client.upload(drainCtx, payload)
				} else {
					sample = client.download(drainCtx, payload)
				}
				bytes.Add(sample.ActualBytes)
				if sample.Status != "succeeded" {
					if !failed.Load() && parent.Err() == nil && !time.Now().Before(until) && sample.Error != nil &&
						(sample.Error.Kind == "timeout" || sample.Error.Kind == "canceled") {
						done <- nil
						return
					}
					err := sample.cause
					if err == nil {
						err = sample.Error
					}
					if err == nil {
						err = errors.New("transfer failed without an acknowledgment")
					}
					failed.Store(true)
					done <- err
					cancel()
					return
				}
				if time.Now().Before(until) {
					acknowledged.Add(sample.ActualBytes)
				}
				target := float64(sample.ActualBytes) / time.Since(started).Seconds()
				payload = max(min(size, uint64(100_000)), uint64(min(float64(size), float64(payload)*4, target)))
			}
			done <- ctx.Err()
		}()
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var firstErr error
	for remaining := len(clients); remaining > 0; {
		select {
		case err := <-done:
			remaining--
			if firstErr == nil {
				firstErr = err
			}
		case <-tick.C:
			progress(bytes.Load(), requests.Load())
		}
	}
	result := capacityResult{bytes: bytes.Load(), measuredBytes: acknowledged.Load(), requests: requests.Load()}
	if parent.Err() != nil {
		firstErr = parent.Err()
	}
	if firstErr == nil && acknowledged.Load() == 0 {
		firstErr = errors.New("no acknowledged throughput samples")
	}
	if firstErr == nil {
		result.bps = float64(result.measuredBytes) * 8 / window.Seconds()
	}
	return result, firstErr
}
