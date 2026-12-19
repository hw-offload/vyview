package mlab

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
	v2 "github.com/m-lab/locate/api/v2"
	"github.com/m-lab/ndt7-client-go"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type staticLocator struct {
	targets []v2.Target
	err     error
	calls   int
	service string
}

func (l *staticLocator) Nearest(_ context.Context, service string) ([]v2.Target, error) {
	l.calls++
	l.service = service
	return l.targets, l.err
}

func TestRedactRemovesURLsAndBothCredentialKinds(t *testing.T) {
	priority := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.c2VjcmV0"
	target := "wss://mlab.example:444/ndt/v7/download?access_token=eyJhbGciOiJIUzI1NiJ9.eyJhdWQiOiJtYWNoaW5lIn0.c2ln&locate_version=v2&index=0"
	input := "GET " + target + " Authorization: Bearer " + priority + " access_token=another-secret"
	redacted := Redact(input)
	for _, secret := range []string{priority, "another-secret", "c2ln", "locate_version", target} {
		if strings.Contains(redacted, secret) {
			t.Errorf("redaction left %q in %q", secret, redacted)
		}
	}
	if !strings.Contains(redacted, "<redacted-url>") || !strings.Contains(redacted, "Bearer <redacted>") {
		t.Fatalf("unexpected redaction: %q", redacted)
	}
	err := exitError(4, "request failed: %s", input)
	if strings.Contains(err.Error(), priority) || strings.Contains(err.Error(), target) {
		t.Fatalf("ExitError leaked credentials: %s", err)
	}
}

func TestOfficialLocatorUsesSharedAndPriorityPathsWithFilters(t *testing.T) {
	for _, test := range []struct {
		name         string
		token        string
		expectedPath string
	}{
		{name: "shared", expectedPath: "/v2/nearest/ndt/ndt7"},
		{name: "priority", token: "priority-secret", expectedPath: "/v2/priority/nearest/ndt/ndt7"},
	} {
		t.Run(test.name, func(t *testing.T) {
			locatorInterface, err := newOfficialLocator(locatorOptions{
				priorityToken: test.token,
				filters:       Filters{Country: "US", Region: "US-NY", Sites: []string{"lga01", "iad01"}, Org: "mlab", MachineType: "physical"},
				version:       "test-build",
			})
			if err != nil {
				t.Fatal(err)
			}
			locator := locatorInterface.(*httpLocator)
			calls := 0
			locator.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.URL.Path != test.expectedPath {
					t.Errorf("path = %q", request.URL.Path)
				}
				if request.URL.Scheme != "https" || request.URL.Host != "locate.measurementlab.net" {
					t.Errorf("unexpected Locate origin: %s://%s", request.URL.Scheme, request.URL.Host)
				}
				query := request.URL.Query()
				if query.Get("country") != "US" || query.Get("region") != "US-NY" || query.Get("org") != "mlab" || query.Get("machine-type") != "physical" {
					t.Errorf("filters = %v", query)
				}
				if len(query["site"]) != 2 {
					t.Errorf("site filters = %v", query["site"])
				}
				if query.Get("lat") != "" || query.Get("lon") != "" {
					t.Errorf("precise location unexpectedly sent: %v", query)
				}
				if !strings.Contains(request.UserAgent(), "vyview/test-build") || !strings.Contains(request.UserAgent(), "ndt7-client-go/0.10.1") {
					t.Errorf("User-Agent = %q", request.UserAgent())
				}
				expectedAuthorization := ""
				if test.token != "" {
					expectedAuthorization = "Bearer " + test.token
				}
				if request.Header.Get("Authorization") != expectedAuthorization {
					t.Errorf("Authorization mismatch")
				}
				return &http.Response{
					StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{"results":[{"machine":"mlab1.example","hostname":"ndt.example","urls":{}}]}`)),
				}, nil
			})
			targets, err := locator.Nearest(context.Background(), "ndt/ndt7")
			if err != nil || len(targets) != 1 || calls != 1 {
				t.Fatalf("targets=%d calls=%d err=%v", len(targets), calls, err)
			}
		})
	}
}

func TestOfficialLocatorNoResultsIsAnError(t *testing.T) {
	locatorInterface, err := newOfficialLocator(locatorOptions{})
	if err != nil {
		t.Fatal(err)
	}
	locator := locatorInterface.(*httpLocator)
	locator.httpClient.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"next_request":{"nbf":"2026-12-09T01:00:00Z","exp":"2026-12-09T01:01:00Z","url":"https://redacted.invalid"}}`))}, nil
	})
	_, err = locator.Nearest(context.Background(), "ndt/ndt7")
	var locateErr *LocateError
	if !errors.As(err, &locateErr) || locateErr.Code != "no_capacity" || locateErr.Status != http.StatusOK {
		t.Fatalf("error = %#v", err)
	}
	schedule := locator.LastSchedule()
	if schedule == nil || schedule.NotBefore == nil || schedule.NotBefore.Format(time.RFC3339) != "2026-12-09T01:00:00Z" || schedule.URL != "redacted" {
		t.Fatalf("schedule = %+v", schedule)
	}
}

