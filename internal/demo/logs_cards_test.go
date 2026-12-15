package demo

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func getLogs(t *testing.T, target string) (int, string) {
	t.Helper()
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec.Code, rec.Body.String()
}

func cardHref(t *testing.T, body, source string) string {
	t.Helper()
	m := regexp.MustCompile(`<a class="log-card[^"]*" href="([^"]+)"[^>]*data-log-source="` + regexp.QuoteMeta(source) + `"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no card link for %s", source)
	}
	return html.UnescapeString(m[1])
}

func TestLogsSourceCardsToggleMultiFilter(t *testing.T) {
	code, body := getLogs(t, "/logs")
	if code != http.StatusOK || !strings.Contains(body, `aria-label="Log window"`) || strings.Contains(body, "Journal entries per bucket") {
		t.Fatalf("GET /logs: %d, cards or window switch missing", code)
	}
	if !strings.Contains(body, `window=1h" data-log-nav="window-1 h" aria-current="true" >1 h</a>`) {
		t.Fatal("1 h is not the default window")
	}

	add := cardHref(t, body, "kernel")
	if !strings.Contains(add, "sources=kernel") {
		t.Fatalf("kernel card href = %q", add)
	}
	code, body = getLogs(t, "/logs?window=7d&sources=kernel")
	if code != http.StatusOK || !strings.Contains(body, "eth0 carrier restored") || strings.Contains(body, "91% allocated") {
		t.Fatal("kernel filter did not restrict the journal table")
	}
	if !strings.Contains(body, "Newest 1 entry from kernel in this example journal.") {
		t.Fatal("journal scope line is missing")
	}
	if !strings.Contains(body, "title=\"90\u2009720 debug entries\"><span class=\"log-card-label\">debug</span><strong>90.7k</strong>") {
		t.Fatal("7 d kernel debug count is not compact with its exact value on hover")
	}
	both := cardHref(t, body, "kea-dhcp4")
	if !strings.Contains(both, "sources=kernel%2Ckea-dhcp4") || !strings.Contains(both, "window=7d") {
		t.Fatalf("second card href = %q, want both sources and the window kept", both)
	}
	if off := cardHref(t, body, "kernel"); strings.Contains(off, "sources=") || !strings.Contains(off, "window=7d") {
		t.Fatalf("selected card href = %q, want it to drop the filter and keep the window", off)
	}
	if !strings.Contains(body, "Clear filter") {
		t.Fatal("clear link missing while filtering")
	}
}

func TestLogsCardsCountOnlyIncludedPriorities(t *testing.T) {
	_, body := getLogs(t, "/logs?priority=warning")
	card := regexp.MustCompile(`(?s)data-log-source="kernel".*?</li>`).FindString(body)
	if !strings.Contains(card, `data-log-count="warning"`) || strings.Contains(card, `data-log-count="notice"`) || strings.Contains(card, `data-log-count="debug"`) {
		t.Fatalf("kernel card at warning shows levels outside the filter: %s", card)
	}
	if strings.Contains(body, `data-log-source="sshd"`) {
		t.Fatal("sshd has only info entries but still has a card at warning")
	}
	_, body = getLogs(t, "/logs?priority=warning&sources=sshd")
	if !strings.Contains(regexp.MustCompile(`(?s)data-log-source="sshd".*?</li>`).FindString(body), "No entries") {
		t.Fatal("a selected source without matching entries must keep its card so it can be cleared")
	}
}

