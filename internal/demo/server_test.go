package demo

import (
	"context"
	"html"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/release"
)

type testProvider struct{ emptyProvider }

func (testProvider) Meta(context.Context) ShellMeta {
	return ShellMeta{Hostname: "injected-router"}
}

func TestAIDiagnosticsPage(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/ai-diagnostics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("AI Diagnostics page: got %d, want 200", rec.Code)
	}
	for _, text := range []string{"AI Diagnostics", `type="password"`, "Check endpoint", "Security review", "Optimization review", "Health review", "Preview context before sending"} {
		if !strings.Contains(rec.Body.String(), text) {
			t.Errorf("missing AI control %q", text)
		}
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ai/models", strings.NewReader(`{}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("AI POST without origin protection: got %d, want 403", rec.Code)
	}
}

func (testProvider) Page(_ context.Context, path, rangeID, scenario string) (Page, error) {
	if path == "/system/storage" {
		return Page{
			Title:    "Storage",
			Sections: []Section{{ID: "overview", Root: true}},
			StorageFiles: &StorageFiles{
				Status: "Partial results", Inspected: "12 entries inspected", Elapsed: "8 ms", CheckedAt: "2026-12-21T19:00:00Z",
				Note:  "Known locations only.",
				Files: []StorageFile{{Category: "VyOS images", Path: `image<&>.raw`, Allocated: "1.0 GiB", FilesystemShare: "12.5%"}},
			},
		}, nil
	}
	if path != "/system" {
		return Page{}, ErrNotFound
	}
	return Page{Title: "Injected system", Sections: []Section{
		{ID: "resources", Title: "Resources", Columns: []string{"Reading"},
			Records: []Record{row("reading", "Sample", "OK", "Injected data", "", rangeID+" / "+scenario)}},
	}}, nil
}

func TestStorageLargestFilesRenderReadOnlyEvidence(t *testing.T) {
	handler, err := HandlerWithProvider(testProvider{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/system/storage", nil))
	body := rec.Body.String()
	for _, want := range []string{
		"Largest files found", "Partial results", "12 entries inspected",
		"Share of filesystem used", "image&lt;&amp;&gt;.raw", "12.5%",
		"Known locations only.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("storage file evidence missing %q", want)
		}
	}
	if strings.Contains(body, `image<&>.raw`) {
		t.Fatal("storage file path was not HTML-escaped")
	}
}

func TestInjectedProviderAndRouteCoverage(t *testing.T) {
	handler, err := HandlerWithProvider(testProvider{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/system?range=7d", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "7d / ") || !strings.Contains(body, "injected-router") {
		t.Fatalf("provider parameters or snapshot not reflected in response: %d", rec.Code)
	}
	if strings.Contains(body, `name="scenario"`) || strings.Contains(body, "Demo data") {
		t.Fatal("live metadata must not enable fixture chrome or scenario form fields")
	}
	handler, err = Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, destination := range append(append([]Destination{}, destinations...),
		Destination{Path: "/interfaces/eth0", Title: "eth0"}, Destination{Path: "/search", Title: "Search & page index"}) {
		t.Run(destination.Path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", destination.Path, nil))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<h1>"+template.HTMLEscapeString(destination.Title)+"</h1>") {
				t.Fatalf("unexpected page response: %d", rec.Code)
			}
		})
	}
}

func TestFixtureRangesAndScenarios(t *testing.T) {
	first, err := Fixture("1h", "warning")
	if err != nil {
		t.Fatal(err)
	}
	last, err := Fixture("7d", "normal")
	if err != nil {
		t.Fatal(err)
	}
	if first.RXPath == last.RXPath || first.PeakRX != 630 || last.PeakRX != 720 {
		t.Fatalf("ranges do not contain their expected distinct samples: %q, %q", first.RXPath, last.RXPath)
	}
	if first.Alert == "" || last.Alert != "" {
		t.Fatal("warning and normal scenarios have incorrect alerts")
	}
	missing, err := Fixture("24h", "unavailable")
	if err != nil {
		t.Fatal(err)
	}
	if len(missing.Points) != 0 || missing.WANAddress != "Unavailable" || len(missing.Clusters) != 1 || len(missing.Clusters[0].Vitals) != 1 {
		t.Fatalf("unavailable scenario should not invent values: %+v", missing)
	}
	for _, args := range [][2]string{{"invalid", "normal"}, {"1h", "invalid"}} {
		if _, err := Fixture(args[0], args[1]); err == nil {
			t.Fatalf("expected invalid fixture input to fail: %v", args)
		}
	}
}

