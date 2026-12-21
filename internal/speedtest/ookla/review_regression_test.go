package ookla

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func plaintextTestConn(ctx context.Context, conn net.Conn, timeout time.Duration) *nativeConn {
	native := newNativeConn(ctx, conn, timeout)
	native.state = stateReady
	native.stream.codec.mode = modePlaintext
	native.stream.codec.detected = true
	return native
}

func TestDownloadRefreshesInactivityDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		native := plaintextTestConn(context.Background(), client, 80*time.Millisecond)
		defer native.Close()
		serverDone := make(chan error, 1)
		go func() {
			defer server.Close()
			reader := bufio.NewReader(server)
			command, err := reader.ReadString('\n')
			if err != nil {
				serverDone <- err
				return
			}
			if command != "DOWNLOAD 6\n" {
				serverDone <- fmt.Errorf("command %q", command)
				return
			}
			for i := 0; i < 6; i++ {
				time.Sleep(40 * time.Millisecond)
				if _, err := server.Write([]byte{byte(i)}); err != nil {
					serverDone <- err
					return
				}
			}
			serverDone <- nil
		}()
		start := time.Now()
		var bytesRead int64
		read, err := native.download(context.Background(), 6, func(count int64) {
			bytesRead += count
			if bytesRead == 6 {
				// Ensure the peer has closed before the client handles the final read.
				synctest.Wait()
			}
		})
		if err != nil || read != 6 || bytesRead != 6 {
			t.Fatalf("progressing DOWNLOAD = %d/%d, %v", read, bytesRead, err)
		}
		if elapsed := time.Since(start); elapsed <= native.timeout {
			t.Fatalf("regression fixture did not exceed the inactivity timeout: %v", elapsed)
		}
		if err := <-serverDone; err != nil {
			t.Fatal(err)
		}
	})
}

type partialUploadConn struct {
	commandDone         bool
	bodyWrites          int
	cancelAfter         int
	failCommand         bool
	partialCommandError bool
	written             bytes.Buffer
	response            *bytes.Reader
	deadlines           []time.Time
}

func (c *partialUploadConn) Read(p []byte) (int, error) {
	if c.response == nil {
		c.response = bytes.NewReader([]byte("OK\n"))
	}
	return c.response.Read(p)
}
func (c *partialUploadConn) Write(p []byte) (int, error) {
	if c.failCommand && !c.commandDone {
		return 0, errors.New("command write failed")
	}
	if c.partialCommandError && !c.commandDone {
		c.commandDone = true
		if len(p) > 4 {
			p = p[:4]
		}
		n, _ := c.written.Write(p)
		return n, errors.New("partial command write failed")
	}
	if !c.commandDone {
		c.commandDone = true
		return c.written.Write(p)
	}
	c.bodyWrites++
	if c.cancelAfter > 0 && c.bodyWrites > c.cancelAfter {
		return 0, context.Canceled
	}
	if len(p) > 4 {
		p = p[:4]
	}
	return c.written.Write(p)
}
func (c *partialUploadConn) Close() error         { return nil }
func (c *partialUploadConn) LocalAddr() net.Addr  { return &net.TCPAddr{} }
func (c *partialUploadConn) RemoteAddr() net.Addr { return &net.TCPAddr{} }
func (c *partialUploadConn) SetDeadline(deadline time.Time) error {
	c.deadlines = append(c.deadlines, deadline)
	return nil
}
func (c *partialUploadConn) SetReadDeadline(time.Time) error  { return nil }
func (c *partialUploadConn) SetWriteDeadline(time.Time) error { return nil }

func TestUploadRefreshesWriteAndResponseDeadlines(t *testing.T) {
	fake := &partialUploadConn{}
	native := plaintextTestConn(context.Background(), fake, 80*time.Millisecond)
	defer native.Close()
	native.random = bytes.NewReader(make([]byte, 100))
	account, err := native.upload(context.Background(), 100, 1, 60, nil)
	if err != nil {
		t.Fatal(err)
	}
	if account.BodyBytes == 0 || account.CommandWireBytes == 0 {
		t.Fatalf("incomplete upload account: %+v", account)
	}
	// Initial command, post-command body, each short body write, and response
	// each receive a fresh inactivity/response deadline.
	if len(fake.deadlines) < 5 {
		t.Fatalf("deadline refreshes=%d, want at least 5", len(fake.deadlines))
	}
	for i := 1; i < len(fake.deadlines); i++ {
		if fake.deadlines[i].Before(fake.deadlines[i-1]) {
			t.Fatalf("deadline moved backwards at %d: %v", i, fake.deadlines)
		}
	}
}