func TestCompactCount(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1k", 1049: "1k", 9_949: "9.9k", 9_950: "10k", 29_440: "29.4k", 99_960: "100k", 294_266: "294k", 999_600: "1M", 1_250_000: "1.3M"} {
		if got := compactCount(n); got != want {
			t.Errorf("compactCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestLogsCardsRenderWhileCountsArePending(t *testing.T) {
	code, body := getLogs(t, "/logs?window=7d&scenario=normal")
	if code != http.StatusOK || !strings.Contains(body, "data-log-pending") || !strings.Contains(body, "Counting entries in the last 7 d") || !strings.Contains(body, "Example journal entry") {
		t.Fatalf("pending 7 d counts: %d, want the journal table with a counting placeholder", code)
	}
}

func TestLogsRejectsUnboundedScope(t *testing.T) {
	many := "a,b,c,d,e,f,g,h,i,j,k,l,m,n,o,p,q" // MaxLogSources + 1
	for _, target := range []string{"/logs?window=30d", "/logs?window=1d", "/logs?sources=-n", "/logs?sources=a%20b", "/logs?sources=kernel,", "/logs?sources=" + many,
		"/logs?priority=8", "/logs?priority=-1", "/logs?older=-n", "/logs?older=i%3D0&newer=i%3D1"} {
		if code, _ := getLogs(t, target); code != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want 400", target, code)
		}
	}
}

func TestLogsKernelFirewallIsItsOwnSourceCard(t *testing.T) {
	_, body := getLogs(t, "/logs?scenario=normal")
	if strings.Contains(body, "log-classes") {
		t.Fatal("firewall rules still render as separate lines")
	}
	card := regexp.MustCompile(`(?s)data-log-source="kernel-firewall".*?</li>`).FindString(body)
	if !strings.Contains(card, `title="302 warning entries"`) {
		t.Fatalf("kernel-firewall card lacks its count: %s", card)
	}
	if kernel := regexp.MustCompile(`(?s)data-log-source="kernel".*?</li>`).FindString(body); !strings.Contains(kernel, `title="8 warning entries"`) {
		t.Fatalf("kernel card still counts firewall lines: %s", kernel)
	}

	href := cardHref(t, body, "kernel-firewall")
	if !strings.Contains(href, "sources=kernel-firewall") {
		t.Fatalf("kernel-firewall href = %q", href)
	}
	code, body := getLogs(t, href)
	if code != http.StatusOK || !strings.Contains(body, "[ipv4-NAM-INT-LOC-99-D]IN=eth1") || strings.Contains(body, "Example journal entry") {
		t.Fatal("kernel-firewall did not narrow the journal to firewall lines")
	}
	if both := cardHref(t, body, "kernel"); !strings.Contains(both, "sources=kernel-firewall%2Ckernel") {
		t.Fatalf("kernel href with kernel-firewall selected = %q, want both", both)
	}
	if other := cardHref(t, body, "kea-dhcp4"); !strings.Contains(other, "sources=kea-dhcp4") || strings.Contains(other, "kernel-firewall") {
		t.Fatalf("kea-dhcp4 href = %q, want kernel-firewall dropped", other)
	}

	_, body = getLogs(t, "/logs?scenario=normal&sources=kernel")
	if !strings.Contains(body, "Example journal entry") || strings.Contains(body, "[ipv4-NAM-") {
		t.Fatal("kernel source shows firewall lines")
	}
	if fw := cardHref(t, body, "kernel-firewall"); !strings.Contains(fw, "sources=kernel%2Ckernel-firewall") {
		t.Fatalf("kernel-firewall href with kernel selected = %q", fw)
	}
	_, body = getLogs(t, "/logs?scenario=normal&sources=sshd")
	if fw := cardHref(t, body, "kernel-firewall"); !strings.Contains(fw, "sources=kernel-firewall") || strings.Contains(fw, "sshd") {
		t.Fatalf("kernel-firewall href with sshd selected = %q, want sshd dropped", fw)
	}
	if code, _ := getLogs(t, "/logs?sources=kernel-firewall,sshd"); code != http.StatusBadRequest {
		t.Errorf("kernel-firewall with sshd = %d, want 400", code)
	}
}

func TestLogsReadArchivedImageJournals(t *testing.T) {
	_, body := getLogs(t, "/logs?scenario=normal&window=24h")
	menu := regexp.MustCompile(`(?s)<details class="log-images".*?</details>`).FindString(body)
	if !strings.Contains(menu, "Running image") || !strings.Contains(menu, "2026.09.01-0034-rolling") {
		t.Fatalf("image menu = %s", menu)
	}
	m := regexp.MustCompile(`href="([^"]+)"[^>]*data-log-nav="image-2026.09.01-0034-rolling"`).FindStringSubmatch(menu)
	if m == nil {
		t.Fatal("no archived image link")
	}
	href := html.UnescapeString(m[1])
	if !strings.Contains(href, "image=2026.09.01-0034-rolling") || !strings.Contains(href, "window=24h") {
		t.Fatalf("image href = %q, want the image and the window", href)
	}
	code, body := getLogs(t, href)
	if code != http.StatusOK || !strings.Contains(body, "<summary>Journal: 2026.09.01-0034-rolling</summary>") {
		t.Fatalf("GET %s = %d, archived image not current", href, code)
	}
	if card := cardHref(t, body, "sshd"); !strings.Contains(card, "image=2026.09.01-0034-rolling") {
		t.Fatalf("source card href %q drops the image", card)
	}
	if !regexp.MustCompile(`href="[^"]*image=2026.09.01-0034-rolling[^"]*" data-log-nav="window-7 d"`).MatchString(body) {
		t.Fatal("window links drop the image")
	}
	if running := regexp.MustCompile(`href="([^"]+)"[^>]*data-log-nav="image-running"`).FindStringSubmatch(body); running == nil || strings.Contains(running[1], "image=") {
		t.Fatalf("running image link = %v", running)
	}
	for _, bad := range []string{"/logs?image=..", "/logs?image=-D", "/logs?image=a%2Fb", "/logs?image=unknown"} {
		if code, _ := getLogs(t, bad); code == http.StatusOK {
			t.Errorf("GET %s = %d, want an error", bad, code)
		}
	}
}