func TestLocateStatusAndSchedulingSemantics(t *testing.T) {
	const secret = "next-request-secret"
	tests := []struct {
		name         string
		status       int
		body         string
		retryAfter   string
		expectedCode string
		wantSchedule bool
	}{
		{name: "204 no capacity", status: http.StatusNoContent, expectedCode: "no_capacity"},
		{name: "200 missing results", status: http.StatusOK, body: `{}`, expectedCode: "no_capacity"},
		{name: "200 empty results", status: http.StatusOK, body: `{"results":[]}`, expectedCode: "no_capacity"},
		{name: "401 structured", status: http.StatusUnauthorized, body: `{"error":{"title":"Unauthorized","detail":"invalid integration credential","status":401}}`, expectedCode: "unauthorized"},
		{name: "429 structured with schedule", status: http.StatusTooManyRequests, retryAfter: "120", body: `{"error":{"title":"Too Many Requests","detail":"back off","status":429,"instance":"https://locate.invalid/error?access_token=body-secret"},"next_request":{"nbf":"2026-12-09T02:00:00Z","exp":"2026-12-09T02:01:00Z","url":"https://locate.invalid/v2/nearest/ndt/ndt7?access_token=` + secret + `"}}`, expectedCode: "rate_limited", wantSchedule: true},
		{name: "429 unstructured", status: http.StatusTooManyRequests, body: `wss://private.invalid/ndt/v7/download?access_token=body-secret`, expectedCode: "rate_limited"},
		{name: "503 structured", status: http.StatusServiceUnavailable, body: `{"error":{"title":"Service Unavailable","detail":"geolocation failed","status":503}}`, expectedCode: "unavailable"},
		{name: "503 unstructured", status: http.StatusServiceUnavailable, body: `temporary proxy failure`, expectedCode: "unavailable"},
		{name: "500 unstructured", status: http.StatusInternalServerError, body: `proxy failure`, expectedCode: "http_error"},
		{name: "malformed success", status: http.StatusOK, body: `{"results":[`, expectedCode: "invalid_response"},
		{name: "empty success", status: http.StatusOK, body: " \n\t", expectedCode: "invalid_response"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			locatorInterface, err := newOfficialLocator(locatorOptions{})
			if err != nil {
				t.Fatal(err)
			}
			locator := locatorInterface.(*httpLocator)
			locator.httpClient.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
				header := make(http.Header)
				if test.retryAfter != "" {
					header.Set("Retry-After", test.retryAfter)
				}
				return &http.Response{StatusCode: test.status, Header: header, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})
			targets, err := locator.Nearest(context.Background(), "ndt/ndt7")
			if err == nil || targets != nil {
				t.Fatalf("targets=%v err=%v", targets, err)
			}
			var locateErr *LocateError
			if !errors.As(err, &locateErr) {
				t.Fatalf("error type = %T", err)
			}
			if locateErr.Code != test.expectedCode || locateErr.Status != test.status {
				t.Fatalf("code=%q status=%d, want %q/%d", locateErr.Code, locateErr.Status, test.expectedCode, test.status)
			}
			if test.status != http.StatusOK && !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", test.status)) {
				t.Errorf("sanitized status missing: %q", err)
			}
			for _, leaked := range []string{secret, "body-secret", "wss://", "https://locate.invalid"} {
				if strings.Contains(err.Error(), leaked) {
					t.Errorf("error leaked %q: %s", leaked, err)
				}
			}
			schedule := locator.LastSchedule()
			if test.wantSchedule {
				if schedule == nil || schedule.NotBefore == nil || schedule.NotBefore.Format(time.RFC3339) != "2026-12-09T02:00:00Z" || schedule.Expires == nil || schedule.Expires.Format(time.RFC3339) != "2026-12-09T02:01:00Z" || schedule.RetryAfter != test.retryAfter || schedule.URL != "redacted" {
					t.Fatalf("schedule = %+v", schedule)
				}
			} else if schedule != nil && test.retryAfter == "" {
				t.Fatalf("unexpected schedule: %+v", schedule)
			}
		})
	}
}