func TestUploadAccountsForPartialCommandWrite(t *testing.T) {
	fake := &partialUploadConn{partialCommandError: true}
	native := plaintextTestConn(context.Background(), fake, time.Second)
	defer native.Close()
	native.random = bytes.NewReader(make([]byte, 100))
	account, err := native.upload(context.Background(), 100, 1, 60, nil)
	if err == nil || account.CommandWireBytes != 4 || account.BodyBytes != 0 {
		t.Fatalf("partial command account=%+v err=%v", account, err)
	}
}

func TestServerUploadRateMultiplicationChecked(t *testing.T) {
	if rate, err := serverUploadRate(serverUploadSample{Bytes: 1000, ElapsedUs: 2000}); err != nil || rate != 500000 {
		t.Fatalf("server rate=%d, %v", rate, err)
	}
	if _, err := serverUploadRate(serverUploadSample{Bytes: math.MaxInt64, ElapsedUs: 1}); err == nil {
		t.Fatal("accepted overflowing server bandwidth multiplication")
	}
}

func runLoopbackConfiguration(t *testing.T, server *mockNativeServer, configure func(*runOptions, *configuration)) Result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	writer, err := output.New("json", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	options := defaultRunOptions()
	options.noUpload = true
	options.noPacketLoss = true
	options.downloadDuration = 200 * time.Millisecond
	options.downloadDurationSet = true
	config := configuration{Engine: defaultEngineSettings()}
	config.Engine.Download.MinDurationSeconds = 0
	if configure != nil {
		configure(&options, &config)
	}
	host, portText, err := net.SplitHostPort(server.address())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	runner := &runner{options: options, writer: writer, stderr: &stderr, config: config, server: Server{Host: host, Port: port}}
	if err := runner.run(context.Background()); err != nil {
		t.Fatalf("loopback run: %v; stderr=%s", err, stderr.String())
	}
	var result Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func transferRunnerForServer(t *testing.T, server *mockNativeServer, options runOptions, config configuration) *runner {
	t.Helper()
	writer, err := output.New("json", io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(server.address())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	return &runner{
		options: options, writer: writer, stderr: io.Discard, config: config,
		server: Server{Host: host, Port: port},
	}
}

func TestRunTransferReturnsLastWorkerErrorAfterMeasuredBytes(t *testing.T) {
	server := newMockNativeServer(t)
	server.failDownloadAfter = 1
	options := defaultRunOptions()
	options.downloadDuration = time.Second
	options.downloadDurationSet = true
	options.maxDownloadBytes = 0
	options.maxTotalBytes = 0
	config := configuration{Engine: defaultEngineSettings()}
	config.Engine.Download.MinDurationSeconds = 0
	config.Engine.Download.PacketSizeBytes = 64
	config.Engine.Download.MaxBytesPerConnection = 0
	runner := transferRunnerForServer(t, server, options, config)
	_, err := runner.runTransfer(context.Background(), "download", config.Engine.Download, 0)
	if err == nil || !strings.Contains(err.Error(), "DOWNLOAD counted body") {
		t.Fatalf("last worker error was lost: %v", err)
	}
	server.errMu.Lock()
	defer server.errMu.Unlock()
	if len(server.downloadSizes) != 2 {
		t.Fatalf("download attempts=%d, want a success followed by a failure", len(server.downloadSizes))
	}
}

func TestRunTransferInitialWorkersAboveScalingMaximumDoNotDeadlock(t *testing.T) {
	server := newMockNativeServer(t)
	options := defaultRunOptions()
	options.downloadDuration = time.Second
	options.downloadDurationSet = true
	options.maxDownloadBytes = 4096
	options.maxTotalBytes = 4096
	config := configuration{Engine: defaultEngineSettings()}
	config.Engine.Download.MinDurationSeconds = 0
	config.Engine.Download.PacketSizeBytes = 1024
	config.Engine.Download.ThreadCount = 3
	config.Engine.Download.Scaling.MaxConnections = 1
	runner := transferRunnerForServer(t, server, options, config)
	done := make(chan error, 1)
	go func() {
		_, err := runner.runTransfer(context.Background(), "download", config.Engine.Download, 0)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("transfer with oversized initial worker count: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("transfer deadlocked waiting for worker completion notifications")
	}
}

func TestDownloadMaxBytesPerConnectionPrecedesPacketSize(t *testing.T) {
	server := newMockNativeServer(t)
	result := runLoopbackConfiguration(t, server, func(options *runOptions, config *configuration) {
		config.Engine.Download.PacketSizeBytes = 1024
		config.Engine.Download.MaxBytesPerConnection = 2048
		options.maxDownloadBytes = 2048
		options.maxTotalBytes = 2048
	})
	if result.Download.Bytes != 2048 {
		t.Fatalf("download bytes=%d", result.Download.Bytes)
	}
	server.errMu.Lock()
	defer server.errMu.Unlock()
	if len(server.downloadSizes) == 0 {
		t.Fatal("no DOWNLOAD command")
	}
	for _, size := range server.downloadSizes {
		if size != 2048 {
			t.Fatalf("DOWNLOAD N=%d, want maxBytesPerConnection=2048", size)
		}
	}
}

func TestOrdinaryProgressOneStopsStageBeforeTimer(t *testing.T) {
	server := newMockNativeServer(t)
	server.downloadDelay = 30 * time.Millisecond
	start := time.Now()
	result := runLoopbackConfiguration(t, server, func(options *runOptions, config *configuration) {
		config.Engine.Download.PacketSizeBytes = 1
		config.Engine.Download.MaxBytesPerConnection = 74
		options.downloadDuration = 700 * time.Millisecond
		options.maxDownloadBytes = 0
		options.maxTotalBytes = 0
	})
	if result.Download.Bytes < 74 {
		t.Fatalf("download bytes=%d", result.Download.Bytes)
	}
	if elapsed := time.Since(start); elapsed >= 600*time.Millisecond {
		t.Fatalf("progress=1 did not stop before stage timer: %v", elapsed)
	}
}

type serializedStderr struct {
	active       atomic.Int32
	calls        atomic.Int32
	firstEntered chan struct{}
	secondCalled chan struct{}
	release      chan struct{}
	overlap      atomic.Bool
}

func (w *serializedStderr) Write(p []byte) (int, error) {
	if !w.active.CompareAndSwap(0, 1) {
		w.overlap.Store(true)
	}
	call := w.calls.Add(1)
	if call == 1 {
		close(w.firstEntered)
		<-w.release
	}
	if call == 2 {
		close(w.secondCalled)
	}
	w.active.Store(0)
	return len(p), nil
}

func TestProgressAndDiagnosticsSerializeStderr(t *testing.T) {
	shared := &serializedStderr{firstEntered: make(chan struct{}), secondCalled: make(chan struct{}), release: make(chan struct{})}
	writer, _ := output.New("human", io.Discard, shared)
	runner := &runner{options: runOptions{progress: true, verbose: 1}, writer: writer, stderr: shared}
	firstDone := make(chan struct{})
	go func() { runner.diagnostic("first diagnostic"); close(firstDone) }()
	<-shared.firstEntered
	secondDone := make(chan error, 1)
	go func() { secondDone <- runner.progress("second progress") }()
	select {
	case <-shared.secondCalled:
		t.Fatal("progress entered stderr while diagnostic held it")
	case <-time.After(20 * time.Millisecond):
	}
	close(shared.release)
	<-firstDone
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	if shared.overlap.Load() || shared.calls.Load() != 2 {
		t.Fatalf("stderr calls=%d overlap=%v", shared.calls.Load(), shared.overlap.Load())
	}
}

func TestRunTransferCancellationWithBytesAndWorkerFailureWithZeroBytes(t *testing.T) {
	t.Run("parent cancellation with bytes > 0 returns context.Canceled", func(t *testing.T) {
		for iter := 0; iter < 5; iter++ {
			server := newMockNativeServer(t)
			server.downloadDelay = 5 * time.Millisecond
			options := defaultRunOptions()
			options.downloadDuration = 2 * time.Second
			options.downloadDurationSet = true
			options.maxDownloadBytes = 0
			options.maxTotalBytes = 0
			options.timeout = time.Second
			cfg := configuration{Engine: defaultEngineSettings()}
			cfg.Engine.Download.MinDurationSeconds = 0
			cfg.Engine.Download.PacketSizeBytes = 1024
			cfg.Engine.Download.MaxBytesPerConnection = 0
			r := transferRunnerForServer(t, server, options, cfg)

			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				// Wait until at least one DOWNLOAD has started and bytes have flowed, then cancel.
				deadline := time.Now().Add(time.Second)
				for time.Now().Before(deadline) {
					server.errMu.Lock()
					started := len(server.downloadSizes) > 0
					server.errMu.Unlock()
					if started {
						time.Sleep(15 * time.Millisecond)
						cancel()
						return
					}
					time.Sleep(time.Millisecond)
				}
				cancel()
			}()
			_, err := r.runTransfer(ctx, "download", cfg.Engine.Download, 0)
			cancel()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("iter %d: canceled transfer with bytes>0 returned err=%v, want context.Canceled", iter, err)
			}
		}
	})

	t.Run("worker failure with bytes == 0 returns actual worker error", func(t *testing.T) {
		for iter := 0; iter < 5; iter++ {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := listener.Addr().String()
			_ = listener.Close() // deterministic dial failure with 0 bytes transferred
			host, portText, _ := net.SplitHostPort(addr)
			port, _ := strconv.Atoi(portText)
			writer, _ := output.New("json", io.Discard, io.Discard)
			options := defaultRunOptions()
			options.downloadDuration = time.Second
			options.downloadDurationSet = true
			options.timeout = time.Second
			cfg := configuration{Engine: defaultEngineSettings()}
			cfg.Engine.Download.MinDurationSeconds = 0
			cfg.Engine.Download.ThreadCount = 1
			r := &runner{options: options, writer: writer, stderr: io.Discard, config: cfg, server: Server{Host: host, Port: port}}
			_, runErr := r.runTransfer(context.Background(), "download", cfg.Engine.Download, 0)
			if runErr == nil {
				t.Fatalf("iter %d: expected dial error", iter)
			}
			if strings.Contains(runErr.Error(), "all native transfer workers exited without measured data") {
				t.Fatalf("iter %d: real worker error was masked: %v", iter, runErr)
			}
			if !strings.Contains(runErr.Error(), "native TCP dial") {
				t.Fatalf("iter %d: unexpected worker error: %v", iter, runErr)
			}
		}
	})

	t.Run("clean worker exit with bytes == 0 falls back to no-data error", func(t *testing.T) {
		server := newMockNativeServer(t)
		options := defaultRunOptions()
		options.downloadDuration = time.Second
		options.downloadDurationSet = true
		options.maxDownloadBytes = 100 // < 4096 and < PacketSizeBytes -> immediate errStageComplete
		options.maxTotalBytes = 100
		cfg := configuration{Engine: defaultEngineSettings()}
		cfg.Engine.Download.MinDurationSeconds = 0
		cfg.Engine.Download.PacketSizeBytes = 8192
		cfg.Engine.Download.MaxBytesPerConnection = 0
		r := transferRunnerForServer(t, server, options, cfg)
		_, err := r.runTransfer(context.Background(), "download", cfg.Engine.Download, 0)
		if err == nil || !strings.Contains(err.Error(), "all native transfer workers exited without measured data") {
			t.Fatalf("zero-byte clean exit err = %v", err)
		}
	})
}

type scriptedUploadConn struct {
	commandsRemaining int
	chunks            []int
	readBuf           *bytes.Reader
	written           bytes.Buffer
}

func (c *scriptedUploadConn) Read(p []byte) (int, error) {
	return c.readBuf.Read(p)
}

func (c *scriptedUploadConn) Write(p []byte) (int, error) {
	if c.commandsRemaining > 0 {
		c.commandsRemaining--
		return c.written.Write(p)
	}
	if len(c.chunks) > 0 {
		limit := c.chunks[0]
		c.chunks = c.chunks[1:]
		if len(p) > limit {
			p = p[:limit]
		}
	}
	return c.written.Write(p)
}
func (c *scriptedUploadConn) Close() error                     { return nil }
func (c *scriptedUploadConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *scriptedUploadConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *scriptedUploadConn) SetDeadline(time.Time) error      { return nil }
func (c *scriptedUploadConn) SetReadDeadline(time.Time) error  { return nil }
func (c *scriptedUploadConn) SetWriteDeadline(time.Time) error { return nil }

func TestUploadOver300msDoesNotReAddWarmupBodyBytes(t *testing.T) {
	runCase := func(t *testing.T, writeTimes []time.Duration) int64 {
		t.Helper()
		// Skip HI, CAPABILITIES, and UPLOAD command writes; split body into 400 + 580 bytes.
		fake := &scriptedUploadConn{
			commandsRemaining: 3,
			chunks:            []int{400, 580},
			readBuf:           bytes.NewReader([]byte("HELLO test 1.2.3 build\nCAPABILITIES\nOK\n")),
		}
		base := time.Unix(1000, 0)
		nowTimes := make([]time.Time, 0, len(writeTimes)+1)
		nowTimes = append(nowTimes, base)
		for _, offset := range writeTimes {
			nowTimes = append(nowTimes, base.Add(offset))
		}
		nowIdx := 0

		writer, _ := output.New("json", io.Discard, io.Discard)
		options := defaultRunOptions()
		options.uploadDuration = time.Second
		options.uploadDurationSet = true
		options.maxUploadBytes = 1000
		options.maxTotalBytes = 1000
		options.timeout = time.Second
		cfg := configuration{Engine: defaultEngineSettings()}
		cfg.Engine.Upload.DurationSeconds = 1
		cfg.Engine.Upload.MinDurationSeconds = 0
		cfg.Engine.Upload.PacketSizeBytes = 1000
		cfg.Engine.Upload.ThreadCount = 1
		cfg.Engine.Upload.Scaling.MaxConnections = 1
		cfg.Engine.Upload.ServerUploadEnabled = false

		r := &runner{
			options: options, writer: writer, stderr: io.Discard, config: cfg,
			server: Server{Host: "127.0.0.1", Port: 8080},
			dial: func(ctx context.Context, _ string, _ net.IP, timeout time.Duration) (*nativeConn, error) {
				conn := newNativeConn(ctx, fake, timeout)
				conn.stream.codec.mode = modePlaintext
				conn.stream.codec.detected = true
				conn.random = bytes.NewReader(make([]byte, 2000))
				conn.now = func() time.Time {
					if nowIdx >= len(nowTimes) {
						return nowTimes[len(nowTimes)-1]
					}
					v := nowTimes[nowIdx]
					nowIdx++
					return v
				}
				return conn, nil
			},
		}
		res, err := r.runTransfer(context.Background(), "upload", cfg.Engine.Upload, 0)
		if err != nil {
			t.Fatalf("runTransfer upload: %v", err)
		}
		return res.Bytes
	}

	// Plaintext command "UPLOAD 1000 1000 16\n" is 20 bytes -> body is 980 bytes (400 + 580).
	// >300ms upload: 400 bytes during warm-up (100ms), 580 bytes after warm-up (350ms).
	// WarmupBodyBytes (400) must NOT be re-added -> total 20 + 580 = 600.
	if got := runCase(t, []time.Duration{100 * time.Millisecond, 350 * time.Millisecond}); got != 600 {
		t.Fatalf("upload >300ms bytes = %d, want 600 (WarmupBodyBytes must not be re-added)", got)
	}
	// <300ms upload: all body bytes written inside warm-up (50ms, 100ms) -> fallback retains 20 + 980 = 1000.
	if got := runCase(t, []time.Duration{50 * time.Millisecond, 100 * time.Millisecond}); got != 1000 {
		t.Fatalf("upload <300ms fallback bytes = %d, want 1000", got)
	}
}

func TestRandomInclusiveNoOverflow(t *testing.T) {
	if got := randomInclusive(5, 5); got != 5 {
		t.Fatalf("equal bounds = %d, want 5", got)
	}
	if got := randomInclusive(10, 5); got != 10 {
		t.Fatalf("reversed bounds = %d, want 10", got)
	}
	if got := randomInclusive(0, math.MaxInt32); got < 0 || got > math.MaxInt32 {
		t.Fatalf("0..MaxInt32 = %d", got)
	}
	if got := randomInclusive(0, math.MaxInt); got < 0 {
		t.Fatalf("0..MaxInt = %d", got)
	}
	_ = randomInclusive(math.MinInt, math.MaxInt)
}

func TestUploadStatsTimeoutAfterSamplesDoesNotRetry(t *testing.T) {
	server := newMockNativeServer(t)
	server.capabilities = "CAPABILITIES UPLOAD_STATS\n"
	server.uploadStatsHandler = func(conn net.Conn, codec *commandCodec, _ []string, _ int) {
		server.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":3000,\"e\":30,\"i\":7}\n")
		// Hold the socket open without a terminator so the client hits its inactivity timeout.
		time.Sleep(400 * time.Millisecond)
	}
	options := defaultRunOptions()
	options.noDownload = true
	options.noPacketLoss = true
	options.uploadDuration = 2 * time.Second
	options.uploadDurationSet = true
	options.uploadSize = 1024
	options.maxUploadBytes = 1024
	options.maxTotalBytes = 1024
	options.timeout = 80 * time.Millisecond
	cfg := configuration{Engine: defaultEngineSettings()}
	cfg.Engine.Upload.MinDurationSeconds = 0
	cfg.Engine.Upload.PacketSizeBytes = 1024
	cfg.Engine.Upload.ThreadCount = 1
	cfg.Engine.Upload.Scaling.MaxConnections = 1

	r := transferRunnerForServer(t, server, options, cfg)
	res, err := r.runTransfer(context.Background(), "upload", cfg.Engine.Upload, 0)
	if err != nil {
		t.Fatalf("runTransfer upload: %v", err)
	}
	server.errMu.Lock()
	attempts := server.uploadStats
	server.errMu.Unlock()
	if attempts != 1 {
		t.Fatalf("UPLOAD_STATS attempts = %d, want 1 (timeout after samples must not retry)", attempts)
	}
	if res.Method != "server" || res.Bytes != 3000 || res.Elapsed != 30 {
		t.Fatalf("result = %+v, want server bytes=3000 elapsed=30", res)
	}
}

