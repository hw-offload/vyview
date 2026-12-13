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
	for _, want := range []string{"WAN IPv4", "WAN IPv6", "Public IPv4", "Public IPv6", "DNS resolvers", "DoT", "Time sources", "Clock offset", "Bandwidth by provider", "ookla", "waveform"} {
		if !strings.Contains(frag, want) {
			t.Errorf("fragment missing %q", want)
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/fragments/wan/vitals?scenario=bogus", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown scenario: %d", rec.Code)
	}
}

type bareProvider struct{}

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
		"series":     []map[string]string{{"label": "Upload"}, {"label": "Download"}},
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
	want := "timestamp_utc,Upload_bps,Download_bps\n2026-12-12T20:00:00Z,,3e+08\n2026-12-12T21:00:00Z,3e+08,\n"
	if rec.Body.String() != want {
		t.Fatalf("csv =\n%s\nwant\n%s", rec.Body.String(), want)
	}
}
