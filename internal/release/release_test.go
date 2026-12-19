package release

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		want            bool
	}{
		{"v0.1.7", "v0.1.6", true},
		{"v0.1.10", "v0.1.9", true},
		{"v0.2.0", "v0.2.0-rc.1", true},
		{"v0.2.0-rc.1", "v0.1.9", true},
		{"0.1.7", "v0.1.6", false},
		{"v0.2", "v0.1.6", false},
		{"v0.1.6", "v0.1.6", false},
		{"v0.1.6", "v0.1.6+tree.07d86b206330", false},
		{"v0.1.6", "v0.1.6+3-gff0d49d-dirty", false},
		{"v0.1.6", "v0.1.7", false},
		{"v0.2.0-rc.1", "v0.2.0", false},
		{"v0.1.7", "dev", false},
		{"2026.12.11-0019-rolling", "v0.1.6", false},
		{"", "v0.1.6", false},
	} {
		if got := Newer(tc.latest, tc.current); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestReleaseURL(t *testing.T) {
	for v, want := range map[string]string{
		"v0.1.6":                   Repository + "/releases/tag/v0.1.6",
		"v0.2.0-rc.1":              Repository + "/releases/tag/v0.2.0-rc.1",
		"v0.1.6+tree.07d86b206330": "",
		"dev":                      "",
		"":                         "",
	} {
		if got := ReleaseURL(v); got != want {
			t.Errorf("ReleaseURL(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestNewCheckerFeedPolicy(t *testing.T) {
	for _, ok := range []string{DefaultFeedURL, "http://127.0.0.1:9/version.json", "http://[::1]:9/v.json", "http://localhost:9/v.json"} {
		if _, err := NewChecker(ok, "v0.1.6"); err != nil {
			t.Errorf("NewChecker(%q) = %v, want accepted", ok, err)
		}
	}
	for _, bad := range []string{"", "none", "http://example.com/version.json", "ftp://example.com/v.json", "https:///v.json", "/version.json"} {
		if _, err := NewChecker(bad, "v0.1.6"); err == nil {
			t.Errorf("NewChecker(%q) accepted, want error", bad)
		}
	}
}

const feedV017 = `[{"version":"v0.1.7","url":"https://github.com/hw-offload/vyview/releases/tag/v0.1.7","timestamp":"2026-12-14T09:30:00Z",
 "assets":{"linux-arm64":{"url":"https://github.com/hw-offload/vyview/releases/download/v0.1.7/vyview-linux-arm64","sha256":"00"}}}]`

func feedServer(t *testing.T, handler http.HandlerFunc) *Checker {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := NewChecker(srv.URL+"/releases/latest/download/version.json", "v0.1.6")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCheckFollowsRedirectAndReportsUpdate(t *testing.T) {
	var ua string
	c := feedServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest/download/version.json":
			http.Redirect(w, r, "/releases/download/v0.1.7/version.json", http.StatusFound)
		case "/releases/download/v0.1.7/version.json":
			ua = r.UserAgent()
			_, _ = w.Write([]byte(feedV017))
		default:
			http.NotFound(w, r)
		}
	})
	if s := c.Status(); s.Current != "v0.1.6" || s.Latest != "" || s.Available {
		t.Fatalf("status before first check = %+v", s)
	}
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := c.Status()
	if s.Latest != "v0.1.7" || !s.Available || s.URL != "https://github.com/hw-offload/vyview/releases/tag/v0.1.7" || s.Err != "" {
		t.Fatalf("status = %+v", s)
	}
	if want := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC); !s.Published.Equal(want) {
		t.Errorf("Published = %v, want %v", s.Published, want)
	}
	if s.CheckedAt.IsZero() {
		t.Error("CheckedAt not set")
	}
	if ua != "vyview/v0.1.6" {
		t.Errorf("User-Agent = %q", ua)
	}
}

func TestCheckSameVersionIsNotAnUpdate(t *testing.T) {
	c := feedServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"version":"v0.1.6","url":"https://github.com/hw-offload/vyview/releases/tag/v0.1.6","timestamp":"2026-12-12T07:00:00Z"}]`))
	})
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Latest != "v0.1.6" || s.Available {
		t.Fatalf("status = %+v", s)
	}
}

func TestCheckRejectsBadFeedsAndKeepsLastGoodStatus(t *testing.T) {
	body, code := feedV017, http.StatusOK
	c := feedServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	})
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	good := c.Status()
	for name, tc := range map[string]struct {
		body string
		code int
	}{
		"not found":   {"Not Found", http.StatusNotFound},
		"empty array": {"[]", http.StatusOK},
		"not json":    {"<html>", http.StatusOK},
		"bad version": {`[{"version":"latest","url":"https://github.com/x"}]`, http.StatusOK},
		"http url":    {`[{"version":"v0.1.8","url":"http://example.com/v0.1.8"}]`, http.StatusOK},
		"script url":  {`[{"version":"v0.1.8","url":"javascript:alert(1)"}]`, http.StatusOK},
		"oversized":   {"[" + strings.Repeat(" ", maxFeedBytes) + "]", http.StatusOK},
	} {
		body, code = tc.body, tc.code
		if err := c.Check(context.Background()); err == nil {
			t.Errorf("%s: Check succeeded", name)
		}
		s := c.Status()
		if s.Err == "" || s.Latest != good.Latest || s.URL != good.URL || !s.Available || !s.CheckedAt.Equal(good.CheckedAt) {
			t.Errorf("%s: status = %+v, want last good %+v plus Err", name, s, good)
		}
	}
	body, code = feedV017, http.StatusOK
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Err != "" {
		t.Errorf("Err not cleared after recovery: %q", s.Err)
	}
}

func TestCheckRefusesRedirectToPlainHTTP(t *testing.T) {
	c, err := NewChecker(DefaultFeedURL, "v0.1.6")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://example.com/version.json", nil)
	if err := c.client.CheckRedirect(req, []*http.Request{{}}); err == nil {
		t.Fatal("redirect from https to plain http allowed")
	}
}

func TestNextDelay(t *testing.T) {
	c, err := NewChecker(DefaultFeedURL, "v0.1.6")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.nextDelay(nil, 0); got != 12*time.Hour {
		t.Errorf("after success = %v", got)
	}
	failed := errors.New("offline")
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
	for i, w := range want {
		if got := c.nextDelay(failed, i+1); got != w {
			t.Errorf("failure %d: %v, want %v", i+1, got, w)
		}
	}
}