func TestLocateRejectsOversizedValidPrefixAndWhitespace(t *testing.T) {
	prefix := `{"results":[]}`
	reader := &countingReader{reader: strings.NewReader(prefix + strings.Repeat(" ", maxLocateResponseBytes))}
	locatorInterface, err := newOfficialLocator(locatorOptions{})
	if err != nil {
		t.Fatal(err)
	}
	locator := locatorInterface.(*httpLocator)
	locator.httpClient.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(reader)}, nil
	})
	targets, err := locator.Nearest(context.Background(), "ndt/ndt7")
	var locateErr *LocateError
	if !errors.As(err, &locateErr) || locateErr.Code != "response_too_large" || targets != nil {
		t.Fatalf("targets=%v err=%#v", targets, err)
	}
	if reader.read > maxLocateResponseBytes+1 {
		t.Fatalf("read %d bytes, limit is %d", reader.read, maxLocateResponseBytes+1)
	}
}

func TestLocateAcceptsExactLimitAndPreservesCompleteTargets(t *testing.T) {
	target := validTargetFixture()[0]
	payload, err := json.Marshal(v2.NearestResult{Results: []v2.Target{target}})
	if err != nil {
		t.Fatal(err)
	}
	payload = append(payload, []byte(strings.Repeat(" ", maxLocateResponseBytes-len(payload)))...)
	locatorInterface, err := newOfficialLocator(locatorOptions{})
	if err != nil {
		t.Fatal(err)
	}
	locator := locatorInterface.(*httpLocator)
	locator.httpClient.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
	})
	targets, err := locator.Nearest(context.Background(), "ndt/ndt7")
	if err != nil || len(targets) != 1 {
		t.Fatalf("targets=%v err=%v", targets, err)
	}
	if targets[0].URLs[downloadURLKey] != target.URLs[downloadURLKey] || targets[0].URLs[uploadURLKey] != target.URLs[uploadURLKey] {
		t.Fatal("signed WSS URL was changed")
	}
}

type countingReader struct {
	reader io.Reader
	read   int
}

func (r *countingReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)
	r.read += count
	return count, err
}

