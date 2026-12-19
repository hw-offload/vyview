package ookla

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestNativeJSONLPingShapeAndFixedTimestamp(t *testing.T) {
	var out bytes.Buffer
	value := nativePingProgress{Jitter: 1, Latency: 2.5, Progress: 0.2}
	if err := writeNativeEvent(&out, "ping", "2026-01-02T03:04:05Z", value); err != nil {
		t.Fatal(err)
	}
	want := "{\"type\":\"ping\",\"timestamp\":\"2026-01-02T03:04:05Z\",\"ping\":{\"jitter\":1.000,\"latency\":2.500,\"progress\":0.200}}\n"
	if out.String() != want {
		t.Fatalf("native ping\n got %q\nwant %q", out.String(), want)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"time", "phase", "data"} {
		if _, exists := record[forbidden]; exists {
			t.Errorf("generic shared event field %q leaked into native JSONL", forbidden)
		}
	}
}

func TestNativeJSONLResultIsNotDoubleWrapped(t *testing.T) {
	result := sampleResult()
	result.Diagnostics = []string{"internal diagnostic"}
	var out bytes.Buffer
	if err := writeNativeResult(&out, result); err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"type", "timestamp", "ping", "download", "upload", "packetLoss", "isp", "server", "result"} {
		if _, exists := record[field]; !exists {
			t.Errorf("native result missing %q", field)
		}
	}
	for _, forbidden := range []string{"data", "time", "phase", "profile", "connections", "uploadMethod", "loadedUdpStatus", "diagnostics"} {
		if _, exists := record[forbidden]; exists {
			t.Errorf("non-native final field %q present", forbidden)
		}
	}
	if strings.Count(out.String(), `"type"`) != 1 || strings.Count(out.String(), `"timestamp"`) != 1 {
		t.Fatalf("duplicate type or timestamp key in JSONL result: %s", out.String())
	}
	if string(record["type"]) != `"result"` || string(record["timestamp"]) != `"2026-01-02T03:04:05Z"` {
		t.Fatalf("result envelope = %s", out.String())
	}
	if !bytes.Contains(out.Bytes(), []byte(`"latency":{"iqm":2.000,"low":1.000,"high":3.000,"jitter":0.200}`)) {
		t.Fatalf("native final latency formatting = %s", out.String())
	}
}

func TestNativeCompactAndPrettyJSONGolden(t *testing.T) {
	result := sampleResult()
	result.Upload.Method = "client"
	result.LoadedUDPStatus = "unsupported"
	result.Diagnostics = []string{"loaded UDP latency is unsupported"}

	var compactOut, prettyOut bytes.Buffer
	compactWriter, _ := output.New("json", &compactOut, &compactOut)
	prettyWriter, _ := output.New("json-pretty", &prettyOut, &prettyOut)
	if err := renderResult(compactWriter, result, "Mbps", 2, false); err != nil {
		t.Fatal(err)
	}
	if err := renderResult(prettyWriter, result, "Mbps", 2, false); err != nil {
		t.Fatal(err)
	}
	if compactOut.String() != wantSampleCompactJSON {
		t.Fatalf("compact golden mismatch\n got %s\nwant %s", compactOut.String(), wantSampleCompactJSON)
	}
	if prettyOut.String() != wantSamplePrettyJSON {
		t.Fatalf("pretty golden mismatch\n got %s\nwant %s", prettyOut.String(), wantSamplePrettyJSON)
	}

	result.PacketLoss = nil
	result.Download.Latency = nil
	result.Upload.Latency = nil
	var omittedOut bytes.Buffer
	omittedWriter, _ := output.New("json", &omittedOut, &omittedOut)
	if err := renderResult(omittedWriter, result, "Mbps", 2, false); err != nil {
		t.Fatal(err)
	}
	wantOmitted := `{"type":"result","timestamp":"2026-01-02T03:04:05Z","ping":{"jitter":0.011,"latency":1.961,"low":1.952,"high":1.981},"download":{"bandwidth":100000000,"bytes":1000000,"elapsed":10},"upload":{"bandwidth":50000000,"bytes":500000,"elapsed":10},"isp":"Example ISP","server":{"id":42,"host":"test.example","port":8080,"name":"Test","location":"City","country":"Country"},"result":{"id":"synthetic","persisted":true}}` + "\n"
	if omittedOut.String() != wantOmitted {
		t.Fatalf("omitted optional fields mismatch\n got %s\nwant %s", omittedOut.String(), wantOmitted)
	}
}

func TestNativeDelimitedBehaviorAndHeaderGate(t *testing.T) {
	var csv bytes.Buffer
	if err := writeNativeDelimitedRow(&csv, output.CSV, []string{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	if got, want := csv.String(), " \"one\",\"two \"\n"; got != want {
		t.Fatalf("native CSV=%q, want %q", got, want)
	}
	var tsv bytes.Buffer
	if err := writeNativeDelimitedRow(&tsv, output.TSV, []string{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	if tsv.String() != "one\ttwo\n" {
		t.Fatalf("native TSV=%q", tsv.String())
	}
	for _, format := range []string{"csv", "tsv"} {
		for _, header := range []bool{false, true} {
			var out bytes.Buffer
			writer, _ := output.New(format, &out, &out)
			result := sampleResult()
			result.Download.Latency = nil
			result.Upload.Latency = nil
			if err := renderResult(writer, result, "Mbps", 2, header); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			wantLines := 1
			if header {
				wantLines = 2
			}
			if len(lines) != wantLines {
				t.Fatalf("%s header=%v lines=%d, want %d", format, header, len(lines), wantLines)
			}
			if header && !strings.Contains(lines[0], "server name") {
				t.Fatalf("%s header=%q", format, lines[0])
			}
		}
	}
}
