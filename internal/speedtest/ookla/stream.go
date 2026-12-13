package ookla

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
)

var errNoWriteProgress = errors.New("native socket write made no progress")

// writeFull deliberately hardens native one-shot writes without changing the
// bytes on the wire.
func writeFull(w io.Writer, data []byte) (int, error) {
	total := 0
	for total < len(data) {
		n, err := w.Write(data[total:])
		if n < 0 || n > len(data)-total {
			return total, errors.New("invalid write count")
		}
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, errNoWriteProgress
		}
	}
	return total, nil
}

// nativeStream is the sole receive buffer for both command frames and raw
// counted bodies. Surplus bytes survive every transition.
type nativeStream struct {
	conn       net.Conn
	codec      *commandCodec
	buf        []byte
	maxFrame   int
	pendingErr error
}

func newNativeStream(conn net.Conn, codec *commandCodec) *nativeStream {
	return &nativeStream{conn: conn, codec: codec, maxFrame: maxCommandFrame}
}

func (s *nativeStream) writeCommand(command string) (int, error) {
	wire, err := s.codec.encode([]byte(command))
	if err != nil {
		return 0, err
	}
	return writeFull(s.conn, wire)
}

func (s *nativeStream) hasBufferedFrame() bool {
	return bytes.IndexByte(s.buf, '\n') >= 0
}

func (s *nativeStream) readRawFrame() ([]byte, error) {
	for {
		if i := bytes.IndexByte(s.buf, '\n'); i >= 0 {
			if i+1 > s.maxFrame {
				return nil, errors.New("native frame exceeds local limit")
			}
			frame := bytes.Clone(s.buf[:i+1])
			s.buf = s.buf[i+1:]
			return frame, nil
		}
		if len(s.buf) > s.maxFrame {
			return nil, errors.New("unterminated native frame exceeds local limit")
		}
		if s.pendingErr != nil {
			err := s.pendingErr
			s.pendingErr = nil
			if len(s.buf) > 0 {
				return nil, fmt.Errorf("unterminated native frame: %w", err)
			}
			return nil, err
		}
		chunk := make([]byte, 4096)
		n, err := s.conn.Read(chunk)
		if n > 0 {
			s.buf = append(s.buf, chunk[:n]...)
		}
		if err != nil {
			if n > 0 {
				s.pendingErr = err
				continue
			}
			if len(s.buf) > 0 {
				return nil, fmt.Errorf("unterminated native frame: %w", err)
			}
			return nil, err
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
}

func (s *nativeStream) readCommand() ([]byte, error) {
	frame, err := s.readRawFrame()
	if err != nil {
		return nil, err
	}
	return s.codec.decode(frame)
}

func (s *nativeStream) readRaw(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(s.buf) > 0 {
		n := copy(p, s.buf)
		s.buf = s.buf[n:]
		return n, nil
	}
	if s.pendingErr != nil {
		err := s.pendingErr
		s.pendingErr = nil
		return 0, err
	}
	return s.conn.Read(p)
}

func (s *nativeStream) readRawExact(total int64, chunk int, progress func(int64)) (int64, error) {
	if total < 0 || chunk <= 0 {
		return 0, errors.New("invalid counted transfer parameters")
	}
	var read int64
	bufSize := chunk
	if int64(bufSize) > total && total > 0 {
		bufSize = int(total)
	}
	if bufSize == 0 {
		return 0, nil
	}
	buf := make([]byte, bufSize)
	for read < total {
		remaining := total - read
		p := buf
		if int64(len(p)) > remaining {
			p = p[:remaining]
		}
		n, err := s.readRaw(p)
		if n > 0 {
			read += int64(n)
			if progress != nil {
				progress(int64(n))
			}
		}
		if read == total {
			return read, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return read, io.ErrUnexpectedEOF
			}
			return read, err
		}
		if n == 0 {
			return read, io.ErrNoProgress
		}
	}
	return read, nil
}
