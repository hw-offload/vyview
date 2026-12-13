package ookla

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestUploadArithmetic(t *testing.T) {
	m, cadence, err := uploadArguments(15, 60)
	if err != nil || m != 15000 || cadence != 16 {
		t.Fatalf("UPLOAD arguments = %d, %d, %v", m, cadence, err)
	}
	if _, cadence, err := uploadArguments(1, 0); err != nil || cadence != 0 {
		t.Fatalf("zero config byte = %d, %v", cadence, err)
	}
	if _, _, err := uploadArguments(65536, 60); err == nil {
		t.Fatal("accepted unrepresentable native duration")
	}
	for _, test := range []struct {
		total, wire, want int64
	}{{100, 37, 63}, {100, 100, 0}, {32000000, 81, 31999919}} {
		got, err := uploadBodyRemaining(test.total, test.wire)
		if err != nil || got != test.want {
			t.Errorf("bodyRemaining(%d,%d) = %d, %v", test.total, test.wire, got, err)
		}
	}
	if _, err := uploadBodyRemaining(10, 11); err == nil {
		t.Fatal("accepted negative upload remainder")
	}
}

func TestUploadStatsJSONNumbersRemainIntegers(t *testing.T) {
	var record struct {
		B int64 `json:"b"`
	}
	if err := json.Unmarshal([]byte(`{"b":1.5}`), &record); err == nil {
		t.Fatal("fractional server bytes unexpectedly accepted")
	}
	if math.MaxInt64/1000 <= 0 {
		t.Fatal("invalid test bound")
	}
}

func TestUploadUsesActualEncodedCommandLength(t *testing.T) {
	ivs := [][]byte{make([]byte, 16), mustHex(t, "000102030405060708090a0b0c0d0e0f")}
	for _, total := range []int64{100, 1000, 32000} {
		for _, suffixLength := range []int{0, 1, 20} {
			for _, iv := range ivs {
				codec := newCommandCodec()
				command := fmt.Sprintf("UPLOAD %d 15000 16\n", total)
				wire, err := codec.encodeFrame([]byte(command), iv, make([]byte, suffixLength))
				if err != nil {
					t.Fatal(err)
				}
				remaining, err := uploadBodyRemaining(total, int64(len(wire)))
				if err != nil || remaining != total-int64(len(wire)) {
					t.Fatalf("total=%d suffix=%d remaining=%d wire=%d err=%v", total, suffixLength, remaining, len(wire), err)
				}
				decoded, err := codec.decode(wire)
				if err != nil || string(decoded) != command[:len(command)-1] {
					t.Fatalf("upload command decode = %q, %v", decoded, err)
				}
			}
		}
	}
}

func TestNativeTimeoutClosesConnection(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	conn := newNativeConn(context.Background(), client, 15*time.Millisecond)
	conn.state = stateReady
	codec := newCommandCodec()
	codec.mode = modePlaintext
	codec.detected = true
	conn.stream.codec = codec
	go func() {
		buffer := make([]byte, 64)
		_, _ = server.Read(buffer)
	}()
	if _, err := conn.ping(context.Background()); err == nil {
		t.Fatal("PING without a response succeeded")
	}
	if conn.state != stateClosed {
		t.Fatal("timed-out native connection was not closed")
	}
}

func TestUploadStatsMultiFrameStreams(t *testing.T) {
	t.Run("non-record OK terminator", func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			defer server.Close()
			line, err := bufio.NewReader(server).ReadString('\n')
			if err != nil || line != "UPLOAD_STATS 5000 16 0\n" {
				return
			}
			_, _ = server.Write([]byte("{\"t\":\"x\",\"b\":1}\n{\"t\":\"u\",\"b\":100,\"e\":10,\"i\":3}\n{\"t\":\"u\",\"b\":250,\"e\":20,\"i\":9}\nOK\n"))
		}()
		samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
		if err != nil || latest != 9 || len(samples) != 2 || conn.state != stateReady {
			t.Fatalf("samples=%+v latest=%d state=%v err=%v", samples, latest, conn.state, err)
		}
	})

	t.Run("terminal JSON record", func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			defer server.Close()
			_, _ = bufio.NewReader(server).ReadString('\n')
			_, _ = server.Write([]byte("{\"t\":\"u\",\"b\":500,\"e\":25,\"i\":4}\n{\"t\":\"done\"}\n"))
		}()
		samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
		if err != nil || latest != 4 || len(samples) != 1 || conn.state != stateReady {
			t.Fatalf("samples=%+v latest=%d state=%v err=%v", samples, latest, conn.state, err)
		}
	})

	t.Run("EOF after frames", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			server, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_, _ = bufio.NewReader(server).ReadString('\n')
			_, _ = server.Write([]byte("{\"t\":\"u\",\"b\":800,\"e\":40,\"i\":5}\n"))
			_ = server.Close()
		}()
		client, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
		if err != nil || latest != 5 || len(samples) != 1 || conn.state != stateClosed {
			t.Fatalf("samples=%+v latest=%d state=%v err=%v", samples, latest, conn.state, err)
		}
	})

	t.Run("bounded 256 frame ceiling", func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			defer server.Close()
			_, _ = bufio.NewReader(server).ReadString('\n')
			for i := 1; i <= maxUploadStatsFrames+10; i++ {
				if _, err := fmt.Fprintf(server, "{\"t\":\"u\",\"b\":%d,\"e\":%d,\"i\":%d}\n", i*100, i*10, i); err != nil {
					return
				}
			}
		}()
		samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
		if err != nil || len(samples) != maxUploadStatsFrames || latest != maxUploadStatsFrames || conn.state != stateClosed {
			t.Fatalf("samples=%d latest=%d state=%v err=%v", len(samples), latest, conn.state, err)
		}
	})
}

