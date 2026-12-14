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

	"github.com/mihakralj/vyview/internal/auth"
)

// SpeedTestRunPath is the only route that starts work on the router: one
// on-demand run of a configured bandwidth provider, outside the rotation.
const SpeedTestRunPath = "/api/speedtest/run"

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
		if !sameOriginAction(r) {
			actionJSON(w, http.StatusForbidden, map[string]string{"error": "Speed-test requests must come from this dashboard."})
			return
		}
		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			actionJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Speed-test requests require application/json."})
			return
		}
		var input struct {
			Provider string `json:"provider"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF ||
			input.Provider == "" || len(input.Provider) > 32 {
			actionJSON(w, http.StatusBadRequest, map[string]string{"error": "Name one speed-test provider."})
			return
		}
		user := auth.UserFromContext(r.Context())
		if err := runner.RunSpeedTest(input.Provider); err != nil {
			var refusal *ActionError
			if !errors.As(err, &refusal) {
				refusal = &ActionError{Status: http.StatusInternalServerError, Message: "Unable to start the speed test."}
			}
			log.Printf("WAN speed tests: on-demand %q run refused for user %q: %s", input.Provider, user, refusal.Message)
			actionJSON(w, refusal.Status, map[string]string{"error": refusal.Message})
			return
		}
		log.Printf("WAN speed tests: on-demand %q run requested by user %q", input.Provider, user)
		actionJSON(w, http.StatusAccepted, map[string]string{"provider": input.Provider, "status": "started"})
	}
}

// sameOriginAction admits only fetches from this dashboard. The custom header
// cannot be sent cross-site without a CORS preflight, which vyview never grants.
func sameOriginAction(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && (origin.Scheme == "http" || origin.Scheme == "https") &&
		strings.EqualFold(origin.Host, r.Host) && origin.User == nil && origin.Path == "" &&
		origin.RawQuery == "" && origin.Fragment == "" && r.Header.Get("X-Vyview-Action") == "speedtest" &&
		(r.Header.Get("Sec-Fetch-Site") == "" || r.Header.Get("Sec-Fetch-Site") == "same-origin")
}

func actionJSON(w http.ResponseWriter, status int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
