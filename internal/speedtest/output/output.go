// Package output provides shared machine-output and diagnostic handling.
package output

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// Format identifies a supported presentation format.
type Format string

const (
	Human      Format = "human"
	JSON       Format = "json"
	JSONPretty Format = "json-pretty"
	JSONL      Format = "jsonl"
	CSV        Format = "csv"
	TSV        Format = "tsv"
)

// ParseFormat validates a shared output format name.
func ParseFormat(value string) (Format, error) {
	format := Format(strings.ToLower(value))
	switch format {
	case Human, JSON, JSONPretty, JSONL, CSV, TSV:
		return format, nil
	default:
		return "", fmt.Errorf("unsupported format %q (want human, json, json-pretty, jsonl, csv, or tsv)", value)
	}
}

// Writer serializes final results and provider events. Machine output is always
// written to Out; progress and diagnostics belong on Err.
type Writer struct {
	Format Format
	Out    io.Writer
	Err    io.Writer
}

// New constructs an output writer after validating format.
func New(format string, out, errOut io.Writer) (*Writer, error) {
	parsed, err := ParseFormat(format)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	return &Writer{Format: parsed, Out: out, Err: errOut}, nil
}

// Result writes a final result. JSONL wraps the value in a result event.
func (w *Writer) Result(value any) error {
	switch w.Format {
	case JSON:
		return json.NewEncoder(w.Out).Encode(value)
	case JSONPretty:
		encoder := json.NewEncoder(w.Out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	case JSONL:
		return w.Event("result", "", value)
	default:
		return fmt.Errorf("format %q requires provider-specific rendering", w.Format)
	}
}

// Event writes one JSONL event. For other formats it emits no output.
func (w *Writer) Event(eventType, phase string, value any) error {
	if w.Format != JSONL {
		return nil
	}
	event := struct {
		Type  string    `json:"type"`
		Time  time.Time `json:"time"`
		Phase string    `json:"phase,omitempty"`
		Data  any       `json:"data,omitempty"`
	}{Type: eventType, Time: time.Now().UTC(), Phase: phase, Data: value}
	return json.NewEncoder(w.Out).Encode(event)
}

// Progress writes human-readable progress to stderr. Machine formats stay clean.
func (w *Writer) Progress(format string, args ...any) error {
	if w.Format != Human {
		return nil
	}
	_, err := fmt.Fprintf(w.Err, format+"\n", args...)
	return err
}

// Human writes human-readable result lines to stdout.
func (w *Writer) Human(lines ...string) error {
	if w.Format != Human {
		return fmt.Errorf("format %q requires machine-readable rendering", w.Format)
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w.Out, line); err != nil {
			return err
		}
	}
	return nil
}

// Delimited writes a complete CSV or TSV document, including its header.
func (w *Writer) Delimited(header []string, records [][]string) error {
	if w.Format != CSV && w.Format != TSV {
		return fmt.Errorf("delimited output requested for format %q", w.Format)
	}
	writer := csv.NewWriter(w.Out)
	writer.Comma = '\t'
	if w.Format == CSV {
		writer.Comma = ','
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	if err := writer.WriteAll(records); err != nil {
		return err
	}
	return writer.Error()
}