func TestLocateTransportAddsAcceptAndRejectsPlaintext(t *testing.T) {
	request, _ := http.NewRequest(http.MethodGet, "https://locate.measurementlab.net/v2/nearest/ndt/ndt7", nil)
	calls := 0
	transport := locateTransport{base: roundTripFunc(func(actual *http.Request) (*http.Response, error) {
		calls++
		if actual.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", actual.Header.Get("Accept"))
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	_, err := transport.RoundTrip(request)
	if err != nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	if request.Header.Get("Accept") != "" {
		t.Fatal("request header mutated")
	}
	plaintext, _ := http.NewRequest(http.MethodGet, "http://locate.measurementlab.net", nil)
	if _, err := transport.RoundTrip(plaintext); err == nil {
		t.Fatal("plaintext Locate request accepted")
	}
}

func TestSecureLocateRedirectPolicy(t *testing.T) {
	previous, _ := http.NewRequest(http.MethodGet, "https://locate.measurementlab.net/v2/nearest/ndt/ndt7", nil)
	sameOrigin, _ := http.NewRequest(http.MethodGet, "https://locate.measurementlab.net/redirect", nil)
	sameOrigin.Header.Set("Authorization", "Bearer secret")
	if err := secureLocateRedirect(sameOrigin, []*http.Request{previous}); err != nil {
		t.Fatal(err)
	}
	if sameOrigin.Header.Get("Authorization") == "" {
		t.Fatal("same-origin authorization should remain")
	}
	crossOrigin, _ := http.NewRequest(http.MethodGet, "https://other.example/redirect", nil)
	crossOrigin.Header.Set("Authorization", "Bearer secret")
	if err := secureLocateRedirect(crossOrigin, []*http.Request{previous}); err != nil {
		t.Fatal(err)
	}
	if crossOrigin.Header.Get("Authorization") != "" {
		t.Fatal("cross-origin authorization was retained")
	}
	plaintext, _ := http.NewRequest(http.MethodGet, "http://locate.measurementlab.net/redirect", nil)
	if err := secureLocateRedirect(plaintext, []*http.Request{previous}); err == nil {
		t.Fatal("plaintext redirect accepted")
	}
	if err := secureLocateRedirect(sameOrigin, make([]*http.Request, 10)); err == nil {
		t.Fatal("redirect limit not enforced")
	}
}

func TestCandidateValidationPreservesSignedURLsAndMetadata(t *testing.T) {
	download := "wss://ndt.example:444/ndt/v7/download?access_token=target-secret&locate_version=v2&index=0&metro_rank=1&client_name=existing"
	upload := "wss://ndt.example:444/ndt/v7/upload?access_token=target-secret&locate_version=v2&index=0&metro_rank=1&client_name=existing"
	targets := []v2.Target{{
		Machine: "mlab1.example", Hostname: "ndt.example", Location: &v2.Location{City: "Example City", Country: "US"},
		URLs: map[string]string{downloadURLKey: download, uploadURLKey: upload, "ws:///ndt/v7/download": "ws://ndt.example/ndt/v7/download"},
	}}
	valid, records := validateTargets(targets, true, true, defaultBuildVersion)
	if len(valid) != 1 || len(records) != 1 {
		t.Fatalf("valid=%d records=%d", len(valid), len(records))
	}
	if valid[0].URLs[downloadURLKey] != download || valid[0].URLs[uploadURLKey] != upload {
		t.Fatal("signed URLs were reconstructed or modified")
	}
	if records[0].candidate.City != "Example City" || records[0].candidate.Country != "US" {
		t.Fatalf("metadata lost: %+v", records[0].candidate)
	}

	bad := targets[0]
	bad.URLs = map[string]string{downloadURLKey: "ws://ndt.example/ndt/v7/download?access_token=target-secret", uploadURLKey: upload}
	if valid, _ := validateTargets([]v2.Target{bad}, true, true, defaultBuildVersion); len(valid) != 0 {
		t.Fatal("plaintext endpoint under WSS key accepted")
	}
	bad.URLs = map[string]string{downloadURLKey: "wss://ndt.example/ndt/v7/download", uploadURLKey: upload}
	if valid, _ := validateTargets([]v2.Target{bad}, true, true, defaultBuildVersion); len(valid) != 0 {
		t.Fatal("missing target token accepted")
	}
}

func TestRecordingLocatorDecoratesSameDiscoveryResponse(t *testing.T) {
	targets := []v2.Target{{
		Machine: "mlab1.example", Hostname: "service.example", Location: &v2.Location{City: "Example City", Country: "US"},
		URLs: map[string]string{
			downloadURLKey: "wss://service.example/ndt/v7/download?access_token=target-secret",
			uploadURLKey:   "wss://service.example/ndt/v7/upload?access_token=target-secret",
		},
	}}
	locator := &staticLocator{targets: targets}
	writer, _ := output.New("jsonl", io.Discard, io.Discard)
	emitter := newEventEmitter(writer, false)
	result := newResult(time.Now(), Discovery{Mode: "shared"}, defaultBuildVersion)
	observer := newRunObserver(result, emitter)
	recording := &recordingLocator{base: locator, observer: observer, download: true, upload: true}
	_, err := recording.Nearest(context.Background(), "ndt/ndt7")
	if err != nil {
		t.Fatal(err)
	}
	observer.selectFQDN("service.example")
	if locator.calls != 1 || locator.service != "ndt/ndt7" {
		t.Fatalf("calls=%d service=%q", locator.calls, locator.service)
	}
	if result.Discovery.Selected == nil || result.Discovery.Selected.City != "Example City" || result.Discovery.Selected.Country != "US" {
		t.Fatalf("selected metadata = %+v", result.Discovery.Selected)
	}
	if err := emitter.close(); err != nil {
		t.Fatal(err)
	}
}

func TestCleanMetadataRemovesTerminalControls(t *testing.T) {
	if got := cleanMetadata(" City\x1b[2J\n"); got != "City[2J" {
		t.Fatalf("cleanMetadata = %q", got)
	}
}

func TestValidateWSSURLExplicitPortValidation(t *testing.T) {
	for _, valid := range []string{
		"wss://service.example:4443/ndt/v7/download?access_token=abc",
		"wss://[::1]/ndt/v7/download?access_token=abc",
		"wss://[::1]:4443/ndt/v7/download?access_token=abc",
	} {
		if _, err := validateWSSURL(valid, "/ndt/v7/download", true, defaultBuildVersion); err != nil {
			t.Fatalf("valid URL %s rejected: %v", valid, err)
		}
	}
	for _, raw := range []string{
		"wss://service.example:0/ndt/v7/download?access_token=abc",
		"wss://service.example:70000/ndt/v7/download?access_token=abc",
		"wss://service.example:notaport/ndt/v7/download?access_token=abc",
		"wss://service.example:/ndt/v7/download?access_token=abc",
		"wss://[::1]:/ndt/v7/download?access_token=abc",
		"wss://a:b:443/ndt/v7/download?access_token=abc",
		"wss://2001:db8::1/ndt/v7/download?access_token=abc",
		"wss://service.example/ndt/v7%2Fdownload?access_token=abc",
		"wss://service.example/%6edt/v7/download?access_token=abc",
	} {
		if _, err := validateWSSURL(raw, "/ndt/v7/download", true, defaultBuildVersion); err == nil {
			t.Errorf("invalid URL accepted: %s", raw)
		}
	}
}

func TestRedactJWTAndCredentialForms(t *testing.T) {
	hyphenJWT := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.c2ln-"
	unsignedJWT := "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ0ZXN0In0."
	cases := []struct {
		name           string
		input          string
		forbidden      []string
		requiredSubstr []string
	}{
		{
			name:           "hyphen-terminated JWT",
			input:          "token " + hyphenJWT + " trailing",
			forbidden:      []string{hyphenJWT, "c2ln-"},
			requiredSubstr: []string{"<redacted-token>", "trailing"},
		},
		{
			name:           "unsigned JWT",
			input:          "token " + unsignedJWT + " trailing",
			forbidden:      []string{unsignedJWT, "eyJhbGci"},
			requiredSubstr: []string{"<redacted-token>", "trailing"},
		},
		{
			name:           "JSON double-quoted credentials",
			input:          `{"access_token":"secret-1","priority_token": "secret-2","authorization":"Basic dXNlcjpwYXNz","visible":"ok"}`,
			forbidden:      []string{"secret-1", "secret-2", "dXNlcjpwYXNz"},
			requiredSubstr: []string{`"access_token":"<redacted>"`, `"priority_token": "<redacted>"`, `"authorization":"<redacted>"`, `"visible":"ok"`},
		},
		{
			name:           "JSON single-quoted credentials",
			input:          `{'access_token':'secret-single','ok':'yes'}`,
			forbidden:      []string{"secret-single"},
			requiredSubstr: []string{`'access_token':'<redacted>'`, `'ok':'yes'`},
		},
		{
			name:           "unquoted colon credentials",
			input:          "access_token: colon-secret-1, priority_token: colon-secret-2",
			forbidden:      []string{"colon-secret-1", "colon-secret-2"},
			requiredSubstr: []string{"access_token: <redacted>", "priority_token: <redacted>"},
		},
		{
			name:           "non-Bearer Basic authorization header",
			input:          "Authorization: Basic dXNlcjpwYXNz\nX-Keep: visible",
			forbidden:      []string{"dXNlcjpwYXNz"},
			requiredSubstr: []string{"Authorization: <redacted>", "X-Keep: visible"},
		},
		{
			name:           "non-Bearer Token authorization header",
			input:          "Authorization: Token tok-secret-99",
			forbidden:      []string{"tok-secret-99"},
			requiredSubstr: []string{"Authorization: <redacted>"},
		},
		{
			name:           "non-Bearer Digest authorization header",
			input:          `Authorization: Digest username="u", realm="r", response="digest-secret"`,
			forbidden:      []string{"digest-secret"},
			requiredSubstr: []string{"Authorization: <redacted>"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.input)
			for _, secret := range tc.forbidden {
				if strings.Contains(got, secret) {
					t.Errorf("redaction left %q in %q", secret, got)
				}
			}
			for _, want := range tc.requiredSubstr {
				if !strings.Contains(got, want) {
					t.Errorf("redaction %q missing %q", got, want)
				}
			}
			if again := Redact(got); again != got {
				t.Errorf("Redact not idempotent: first=%q second=%q", got, again)
			}
		})
	}
}

func TestSecureLocateRedirectMultiHopNormalizationAndLoopUnit(t *testing.T) {
	origin, _ := http.NewRequest(http.MethodGet, "https://locate.measurementlab.net/v2/priority/nearest/ndt/ndt7", nil)
	explicit443, _ := http.NewRequest(http.MethodGet, "https://LOCATE.MEASUREMENTLAB.NET:443/v2/priority/nearest/ndt/ndt7?next=1", nil)
	explicit443.Header.Set("Authorization", "Bearer secret")
	if err := secureLocateRedirect(explicit443, []*http.Request{origin}); err != nil {
		t.Fatalf("implicit/explicit 443 same-origin rejected: %v", err)
	}
	if explicit443.Header.Get("Authorization") == "" {
		t.Fatal("implicit/explicit 443 same-origin stripped Authorization")
	}

	subHop1, _ := http.NewRequest(http.MethodGet, "https://sub.locate.measurementlab.net/hop1", nil)
	subHop2, _ := http.NewRequest(http.MethodGet, "https://sub.locate.measurementlab.net/hop2", nil)
	subHop2.Header.Set("Authorization", "Bearer secret")
	if err := secureLocateRedirect(subHop2, []*http.Request{origin, subHop1}); err != nil {
		t.Fatalf("multi-hop subdomain redirect rejected: %v", err)
	}
	if subHop2.Header.Get("Authorization") != "" {
		t.Fatal("multi-hop subdomain redirect retained Authorization")
	}

	altPortHop1, _ := http.NewRequest(http.MethodGet, "https://locate.measurementlab.net:8443/hop1", nil)
	altPortHop2, _ := http.NewRequest(http.MethodGet, "https://locate.measurementlab.net:8443/hop2", nil)
	altPortHop2.Header.Set("Authorization", "Bearer secret")
	if err := secureLocateRedirect(altPortHop2, []*http.Request{origin, altPortHop1}); err != nil {
		t.Fatalf("multi-hop alternate port redirect rejected: %v", err)
	}
	if altPortHop2.Header.Get("Authorization") != "" {
		t.Fatal("multi-hop alternate port redirect retained Authorization")
	}

	loopNormalized, _ := http.NewRequest(http.MethodGet, "https://LOCATE.MEASUREMENTLAB.NET:443/v2/priority/nearest/ndt/ndt7", nil)
	if err := secureLocateRedirect(loopNormalized, []*http.Request{origin, subHop1}); err == nil || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("normalized redirect loop not rejected: %v", err)
	}
}

func makeTestTLSCertificate(t *testing.T, dnsNames []string, ips []net.IP) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "mlab-test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}, pool
}