func TestHTTPDemo(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, method, path string
		status             int
		contains           string
	}{
		{"default overview", "GET", "/", http.StatusOK, "Demo data"},
		{"selected range", "GET", "/?range=1h&scenario=normal", http.StatusOK, "verdict-state\">Healthy"},
		{"unavailable", "GET", "/?scenario=unavailable", http.StatusOK, "No current fixture sample is available."},
		{"bad range", "GET", "/?range=unknown", http.StatusBadRequest, "unknown range"},
		{"bad scenario", "GET", "/?scenario=unknown", http.StatusBadRequest, "unknown demo scenario"},
		{"missing heatmap sample", "GET", "/system/cpu?sel=cpu&sample=core0-99", http.StatusNotFound, ""},
		{"legacy heatmap sample", "GET", "/system?sel=cpu&sample=core1-2", http.StatusTemporaryRedirect, "/system/cpu?sample=core1-2"},
		{"valid heatmap sample", "GET", "/system/cpu?sel=cpu&sample=core1-2", http.StatusOK, "Core 1, 20h ago: 81%"},
		{"method rejected", "POST", "/", http.StatusMethodNotAllowed, ""},
		{"missing page", "GET", "/missing", http.StatusNotFound, ""},
		{"asset", "GET", "/assets/app.css", http.StatusOK, "--bg"},
		{"font asset", "GET", "/assets/fonts/IBMPlexSans-Regular.woff2", http.StatusOK, "wOF2"},
		{"head", "HEAD", "/", http.StatusOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.contains) {
				t.Fatalf("got status %d and body %q, want %d containing %q", rec.Code, rec.Body.String(), tt.status, tt.contains)
			}
			if rec.Header().Get("Content-Security-Policy") == "" {
				t.Error("missing content security policy")
			}
		})
	}
}

func TestAssetCachingHeaders(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/assets/app.css?v="+assetVersion, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	cc := rec.Header().Get("Cache-Control")
	if etag == "" || !strings.Contains(cc, "immutable") {
		t.Fatalf("expected ETag and immutable Cache-Control, got ETag=%q Cache-Control=%q", etag, cc)
	}
	req304 := httptest.NewRequest("GET", "/assets/app.css?v="+assetVersion, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on matching ETag, got %d", rec304.Code)
	}

	fontRec := httptest.NewRecorder()
	handler.ServeHTTP(fontRec, httptest.NewRequest("GET", "/assets/fonts/IBMPlexSans-Regular.woff2", nil))
	if !strings.Contains(fontRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control for font, got %q", fontRec.Header().Get("Cache-Control"))
	}
}

