package waveform

import (
	"encoding/json"
	"sync"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

type eventSink struct {
	writer   *shared.Writer
	progress bool
	mu       sync.Mutex
	seq      uint64
	firstErr error
}

func newEventSink(writer *shared.Writer, progress bool) *eventSink {
	return &eventSink{writer: writer, progress: progress}
}

// Event uses the shared event API for non-JSONL formats. JSONL is encoded here
// to add the profile-required root-level monotonic seq field.
func (s *eventSink) Event(eventType, phase string, value any) error {
	if s.writer.Format != shared.JSONL {
		err := s.writer.Event(eventType, phase, value)
		s.recordError(err)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	event := struct {
		Seq   uint64    `json:"seq"`
		Type  string    `json:"type"`
		Time  time.Time `json:"time"`
		Phase string    `json:"phase,omitempty"`
		Data  any       `json:"data,omitempty"`
	}{Seq: s.seq, Type: eventType, Time: time.Now().UTC(), Phase: phase, Data: value}
	err := json.NewEncoder(s.writer.Out).Encode(event)
	if err != nil && s.firstErr == nil {
		s.firstErr = err
	}
	return err
}

func (s *eventSink) Progress(format string, args ...any) error {
	if !s.progress {
		return nil
	}
	err := s.writer.Progress(format, args...)
	s.recordError(err)
	return err
}

func (s *eventSink) recordError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	if s.firstErr == nil {
		s.firstErr = err
	}
	s.mu.Unlock()
}

func (s *eventSink) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.firstErr
}

type errorLog struct {
	mu      sync.Mutex
	records []ErrorRecord
	sink    *eventSink
}

func newErrorLog(sink *eventSink) *errorLog {
	return &errorLog{records: make([]ErrorRecord, 0), sink: sink}
}

func (l *errorLog) Add(record ErrorRecord) {
	if record.Timestamp.IsZero() {
		record.Timestamp = time.Now().UTC()
	}
	if record.Severity == "" {
		record.Severity = "error"
	}
	if record.Message == "" {
		record.Message = record.Class
	}
	l.mu.Lock()
	l.records = append(l.records, record)
	l.mu.Unlock()
	_ = l.sink.Event("error", record.Phase, record)
}

func (l *errorLog) Records() []ErrorRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ErrorRecord(nil), l.records...)
}
