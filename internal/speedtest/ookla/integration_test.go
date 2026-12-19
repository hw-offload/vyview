package ookla

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

type mockNativeServer struct {
	listener           net.Listener
	codecMu            sync.Mutex
	iv                 byte
	wg                 sync.WaitGroup
	errMu              sync.Mutex
	err                error
	uploads            int
	downloadSizes      []int64
	uploadStats        int
	capabilities       string
	failUploadStats    bool
	uploadStatsHandler func(conn net.Conn, codec *commandCodec, fields []string, attempt int)
	failDownloadAfter  int
	downloadDelay      time.Duration
	pingDelay          time.Duration
	failPingAfter      int
	pings              int
}

func newMockNativeServer(t *testing.T) *mockNativeServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &mockNativeServer{listener: listener}
	server.wg.Add(1)
	go server.accept()
	t.Cleanup(server.close)
	return server
}

func (s *mockNativeServer) address() string { return s.listener.Addr().String() }

func (s *mockNativeServer) setError(err error) {
	if err == nil || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
		return
	}
	s.errMu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.errMu.Unlock()
}

func (s *mockNativeServer) accept() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			s.serve(conn)
		}()
	}
}

func (s *mockNativeServer) nextIV() []byte {
	s.codecMu.Lock()
	defer s.codecMu.Unlock()
	s.iv++
	iv := make([]byte, 16)
	iv[0] = s.iv
	return iv
}

func (s *mockNativeServer) sendCommand(conn net.Conn, codec *commandCodec, text string) {
	wire, err := codec.encodeFrame([]byte(text), s.nextIV(), nil)
	if err != nil {
		s.setError(err)
		return
	}
	for len(wire) > 0 {
		n := 3
		if n > len(wire) {
			n = len(wire)
		}
		if _, err := conn.Write(wire[:n]); err != nil {
			return
		}
		wire = wire[n:]
	}
}

func (s *mockNativeServer) serve(conn net.Conn) {
	codec := newCommandCodec()
	stream := newNativeStream(conn, codec)
	for {
		raw, err := stream.readRawFrame()
		if err != nil {
			return
		}
		plain, err := codec.decode(raw)
		if err != nil {
			s.setError(err)
			return
		}
		fields := strings.Fields(string(plain))
		if len(fields) == 0 {
			s.setError(errors.New("empty command"))
			return
		}
		switch fields[0] {
		case "HI":
			s.sendCommand(conn, codec, "HELLO mock 1.2.3 synthetic\n")
		case "GETIP":
			s.sendCommand(conn, codec, "YOURIP 192.0.2.10\n")
		case "CAPABILITIES":
			capabilities := s.capabilities
			if capabilities == "" {
				capabilities = "CAPABILITIES\n"
			}
			s.sendCommand(conn, codec, capabilities)
		case "PING":
			s.errMu.Lock()
			s.pings++
			pingNum := s.pings
			s.errMu.Unlock()
			if s.failPingAfter > 0 && pingNum > s.failPingAfter {
				s.sendCommand(conn, codec, "ERROR ping-failed\n")
				continue
			}
			if s.pingDelay > 0 {
				time.Sleep(s.pingDelay)
			}
			response := "PONG\n"
			if len(fields) > 1 {
				response = "PONG " + fields[1] + "\n"
			}
			s.sendCommand(conn, codec, response)
		case "DOWNLOAD":
			if len(fields) != 2 {
				s.setError(errors.New("bad DOWNLOAD"))
				return
			}
			n, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				s.setError(err)
				return
			}
			s.errMu.Lock()
			s.downloadSizes = append(s.downloadSizes, n)
			downloadNumber := len(s.downloadSizes)
			s.errMu.Unlock()
			if s.failDownloadAfter > 0 && downloadNumber > s.failDownloadAfter {
				return
			}
			body := make([]byte, n)
			for i := range body {
				body[i] = byte(i * 31)
			}
			copy(body, []byte("ERROR\n\xef"))
			for len(body) > 0 {
				if s.downloadDelay > 0 {
					time.Sleep(s.downloadDelay)
				}
				chunk := 37
				if chunk > len(body) {
					chunk = len(body)
				}
				if _, err := conn.Write(body[:chunk]); err != nil {
					return
				}
				body = body[chunk:]
			}
		case "UPLOAD":
			if len(fields) != 4 {
				s.setError(errors.New("bad UPLOAD"))
				return
			}
			n, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				s.setError(err)
				return
			}
			bodyBytes := n - int64(len(raw))
			if bodyBytes < 0 {
				s.setError(errors.New("negative upload body"))
				return
			}
			read, err := stream.readRawExact(bodyBytes, 31, nil)
			if err != nil || read != bodyBytes {
				s.setError(fmt.Errorf("upload body read %d/%d: %w", read, bodyBytes, err))
				return
			}
			s.errMu.Lock()
			s.uploads++
			s.errMu.Unlock()
			s.sendCommand(conn, codec, "OK arbitrary-native-ack\n")
		case "UPLOAD_STATS":
			s.errMu.Lock()
			s.uploadStats++
			attempt := s.uploadStats
			handler := s.uploadStatsHandler
			s.errMu.Unlock()
			if handler != nil {
				handler(conn, codec, fields, attempt)
				continue
			}
			if s.failUploadStats {
				s.sendCommand(conn, codec, "ERROR stats-unavailable\n")
			} else {
				s.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":1,\"e\":1,\"i\":0}\n")
				s.sendCommand(conn, codec, "OK\n")
			}
		case "QUIT":
			return
		default:
			s.sendCommand(conn, codec, "ERROR unknown\n")
		}
	}
}

