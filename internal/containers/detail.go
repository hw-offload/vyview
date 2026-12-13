package containers

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Mount is one filesystem mounted into a container. The host source path is
// deliberately not kept: it can point at secrets on the router.
type Mount struct {
	Type        string `json:"type"`           // bind, volume, tmpfs, ...
	Name        string `json:"name,omitempty"` // volume name, for named volumes only
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
}

// Security is the displayed subset of a container's isolation settings.
type Security struct {
	Privileged     bool     `json:"privileged"`
	ReadOnlyRootfs bool     `json:"readOnlyRootfs"`
	User           string   `json:"user,omitempty"` // empty: the image default
	CapAdd         []string `json:"capAdd,omitempty"`
	CapDrop        []string `json:"capDrop,omitempty"`
	Seccomp        string   `json:"seccomp"` // default, unconfined or custom
}

// LogLine is one line a container printed.
type LogLine struct {
	Time   time.Time `json:"time,omitzero"`
	Stream string    `json:"stream,omitempty"` // stdout, stderr, or empty for TTY containers
	Text   string    `json:"text"`
}

// MaxLogLines is how many recent lines vyview keeps per container.
const MaxLogLines = 100

// MaxLogLineLen bounds one log line, in characters.
const MaxLogLineLen = 500

// MaxLogBytes bounds the text kept per container, so 64 containers stay well
// inside the snapshot size limit. The newest lines are kept.
const MaxLogBytes = 16 << 10

// logsQuery is the only logs request vyview sends: the last MaxLogLines
// lines of both streams with timestamps, never following the stream.
const logsQuery = "/logs?stdout=true&stderr=true&tail=100&timestamps=true"

// seccompMode reports default, unconfined or custom without exposing a
// custom profile's host path.
func seccompMode(securityOpt []string) string {
	mode := "default"
	for _, opt := range securityOpt {
		v, ok := strings.CutPrefix(opt, "seccomp=")
		if !ok {
			continue
		}
		if v == "unconfined" {
			return "unconfined"
		}
		mode = "custom"
	}
	return mode
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07`)

// ParseLogs decodes a Libpod logs response, multiplexed or raw (TTY), and
// keeps the last MaxLogLines lines. Terminal escape sequences and control
// characters are removed and long lines are cut at MaxLogLineLen.
func ParseLogs(raw []byte) []LogLine {
	var out []LogLine
	add := func(stream string, chunk []byte) {
		for line := range strings.SplitSeq(strings.TrimRight(string(chunk), "\n"), "\n") {
			if line = strings.TrimRight(line, "\r"); line == "" {
				continue
			}
			out = append(out, logLine(stream, line))
		}
	}
	if multiplexed(raw) {
		streams := map[byte]string{0: "stdin", 1: "stdout", 2: "stderr"}
		for len(raw) >= 8 && multiplexed(raw) {
			size := int(binary.BigEndian.Uint32(raw[4:8]))
			if size > len(raw)-8 {
				size = len(raw) - 8
			}
			add(streams[raw[0]], raw[8:8+size])
			raw = raw[8+size:]
		}
	} else {
		add("", raw)
	}
	if len(out) > MaxLogLines {
		out = out[len(out)-MaxLogLines:]
	}
	total := 0
	for i := len(out) - 1; i >= 0; i-- {
		if total += len(out[i].Text); total > MaxLogBytes {
			out = out[i+1:]
			break
		}
	}
	return slices.Clip(out)
}

// multiplexed reports whether raw starts with a Docker/Libpod stream header.
func multiplexed(raw []byte) bool {
	return len(raw) >= 8 && raw[0] <= 2 && bytes.Equal(raw[1:4], []byte{0, 0, 0})
}

func logLine(stream, line string) LogLine {
	l := LogLine{Stream: stream}
	if ts, rest, ok := strings.Cut(line, " "); ok {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			l.Time, line = t.UTC(), rest
		}
	}
	line = ansiEscape.ReplaceAllString(line, "")
	line = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
	if r := []rune(line); len(r) > MaxLogLineLen {
		line = string(r[:MaxLogLineLen]) + "…"
	}
	l.Text = line
	return l
}
