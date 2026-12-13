package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseFormat(t *testing.T) {
	for _, value := range []string{"human", "json", "json-pretty", "jsonl", "csv", "tsv", "JSON"} {
		if _, err := ParseFormat(value); err != nil {
			t.Errorf("ParseFormat(%q): %v", value, err)
		}
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Fatal("expected unsupported-format error")
	}
}

func TestJSONResultsAndEvents(t *testing.T) {
	for _, format := range []string{"json", "json-pretty"} {
		var stdout, stderr bytes.Buffer
		writer, err := New(format, &stdout, &stderr)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Event("progress", "download", map[string]int{"bytes": 10}); err != nil {
			t.Fatal(err)
		}
		if err := writer.Result(map[string]int{"bytes": 42}); err != nil {
			t.Fatal(err)
		}
		var result map[string]int
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result["bytes"] != 42 {
			t.Fatalf("unexpected result %v", result)
		}
		if strings.Contains(stdout.String(), "progress") {
			t.Fatal("non-JSONL output included an event")
		}
	}
}

func TestJSONLResultAndEvent(t *testing.T) {
	var stdout, stderr bytes.Buffer
	writer, err := New("jsonl", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event("progress", "download", map[string]int{"bytes": 10}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Result(map[string]int{"bytes": 42}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d JSONL events", len(lines))
	}
	for index, line := range lines {
		var event struct {
			Type  string         `json:"type"`
			Phase string         `json:"phase"`
			Data  map[string]int `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if index == 0 && (event.Type != "progress" || event.Phase != "download") {
			t.Fatalf("unexpected progress event %+v", event)
		}
		if index == 1 && (event.Type != "result" || event.Data["bytes"] != 42) {
			t.Fatalf("unexpected result event %+v", event)
		}
	}
}

func TestDelimited(t *testing.T) {
	for _, test := range []struct {
		format string
		sep    string
	}{
		{"csv", ","}, {"tsv", "\t"},
	} {
		var stdout, stderr bytes.Buffer
		writer, err := New(test.format, &stdout, &stderr)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Delimited([]string{"name", "value"}, [][]string{{"example", "1,024"}}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stdout.String(), "name"+test.sep+"value") || !strings.Contains(stdout.String(), "1,024") {
			t.Fatalf("unexpected %s output %q", test.format, stdout.String())
		}
	}
}

func TestHumanOutputAndProgressSeparation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	writer, err := New("human", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Progress("download %d", 50); err != nil {
		t.Fatal(err)
	}
	if err := writer.Human("Download: 50 Mbps"); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "Download: 50 Mbps\n" || stderr.String() != "download 50\n" {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestWriteErrorsPropagate(t *testing.T) {
	writer, err := New("json", failingWriter{}, failingWriter{})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Result(map[string]int{"bytes": 42}); err == nil {
		t.Fatal("expected output error")
	}
}
