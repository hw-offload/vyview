package logs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

// Entry represents a single parsed systemd journal record.
type Entry struct {
	Cursor    string
	Timestamp time.Time
	TimeLabel string
	ShortTime string
	Priority  int    // syslog 0..7
	Severity  string // "Critical", "Error", "Warning", "Info", "Debug"
	Status    string // "warning", "ok", "info" (for overview event dot)
	Unit      string
	Source    string // SYSLOG_IDENTIFIER as written; the key of SourceCounts
	Message   string
	Related   string // deep link into vyview (e.g. /interfaces/eth0, /system)
}

// Priorities follow syslog's numeric ordering, most urgent first.
var Priorities = [...]struct{ Keyword, Label string }{
	{"emerg", "Emergency"}, {"alert", "Alert"}, {"crit", "Critical"}, {"err", "Error"},
	{"warning", "Warning"}, {"notice", "Notice"}, {"info", "Info"}, {"debug", "Debug"},
}

const PageSize = 100

type PageQuery struct {
	Window, Older, Newer string
	// At reads back in time from this entry, itself included; Select names the
	// entry the user opened, so the page can be read at it once it scrolled away.
	At, Select string
	Priority   int
	Sources    []string
	// Image reads an archived image's journal instead of the running one.
	Image string
}

type Page struct {
	Entries      []Entry
	Older, Newer string
	// End is the archived image's last entry; windows end there. Zero for the running journal.
	End time.Time
}

// CollectPage reads one bounded page plus a lookahead entry in the requested direction.
func CollectPage(ctx context.Context, q PageQuery) (Page, error) {
	cursor, older := q.Newer, q.Older != ""
	if older {
		cursor = q.Older
	}
	filter, ids, err := pageSelection(q.Sources)
	if err != nil {
		return Page{}, err
	}
	scope, err := ImageScope(ctx, q.Image)
	if err != nil {
		return Page{}, err
	}
	var raw []byte
	if q.At != "" {
		older = true
		raw, err = vyexec.RunJournalPageFrom(ctx, scope, PageSize+1, q.Window, q.Priority, q.At, filter, ids...)
	} else {
		raw, err = vyexec.RunJournalPage(ctx, scope, PageSize+1, q.Window, q.Priority, cursor, older, filter, ids...)
	}
	if err != nil {
		return Page{}, err
	}
	entries := decodeJournalEntries(raw, time.Now().UTC(), true)
	if !older {
		slices.Reverse(entries)
	}
	page := journalPage(entries, q)
	page.End = scope.End
	return page, nil
}

func journalPage(entries []Entry, q PageQuery) Page {
	more := len(entries) > PageSize
	if more {
		if q.Newer != "" {
			entries = entries[len(entries)-PageSize:]
		} else {
			entries = entries[:PageSize]
		}
	}
	p := Page{Entries: entries}
	if len(entries) == 0 {
		return p
	}
	if q.Older != "" || q.At != "" || q.Newer != "" && more {
		p.Newer = entries[0].Cursor
	}
	if q.Newer != "" || more {
		p.Older = entries[len(entries)-1].Cursor
	}
	return p
}

// Snapshot holds recent journal entries and a 7-bucket volume histogram.
type Snapshot struct {
	Entries []Entry
	Buckets []int
	ErrWarn int
}

// CollectEvents reads the journal tail without per-packet firewall noise.
func CollectEvents(ctx context.Context, lines int, rangeID string, identifiers ...string) (Snapshot, error) {
	raw, err := vyexec.RunJournalPage(ctx, vyexec.JournalScope{}, lines, rangeID, 7, "", false, vyexec.KernelNoFirewall, identifiers...)
	if err != nil {
		return Snapshot{}, err
	}
	return ParseJSONLines(raw, time.Now().UTC()), nil
}

