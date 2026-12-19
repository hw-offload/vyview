package fastly

import (
	"fmt"
	"strings"
	"sync"
	"unicode"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

type eventOutput struct {
	writer       *shared.Writer
	showProgress bool
	onError      func(error)
	mu           sync.Mutex
	err          error
}

func newEventOutput(writer *shared.Writer) *eventOutput {
	return &eventOutput{writer: writer}
}

func (e *eventOutput) event(eventType, phase string, value any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	if err := e.writer.Event(eventType, phase, value); err != nil {
		e.err = err
		if e.onError != nil {
			e.onError(err)
		}
	}
	return e.err
}

func (e *eventOutput) Error() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

func (e *eventOutput) diagnostic(format string, args ...any) error {
	if e.writer.Format != shared.Human {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	_, e.err = fmt.Fprintf(e.writer.Err, format+"\n", args...)
	if e.err != nil && e.onError != nil {
		e.onError(e.err)
	}
	return e.err
}

func (e *eventOutput) progress(format string, args ...any) error {
	if !e.showProgress || e.writer.Format != shared.Human {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	e.err = e.writer.Progress(format, args...)
	if e.err != nil && e.onError != nil {
		e.onError(e.err)
	}
	return e.err
}

func sanitizeTerminal(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
}