func (s *mockNativeServer) close() {
	s.listener.Close()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2500 * time.Millisecond):
	}
}

func TestHandshakePlaintextDowngradeSamePipe(t *testing.T) {
	client, server := net.Pipe()
	client.SetDeadline(time.Now().Add(time.Second))
	server.SetDeadline(time.Now().Add(time.Second))
	conn := newNativeConn(context.Background(), client, time.Second)
	defer conn.Close()
	go func() {
		defer server.Close()
		reader := newNativeStream(server, newCommandCodec())
		raw, err := reader.readRawFrame()
		if err != nil || bytes.HasPrefix(raw, []byte("HI\n")) {
			return
		}
		_, _ = server.Write([]byte("ERROR\n"))
		plain, err := reader.readRawFrame()
		if err != nil || string(plain) != "HI\n" {
			return
		}
		_, _ = server.Write([]byte("HELLO plain 1.2.3 build\n"))
	}()
	hello, err := conn.handshake(context.Background(), "")
	if err != nil || hello.Product != "plain" || conn.stream.codec.mode != modePlaintext {
		t.Fatalf("downgrade HELLO = %+v, %v, mode %v", hello, err, conn.stream.codec.mode)
	}
}

func TestHandshakeLegacyRotation(t *testing.T) {
	client, server := net.Pipe()
	client.SetDeadline(time.Now().Add(time.Second))
	server.SetDeadline(time.Now().Add(time.Second))
	conn := newNativeConn(context.Background(), client, time.Second)
	defer conn.Close()
	go func() {
		defer server.Close()
		buffer := make([]byte, 4096)
		server.Read(buffer) // initial AES HI is intentionally opaque here
		response := rotateLetters([]byte("HI legacy 1.2.3 build\n"), 19)
		_, _ = server.Write(response)
	}()
	hello, err := conn.handshake(context.Background(), "")
	if err != nil || hello.Product != "legacy" || conn.stream.codec.mode != modeLegacy || conn.stream.codec.legacy != 19 {
		t.Fatalf("legacy HELLO = %+v, %v, mode %v/%d", hello, err, conn.stream.codec.mode, conn.stream.codec.legacy)
	}
}

func TestDecoupledControlTickersAt100msAnd1000msProgressInterval(t *testing.T) {
	runWithInterval := func(intervalMs int, stableCfg stableStopConfig, scalingCfg scalingConfig, duration time.Duration) (transferResult, int, time.Duration) {
		server := newMockNativeServer(t)
		server.downloadDelay = 2 * time.Millisecond
		var stdout, stderr bytes.Buffer
		writer, err := output.New("jsonl", &stdout, &stderr)
		if err != nil {
			t.Fatal(err)
		}
		options := defaultRunOptions()
		options.progressInterval = intervalMs
		options.noUpload = true
		options.noPacketLoss = true
		options.downloadDuration = duration
		options.downloadDurationSet = true
		options.maxDownloadBytes = 0
		options.maxTotalBytes = 0
		config := configuration{Engine: defaultEngineSettings()}
		config.Engine.Download.MinDurationSeconds = 0
		config.Engine.Download.PacketSizeBytes = 256
		config.Engine.Download.MaxBytesPerConnection = 0
		config.Engine.Download.ThreadCount = 1
		config.Engine.Download.Scaling = scalingCfg
		config.Engine.Stable = stableCfg
		host, portText, err := net.SplitHostPort(server.address())
		if err != nil {
			t.Fatal(err)
		}
		port, _ := strconv.Atoi(portText)
		r := &runner{options: options, writer: writer, stderr: &stderr, config: config, server: Server{Host: host, Port: port}}
		start := time.Now()
		res, err := r.runTransfer(context.Background(), "download", config.Engine.Download, 20)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("interval=%d runTransfer: %v", intervalMs, err)
		}
		events := 0
		for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
			if line != "" {
				events++
			}
		}
		return res, events, elapsed
	}

	t.Run("500ms dynamic scaling runs at 1000ms progress interval", func(t *testing.T) {
		scaling := scalingConfig{Enabled: true, ScalingFactor: 10, MaxConnections: 4}
		stable := stableStopConfig{Enabled: false, FastPeriod: 12, SlowPeriod: 26, StopCount: 9, StopDelta: 420}
		res100, events100, _ := runWithInterval(100, stable, scaling, 1300*time.Millisecond)
		res1000, events1000, _ := runWithInterval(1000, stable, scaling, 1300*time.Millisecond)
		if res100.Connections != scaling.MaxConnections || res1000.Connections != scaling.MaxConnections {
			t.Fatalf("dynamic scaling did not reach max connections independently of progress interval: conn100=%d conn1000=%d want=%d", res100.Connections, res1000.Connections, scaling.MaxConnections)
		}
		if events100 < 6 || events100 <= events1000 || events1000 > 2 {
			t.Fatalf("progress cadence mismatch: events100=%d (want >=6 and >events1000) events1000=%d (want <=2)", events100, events1000)
		}
	})

	t.Run("100ms stable-stop terminates early at 1000ms progress interval", func(t *testing.T) {
		scaling := scalingConfig{Enabled: false, MaxConnections: 1}
		stable := stableStopConfig{Enabled: true, FastPeriod: 1, SlowPeriod: 1, StopCount: 2, StopDelta: 1_000_000}
		_, events100, elapsed100 := runWithInterval(100, stable, scaling, 1500*time.Millisecond)
		_, events1000, elapsed1000 := runWithInterval(1000, stable, scaling, 1500*time.Millisecond)
		if elapsed100 >= 900*time.Millisecond || elapsed1000 >= 900*time.Millisecond {
			t.Fatalf("stable-stop did not terminate early before 1000ms/1500ms: elapsed100=%v elapsed1000=%v", elapsed100, elapsed1000)
		}
		if events100 < 2 || events1000 != 1 {
			t.Fatalf("progress cadence mismatch: events100=%d (want >=2) events1000=%d (want 1)", events100, events1000)
		}
	})
}