func TestTopbarShowsBuildAndNewerRelease(t *testing.T) {
	const tag = "https://github.com/hw-offload/vyview/releases/tag/"
	status := release.Status{Current: "v0.1.6", Latest: "v0.1.7", URL: tag + "v0.1.7", Available: true}
	handler, err := newHandler(Fixtures{}, Options{Release: func() release.Status { return status }}, fixtureScenario)
	if err != nil {
		t.Fatal(err)
	}
	topbar := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d", path, rec.Code)
		}
		_, rest, _ := strings.Cut(rec.Body.String(), `<header class="topbar">`)
		bar, _, _ := strings.Cut(rest, "</header>")
		return html.UnescapeString(bar)
	}
	for _, path := range []string{"/", "/interfaces", "/internet"} {
		bar := topbar(path)
		for _, want := range []string{
			`<a class="version-chip" href="` + tag + `v0.1.6"`, `>v0.1.6</a>`,
			`<a class="update-chip" data-update-available href="` + tag + `v0.1.7" target="_blank" rel="noopener noreferrer"`,
			`aria-label="vyview v0.1.7 is available; running v0.1.6. Release notes open in a new tab."`,
			`#icon-update`, `v0.1.7 available`,
		} {
			if !strings.Contains(bar, want) {
				t.Errorf("%s topbar missing %q:\n%s", path, want, bar)
			}
		}
	}

	status = release.Status{Current: "v0.1.7", Latest: "v0.1.7", URL: tag + "v0.1.7"}
	if bar := topbar("/"); strings.Contains(bar, "data-update-available") || !strings.Contains(bar, `>v0.1.7</a>`) {
		t.Errorf("up-to-date build shows an update or hides its version:\n%s", bar)
	}

	status = release.Status{Current: "v0.1.6+tree.07d86b206330", Latest: "v0.1.6", URL: tag + "v0.1.6"}
	if bar := topbar("/"); !strings.Contains(bar, `<span class="version-chip" title="vyview v0.1.6+tree.07d86b206330`) || strings.Contains(bar, "data-update-available") {
		t.Errorf("unpublished build must show its version without a release link:\n%s", bar)
	}

	handler, err = Handler()
	if err != nil {
		t.Fatal(err)
	}
	if bar := topbar("/"); !strings.Contains(bar, `class="version-chip"`) || !strings.Contains(bar, ">"+release.Version+"<") {
		t.Errorf("default handler omits the running build %q:\n%s", release.Version, bar)
	}
}

type fakeExportProvider struct{ Fixtures }

func (fakeExportProvider) QuerySeries(_ context.Context, metric, rangeID string) (any, bool) {
	return map[string]any{"metric": metric, "range": rangeID}, true
}
func (fakeExportProvider) LatestTick(context.Context) (any, bool) { return nil, false }

func TestExportRejectsContentDispositionInjection(t *testing.T) {
	h, err := HandlerWithOptions(fakeExportProvider{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", `/api/export?metric=iface:eth0%22%3Bfilename=%22evil.exe&format=json`, nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsafe export metric returned %d (Content-Disposition=%q), want 400", rec.Code, rec.Header().Get("Content-Disposition"))
	}
}

func TestGroupedPageSortsRecordsInsideGroups(t *testing.T) {
	page := Page{
		Path:  "/firewall",
		Title: "Firewall",
		Sections: []Section{{
			ID: "rules", Title: "Rules", Columns: []string{"Action"},
			Records: []Record{
				{ID: "r1", Name: "z-rule", Group: "WAN-IN", Status: "ok", Values: []string{"drop"}},
				{ID: "r2", Name: "a-rule", Group: "WAN-IN", Status: "ok", Values: []string{"accept"}},
			},
		}},
	}
	v, err := pageView(page, Shell{}, url.Values{"sort": {"name"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.RecordGroups) != 1 || len(v.RecordGroups[0].Records) != 2 {
		t.Fatalf("unexpected groups: %+v", v.RecordGroups)
	}
	if v.RecordGroups[0].Records[0].Name != "a-rule" {
		t.Fatalf("grouped records not sorted: got %q before %q", v.RecordGroups[0].Records[0].Name, v.RecordGroups[0].Records[1].Name)
	}
}

func TestParseLogScopeCarriesASelectedJournalEntry(t *testing.T) {
	q, msg := parseLogScope(url.Values{"sel": {"j-s=abc;i=12"}})
	if msg != "" || q.Select != "s=abc;i=12" {
		t.Fatalf("scope = %+v, %q", q, msg)
	}
	if q, _ := parseLogScope(url.Values{"sel": {"j---boot"}}); q.Select != "" {
		t.Fatalf("an option is not a cursor: %+v", q)
	}
	if q, _ := parseLogScope(url.Values{"sel": {"commit-1"}}); q.Select != "" {
		t.Fatalf("only journal entries: %+v", q)
	}
}
