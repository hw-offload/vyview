package waveform

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type byteBudget struct {
	max       atomic.Int64
	readMu    sync.Mutex
	available int64
	readReady chan struct{}
	reserved  atomic.Int64
	download  atomic.Int64
	upload    atomic.Int64
	total     atomic.Int64
	stop      chan struct{}
	stopOnce  sync.Once

	// beforeCommit supports deterministic regression tests of the post-CAS
	// stop check; it is nil during measurements.
	beforeCommit func()
}

func newByteBudget(max int64) *byteBudget {
	budget := &byteBudget{available: max, readReady: make(chan struct{}), stop: make(chan struct{})}
	budget.max.Store(max)
	return budget
}

// Reserve records planned compatibility bytes. Only observed payload advances
// the positive cap: a large or short-filled request must not consume capacity
// that can still be used by actual payload. A zero cap disables both reservation
// limiting and the stop signal.
func (b *byteBudget) Reserve(n int64) error {
	if n < 0 {
		return fmt.Errorf("negative reservation")
	}
	for {
		if b.max.Load() > 0 {
			select {
			case <-b.stop:
				return errMaxTotalBytes
			default:
			}
		}
		current := b.reserved.Load()
		if b.beforeCommit != nil {
			b.beforeCommit()
		}
		if b.reserved.CompareAndSwap(current, current+n) {
			if b.max.Load() > 0 {
				select {
				case <-b.stop:
					return errMaxTotalBytes
				default:
				}
			}
			return nil
		}
	}
}