func TestMultiWorkerUploadStatsAggregateIsMonotonic(t *testing.T) {
	server := newMockNativeServer(t)
	server.capabilities = "CAPABILITIES UPLOAD_STATS\n"
	firstDone := make(chan struct{})
	server.uploadStatsHandler = func(conn net.Conn, codec *commandCodec, _ []string, attempt int) {
		if attempt == 1 {
			server.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":5000,\"e\":50,\"i\":2}\n")
			server.sendCommand(conn, codec, "OK\n")
			close(firstDone)
			return
		}
		// Ensure worker 2 delivers a smaller sample strictly AFTER worker 1's larger sample.
		<-firstDone
		time.Sleep(15 * time.Millisecond)
		server.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":1000,\"e\":10,\"i\":1}\n")
		server.sendCommand(conn, codec, "OK\n")
	}
	options := defaultRunOptions()
	options.noDownload = true
	options.noPacketLoss = true
	options.uploadDuration = time.Second
	options.uploadDurationSet = true
	options.uploadSize = 1024
	options.maxUploadBytes = 2048
	options.maxTotalBytes = 2048
	options.timeout = time.Second
	cfg := configuration{Engine: defaultEngineSettings()}
	cfg.Engine.Upload.MinDurationSeconds = 0
	cfg.Engine.Upload.PacketSizeBytes = 1024
	cfg.Engine.Upload.ThreadCount = 2
	cfg.Engine.Upload.Scaling.MaxConnections = 2

	r := transferRunnerForServer(t, server, options, cfg)
	res, err := r.runTransfer(context.Background(), "upload", cfg.Engine.Upload, 0)
	if err != nil {
		t.Fatalf("runTransfer multi-worker upload: %v", err)
	}
	if res.Method != "server" || res.Bytes != 5000 || res.Elapsed != 50 {
		t.Fatalf("aggregate.server regressed: got %+v, want bytes=5000 elapsed=50", res)
	}
}

