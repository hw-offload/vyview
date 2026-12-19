package ookla

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func mustHex(t *testing.T, text string) []byte {
	t.Helper()
	value, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestNativeEscapesAndSuffixes(t *testing.T) {
	input := []byte{0x00, 0x0a, 0x0d, 0x16, 0xef, 0x41}
	want := []byte{0xef, 0x01, 0xef, 0x0b, 0xef, 0x0e, 0xef, 0x17, 0xef, 0xf0, 0x41, 0x0a}
	if got := escapeNativeFrame(input); !bytes.Equal(got, want) {
		t.Fatalf("escape = %x, want %x", got, want)
	}
	plain, err := unescapeNativeFrame(want)
	if err != nil || !bytes.Equal(plain, input) {
		t.Fatalf("unescape = %x, %v", plain, err)
	}
	for _, n := range []int{0, 1, 20} {
		codec := newCommandCodec()
		suffix := bytes.Repeat([]byte{0x42}, n)
		wire, err := codec.encodeFrame([]byte("PING 123\n"), mustHex(t, "000102030405060708090a0b0c0d0e0f"), suffix)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := codec.decode(wire)
		if err != nil || string(decoded) != "PING 123" {
			t.Fatalf("suffix %d decoded %q, %v", n, decoded, err)
		}
	}
	codec := newCommandCodec()
	plainWithEF := append([]byte("PING 1"), 0xef)
	plainWithEF = append(plainWithEF, bytes.Repeat([]byte{9}, 20)...)
	ciphertext, err := codec.ctr(plainWithEF, make([]byte, 16))
	if err != nil {
		t.Fatal(err)
	}
	frame := escapeNativeFrame(append(make([]byte, 16), ciphertext...))
	decoded, err := codec.decode(frame)
	if err != nil || string(decoded) != "PING 1" {
		t.Fatalf("EF truncation = %q, %v", decoded, err)
	}
}

func manualCTR(t *testing.T, key, iv, input []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	counter := append([]byte(nil), iv...)
	out := make([]byte, len(input))
	for offset := 0; offset < len(input); offset += 16 {
		var stream [16]byte
		block.Encrypt(stream[:], counter)
		for i := 0; i < 16 && offset+i < len(input); i++ {
			out[offset+i] = input[offset+i] ^ stream[i]
		}
		for i := 15; i >= 0; i-- {
			counter[i]++
			if counter[i] != 0 {
				break
			}
		}
	}
	return out
}

func TestNativeCTRBlocksAndBigEndianCarry(t *testing.T) {
	iv := mustHex(t, "fffffffffffffffffffffffffffffffe")
	codec := newCommandCodec()
	key, err := deriveNativeKey(iv)
	if err != nil {
		t.Fatal(err)
	}
	codec.key = key
	codec.keySet = true
	codec.block, err = aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 15, 16, 17, 31, 32, 33, 65} {
		input := make([]byte, n)
		for i := range input {
			input[i] = byte(i * 37)
		}
		got, err := codec.ctr(input, iv)
		if err != nil {
			t.Fatal(err)
		}
		want := manualCTR(t, key[:], iv, input)
		if !bytes.Equal(got, want) {
			t.Fatalf("CTR length %d differs", n)
		}
	}
}

func TestNativeModeDetectionAndRotation(t *testing.T) {
	for _, test := range []struct {
		input string
		mode  commandMode
		shift byte
	}{
		{"AB legacy", modeLegacy, 19},
		{"ZA wrapped", modeLegacy, 18},
		{"short", modePlaintext, 0},
		{"HELLO_1.2.3-test", modePlaintext, 0},
		{"0123456789abcdef\x01", modeAES, 0},
	} {
		codec := newCommandCodec()
		codec.detect([]byte(test.input))
		if codec.mode != test.mode || codec.legacy != test.shift {
			t.Errorf("detect %q = %v/%d, want %v/%d", test.input, codec.mode, codec.legacy, test.mode, test.shift)
		}
	}
	codec := newCommandCodec()
	codec.detect([]byte("AB x"))
	rotated, err := codec.encode([]byte("HI Az\n"))
	if err != nil || string(rotated) != "AB Ts\n" {
		t.Fatalf("legacy encode = %q, %v", rotated, err)
	}
	decoded, err := codec.decode(rotated)
	if err != nil || string(decoded) != "HI Az\n" {
		t.Fatalf("legacy decode = %q, %v", decoded, err)
	}
	withoutAES := newCommandCodec()
	withoutAES.aesPresent = false
	withoutAES.detect(bytes.Repeat([]byte{1}, 16))
	if withoutAES.detected {
		t.Fatal("AES without an object must remain retryable")
	}
}

