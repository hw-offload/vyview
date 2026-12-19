package demo

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hw-offload/vyview/internal/auth"
)

// SpeedTestRunPath is the only route that starts work on the router: one
// on-demand run of a configured bandwidth provider, outside the rotation.
const SpeedTestRunPath = "/api/speedtest/run"

// SpeedTestProvidersPath switches one configured provider in or out of the
// scheduled tests. It writes only the switches in vyview's settings.json.
const SpeedTestProvidersPath = "/api/speedtest/providers"

// SpeedTestSwitcher is optionally implemented by live providers to switch a
// provider's scheduled tests on or off. A refusal is an *ActionError.
type SpeedTestSwitcher interface {
	SetSpeedTestProvider(provider string, on bool) error
}

// SpeedTestRunner is optionally implemented by live providers to start one
// provider's bandwidth test now. A refusal is an *ActionError.
type SpeedTestRunner interface {
	RunSpeedTest(provider string) error
}

// ActionError is a refusal shown to the user with its HTTP status.
type ActionError struct {
	Status  int
	Message string
}

func (e *ActionError) Error() string { return e.Message }

func handleSpeedTestRun(provider Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		runner, ok := provider.(SpeedTestRunner)
		if !ok {
			actionJSON(w, http.StatusNotFound, map[string]string{"error": "On-demand speed tests are not available here."})
			return
		}
		var input struct {
			Provider string `json:"provider"`
		}
		if !decodeSpeedTestAction(w, r, &input) || !validProvider(w, input.Provider) {
			return
		}
		user := auth.UserFromContext(r.Context())
		if err := runner.RunSpeedTest(input.Provider); err != nil {
			refusal := asRefusal(err, "Unable to start the speed test.")
			log.Printf("WAN speed tests: on-demand %q run refused for user %q: %s", input.Provider, user, refusal.Message)
			actionJSON(w, refusal.Status, map[string]string{"error": refusal.Message})
			return
		}
		log.Printf("WAN speed tests: on-demand %q run requested by user %q", input.Provider, user)
		actionJSON(w, http.StatusAccepted, map[string]string{"provider": input.Provider, "status": "started"})
	}
}

func handleSpeedTestSwitch(provider Provider) http.HandlerFunc {
	allowSwitch := newSessionLimiter(10).allow

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switcher, ok := provider.(SpeedTestSwitcher)
		if !ok {
			actionJSON(w, http.StatusNotFound, map[string]string{"error": "Speed-test provider switches are not available here."})
			return
		}
		var input struct {
			Provider string `json:"provider"`
			Enabled  *bool  `json:"enabled"`
		}
		if !decodeSpeedTestAction(w, r, &input) || !validProvider(w, input.Provider) {
			return
		}
		if input.Enabled == nil {
			actionJSON(w, http.StatusBadRequest, map[string]string{"error": "Say whether the provider is on or off."})
			return
		}
		rateKey := auth.SessionKeyFromContext(r.Context())
		if rateKey == "" {
			rateKey = "anon"
		}
		if !allowSwitch(rateKey) {
			w.Header().Set("Retry-After", "60")
			actionJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many provider switch changes. Wait a minute before trying again."})
			return
		}
		user, on := auth.UserFromContext(r.Context()), *input.Enabled
		if err := switcher.SetSpeedTestProvider(input.Provider, on); err != nil {
			refusal := asRefusal(err, "Unable to save the provider switch.")
			log.Printf("WAN speed tests: switching %q to enabled=%t refused for user %q: %v", input.Provider, on, user, err)
			actionJSON(w, refusal.Status, map[string]string{"error": refusal.Message})
			return
		}
		log.Printf("WAN speed tests: %q switched to enabled=%t by user %q", input.Provider, on, user)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"provider": input.Provider, "enabled": on})
	}
}

// decodeSpeedTestAction admits one small JSON document from this dashboard
// into input, answering the refusal itself.
func decodeSpeedTestAction(w http.ResponseWriter, r *http.Request, input any) bool {
	if !sameOriginAction(r, "speedtest") {
		actionJSON(w, http.StatusForbidden, map[string]string{"error": "Speed-test requests must come from this dashboard."})
		return false
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		actionJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Speed-test requests require application/json."})
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil || decoder.Decode(new(any)) != io.EOF {
		actionJSON(w, http.StatusBadRequest, map[string]string{"error": "Name one speed-test provider."})
		return false
	}
	return true
}

func validProvider(w http.ResponseWriter, name string) bool {
	if name == "" || len(name) > 32 {
		actionJSON(w, http.StatusBadRequest, map[string]string{"error": "Name one speed-test provider."})
		return false
	}
	return true
}

func asRefusal(err error, fallback string) *ActionError {
	var refusal *ActionError
	if !errors.As(err, &refusal) {
		refusal = &ActionError{Status: http.StatusInternalServerError, Message: fallback}
	}
	return refusal
}

// sameOriginAction admits only fetches from this dashboard naming action. The
// custom header cannot be sent cross-site without a CORS preflight, which
// vyview never grants.
func sameOriginAction(r *http.Request, action string) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && (origin.Scheme == "http" || origin.Scheme == "https") &&
		strings.EqualFold(origin.Host, r.Host) && origin.User == nil && origin.Path == "" &&
		origin.RawQuery == "" && origin.Fragment == "" && r.Header.Get("X-Vyview-Action") == action &&
		(r.Header.Get("Sec-Fetch-Site") == "" || r.Header.Get("Sec-Fetch-Site") == "same-origin")
}

// sessionLimiter admits at most limit actions per session in any minute.
type sessionLimiter struct {
	mu    sync.Mutex
	limit int
	rates map[string][]time.Time
}

func newSessionLimiter(maxPerMin int) *sessionLimiter {
	return &sessionLimiter{limit: maxPerMin, rates: map[string][]time.Time{}}
}

func (l *sessionLimiter) allow(key string) bool {
	now := time.Now()
	cutoff := now.Add(-time.Minute)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rates) > 512 {
		for k, ts := range l.rates {
			if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
				delete(l.rates, k)
			}
		}
	}
	kept := l.rates[key][:0]
	for _, ts := range l.rates[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.limit {
		l.rates[key] = kept
		return false
	}
	l.rates[key] = append(kept, now)
	return true
}

func actionJSON(w http.ResponseWriter, status int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
