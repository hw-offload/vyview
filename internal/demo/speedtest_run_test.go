package demo

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type runnerProvider struct {
	emptyProvider
	ran *[]string
}

func (p runnerProvider) RunSpeedTest(name string) error {
	if name == "busy" {
		return &ActionError{Status: http.StatusConflict, Message: "Another speed test is running."}
	}
	*p.ran = append(*p.ran, name)
	return nil
}

func TestSpeedTestRunRequiresADashboardRequest(t *testing.T) {
	var ran []string
	handler, err := HandlerWithProvider(runnerProvider{ran: &ran})
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string, edit func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://router.lan"+SpeedTestRunPath, strings.NewReader(body))
		req.Header.Set("Origin", "http://router.lan")
		req.Header.Set("X-Vyview-Action", "speedtest")
		req.Header.Set("Content-Type", "application/json")
		if edit != nil {
			edit(req)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for name, tc := range map[string]struct {
		body string
		edit func(*http.Request)
		want int
	}{
		"cross-site origin":   {`{"provider":"ookla"}`, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, http.StatusForbidden},
		"no action header":    {`{"provider":"ookla"}`, func(r *http.Request) { r.Header.Del("X-Vyview-Action") }, http.StatusForbidden},
		"cross-site fetch":    {`{"provider":"ookla"}`, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden},
		"form post":           {`provider=ookla`, func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, http.StatusUnsupportedMediaType},
		"unknown field":       {`{"provider":"ookla","interval":"1s"}`, nil, http.StatusBadRequest},
		"two documents":       {`{"provider":"ookla"}{"provider":"fast"}`, nil, http.StatusBadRequest},
		"no provider":         {`{}`, nil, http.StatusBadRequest},
		"refused by schedule": {`{"provider":"busy"}`, nil, http.StatusConflict},
	} {
		if rec := post(tc.body, tc.edit); rec.Code != tc.want {
			t.Errorf("%s: got %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
	}
	if len(ran) != 0 {
		t.Fatalf("rejected requests started runs: %v", ran)
	}
	rec := post(`{"provider":"ookla"}`, nil)
	if rec.Code != http.StatusAccepted || strings.Join(ran, ",") != "ookla" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("dashboard request: got %d %s, ran %v", rec.Code, rec.Body, ran)
	}

	plain, err := HandlerWithProvider(emptyProvider{})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://router.lan"+SpeedTestRunPath, strings.NewReader(`{"provider":"ookla"}`))
	rec = httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("provider without a scheduler: got %d, want 404", rec.Code)
	}
}

type switchProvider struct {
	emptyProvider
	set *[]string
}

func (p switchProvider) SetSpeedTestProvider(name string, on bool) error {
	if name == "nope" {
		return &ActionError{Status: http.StatusNotFound, Message: "That provider is not configured."}
	}
	*p.set = append(*p.set, fmt.Sprintf("%s=%t", name, on))
	return nil
}

func TestSpeedTestSwitchRequiresADashboardRequest(t *testing.T) {
	var set []string
	handler, err := HandlerWithProvider(switchProvider{set: &set})
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string, edit func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://router.lan"+SpeedTestProvidersPath, strings.NewReader(body))
		req.Header.Set("Origin", "http://router.lan")
		req.Header.Set("X-Vyview-Action", "speedtest")
		req.Header.Set("Content-Type", "application/json")
		if edit != nil {
			edit(req)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for name, tc := range map[string]struct {
		body string
		edit func(*http.Request)
		want int
	}{
		"cross-site origin": {`{"provider":"fast","enabled":false}`, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, http.StatusForbidden},
		"no action header":  {`{"provider":"fast","enabled":false}`, func(r *http.Request) { r.Header.Del("X-Vyview-Action") }, http.StatusForbidden},
		"form post":         {`provider=fast&enabled=false`, func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, http.StatusUnsupportedMediaType},
		"no state":          {`{"provider":"fast"}`, nil, http.StatusBadRequest},
		"string state":      {`{"provider":"fast","enabled":"no"}`, nil, http.StatusBadRequest},
		"unknown field":     {`{"provider":"fast","enabled":false,"interval":"1s"}`, nil, http.StatusBadRequest},
		"unknown provider":  {`{"provider":"nope","enabled":false}`, nil, http.StatusNotFound},
	} {
		if rec := post(tc.body, tc.edit); rec.Code != tc.want {
			t.Errorf("%s: got %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
	}
	if len(set) != 0 {
		t.Fatalf("rejected requests changed switches: %v", set)
	}
	rec := post(`{"provider":"fast","enabled":false}`, nil)
	if rec.Code != http.StatusOK || strings.Join(set, ",") != "fast=false" || rec.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("dashboard request: got %d %s, set %v", rec.Code, rec.Body, set)
	}
}