func TestNativeMalformedFrames(t *testing.T) {
	codec := newCommandCodec()
	codec.detected = true
	if _, err := unescapeNativeFrame([]byte{0xef, 0x0a}); err == nil {
		t.Fatal("accepted trailing escape")
	}
	if _, err := unescapeNativeFrame([]byte{1, 2}); err == nil {
		t.Fatal("accepted missing LF")
	}
	if _, err := codec.decode([]byte{1, 2, 3, 0x0a}); err == nil {
		t.Fatal("accepted short IV")
	}
	iv := make([]byte, 16)
	wire := escapeNativeFrame(iv)
	plain, err := codec.decode(wire)
	if err != nil || len(plain) != 0 {
		t.Fatalf("empty ciphertext = %x, %v", plain, err)
	}
}

func readFragmentedFrame(t *testing.T, codec *commandCodec, wire []byte, split int) ([]byte, error) {
	t.Helper()
	left, right := net.Pipe()
	left.SetDeadline(time.Now().Add(time.Second))
	right.SetDeadline(time.Now().Add(time.Second))
	stream := newNativeStream(left, codec)
	go func() {
		defer right.Close()
		if split <= 0 {
			_, _ = right.Write(wire)
			return
		}
		for i := 0; i < len(wire); i += split {
			end := i + split
			if end > len(wire) {
				end = len(wire)
			}
			if _, err := right.Write(wire[i:end]); err != nil {
				return
			}
		}
	}()
	return stream.readCommand()
}

func TestNativeStreamEverySplitAndCoalescing(t *testing.T) {
	wire1 := mustHex(t, "ef01010203040506070809ef0b0b0cef0e0e0feff0730a")
	wire2 := mustHex(t, "101112131415ef171718191a1b1c1d1e1fe3657c061c0a")
	for split := 1; split < len(wire1); split++ {
		plain, err := readFragmentedFrame(t, newCommandCodec(), wire1, split)
		if err != nil || string(plain) != "HI" {
			t.Fatalf("split %d = %q, %v", split, plain, err)
		}
	}
	for split := 1; split < len(wire2); split++ {
		codec := newCommandCodec()
		if err := codec.setKeyFromIV(mustHex(t, "000102030405060708090a0b0c0d0e0f")); err != nil {
			t.Fatal(err)
		}
		codec.detected = true
		plain, err := readFragmentedFrame(t, codec, wire2, split)
		if err != nil || string(plain) != "GETIP" {
			t.Fatalf("second split %d = %q, %v", split, plain, err)
		}
	}
	left, right := net.Pipe()
	left.SetDeadline(time.Now().Add(time.Second))
	stream := newNativeStream(left, newCommandCodec())
	go func() {
		_, _ = right.Write(append(append([]byte(nil), wire1...), wire2...))
	}()
	first, err := stream.readCommand()
	if err != nil || string(first) != "HI" {
		t.Fatalf("coalesced first = %q, %v", first, err)
	}
	second, err := stream.readCommand()
	if err != nil || string(second) != "GETIP" {
		t.Fatalf("coalesced second = %q, %v", second, err)
	}
	right.Close()
}

func TestNativeStreamOverLimit(t *testing.T) {
	left, right := net.Pipe()
	left.SetDeadline(time.Now().Add(time.Second))
	stream := newNativeStream(left, newCommandCodec())
	stream.maxFrame = 4
	go func() {
		_, _ = right.Write([]byte("hello\n"))
		right.Close()
	}()
	if _, err := stream.readRawFrame(); err == nil {
		t.Fatal("accepted over-limit frame")
	}
}

func TestNativeStreamSurplusAndUnterminatedEOF(t *testing.T) {
	left, right := net.Pipe()
	left.SetDeadline(time.Now().Add(time.Second))
	codec := newCommandCodec()
	codec.mode = modePlaintext
	codec.detected = true
	stream := newNativeStream(left, codec)
	go func() {
		_, _ = right.Write([]byte("OK\nabc\x00\nZpartial"))
		right.Close()
	}()
	command, err := stream.readCommand()
	if err != nil || string(command) != "OK\n" {
		t.Fatalf("command = %q, %v", command, err)
	}
	read, err := stream.readRawExact(6, 2, nil)
	if err != nil || read != 6 {
		t.Fatalf("raw read = %d, %v", read, err)
	}
	_, err = stream.readRawFrame()
	if err == nil {
		t.Fatal("expected unterminated EOF")
	}
}