func decodeJournalEntries(raw []byte, now time.Time, includeEmptyMessages bool) []Entry {
	var parsed []Entry
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(line, &fields); err != nil {
			continue
		}
		msg := extractString(fields["MESSAGE"])
		if msg == "" && !includeEmptyMessages {
			continue
		}
		prio := 6
		if pStr := extractString(fields["PRIORITY"]); pStr != "" {
			if p, err := strconv.Atoi(pStr); err == nil && p >= 0 && p <= 7 {
				prio = p
			}
		}
		ts := now
		if tsStr := extractString(fields["__REALTIME_TIMESTAMP"]); tsStr != "" {
			if usec, err := strconv.ParseInt(tsStr, 10, 64); err == nil && usec > 0 {
				ts = time.UnixMicro(usec).UTC()
			}
		}
		source := extractString(fields["SYSLOG_IDENTIFIER"])
		unit := firstNonEmpty(
			source,
			strings.TrimSuffix(extractString(fields["_SYSTEMD_UNIT"]), ".service"),
			extractString(fields["_COMM"]),
			"system",
		)
		sev, st := mapPriority(prio)
		parsed = append(parsed, Entry{
			Cursor:    extractString(fields["__CURSOR"]),
			Timestamp: ts,
			TimeLabel: ts.Format("2006-01-02 15:04:05 UTC"),
			ShortTime: ts.Format("15:04:05"),
			Priority:  prio,
			Severity:  sev,
			Status:    st,
			Unit:      unit,
			Source:    source,
			Message:   msg,
			Related:   inferRelatedLink(unit, msg),
		})
	}
	return parsed
}

// ParseJSONLines decodes newline-delimited `journalctl -o json` output into
// newest-first Entry records and a 7-bucket count histogram.
func ParseJSONLines(raw []byte, now time.Time) Snapshot {
	parsed := decodeJournalEntries(raw, now, false)
	// Build 7-bucket histogram spanning oldest..newest entry.
	buckets := make([]int, 7)
	errWarn := 0
	if len(parsed) > 0 {
		minTS := parsed[0].Timestamp
		maxTS := parsed[0].Timestamp
		for _, e := range parsed {
			if e.Timestamp.Before(minTS) {
				minTS = e.Timestamp
			}
			if e.Timestamp.After(maxTS) {
				maxTS = e.Timestamp
			}
			if e.Priority <= 4 {
				errWarn++
			}
		}
		span := maxTS.Sub(minTS)
		for _, e := range parsed {
			idx := 6
			if span > 0 {
				idx = int(float64(e.Timestamp.Sub(minTS)) / float64(span) * 6.999)
				if idx < 0 {
					idx = 0
				}
				if idx > 6 {
					idx = 6
				}
			}
			buckets[idx]++
		}
	}

	// Reverse so newest entries appear first in tables.
	for i, j := 0, len(parsed)-1; i < j; i, j = i+1, j-1 {
		parsed[i], parsed[j] = parsed[j], parsed[i]
	}

	return Snapshot{
		Entries: parsed,
		Buckets: buckets,
		ErrWarn: errWarn,
	}
}

func extractString(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case []any:
		// journalctl encodes non-UTF8 messages as JSON byte arrays
		buf := make([]byte, 0, len(val))
		for _, elem := range val {
			if f, ok := elem.(float64); ok && f >= 0 && f <= 255 {
				buf = append(buf, byte(f))
			}
		}
		return strings.TrimSpace(string(buf))
	case float64:
		return fmt.Sprintf("%.0f", val)
	default:
		return ""
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func mapPriority(prio int) (severity, status string) {
	switch {
	case prio <= 2:
		return "Critical", "warning"
	case prio == 3:
		return "Error", "warning"
	case prio == 4:
		return "Warning", "warning"
	case prio <= 6:
		return "Info", "info"
	default:
		return "Debug", "info"
	}
}

func inferRelatedLink(unit, msg string) string {
	lu := strings.ToLower(unit)
	lm := strings.ToLower(msg)
	switch {
	case strings.Contains(lu, "kea") || strings.Contains(lu, "dhcp") || strings.Contains(lu, "pdns") || strings.Contains(lu, "chrony"):
		return "/services"
	case strings.Contains(lu, "bgpd") || strings.Contains(lu, "ospf") || strings.Contains(lu, "zebra") || strings.Contains(lu, "frr"):
		return "/routing"
	case strings.Contains(lu, "wireguard") || strings.Contains(lm, "wg0"):
		return "/vpn/wireguard"
	case strings.Contains(lu, "pppd") || strings.Contains(lu, "pppoe") || strings.Contains(lm, "link is up") || strings.Contains(lm, "link is down") || strings.Contains(lm, "carrier"):
		return "/interfaces"
	case strings.Contains(lu, "vyos-config") || strings.Contains(lm, "commit"):
		return "/config"
	default:
		return "/system"
	}
}