func TestServerUploadFinalEmitTransferUsesServerElapsed(t *testing.T) {
	server := newMockNativeServer(t)
	server.capabilities = "CAPABILITIES UPLOAD_STATS\n"
	server.uploadStatsHandler = func(conn net.Conn, codec *commandCodec, _ []string, _ int) {
		// Delay longer than server-reported elapsed (20ms) so client wall-clock differs clearly.
		time.Sleep(80 * time.Millisecond)
		server.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":4000,\"e\":20,\"i\":1}\n")
		server.sendCommand(conn, codec, "OK\n")
	}
	var stdout, stderr bytes.Buffer
	writer, err := output.New("jsonl", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	options := defaultRunOptions()
	options.noDownload = true
	options.noPacketLoss = true
	options.uploadDuration = time.Second
	options.uploadDurationSet = true
	options.uploadSize = 1024
	options.maxUploadBytes = 1024
	options.maxTotalBytes = 1024
	options.timeout = time.Second
	cfg := configuration{Engine: defaultEngineSettings()}
	cfg.Engine.Upload.MinDurationSeconds = 0
	cfg.Engine.Upload.PacketSizeBytes = 1024
	cfg.Engine.Upload.ThreadCount = 1
	cfg.Engine.Upload.Scaling.MaxConnections = 1
	host, portText, _ := net.SplitHostPort(server.address())
	port, _ := strconv.Atoi(portText)
	r := &runner{options: options, writer: writer, stderr: &stderr, config: cfg, server: Server{Host: host, Port: port}}
	res, err := r.runTransfer(context.Background(), "upload", cfg.Engine.Upload, 0)
	if err != nil {
		t.Fatalf("runTransfer upload: %v", err)
	}
	if res.Method != "server" || res.Elapsed != 20 {
		t.Fatalf("result = %+v, want server elapsed=20", res)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("expected JSONL upload event")
	}
	var finalEvent struct {
		Type   string `json:"type"`
		Upload struct {
			Bytes    int64   `json:"bytes"`
			Elapsed  int64   `json:"elapsed"`
			Progress float64 `json:"progress"`
		} `json:"upload"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &finalEvent); err != nil {
		t.Fatalf("unmarshal final event: %v\n%s", err, lines[len(lines)-1])
	}
	if finalEvent.Type != "upload" || finalEvent.Upload.Bytes != 4000 || finalEvent.Upload.Elapsed != 20 {
		t.Fatalf("final emitTransfer event = %+v, want elapsed=20 bytes=4000", finalEvent)
	}
}

func TestRunTransferRemainingCapUnder4096NoSpuriousDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		name             string
		maxDownloadBytes int64
		maxTotalBytes    int64
	}{
		{"stage cap remainder < 4096", 10000, 0},
		{"total cap remainder < 4096", 0, 10000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newMockNativeServer(t)
			options := defaultRunOptions()
			options.downloadDuration = time.Second
			options.downloadDurationSet = true
			options.maxDownloadBytes = tc.maxDownloadBytes
			options.maxTotalBytes = tc.maxTotalBytes
			options.timeout = time.Second
			cfg := configuration{Engine: defaultEngineSettings()}
			cfg.Engine.Download.MinDurationSeconds = 0
			cfg.Engine.Download.PacketSizeBytes = 8192
			cfg.Engine.Download.MaxBytesPerConnection = 0
			cfg.Engine.Download.ThreadCount = 1
			cfg.Engine.Download.Scaling.MaxConnections = 1

			r := transferRunnerForServer(t, server, options, cfg)
			res, err := r.runTransfer(context.Background(), "download", cfg.Engine.Download, 0)
			if err != nil || res.Bytes != 8192 {
				t.Fatalf("res=%+v err=%v, want 8192 bytes", res, err)
			}
			r.diagMu.Lock()
			diags := append([]string(nil), r.diagnostics...)
			r.diagMu.Unlock()
			for _, d := range diags {
				if strings.Contains(d, "exited before the byte cap") {
					t.Fatalf("spurious diagnostic emitted: %q", d)
				}
			}
		})
	}
}

func TestLoadedTCPWorker(t *testing.T) {
	t.Run("collects burst samples and exits cleanly on cancel", func(t *testing.T) {
		server := newMockNativeServer(t)
		options := defaultRunOptions()
		options.timeout = time.Second
		cfg := configuration{Engine: defaultEngineSettings()}
		cfg.Engine.Loaded = loadedSettings{
			TCP: true, MinDelayMicros: 1000, MaxDelayMicros: 2000, MinBurst: 2, MaxBurst: 2,
		}
		r := transferRunnerForServer(t, server, options, cfg)
		var agg loadedAggregator
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- r.loadedTCPWorker(ctx, cfg.Engine.Download, time.Now(), &agg)
		}()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if agg.currentStats().Count >= 4 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("loadedTCPWorker on cancel: %v", err)
		}
		stats := agg.finalStats()
		if stats.Count < 4 || stats.Low < 0 {
			t.Fatalf("loadedTCPWorker stats = %+v, want >= 4 samples", stats)
		}
	})

	t.Run("stops cleanly at maxLoadedSamples ceiling", func(t *testing.T) {
		server := newMockNativeServer(t)
		options := defaultRunOptions()
		options.timeout = time.Second
		cfg := configuration{Engine: defaultEngineSettings()}
		cfg.Engine.Loaded = loadedSettings{
			TCP: true, MinDelayMicros: 1000, MaxDelayMicros: 1000, MinBurst: 2, MaxBurst: 2,
		}
		r := transferRunnerForServer(t, server, options, cfg)
		var agg loadedAggregator
		for i := 0; i < maxLoadedSamples-1; i++ {
			agg.add(loadedSample{ID: int64(i + 1), SendTimeMs: float64(i), RTTMs: 1})
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := r.loadedTCPWorker(ctx, cfg.Engine.Download, time.Now(), &agg); err != nil {
			t.Fatalf("loadedTCPWorker ceiling: %v", err)
		}
		if stats := agg.finalStats(); stats.Count != maxLoadedSamples {
			t.Fatalf("count=%d, want %d", stats.Count, maxLoadedSamples)
		}
	})

	t.Run("propagates non-canceled ping error", func(t *testing.T) {
		server := newMockNativeServer(t)
		server.failPingAfter = 1
		options := defaultRunOptions()
		options.timeout = time.Second
		cfg := configuration{Engine: defaultEngineSettings()}
		cfg.Engine.Loaded = loadedSettings{
			TCP: true, MinDelayMicros: 1000, MaxDelayMicros: 1000, MinBurst: 2, MaxBurst: 2,
		}
		r := transferRunnerForServer(t, server, options, cfg)
		var agg loadedAggregator
		err := r.loadedTCPWorker(context.Background(), cfg.Engine.Download, time.Now(), &agg)
		if err == nil || !strings.Contains(err.Error(), "ERROR") {
			t.Fatalf("loadedTCPWorker ping error = %v, want ERROR", err)
		}
	})
}

func TestUploadStatsErrorRetainsClientMeasurementWithoutIdle(t *testing.T) {
	server := newMockNativeServer(t)
	server.capabilities = "CAPABILITIES UPLOAD_STATS\n"
	server.failUploadStats = true
	options := defaultRunOptions()
	options.format = "json"
	options.host = server.address()
	options.noDownload, options.noPacketLoss = true, true
	options.downloadDuration, options.uploadDuration = 700*time.Millisecond, 700*time.Millisecond
	options.downloadDurationSet, options.uploadDurationSet = true, true
	options.uploadSize, options.maxUploadBytes, options.maxTotalBytes = 1024, 2048, 2048
	options.connections, options.maxConnections = 1, 1
	options.timeout = time.Second
	r, stdout := directLoopbackRunner(t, server, options, nil)
	start := time.Now()
	if err := r.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	var result Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Upload.Bytes < 1024 || result.Upload.Bytes > 2048 || strings.Contains(stdout.String(), `"uploadMethod"`) {
		t.Fatalf("client upload result=%+v stdout=%s; completed warm-up body must be retained", result.Upload, stdout)
	}
	if elapsed := time.Since(start); elapsed >= 600*time.Millisecond {
		t.Fatalf("upload stats failure idled until stage timer: %v", elapsed)
	}
	server.errMu.Lock()
	defer server.errMu.Unlock()
	if server.uploadStats == 0 {
		t.Fatal("UPLOAD_STATS was not attempted")
	}
}

// A server can send hundreds of thousands of invalid upload-stats records per
// run; each becomes a diagnostic, so their storage must stay bounded.
func TestDiagnosticsStayBounded(t *testing.T) {
	r := &runner{stderr: io.Discard}
	for i := 0; i < 100_000; i++ {
		r.diagnostic("ignoring invalid server upload sample %d", i)
	}
	if len(r.diagnostics) > maxDiagnostics {
		t.Fatalf("kept %d diagnostics, want at most %d", len(r.diagnostics), maxDiagnostics)
	}
}