func TestSecureLocateRedirectTLSServerMultiHopAndLoop(t *testing.T) {
	const token = "priority-jwt-secret"
	validJSON := `{"results":[{"machine":"mlab1.example","hostname":"ndt.example","urls":{"wss:///ndt/v7/download":"wss://ndt.example/ndt/v7/download?access_token=abc","wss:///ndt/v7/upload":"wss://ndt.example/ndt/v7/upload?access_token=abc"}}]}`

	t.Run("alternate port multi-hop strips authorization on every hop", func(t *testing.T) {
		var mu sync.Mutex
		var seen []string

		var serverB *httptest.Server
		serverB = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, r.URL.Path+"|"+r.Header.Get("Authorization"))
			mu.Unlock()
			switch r.URL.Path {
			case "/hop1":
				http.Redirect(w, r, serverB.URL+"/hop2", http.StatusFound)
			case "/hop2":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, validJSON)
			default:
				http.Error(w, "unexpected path", http.StatusNotFound)
			}
		}))
		defer serverB.Close()

		serverA := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, "A:"+r.URL.Path+"|"+r.Header.Get("Authorization"))
			mu.Unlock()
			http.Redirect(w, r, serverB.URL+"/hop1", http.StatusFound)
		}))
		defer serverA.Close()

		pool := x509.NewCertPool()
		pool.AddCert(serverA.Certificate())
		pool.AddCert(serverB.Certificate())

		locatorInterface, err := newOfficialLocator(locatorOptions{priorityToken: token, version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		locator := locatorInterface.(*httpLocator)
		baseURL, _ := url.Parse(serverA.URL + "/v2/priority/nearest/")
		locator.baseURL = baseURL
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
		locator.httpClient.Transport = locateTransport{base: transport}

		targets, err := locator.Nearest(context.Background(), "ndt/ndt7")
		if err != nil || len(targets) != 1 {
			t.Fatalf("targets=%d err=%v", len(targets), err)
		}
		want := []string{
			"A:/v2/priority/nearest/ndt/ndt7|Bearer " + token,
			"/hop1|",
			"/hop2|",
		}
		if len(seen) != len(want) {
			t.Fatalf("seen = %v, want %v", seen, want)
		}
		for i := range want {
			if seen[i] != want[i] {
				t.Errorf("hop %d = %q, want %q", i, seen[i], want[i])
			}
		}
	})

	t.Run("subdomain multi-hop strips authorization and implicit vs explicit 443 preserves it", func(t *testing.T) {
		cert, pool := makeTestTLSCertificate(t, []string{"example.com", "*.example.com"}, []net.IP{net.ParseIP("127.0.0.1")})
		var mu sync.Mutex
		var seen []string

		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, r.Host+r.URL.Path+"|"+r.Header.Get("Authorization"))
			mu.Unlock()
			switch r.URL.Path {
			case "/v2/priority/nearest/ndt/ndt7":
				http.Redirect(w, r, "https://example.com:443/same-origin-443", http.StatusFound)
			case "/same-origin-443":
				http.Redirect(w, r, "https://sub.example.com/hop1", http.StatusFound)
			case "/hop1":
				http.Redirect(w, r, "https://sub.example.com/hop2", http.StatusFound)
			case "/hop2":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, validJSON)
			default:
				http.Error(w, "unexpected path", http.StatusNotFound)
			}
		}))
		server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		server.StartTLS()
		defer server.Close()

		locatorInterface, err := newOfficialLocator(locatorOptions{priorityToken: token, version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		locator := locatorInterface.(*httpLocator)
		baseURL, _ := url.Parse("https://example.com/v2/priority/nearest/")
		locator.baseURL = baseURL
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
		dialer := &net.Dialer{}
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, server.Listener.Addr().String())
		}
		locator.httpClient.Transport = locateTransport{base: transport}

		targets, err := locator.Nearest(context.Background(), "ndt/ndt7")
		if err != nil || len(targets) != 1 {
			t.Fatalf("targets=%d err=%v", len(targets), err)
		}
		want := []string{
			"example.com/v2/priority/nearest/ndt/ndt7|Bearer " + token,
			"example.com:443/same-origin-443|Bearer " + token,
			"sub.example.com/hop1|",
			"sub.example.com/hop2|",
		}
		if len(seen) != len(want) {
			t.Fatalf("seen = %v, want %v", seen, want)
		}
		for i := range want {
			if seen[i] != want[i] {
				t.Errorf("hop %d = %q, want %q", i, seen[i], want[i])
			}
		}
	})

	t.Run("redirect loop rejected before redirect limit", func(t *testing.T) {
		hits := 0
		var server *httptest.Server
		server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			switch r.URL.Path {
			case "/v2/nearest/ndt/ndt7":
				http.Redirect(w, r, server.URL+"/hop1", http.StatusFound)
			case "/hop1":
				http.Redirect(w, r, server.URL+"/v2/nearest/ndt/ndt7", http.StatusFound)
			default:
				http.Error(w, "unexpected", http.StatusInternalServerError)
			}
		}))
		defer server.Close()

		pool := x509.NewCertPool()
		pool.AddCert(server.Certificate())
		locatorInterface, err := newOfficialLocator(locatorOptions{version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		locator := locatorInterface.(*httpLocator)
		baseURL, _ := url.Parse(server.URL + "/v2/nearest/")
		locator.baseURL = baseURL
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: pool}
		locator.httpClient.Transport = locateTransport{base: transport}

		_, err = locator.Nearest(context.Background(), "ndt/ndt7")
		if err == nil || !strings.Contains(err.Error(), "Locate redirect loop detected") {
			t.Fatalf("expected redirect loop error, got %v", err)
		}
		if hits != 2 {
			t.Fatalf("hits = %d, want 2 (loop should abort immediately)", hits)
		}
	})
}