type chunkWriter struct {
	max   int
	zero  bool
	calls int
	data  bytes.Buffer
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	w.calls++
	if w.zero {
		return 0, nil
	}
	if len(p) > w.max {
		p = p[:w.max]
	}
	return w.data.Write(p)
}

func TestWriteFullShortAndZeroProgress(t *testing.T) {
	writer := &chunkWriter{max: 2}
	n, err := writeFull(writer, []byte("abcdefg"))
	if err != nil || n != 7 || writer.data.String() != "abcdefg" || writer.calls != 4 {
		t.Fatalf("writeFull = %d, %v, %q, calls %d", n, err, writer.data.String(), writer.calls)
	}
	zero := &chunkWriter{zero: true}
	if _, err := writeFull(zero, []byte("x")); !errors.Is(err, errNoWriteProgress) {
		t.Fatalf("zero progress error = %v", err)
	}
	if n, err := writeFull(io.Discard, nil); err != nil || n != 0 {
		t.Fatalf("empty write = %d, %v", n, err)
	}
}

func TestCommandCodecDetectNewlineTerminatedPlaintextAndShortFrames(t *testing.T) {
	for _, frame := range []string{
		"HELLO plain 1.2.3 build\n",
		"HELLO_1.2.3-test\n",
		string(append(bytes.Repeat([]byte{0x01}, 15), '\n')),
	} {
		codec := newCommandCodec()
		decoded, err := codec.decode([]byte(frame))
		if err != nil {
			t.Fatalf("decode(%q): %v", frame, err)
		}
		if codec.mode != modePlaintext || !codec.detected {
			t.Fatalf("decode(%q) mode=%v detected=%v, want plaintext/true", frame, codec.mode, codec.detected)
		}
		if string(decoded) != frame {
			t.Fatalf("decode(%q) = %q", frame, decoded)
		}
	}

	// Ensure AES frames keep their outer LF intact for unescapeNativeFrame.
	wire := mustHex(t, "ef01010203040506070809ef0b0b0cef0e0e0feff0730a")
	codec := newCommandCodec()
	plain, err := codec.decode(wire)
	if err != nil || codec.mode != modeAES || string(plain) != "HI" {
		t.Fatalf("AES decode after detect = %q mode=%v err=%v", plain, codec.mode, err)
	}
}

type oneShotErrConn struct {
	payload []byte
	err     error
	reads   int
}

func (c *oneShotErrConn) Read(p []byte) (int, error) {
	c.reads++
	if c.reads > 1 {
		return 0, errors.New("unexpected second Read after pendingErr")
	}
	n := copy(p, c.payload)
	return n, c.err
}
func (c *oneShotErrConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *oneShotErrConn) Close() error                     { return nil }
func (c *oneShotErrConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *oneShotErrConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *oneShotErrConn) SetDeadline(time.Time) error      { return nil }
func (c *oneShotErrConn) SetReadDeadline(time.Time) error  { return nil }
func (c *oneShotErrConn) SetWriteDeadline(time.Time) error { return nil }

func TestNativeStreamReadRawReturnsAndClearsPendingErr(t *testing.T) {
	sentinel := errors.New("connection reset after frame")
	conn := &oneShotErrConn{payload: []byte("OK\nabc"), err: sentinel}
	codec := newCommandCodec()
	codec.mode = modePlaintext
	codec.detected = true
	stream := newNativeStream(conn, codec)

	cmd, err := stream.readCommand()
	if err != nil || string(cmd) != "OK\n" {
		t.Fatalf("readCommand = %q, %v", cmd, err)
	}
	read, err := stream.readRawExact(5, 8, nil)
	if read != 3 || !errors.Is(err, sentinel) {
		t.Fatalf("readRawExact = %d, %v; want 3, %v", read, err, sentinel)
	}
	if conn.reads != 1 {
		t.Fatalf("conn.Read called %d times, want 1 (pendingErr must be returned without re-reading)", conn.reads)
	}
	if stream.pendingErr != nil {
		t.Fatalf("pendingErr was not cleared: %v", stream.pendingErr)
	}

	eofConn := &oneShotErrConn{payload: []byte("OK\nabc"), err: io.EOF}
	eofStream := newNativeStream(eofConn, codec)
	if _, err := eofStream.readCommand(); err != nil {
		t.Fatal(err)
	}
	read, err = eofStream.readRawExact(5, 8, nil)
	if read != 3 || !errors.Is(err, io.ErrUnexpectedEOF) || eofConn.reads != 1 {
		t.Fatalf("EOF readRawExact = %d, %v, reads=%d", read, err, eofConn.reads)
	}
}
