package demo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWANVitalsLoadAfterPageRender(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/internet", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("/internet: %d", rec.Code)
	}
	for _, want := range []string{`id="wan-vitals"`, `data-async-src="/fragments/wan/vitals"`, `aria-busy="true"`, "Public IPv4", "Loading…"} {
		if !strings.Contains(body, want) {
			t.Errorf("vitals placeholder missing %q", want)
		}
	}
	if strings.Contains(body, "203.0.113.") {
		t.Error("page render must not include collected vitals")
	}
	if strings.Contains(body, `id="records-title"`) {
		t.Error("vitals tab must not render an empty records card")
	}
	if strings.Contains(body, "Bandwidth history") || strings.Contains(body, `id="sample-title"`) {
		t.Error("WAN page must not render a bandwidth history chart")
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/fragments/wan/vitals?scenario=normal", nil))
	frag := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("fragment: %d %q %q", rec.Code, rec.Header().Get("Cache-Control"), rec.Header().Get("Content-Type"))
	}
	if strings.Contains(frag, "<html") || strings.Contains(frag, `aria-busy`) {
		t.Fatal("fragment must be the bare vitals region, not a page or placeholder")
	}
	for _, want := range []string{"WAN IPv4", "WAN IPv6", "Public IPv4", "Public IPv6", "DNS resolvers", "DoT", "Time sources", "Clock offset"} {
		if !strings.Contains(frag, want) {
			t.Errorf("fragment missing %q", want)
		}
	}
	if strings.Contains(frag, "Bandwidth by provider") {
		t.Error("provider results belong to the Bandwidth tab")
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/fragments/wan/vitals?scenario=bogus", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown scenario: %d", rec.Code)
	}
}

func TestWANBandwidthTabShowsEveryProvider(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(url string) string {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", url, rec.Code)
		}
		return rec.Body.String()
	}
	if body := get("/internet"); !strings.Contains(body, "tab=bandwidth") {
		t.Error("WAN page has no Bandwidth tab")
	}

	body := get("/internet?tab=bandwidth&scenario=normal")
	for _, want := range []string{"Speedtest by Ookla", "FAST.com", "HowFastly", "Cloudflare Speed Test", "M-Lab Speed Test", "Apple Network Quality", "Download", "Upload", "Ping", "Jitter", "918 Mb/s", "0.350 ms", "Run at 14:00 UTC"} {
		if !strings.Contains(body, want) {
			t.Errorf("bandwidth tab missing %q", want)
		}
	}
	if n := strings.Count(body, `class="btop-spark"`); n != 6 {
		t.Errorf("sparklines = %d, want one per provider", n)
	}
	if strings.Contains(body, `id="wan-vitals"`) || strings.Contains(body, "Bandwidth history") {
		t.Error("bandwidth tab must not carry the vitals region or the old history chart")
	}

	if body := get("/internet?tab=bandwidth&scenario=warning"); !strings.Contains(body, "maximum total payload bytes reached") {
		t.Error("warning scenario must show the failed provider's cause")
	}
	body = get("/internet?tab=bandwidth&scenario=unavailable")
	if !strings.Contains(body, "This fixture source is unavailable.") || strings.Contains(body, `class="btop-spark"`) {
		t.Error("unavailable scenario must show the empty state without charts")
	}
}

type bareProvider struct{}

type bandwidthChartProvider struct{ Fixtures }

func (bandwidthChartProvider) Page(ctx context.Context, path, rangeID, scenario string) (Page, error) {
	page, err := (Fixtures{}).Page(ctx, path, "24h", "normal")
	if path == "/internet" {
		page.Series = map[string]*Series{"bandwidth": {
			Title: "Speed tests · JMA(10) average and every test", Metric: "wan:speedtest",
			Unit: "bps", Mode: "speed", Ranges: []string{"24h", "7d", "30d", "90d"},
		}}
	}
	return page, err
}

func TestWANBandwidthChartsBeforeResults(t *testing.T) {
	handler, err := HandlerWithProvider(bandwidthChartProvider{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/internet?tab=bandwidth&range=7d", nil))
	body := rec.Body.String()
	throughput := strings.Index(body, `id="bandwidth-chart"`)
	latency := strings.Index(body, `id="latency-chart"`)
	table := strings.Index(body, `aria-label="Provider results"`)
	if rec.Code != http.StatusOK || throughput < 0 || latency <= throughput || table <= latency {
		t.Fatalf("want throughput and latency charts before the table: status=%d positions=%d,%d,%d", rec.Code, throughput, latency, table)
	}
	for _, unit := range []string{"bps", "ms"} {
		if !strings.Contains(body, `data-range="7d" data-mode="speed" data-unit="`+unit+`"`) {
			t.Errorf("missing 7d speed chart for %s", unit)
		}
	}
	if strings.Count(body, "<vy-chart ") != 2 {
		t.Error("want exactly two charts, without the old combined chart")
	}
}

func (bareProvider) Overview(ctx context.Context, rangeID, scenario string) (Overview, error) {
	return Fixtures{}.Overview(ctx, rangeID, scenario)
}

func (bareProvider) Page(ctx context.Context, path, rangeID, scenario string) (Page, error) {
	return Fixtures{}.Page(ctx, path, rangeID, scenario)
}

func TestWANVitalsFragmentRequiresProvider(t *testing.T) {
	handler, err := HandlerWithProvider(bareProvider{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/fragments/wan/vitals", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("fragment without provider: %d", rec.Code)
	}
}

type gapSeriesProvider struct{ Fixtures }

func (gapSeriesProvider) QuerySeries(context.Context, string, string) (any, bool) {
	up := 3e8
	return map[string]any{
		"unit":       "bps",
		"series":     []map[string]string{{"label": "Upload"}, {"label": "Ping", "unit": "ms"}},
		"timestamps": []float64{1797105600, 1797109200},
		"values":     [][]*float64{{nil, &up}, {&up, nil}},
	}, true
}

func (gapSeriesProvider) LatestTick(context.Context) (any, bool) { return nil, false }

func TestCSVExportLeavesGapsEmpty(t *testing.T) {
	handler, err := HandlerWithProvider(gapSeriesProvider{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/export?metric=wan:speedtest&range=24h", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rec.Code, rec.Body.String())
	}
	want := "timestamp_utc,Upload_bps,Ping_ms\n2026-12-12T20:00:00Z,,3e+08\n2026-12-12T21:00:00Z,3e+08,\n"
	if rec.Body.String() != want {
		t.Fatalf("csv =\n%s\nwant\n%s", rec.Body.String(), want)
	}
}
