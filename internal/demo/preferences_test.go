package demo

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/settings"
)

const validLayout = `{"version":2,"cols":6,"rows":8,"dock":"side","cards":{"wan-link":[0,1],"wan-identity":[1,1]},"parked":{"containers":[3,2]}}`

func prefsRequest(body string, edit func(*http.Request)) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "http://router.lan"+PreferencesPath, strings.NewReader(body))
	req.Header.Set("Origin", "http://router.lan")
	req.Header.Set("X-Vyview-Action", "preferences")
	req.Header.Set("Content-Type", "application/json")
	if edit != nil {
		edit(req)
	}
	return req
}

func signedIn(user, session string) func(*http.Request) (string, string) {
	return func(*http.Request) (string, string) { return user, session }
}

func TestPreferencesSavesOnlyTheSignedInUsersLayout(t *testing.T) {
	store := settings.Memory()
	h := handlePreferences(store, signedIn("vyos", "s1"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, prefsRequest(`{"overview":`+validLayout+`}`, nil))
	if rec.Code != http.StatusNoContent || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("save: got %d %s", rec.Code, rec.Body)
	}
	got, err := ParseOverviewLayout(store.UserPref("vyos", "overview"))
	if err != nil || got.Cols != 6 || got.Cards[CardWANIdentity] != [2]int{1, 1} || got.Parked[CardContainers] != [2]int{3, 2} {
		t.Fatalf("stored layout = %+v, %v (%s)", got, err, store.UserPref("vyos", "overview"))
	}
	if store.UserPref("alice", "overview") != nil {
		t.Fatal("another identity's record changed")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, prefsRequest(`{"overview":null}`, nil))
	if rec.Code != http.StatusNoContent || store.UserPref("vyos", "overview") != nil {
		t.Fatalf("reset: got %d, stored %s", rec.Code, store.UserPref("vyos", "overview"))
	}
}

func TestPreferencesRejects(t *testing.T) {
	big := `{"overview":` + validLayout + `,"pad":"` + strings.Repeat("a", 4<<10) + `"}`
	for name, tc := range map[string]struct {
		body string
		edit func(*http.Request)
		user string
		want int
	}{
		"cross-site origin": {`{"overview":null}`, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, "vyos", http.StatusForbidden},
		"cross-site fetch":  {`{"overview":null}`, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, "vyos", http.StatusForbidden},
		"no action header":  {`{"overview":null}`, func(r *http.Request) { r.Header.Del("X-Vyview-Action") }, "vyos", http.StatusForbidden},
		"speed-test header": {`{"overview":null}`, func(r *http.Request) { r.Header.Set("X-Vyview-Action", "speedtest") }, "vyos", http.StatusForbidden},
		"no identity":       {`{"overview":` + validLayout + `}`, nil, "", http.StatusForbidden},
		"form post":         {`overview=x`, func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, "vyos", http.StatusUnsupportedMediaType},
		"oversized":         {big, nil, "vyos", http.StatusRequestEntityTooLarge},
		"not an object":     {`["overview"]`, nil, "vyos", http.StatusBadRequest},
		"empty object":      {`{}`, nil, "vyos", http.StatusBadRequest},
		"trailing data":     {`{"overview":null}{}`, nil, "vyos", http.StatusBadRequest},
		"unknown key":       {`{"theme":"dark"}`, nil, "vyos", http.StatusBadRequest},
		"names a user":      {`{"user":"alice","overview":` + validLayout + `}`, nil, "vyos", http.StatusBadRequest},
		"out-of-range grid": {`{"overview":{"version":2,"cols":11,"rows":8,"dock":"side","cards":{},"parked":{}}}`, nil, "vyos", http.StatusBadRequest},
		"overlapping cards": {`{"overview":{"version":2,"cols":6,"rows":8,"dock":"side","cards":{"wan-identity":[0,0],"dns":[1,0]},"parked":{}}}`, nil, "vyos", http.StatusBadRequest},
		"free text in dock": {`{"overview":{"version":2,"cols":6,"rows":8,"dock":"<b>","cards":{},"parked":{}}}`, nil, "vyos", http.StatusBadRequest},
	} {
		store := settings.Memory()
		rec := httptest.NewRecorder()
		handlePreferences(store, signedIn(tc.user, "s1")).ServeHTTP(rec, prefsRequest(tc.body, tc.edit))
		if rec.Code != tc.want {
			t.Errorf("%s: got %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
		for _, u := range []string{"vyos", "alice", ""} {
			if store.UserPref(u, "overview") != nil {
				t.Errorf("%s: rejected request stored a layout for %q", name, u)
			}
		}
	}
}

func TestPreferencesRateLimitPerSession(t *testing.T) {
	h := handlePreferences(settings.Memory(), signedIn("vyos", "s1"))
	for i := range 10 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, prefsRequest(`{"overview":`+validLayout+`}`, nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("write %d: got %d", i+1, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, prefsRequest(`{"overview":`+validLayout+`}`, nil))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("write 11: got %d", rec.Code)
	}
	other := httptest.NewRecorder()
	handlePreferences(settings.Memory(), signedIn("vyos", "s2")).ServeHTTP(other, prefsRequest(`{"overview":null}`, nil))
	if other.Code != http.StatusNoContent {
		t.Fatalf("another session limited: got %d", other.Code)
	}
}

func TestPreferencesRefusedWhenStoreRefuses(t *testing.T) {
	store := settings.Memory()
	for i := range settings.MaxUsers {
		if err := store.SetUserPref("u"+string(rune('A'+i%26))+string(rune('a'+i/26)), "overview", []byte(`1`)); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	handlePreferences(store, signedIn("newcomer", "s1")).ServeHTTP(rec, prefsRequest(`{"overview":`+validLayout+`}`, nil))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("user beyond the cap: got %d %s", rec.Code, rec.Body)
	}
}

func TestPreferencesRouteMethodsAndAuthOff(t *testing.T) {
	handler, err := HandlerWithOptions(emptyProvider{}, Options{Preferences: settings.Memory()})
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, "http://router.lan"+PreferencesPath, nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: got %d, want 405", method, rec.Code)
		}
	}
	// There is no read route: a GET falls through to the page router.
	if rec := httptest.NewRecorder(); func() int {
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://router.lan"+PreferencesPath, nil))
		return rec.Code
	}() < 400 {
		t.Errorf("GET: got %d, want an error", rec.Code)
	}
	// Without the auth middleware there is no identity, as with -auth off.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, prefsRequest(`{"overview":`+validLayout+`}`, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("-auth off POST: got %d, want 403", rec.Code)
	}

	none, err := HandlerWithOptions(emptyProvider{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	none.ServeHTTP(rec, prefsRequest(`{"overview":null}`, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("no store: got %d, want 404", rec.Code)
	}
}