func TestTransferWorkerResumesUploadStatsFromLatestSequence(t *testing.T) {
	server := newMockNativeServer(t)
	server.capabilities = "CAPABILITIES UPLOAD_STATS\n"
	var mu sync.Mutex
	var seenResumes []string
	server.uploadStatsHandler = func(conn net.Conn, codec *commandCodec, fields []string, attempt int) {
		mu.Lock()
		if len(fields) >= 4 {
			seenResumes = append(seenResumes, fields[3])
		}
		mu.Unlock()
		if attempt == 1 {
			server.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":1000,\"e\":10,\"i\":11}\n")
			_, _ = conn.Write([]byte("{\"t\":\"u\""))
			_ = conn.Close()
			return
		}
		server.sendCommand(conn, codec, "{\"t\":\"u\",\"b\":4000,\"e\":20,\"i\":12}\n")
		server.sendCommand(conn, codec, "OK\n")
	}
	options := defaultRunOptions()
	options.noDownload = true
	options.noPacketLoss = true
	options.uploadDuration = 300 * time.Millisecond
	options.uploadDurationSet = true
	options.uploadSize = 1024
	options.maxUploadBytes = 1024
	options.maxTotalBytes = 1024
	options.timeout = time.Second
	config := configuration{Engine: defaultEngineSettings()}
	config.Engine.Upload.MinDurationSeconds = 0
	config.Engine.Upload.PacketSizeBytes = 1024
	config.Engine.Upload.ThreadCount = 1
	config.Engine.Upload.Scaling.MaxConnections = 1
	r := transferRunnerForServer(t, server, options, config)
	result, err := r.runTransfer(context.Background(), "upload", config.Engine.Upload, 0)
	if err != nil {
		t.Fatalf("runTransfer upload: %v", err)
	}
	mu.Lock()
	resumes := append([]string(nil), seenResumes...)
	mu.Unlock()
	if len(resumes) < 2 || resumes[0] != "0" || resumes[1] != "11" {
		t.Fatalf("UPLOAD_STATS resume sequence = %v, want [0 11 ...]", resumes)
	}
	if result.Method != "server" || result.Bytes != 4000 || result.Bandwidth != 200000 {
		t.Fatalf("upload result = %+v, want server bytes=4000 bandwidth=200000", result)
	}
}

func TestLoadedUDPUnsupportedStatusStructuredAndHuman(t *testing.T) {
	server := newMockNativeServer(t)
	var stdout, stderr bytes.Buffer
	writer, err := output.New("human", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	options := defaultRunOptions()
	options.noUpload = true
	options.noPacketLoss = true
	options.downloadDuration = 20 * time.Millisecond
	options.downloadDurationSet = true
	options.maxDownloadBytes = 1024
	options.maxTotalBytes = 1024
	config := configuration{Engine: defaultEngineSettings()}
	config.Engine.Loaded.UDP = true
	config.Engine.Download.MinDurationSeconds = 0
	config.Engine.Download.PacketSizeBytes = 1024
	host, portText, _ := net.SplitHostPort(server.address())
	port, _ := strconv.Atoi(portText)
	r := &runner{options: options, writer: writer, stderr: &stderr, config: config, server: Server{Host: host, Port: port}}
	if err := r.run(context.Background()); err != nil {
		t.Fatalf("runner.run: %v", err)
	}
	if r.result.LoadedUDPStatus != "unsupported" {
		t.Fatalf("LoadedUDPStatus=%q, want unsupported", r.result.LoadedUDPStatus)
	}
	if !strings.Contains(stdout.String(), "Loaded UDP Latency: unsupported") {
		t.Fatalf("human output missing Loaded UDP Latency: %s", stdout.String())
	}
}