func TestUploadStatsInterruptedStreamReturnsLatestSequenceAndEligibility(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		server, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer server.Close()
		_, _ = bufio.NewReader(server).ReadString('\n')
		_, _ = server.Write([]byte("{\"t\":\"u\",\"b\":300,\"e\":10,\"i\":11}\n{\"t\":\"u\""))
	}()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn := plaintextTestConn(context.Background(), client, time.Second)
	conn.caps = map[string]bool{"UPLOAD_STATS": true}
	defer conn.Close()
	samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
	if err == nil || !strings.Contains(err.Error(), "unterminated") {
		t.Fatalf("expected unterminated read error, got %v", err)
	}
	if len(samples) != 1 || latest != 11 || conn.state != stateClosed {
		t.Fatalf("partial samples=%+v latest=%d state=%v", samples, latest, conn.state)
	}
	if !isEligibleUploadStatsRetry(context.Background(), err, true) {
		t.Fatalf("interrupted read error %v should be retry-eligible", err)
	}
	if isEligibleUploadStatsRetry(context.Background(), errUploadStatsServerError, false) {
		t.Fatal("server ERROR should not be retry-eligible")
	}
	if isEligibleUploadStatsRetry(context.Background(), &uploadStatsProtocolError{err: errors.New("bad json")}, false) {
		t.Fatal("protocol JSON error should not be retry-eligible")
	}
	if isEligibleUploadStatsRetry(context.Background(), os.ErrDeadlineExceeded, true) {
		t.Fatal("os.ErrDeadlineExceeded should not be retry-eligible after samples were collected")
	}
	if isEligibleUploadStatsRetry(context.Background(), fakeTimeoutError{}, true) {
		t.Fatal("net.Error.Timeout() should not be retry-eligible after samples were collected")
	}
	if !isEligibleUploadStatsRetry(context.Background(), os.ErrDeadlineExceeded, false) {
		t.Fatal("os.ErrDeadlineExceeded before any samples should remain retry-eligible")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if isEligibleUploadStatsRetry(canceledCtx, io.ErrUnexpectedEOF, false) {
		t.Fatal("canceled context should not be retry-eligible")
	}
}

type fakeTimeoutError struct{}

func (fakeTimeoutError) Error() string   { return "i/o timeout" }
func (fakeTimeoutError) Timeout() bool   { return true }
func (fakeTimeoutError) Temporary() bool { return true }

