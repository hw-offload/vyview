package demo

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/hw-offload/vyview/internal/settings"
)

// PreferencesPath writes the signed-in user's display preferences to
// settings.json (docs/architecture/security-and-mcp.md §1.1).
const PreferencesPath = "/api/preferences"

// maxPreferencesBody bounds one request body.
const maxPreferencesBody = 4 << 10

// PreferenceStore keeps per-user display preferences; *settings.Store is the
// implementation.
type PreferenceStore interface {
	UserPref(user, key string) json.RawMessage
	SetUserPref(user, key string, value json.RawMessage) error
}

func temperatureFahrenheit(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var unit string
	if err := json.Unmarshal(raw, &unit); err != nil || (unit != "c" && unit != "f") {
		log.Print("preferences: invalid temperatureUnit; displaying Celsius")
	}
	return unit == "f"
}

// preferenceKeys validates each accepted key and returns its stored form.
var preferenceKeys = map[string]func(json.RawMessage) (json.RawMessage, error){
	"overview": func(raw json.RawMessage) (json.RawMessage, error) {
		l, err := ParseOverviewLayout(raw)
		if err != nil {
			return nil, err
		}
		return json.Marshal(l)
	},
}

// handlePreferences sets or clears preference keys for the identity that
// identify returns; the request body can never name a user.
func handlePreferences(store PreferenceStore, identify func(*http.Request) (user, session string)) http.HandlerFunc {
	allow := newSessionLimiter(10).allow
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if store == nil {
			actionJSON(w, http.StatusNotFound, map[string]string{"error": "Saved preferences are not available here."})
			return
		}
		if !sameOriginAction(r, "preferences") {
			actionJSON(w, http.StatusForbidden, map[string]string{"error": "Preference changes must come from this dashboard."})
			return
		}
		user, session := identify(r)
		if user == "" {
			actionJSON(w, http.StatusForbidden, map[string]string{"error": "Saving preferences needs a signed-in user; without sign-in they stay in this browser."})
			return
		}
		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			actionJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Preference changes require application/json."})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPreferencesBody))
		if err != nil {
			actionJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "Preference changes are limited to 4 KiB."})
			return
		}
		changes, msg := parsePreferenceChanges(body)
		if msg != "" {
			actionJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
		if session == "" {
			session = "user:" + user
		}
		if !allow(session) {
			w.Header().Set("Retry-After", "60")
			actionJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many preference changes. Wait a minute before trying again."})
			return
		}
		keys := slices.Sorted(maps.Keys(changes))
		for _, key := range keys {
			if err := store.SetUserPref(user, key, changes[key]); err != nil {
				status, text := preferenceRefusal(err)
				log.Printf("preferences: saving %s for user %q refused: %v", key, user, err)
				actionJSON(w, status, map[string]string{"error": text})
				return
			}
		}
		log.Printf("preferences: user %q changed %s", user, strings.Join(keys, ", "))
		w.WriteHeader(http.StatusNoContent)
	}
}

// parsePreferenceChanges validates every key before anything is applied. A
// nil value deletes its key. The message is empty when the body is valid.
func parsePreferenceChanges(body []byte) (map[string]json.RawMessage, string) {
	var in map[string]json.RawMessage
	dec := json.NewDecoder(strings.NewReader(string(body)))
	if err := dec.Decode(&in); err != nil || in == nil || dec.Decode(new(any)) != io.EOF {
		return nil, "Send one JSON object of preference keys."
	}
	if len(in) == 0 {
		return nil, "Name at least one preference."
	}
	out := make(map[string]json.RawMessage, len(in))
	for key, raw := range in {
		validate, ok := preferenceKeys[key]
		if !ok {
			return nil, "Unknown preference key."
		}
		if string(raw) == "null" {
			out[key] = nil
			continue
		}
		stored, err := validate(raw)
		if err != nil {
			return nil, err.Error()
		}
		out[key] = stored
	}
	return out, ""
}

func preferenceRefusal(err error) (int, string) {
	switch {
	case errors.Is(err, settings.ErrNewerVersion):
		return http.StatusConflict, "Preferences are read-only: settings.json was saved by a newer vyview."
	case errors.Is(err, settings.ErrTooManyUsers), errors.Is(err, settings.ErrRecordTooLarge), errors.Is(err, settings.ErrFileTooLarge):
		return http.StatusRequestEntityTooLarge, "The preferences file has no room for this change."
	case errors.Is(err, settings.ErrNoIdentity):
		return http.StatusForbidden, "Saving preferences needs a signed-in user."
	}
	return http.StatusInternalServerError, "Unable to save preferences."
}
