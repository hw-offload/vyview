package demo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// No metadata, configuration, or readings are available.
type emptyProvider struct{}

func (emptyProvider) Overview(context.Context, string, string) (Overview, error) {
	return Overview{}, nil
}

func (emptyProvider) Page(context.Context, string, string, string) (Page, error) {
	return Page{}, ErrNotFound
}

func (emptyProvider) WANVitals(context.Context, string) (WANVitals, error) {
	return WANVitals{}, nil
}

func TestProviderCannotFallBackToFixtures(t *testing.T) {
	if _, err := HandlerWithProvider(nil); err == nil {
		t.Error("missing provider accepted")
	}
	h, err := HandlerWithProvider(emptyProvider{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		path string
		code int
	}{
		{"/", http.StatusOK},
		{"/tree?node=interfaces+ethernet+eth0", http.StatusOK},
		{"/config?node=interfaces+ethernet+eth0", http.StatusNotFound},
		{"/?scenario=warning", http.StatusBadRequest},
		{"/fragments/wan/vitals?scenario=normal", http.StatusBadRequest},
	} {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.code {
				t.Errorf("status = %d, want %d", rec.Code, tt.code)
			}
			for _, label := range []string{"demo-router", "Demo data", "set interfaces ethernet eth0", "203.0.113.42", `name="scenario"`} {
				if strings.Contains(rec.Body.String(), label) {
					t.Errorf("found fixture content %q", label)
				}
			}
		})
	}
}