func TestNativeConnFailReturnsContextErrOnMidFlightCancelAndDeadline(t *testing.T) {
	t.Run("mid-flight cancel returns context.Canceled", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		accepted := make(chan net.Conn, 1)
		go func() {
			server, acceptErr := listener.Accept()
			if acceptErr == nil {
				accepted <- server
			}
		}()
		ctx, cancel := context.WithCancel(context.Background())
		conn, err := dialNative(ctx, listener.Addr().String(), nil, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		serverConn := <-accepted
		defer serverConn.Close()
		conn.state = stateReady
		conn.stream.codec.mode = modePlaintext
		conn.stream.codec.detected = true

		// Read the PING on the server side so the client blocks in readCommand, then cancel.
		pingRead := make(chan struct{})
		go func() {
			_, _ = bufio.NewReader(serverConn).ReadString('\n')
			close(pingRead)
		}()
		errCh := make(chan error, 1)
		go func() {
			_, pingErr := conn.ping(ctx)
			errCh <- pingErr
		}()
		<-pingRead
		cancel()
		gotErr := <-errCh
		if !errors.Is(gotErr, context.Canceled) {
			t.Fatalf("mid-flight canceled ping err = %v, want context.Canceled", gotErr)
		}
		if errors.Is(gotErr, net.ErrClosed) {
			t.Fatalf("mid-flight canceled ping leaked net.ErrClosed: %v", gotErr)
		}
	})

	t.Run("mid-flight deadline returns context.DeadlineExceeded", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		accepted := make(chan net.Conn, 1)
		go func() {
			server, acceptErr := listener.Accept()
			if acceptErr == nil {
				accepted <- server
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		conn, err := dialNative(ctx, listener.Addr().String(), nil, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		serverConn := <-accepted
		defer serverConn.Close()
		conn.state = stateReady
		conn.stream.codec.mode = modePlaintext
		conn.stream.codec.detected = true

		go func() {
			_, _ = bufio.NewReader(serverConn).ReadString('\n')
		}()
		_, gotErr := conn.ping(ctx)
		if !errors.Is(gotErr, context.DeadlineExceeded) {
			t.Fatalf("mid-flight timed-out ping err = %v, want context.DeadlineExceeded", gotErr)
		}
		if errors.Is(gotErr, net.ErrClosed) {
			t.Fatalf("mid-flight timed-out ping leaked net.ErrClosed: %v", gotErr)
		}
	})
}

// loopbackTCPPair returns both ends of a loopback TCP connection. Unlike
// net.Pipe, SetDeadline keeps working after the peer closes, as on the wire.
func loopbackTCPPair(t *testing.T) (client, server net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, _ := listener.Accept()
		accepted <- conn
	}()
	client, err = net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server = <-accepted
	if server == nil {
		t.Fatal("loopback accept failed")
	}
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	return client, server
}

func TestUploadStatsRejectsGarbageAfterBlankOrValidFrame(t *testing.T) {
	t.Run("non-JSON garbage after blank frame 0 is rejected", func(t *testing.T) {
		client, server := loopbackTCPPair(t)
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			defer server.Close()
			_, _ = bufio.NewReader(server).ReadString('\n')
			_, _ = server.Write([]byte("\nGARBAGE\n"))
		}()
		_, _, err := conn.uploadStats(context.Background(), 5, 60, 0)
		var protoErr *uploadStatsProtocolError
		if !errors.As(err, &protoErr) || conn.state != stateClosed {
			t.Fatalf("expected uploadStatsProtocolError and closed conn, got err=%v state=%v", err, conn.state)
		}
	})

	t.Run("EOF after blank frame 0 fails", func(t *testing.T) {
		client, server := loopbackTCPPair(t)
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			_, _ = bufio.NewReader(server).ReadString('\n')
			_, _ = server.Write([]byte("\n"))
			_ = server.Close()
		}()
		_, _, err := conn.uploadStats(context.Background(), 5, 60, 0)
		if !errors.Is(err, io.EOF) || conn.state != stateClosed {
			t.Fatalf("expected io.EOF and closed conn, got err=%v state=%v", err, conn.state)
		}
	})

	t.Run("non-JSON garbage after valid sample is rejected", func(t *testing.T) {
		client, server := loopbackTCPPair(t)
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			defer server.Close()
			_, _ = bufio.NewReader(server).ReadString('\n')
			_, _ = server.Write([]byte("{\"t\":\"u\",\"b\":100,\"e\":10,\"i\":1}\nNOT_JSON_GARBAGE\n"))
		}()
		samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
		var protoErr *uploadStatsProtocolError
		if !errors.As(err, &protoErr) || len(samples) != 1 || latest != 1 || conn.state != stateClosed {
			t.Fatalf("expected protocol error preserving sample 1, got samples=%+v latest=%d state=%v err=%v", samples, latest, conn.state, err)
		}
	})

	t.Run("blank line after valid sample terminates cleanly", func(t *testing.T) {
		client, server := loopbackTCPPair(t)
		defer server.Close()
		conn := plaintextTestConn(context.Background(), client, time.Second)
		conn.caps = map[string]bool{"UPLOAD_STATS": true}
		defer conn.Close()
		go func() {
			defer server.Close()
			_, _ = bufio.NewReader(server).ReadString('\n')
			_, _ = server.Write([]byte("\n{\"t\":\"u\",\"b\":200,\"e\":20,\"i\":2}\n\n"))
		}()
		samples, latest, err := conn.uploadStats(context.Background(), 5, 60, 0)
		if err != nil || len(samples) != 1 || latest != 2 || conn.state != stateReady {
			t.Fatalf("samples=%+v latest=%d state=%v err=%v", samples, latest, conn.state, err)
		}
	})
}
