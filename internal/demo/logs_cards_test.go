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
	if !strings.Contains(body, `window=1h#log-sources" aria-current="true" >1 h</a>`) {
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
	if !strings.Contains(body, "90\u2009720") {
		t.Fatal("7 d kernel debug count is missing or ungrouped")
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

func TestLogsRejectsUnboundedScope(t *testing.T) {
	many := "a,b,c,d,e,f,g,h,i,j,k,l,m,n,o,p,q" // MaxLogSources + 1
	for _, target := range []string{"/logs?window=30d", "/logs?window=1d", "/logs?sources=-n", "/logs?sources=a%20b", "/logs?sources=kernel,", "/logs?sources=" + many} {
		if code, _ := getLogs(t, target); code != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want 400", target, code)
		}
	}
}
