package containers

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseInspectStorageAndSecurity(t *testing.T) {
	in, err := ParseInspect(fixture(t, "inspect-homeassistant.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Mount{
		{Type: "bind", Destination: "/config"},
		{Type: "volume", Name: "ha-media", Destination: "/media", ReadOnly: true},
		{Type: "tmpfs", Destination: "/tmp"},
	}
	if len(in.Mounts) != len(want) {
		t.Fatalf("mounts = %+v, want %+v", in.Mounts, want)
	}
	for i := range want {
		if in.Mounts[i] != want[i] {
			t.Errorf("mount %d = %+v, want %+v", i, in.Mounts[i], want[i])
		}
	}
	sec := in.Security
	if sec == nil || sec.Privileged || !sec.ReadOnlyRootfs || sec.User != "1000:1000" || sec.Seccomp != "custom" {
		t.Fatalf("unexpected security: %+v", sec)
	}
	if strings.Join(sec.CapAdd, ",") != "CAP_NET_ADMIN,CAP_NET_RAW" || strings.Join(sec.CapDrop, ",") != "CAP_MKNOD" {
		t.Fatalf("unexpected capabilities: add=%v drop=%v", sec.CapAdd, sec.CapDrop)
	}
	wire, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "SUPER-SECRET") {
		t.Fatalf("host paths, environment or labels leaked: %s", wire)
	}
}

func TestSeccompMode(t *testing.T) {
	for opts, want := range map[string]string{
		"":                                 "default",
		"label=disable":                    "default",
		"seccomp=unconfined":               "unconfined",
		"seccomp=/etc/profile.json":        "custom",
		"label=disable,seccomp=unconfined": "unconfined",
	} {
		var list []string
		if opts != "" {
			list = strings.Split(opts, ",")
		}
		if got := seccompMode(list); got != want {
			t.Errorf("seccompMode(%q) = %q, want %q", opts, got, want)
		}
	}
}

// frame builds one Docker/Libpod multiplexed log frame.
func frame(stream byte, payload string) []byte {
	var b bytes.Buffer
	b.Write([]byte{stream, 0, 0, 0})
	_ = binary.Write(&b, binary.BigEndian, uint32(len(payload)))
	b.WriteString(payload)
	return b.Bytes()
}

func TestParseLogsMultiplexed(t *testing.T) {
	var raw []byte
	raw = append(raw, frame(1, "2026-12-13T10:00:01.123456789Z GET / 200\n")...)
	raw = append(raw, frame(2, "2026-12-13T10:00:02Z warn: \x1b[33mslow\x1b[0m upstream\n2026-12-13T10:00:03Z second line\n")...)
	lines := ParseLogs(raw)
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %d: %+v", len(lines), lines)
	}
	if lines[0].Stream != "stdout" || lines[0].Text != "GET / 200" || !lines[0].Time.Equal(time.Date(2026, 12, 13, 10, 0, 1, 123456789, time.UTC)) {
		t.Fatalf("unexpected first line: %+v", lines[0])
	}
	if lines[1].Stream != "stderr" || lines[1].Text != "warn: slow upstream" {
		t.Fatalf("escape sequences must be stripped: %+v", lines[1])
	}
	if lines[2].Stream != "stderr" || lines[2].Text != "second line" {
		t.Fatalf("unexpected third line: %+v", lines[2])
	}
}

func TestParseLogsRawAndLimits(t *testing.T) {
	var b strings.Builder
	for i := range MaxLogLines + 20 {
		b.WriteString("2026-12-13T10:00:00Z line ")
		b.WriteString(strings.Repeat("x", i%3))
		b.WriteString("\n")
	}
	b.WriteString("2026-12-13T10:00:00Z " + strings.Repeat("y", MaxLogLineLen+50) + "\n")
	lines := ParseLogs([]byte(b.String()))
	if len(lines) != MaxLogLines {
		t.Fatalf("want the last %d lines, got %d", MaxLogLines, len(lines))
	}
	last := lines[len(lines)-1]
	if last.Stream != "" || len([]rune(last.Text)) != MaxLogLineLen+1 || !strings.HasSuffix(last.Text, "…") {
		t.Fatalf("long line not truncated: stream=%q len=%d", last.Stream, len([]rune(last.Text)))
	}
	var big strings.Builder
	for range MaxLogLines {
		big.WriteString("2026-12-13T10:00:00Z " + strings.Repeat("z", MaxLogLineLen) + "\n")
	}
	kept := ParseLogs([]byte(big.String()))
	size := 0
	for _, l := range kept {
		size += len(l.Text)
	}
	if size > MaxLogBytes || len(kept) == 0 || len(kept) == MaxLogLines {
		t.Fatalf("log byte budget not applied: %d lines, %d bytes", len(kept), size)
	}
	if got := ParseLogs(nil); len(got) != 0 {
		t.Fatalf("empty logs: %+v", got)
	}
}

func TestCollectReadsLogsAndDetail(t *testing.T) {
	fake := &fakePodman{}
	src := &Source{SocketPath: fake.start(t), Timeout: time.Second}
	snap, err := src.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ha Container
	for _, c := range snap.Containers {
		if c.Name == "homeassistant" {
			ha = c
		}
	}
	if len(ha.Mounts) != 3 || ha.Security == nil || !ha.Security.ReadOnlyRootfs {
		t.Fatalf("inspect detail not merged: mounts=%+v security=%+v", ha.Mounts, ha.Security)
	}
	if len(ha.Logs) != 2 || ha.Logs[1].Text != "Home Assistant started" || ha.Logs[1].Stream != "stderr" {
		t.Fatalf("logs not merged: %+v", ha.Logs)
	}
	if !ha.LogsAvailable {
		t.Fatal("LogsAvailable must be true when Podman returned logs")
	}
	for _, c := range snap.Containers {
		if c.Name != "homeassistant" && c.LogsAvailable {
			t.Fatalf("%s: LogsAvailable without a logs response", c.Name)
		}
	}
}