func TestDialNetworkSelection(t *testing.T) {
	tests := []struct {
		name      string
		ipVersion string
		sourceIP  netip.Addr
		fallback  string
		want      string
	}{
		{name: "auto without source IP", ipVersion: "auto", fallback: "tcp", want: "tcp"},
		{name: "auto with IPv4 source IP", ipVersion: "auto", sourceIP: netip.MustParseAddr("127.0.0.1"), fallback: "tcp", want: "tcp4"},
		{name: "auto with IPv6 source IP", ipVersion: "auto", sourceIP: netip.MustParseAddr("::1"), fallback: "tcp", want: "tcp6"},
		{name: "auto with IPv4-mapped IPv6 source IP", ipVersion: "auto", sourceIP: netip.MustParseAddr("::ffff:127.0.0.1"), fallback: "tcp", want: "tcp4"},
		{name: "explicit IPv4", ipVersion: "4", fallback: "tcp", want: "tcp4"},
		{name: "explicit IPv6", ipVersion: "6", fallback: "tcp", want: "tcp6"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := dialNetwork(tc.ipVersion, tc.sourceIP, tc.fallback); got != tc.want {
				t.Fatalf("dialNetwork(%q, %v, %q) = %q, want %q", tc.ipVersion, tc.sourceIP, tc.fallback, got, tc.want)
			}
		})
	}
}