// prepareRead acquires actual-payload allowance before a body read. If all
// remaining allowance is held by concurrent reads, wait for release instead of
// mistaking outstanding allowance for observed payload. The commit function
// releases unused allowance after a short read.
func (b *byteBudget) prepareRead(ctx context.Context, d direction, p []byte) ([]byte, func(int) error, error) {
	grant := len(p)
	if b.max.Load() > 0 {
		for {
			select {
			case <-b.stop:
				return nil, nil, errMaxTotalBytes
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			default:
			}
			b.readMu.Lock()
			if b.available > 0 {
				grant = len(p)
				if int64(grant) > b.available {
					grant = int(b.available)
				}
				b.available -= int64(grant)
				b.readMu.Unlock()
				break
			}
			ready := b.readReady
			b.readMu.Unlock()
			if b.total.Load() >= b.max.Load() {
				b.stopOnce.Do(func() { close(b.stop) })
				return nil, nil, errMaxTotalBytes
			}
			select {
			case <-ready:
			case <-b.stop:
				return nil, nil, errMaxTotalBytes
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
	}
	return p[:grant], func(n int) error {
		return b.commitRead(d, grant, n)
	}, nil
}

func (b *byteBudget) commitRead(d direction, grant, n int) error {
	if n <= 0 {
		n = 0
	}
	var total int64
	if n > 0 {
		if d == upload {
			b.upload.Add(int64(n))
		} else {
			b.download.Add(int64(n))
		}
		total = b.total.Add(int64(n))
	}
	if b.max.Load() > 0 {
		b.readMu.Lock()
		if grant > n {
			b.available += int64(grant - n)
		}
		close(b.readReady)
		b.readReady = make(chan struct{})
		b.readMu.Unlock()
		if total >= b.max.Load() && n > 0 {
			b.stopOnce.Do(func() { close(b.stop) })
			return errMaxTotalBytes
		}
	}
	select {
	case <-b.stop:
		return errMaxTotalBytes
	default:
		return nil
	}
}

func (b *byteBudget) reached() bool {
	max := b.max.Load()
	return max > 0 && b.total.Load() >= max
}

func (b *byteBudget) snapshot() Budgets {
	return Budgets{
		ActualPayloadBytes: b.total.Load(), ActualDownloadBytes: b.download.Load(),
		ActualUploadBytes: b.upload.Load(), RequestedBytesReserved: b.reserved.Load(), OverheadIncluded: false,
	}
}

type zeroReader struct {
	mu         sync.Mutex
	remaining  atomic.Int64
	budget     *byteBudget
	ctx        context.Context
	onProgress func()
}

// uploadFill is the upload payload pattern; copying it is far cheaper than a
// byte-at-a-time fill at multi-gigabit rates.
var uploadFill = func() (b [32 << 10]byte) {
	for i := range b {
		b[i] = '0'
	}
	return b
}()

func (r *zeroReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	remaining := r.remaining.Load()
	if remaining == 0 {
		return 0, io.EOF
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	p, commit, err := r.budget.prepareRead(r.ctx, upload, p)
	if err != nil {
		return 0, err
	}
	for n := 0; n < len(p); {
		n += copy(p[n:], uploadFill[:])
	}
	r.remaining.Add(-int64(len(p)))
	if len(p) > 0 && r.onProgress != nil {
		r.onProgress()
	}
	if err := commit(len(p)); err != nil {
		return len(p), err
	}
	return len(p), nil
}

type transferEngine struct {
	client         *http.Client
	endpoints      EndpointMap
	counter        requestCounter
	budget         *byteBudget
	requestTimeout time.Duration
	inFlight       atomic.Int64
	requests       atomic.Uint64
}

func (e *transferEngine) Transfer(parent context.Context, d direction, stream int, block float64, phase, operation string) (TransferRecord, error) {
	record := TransferRecord{Phase: phase, Operation: operation, Direction: d, Stream: stream, StartedAt: time.Now().UTC()}
	var id uint64
	if d == download {
		id = e.counter.Next()
		record.RequestUUID = &id
	}
	rawURL, n, err := e.endpoints.TransferURL(d, stream, block, id)
	if err != nil {
		record.CompletedAt = time.Now().UTC()
		record.Error = "invalid_block"
		return record, err
	}
	record.Host = endpointHost(rawURL)
	record.RequestedBytes = n
	if err := e.budget.Reserve(n); err != nil {
		record.CompletedAt = time.Now().UTC()
		record.Error = classifyError(err)
		return record, err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	doWatchdog := startStallWatchdog(ctx, cancel, e.requestTimeout)
	defer doWatchdog.Stop()
	var body io.Reader
	var uploadCounter *zeroReader
	method := http.MethodGet
	if d == upload {
		method = http.MethodPost
		uploadCounter = &zeroReader{budget: e.budget, ctx: ctx, onProgress: doWatchdog.Reset}
		uploadCounter.remaining.Store(n)
		body = uploadCounter
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		doWatchdog.Stop()
		record.CompletedAt = time.Now().UTC()
		record.Error = classifyError(err)
		return record, err
	}
	if d == upload {
		req.ContentLength = n
		if n == 0 {
			req.Body = http.NoBody
		}
	}
	record.RequestContentLength = req.ContentLength
	record.RequestContentType = req.Header.Get("Content-Type")
	e.inFlight.Add(1)
	e.requests.Add(1)
	defer e.inFlight.Add(-1)
	start := time.Now()
	response, err := e.client.Do(req)
	doWatchdog.Stop()
	if err == nil && doWatchdog.Stalled() {
		_ = response.Body.Close()
		err = context.DeadlineExceeded
	} else if err != nil && doWatchdog.Stalled() && parent.Err() == nil {
		err = context.DeadlineExceeded
	}
	var readErr error
	if err == nil {
		record.Status = response.StatusCode
		record.Protocol = response.Proto
		record.ActualDownloadBytes, readErr = drainResponse(ctx, cancel, response, e.requestTimeout, e.budget)
	}
	cancel()
	if uploadCounter != nil {
		uploadCounter.mu.Lock()
		record.ActualUploadBytes = n - uploadCounter.remaining.Load()
		uploadCounter.mu.Unlock()
	}
	if err != nil {
		record.CompletedAt = time.Now().UTC()
		record.DurationMS = durationMilliseconds(start)
		record.Error = classifyError(err)
		return record, err
	}
	record.CompletedAt = time.Now().UTC()
	record.DurationMS = durationMilliseconds(start)
	if readErr != nil {
		record.Error = classifyError(readErr)
		return record, readErr
	}
	return record, nil
}

func durationMilliseconds(start time.Time) float64 {
	return float64(time.Since(start)) / float64(time.Millisecond)
}