type spyIdleClosingTransport struct {
	roundTrip func(*http.Request) (*http.Response, error)
	closed    int
}

func (s *spyIdleClosingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return s.roundTrip(r)
}

func (s *spyIdleClosingTransport) CloseIdleConnections() {
	s.closed++
}

func TestOfficialLocatorClonedTransportAndIdleClose(t *testing.T) {
	locatorInterface, err := newOfficialLocator(locatorOptions{
		ipVersion: "auto",
		sourceIP:  netip.MustParseAddr("127.0.0.1"),
		version:   "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	locator := locatorInterface.(*httpLocator)
	lt, ok := locator.httpClient.Transport.(locateTransport)
	if !ok {
		t.Fatalf("transport type = %T, want locateTransport", locator.httpClient.Transport)
	}
	tr, ok := lt.base.(*http.Transport)
	if !ok {
		t.Fatalf("base transport type = %T, want *http.Transport", lt.base)
	}
	if tr == http.DefaultTransport {
		t.Fatal("newOfficialLocator mutated or reused http.DefaultTransport directly")
	}
	if tr.DialContext == nil {
		t.Fatal("cloned transport missing DialContext")
	}

	spy := &spyIdleClosingTransport{
		roundTrip: func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"results":[{"machine":"m","hostname":"h","urls":{}}]}`)),
			}, nil
		},
	}
	locator.httpClient.Transport = locateTransport{base: spy}
	if _, err := locator.Nearest(context.Background(), "ndt/ndt7"); err != nil {
		t.Fatal(err)
	}
	if spy.closed != 1 {
		t.Fatalf("CloseIdleConnections calls = %d, want 1", spy.closed)
	}
}

func TestDetectNDT7ClientGoVersionAndWireVersion(t *testing.T) {
	const modPath = "github.com/m-lab/ndt7-client-go"
	cases := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{name: "no build info", ok: false, want: defaultNDT7ClientGoVersion},
		{name: "normal module version", ok: true, info: &debug.BuildInfo{Deps: []*debug.Module{{Path: modPath, Version: "v0.12.3"}}}, want: "0.12.3"},
		{name: "devel module version falls back", ok: true, info: &debug.BuildInfo{Deps: []*debug.Module{{Path: modPath, Version: "(devel)"}}}, want: defaultNDT7ClientGoVersion},
		{name: "empty module version falls back", ok: true, info: &debug.BuildInfo{Deps: []*debug.Module{{Path: modPath, Version: ""}}}, want: defaultNDT7ClientGoVersion},
		{name: "replace with explicit version", ok: true, info: &debug.BuildInfo{Deps: []*debug.Module{{Path: modPath, Version: "v0.10.1", Replace: &debug.Module{Path: modPath, Version: "v0.11.0-custom"}}}}, want: "0.11.0-custom"},
		{name: "local replace with empty version falls back", ok: true, info: &debug.BuildInfo{Deps: []*debug.Module{{Path: modPath, Version: "v0.10.1", Replace: &debug.Module{Path: "../local", Version: ""}}}}, want: defaultNDT7ClientGoVersion},
		{name: "replace with devel version falls back", ok: true, info: &debug.BuildInfo{Deps: []*debug.Module{{Path: modPath, Version: "v0.10.1", Replace: &debug.Module{Path: modPath, Version: "(devel)"}}}}, want: defaultNDT7ClientGoVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectNDT7ClientGoVersionFromBuildInfo(tc.info, tc.ok); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	if got := parseNDT7WireLibraryVersion(ndt7.MakeUserAgent("", "")); got != ndt7WireLibraryVersion || got == "" {
		t.Fatalf("wire version = %q (var=%q)", got, ndt7WireLibraryVersion)
	}
	if got := parseNDT7WireLibraryVersion("/ ndt7-client-go/9.8.7"); got != "9.8.7" {
		t.Fatalf("parsed custom wire version = %q, want 9.8.7", got)
	}

	// Verify validateWSSURL enforces the exact 4096-byte budget using ndt7WireLibraryVersion.
	baseQuery := url.Values{}
	baseQuery.Set("access_token", "x")
	baseQuery.Set("client_arch", runtime.GOARCH)
	baseQuery.Set("client_library_name", "ndt7-client-go")
	baseQuery.Set("client_library_version", ndt7WireLibraryVersion)
	baseQuery.Set("client_name", applicationName)
	baseQuery.Set("client_os", runtime.GOOS)
	baseQuery.Set("client_version", "vtest")
	overhead := len(baseQuery.Encode()) - 1 // subtract the 1-byte "x"
	exactToken := strings.Repeat("a", 4096-overhead)
	exactURL := "wss://service.example/ndt/v7/download?access_token=" + exactToken
	if _, err := validateWSSURL(exactURL, "/ndt/v7/download", true, "vtest"); err != nil {
		t.Fatalf("exact 4096-byte query rejected: %v", err)
	}
	overURL := "wss://service.example/ndt/v7/download?access_token=" + exactToken + "b"
	if _, err := validateWSSURL(overURL, "/ndt/v7/download", true, "vtest"); err == nil {
		t.Fatal("4097-byte query accepted")
	}
}
