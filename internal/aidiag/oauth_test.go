package aidiag

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// fakeProviders imitates auth.openai.com, api.openai.com and the Google
// OAuth and Gemini endpoints closely enough to exercise the account flow.
type fakeProviders struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	mu          sync.Mutex
	codes       map[string]url.Values // code -> authorize query
	subject     string
	nonce       string // overrides the ID token nonce when set
	scope       string
	refreshErr  string
	exchangeErr string
	revoked     []string
	apiAuth     []string
	userProject []string
	responses   []map[string]any
	sse         string
}

func newFakeProviders(t *testing.T) *fakeProviders {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeProviders{t: t, key: key, codes: map[string]url.Values{}, subject: "user-1", scope: chatGPTScopes,
		sse: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Looks \"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"healthy.\"}\n\ndata: {\"type\":\"response.completed\"}\n\n"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeProviders) accounts(gemini bool) *Accounts {
	cfg := AccountsConfig{
		Session: func(r *http.Request) (string, string) {
			return r.Header.Get("X-Test-Session"), r.Header.Get("X-Test-User")
		},
		ChatGPTHostID: HostIDFromMachineID("synthetic-machine"),
		OpenAI: OpenAIEndpoints{
			Issuer: "https://auth.openai.test", Authorize: f.srv.URL + "/authorize", Token: f.srv.URL + "/oauth/token",
			JWKS: f.srv.URL + "/jwks", Revoke: f.srv.URL + "/oauth/revoke", API: f.srv.URL + "/v1",
		},
		Google: GoogleEndpoints{
			Authorize: f.srv.URL + "/google/auth", Token: f.srv.URL + "/google/token",
			Revoke: f.srv.URL + "/google/revoke", API: f.srv.URL + "/v1beta",
		},
		HTTPClient: f.srv.Client(),
	}
	if gemini {
		cfg.Gemini = &GoogleClient{ClientID: "google-client", ClientSecret: "google-secret", Project: "synthetic-project"}
	}
	return NewAccounts(cfg)
}

func (f *fakeProviders) idToken(clientID, nonce string) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	if f.nonce != "" {
		nonce = f.nonce
	}
	subject := f.subject
	f.mu.Unlock()
	raw, err := jwt.Signed(signer).Claims(jwt.Claims{
		Issuer: "https://auth.openai.test", Subject: subject, Audience: jwt.Audience{clientID},
		Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour)), IssuedAt: jwt.NewNumericDate(time.Now()),
	}).Claims(map[string]any{"nonce": nonce}).Serialize()
	if err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func (f *fakeProviders) serve(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/jwks":
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	case "/oauth/token", "/google/token":
		if r.Form.Get("grant_type") == "refresh_token" {
			if f.refreshErr != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"error":%q}`, f.refreshErr)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"refreshed-access","token_type":"Bearer","expires_in":3600}`)
			return
		}
		if f.exchangeErr != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":%q,"error_description":"Authorization code expired.\nRetry"}`, f.exchangeErr)
			return
		}
		auth, ok := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != auth.Get("code_challenge") ||
			r.Form.Get("redirect_uri") != auth.Get("redirect_uri") {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		body := map[string]any{"access_token": "access-" + r.Form.Get("client_id"), "refresh_token": "refresh-1", "token_type": "Bearer", "expires_in": 3600}
		if r.URL.Path == "/oauth/token" {
			if r.Form.Get("resource") != f.srv.URL+"/v1" || r.Form.Get("client_id") != "oaiapp_issued" {
				http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
				return
			}
			body["scope"] = f.scope
			f.mu.Unlock()
			body["id_token"] = f.idToken(r.Form.Get("client_id"), auth.Get("nonce"))
			f.mu.Lock()
		} else if r.Form.Get("client_secret") != "google-secret" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	case "/oauth/revoke", "/google/revoke":
		f.revoked = append(f.revoked, r.URL.Path+":"+r.Form.Get("token"))
	case "/v1/models":
		f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"models":[{"slug":"gpt-x","display_name":"GPT X","visibility":"list"},{"slug":"hidden","display_name":"Hidden","visibility":"hide"},{"slug":"gpt-y","display_name":"","visibility":"list"}]}`)
	case "/v1/responses":
		f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.responses = append(f.responses, body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, f.sse)
	case "/v1beta/models":
		f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
		f.userProject = append(f.userProject, r.Header.Get("X-Goog-User-Project"))
		if r.URL.Query().Get("pageToken") == "" {
			fmt.Fprint(w, `{"models":[{"name":"models/gemini-a","displayName":"Gemini A","supportedGenerationMethods":["generateContent"]},{"name":"models/embed","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"p2"}`)
		} else {
			fmt.Fprint(w, `{"models":[{"name":"models/gemini-b","displayName":"Gemini B","supportedGenerationMethods":["countTokens","generateContent"]}]}`)
		}
	case "/v1beta/models/gemini-a:generateContent":
		f.userProject = append(f.userProject, r.Header.Get("X-Goog-User-Project"))
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.responses = append(f.responses, body)
		fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"Gemini says ok."}]},"finishReason":"MAX_TOKENS"}]}`)
	default:
		http.NotFound(w, r)
	}
}

// approve plays the provider's consent screen: it records the authorize
// request and returns the loopback address the browser would fail to load.
func (f *fakeProviders) approve(t *testing.T, authorizeURL string, extra url.Values) string {
	t.Helper()
	u, err := url.Parse(authorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	code := fmt.Sprintf("code-%d", time.Now().UnixNano())
	f.mu.Lock()
	f.codes[code] = q
	f.mu.Unlock()
	cb := url.Values{"code": {code}, "state": {q.Get("state")}}
	if strings.HasSuffix(u.Path, "/authorize") && q.Get("client_id") == dynamicClientID {
		cb.Set("client_id", "oaiapp_issued")
	}
	for k, v := range extra {
		cb[k] = v
	}
	return q.Get("redirect_uri") + "?" + cb.Encode()
}

func sessionRequest(key, user string) *http.Request {
	r := httptest.NewRequest("GET", "http://dashboard/", nil)
	r.Header.Set("X-Test-Session", key)
	r.Header.Set("X-Test-User", user)
	return r
}

func TestChatGPTAccountFlow(t *testing.T) {
	f := newFakeProviders(t)
	a := f.accounts(false)
	r := sessionRequest("s1", "admin")
	ctx := context.Background()

	started, err := a.start(r, ProviderChatGPT)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(started.AuthorizeURL)
	q := u.Query()
	for param, want := range map[string]string{
		"client_id": dynamicClientID, "code_challenge_method": "S256", "resource": f.srv.URL + "/v1",
		"ext_agent_host_id": HostIDFromMachineID("synthetic-machine"), "agent_name_hint": "vyview", "response_type": "code",
	} {
		if q.Get(param) != want {
			t.Errorf("authorize %s = %q, want %q", param, q.Get(param), want)
		}
	}
	if q.Get("nonce") == "" || q.Get("scope") != chatGPTScopes || !strings.HasPrefix(started.Callback, "http://127.0.0.1:") ||
		!strings.HasSuffix(started.Callback, "/auth/callback") || q.Get("redirect_uri") != started.Callback {
		t.Fatalf("authorize request incomplete: %v (callback %s)", q, started.Callback)
	}

	callback := f.approve(t, started.AuthorizeURL, nil)
	if _, err := a.finish(ctx, sessionRequest("s2", "admin"), started.Attempt, callback); err == nil {
		t.Fatal("another dashboard session redeemed the attempt")
	}
	status, err := a.finish(ctx, r, started.Attempt, callback)
	if err != nil {
		t.Fatal(err)
	}
	if status.Connection == nil || status.Connection.Provider != ProviderChatGPT || status.Connection.Method != "OAuth 2.0" {
		t.Fatalf("status after finish = %+v", status)
	}
	if _, err := a.finish(ctx, r, started.Attempt, callback); err == nil {
		t.Fatal("replayed callback accepted")
	}
	if other := a.status(sessionRequest("s2", "admin")); other.Connection != nil {
		t.Fatal("account leaked into another dashboard session")
	}

	use, err := a.use(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	models, err := a.models(ctx, use)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(models) != "[{gpt-x GPT X} {gpt-y gpt-y}]" {
		t.Fatalf("models = %v", models)
	}
	answer, err := a.review(ctx, use, "gpt-x", []byte(`{"source":"demo"}`), "Check health.")
	if err != nil || answer.text != "Looks healthy." || answer.truncated {
		t.Fatalf("review = %+v, %v", answer, err)
	}
	sent := f.responses[0]
	if sent["stream"] != true || sent["store"] != false || sent["instructions"] != systemPrompt || sent["max_output_tokens"] != nil {
		t.Fatalf("responses request = %v", sent)
	}
	if f.apiAuth[0] != "Bearer access-oaiapp_issued" {
		t.Fatalf("API authorization = %q", f.apiAuth[0])
	}

	// A second sign-in for the same dashboard user reuses the issued client.
	again, err := a.start(r, ProviderChatGPT)
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(again.AuthorizeURL)
	if u.Query().Get("client_id") != "oaiapp_issued" || u.Query().Has("agent_name_hint") {
		t.Fatalf("re-registration not reused: %v", u.Query())
	}
	a.cancel(r, again.Attempt)

	status, revoked := a.disconnect(ctx, r)
	if status.Connection != nil || !revoked || len(f.revoked) != 1 || f.revoked[0] != "/oauth/revoke:refresh-1" {
		t.Fatalf("disconnect: status=%+v revoked=%v calls=%v", status, revoked, f.revoked)
	}
	if _, err := a.use(ctx, r); err == nil {
		t.Fatal("account usable after disconnect")
	}
}

func TestChatGPTAccountRejections(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		setup func(*fakeProviders)
		extra url.Values
		edit  func(string) string
		want  string
		log   string
	}{
		{name: "denied", extra: url.Values{"error": {"access_denied"}}, want: "declined"},
		{name: "state", edit: func(cb string) string { return strings.Replace(cb, "state=", "state=x", 1) }, want: "different sign-in"},
		{name: "wrong host", edit: func(cb string) string { return strings.Replace(cb, "127.0.0.1", "127.0.0.2", 1) }, want: "full address"},
		{name: "no client", extra: url.Values{"client_id": {""}}, want: "registering"},
		{name: "scope", setup: func(f *fakeProviders) { f.scope = "openid offline_access" }, want: "plan use wasn't granted"},
		{name: "nonce", setup: func(f *fakeProviders) { f.nonce = "attacker" }, want: "identity token"},
		{name: "code rejected", setup: func(f *fakeProviders) { f.exchangeErr = "invalid_grant" }, want: "single-use",
			log: `chatgpt token exchange rejected: status=400 error=invalid_grant description="Authorization code expired. Retry"`},
		{name: "plan not eligible", setup: func(f *fakeProviders) { f.exchangeErr = "subscription_sharing_user_not_eligible" },
			want: "isn't eligible", log: "error=subscription_sharing_user_not_eligible"},
		{name: "other oauth error", setup: func(f *fakeProviders) { f.exchangeErr = "invalid_request" }, want: "(invalid_request)",
			log: "error=invalid_request"},
		{name: "unreachable", setup: func(f *fakeProviders) { f.srv.Close() }, want: "couldn't reach ChatGPT",
			log: "chatgpt token exchange failed:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeProviders(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			a := f.accounts(false)
			r := sessionRequest("s1", "admin")
			started, err := a.start(r, ProviderChatGPT)
			if err != nil {
				t.Fatal(err)
			}
			cb := f.approve(t, started.AuthorizeURL, tc.extra)
			if tc.edit != nil {
				cb = tc.edit(cb)
			}
			var logged bytes.Buffer
			log.SetOutput(&logged)
			_, err = a.finish(ctx, r, started.Attempt, cb)
			log.SetOutput(os.Stderr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("finish error = %v, want %q", err, tc.want)
			}
			if !strings.Contains(logged.String(), tc.log) || strings.Contains(logged.String(), "code-") {
				t.Fatalf("log = %q, want %q and no authorization code", logged.String(), tc.log)
			}
			if a.status(r).Connection != nil {
				t.Fatal("rejected sign-in left a connection")
			}
		})
	}
}

func TestChatGPTAccountSubjectChangeAndExpiry(t *testing.T) {
	f := newFakeProviders(t)
	now := time.Now()
	a := f.accounts(false)
	a.cfg.Now = func() time.Time { return now }
	r := sessionRequest("s1", "admin")
	ctx := context.Background()
	connect := func() error {
		started, err := a.start(r, ProviderChatGPT)
		if err != nil {
			return err
		}
		_, err = a.finish(ctx, r, started.Attempt, f.approve(t, started.AuthorizeURL, nil))
		return err
	}
	if err := connect(); err != nil {
		t.Fatal(err)
	}
	f.subject = "user-2"
	if err := connect(); err == nil || !strings.Contains(err.Error(), "different ChatGPT account") {
		t.Fatalf("subject change error = %v", err)
	}

	f.subject = "user-1"
	started, err := a.start(r, ProviderChatGPT)
	if err != nil {
		t.Fatal(err)
	}
	cb := f.approve(t, started.AuthorizeURL, nil)
	now = now.Add(attemptTTL + time.Second)
	if _, err := a.finish(ctx, r, started.Attempt, cb); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired attempt error = %v", err)
	}

	// The account from the first connect is still active; force a refresh
	// that the provider rejects.
	acct := a.accounts["s1"]
	acct.token.Expiry = time.Now().Add(-time.Minute)
	f.refreshErr = "invalid_grant"
	if _, err := a.use(ctx, r); !errors.Is(err, errReconnect) {
		t.Fatalf("use after revoked refresh = %v", err)
	}
	if status := a.status(r); status.Connection != nil || status.Reconnect != "ChatGPT" {
		t.Fatalf("status after invalid_grant = %+v", status)
	}
}

func TestAccountProvidersOrderAndSetup(t *testing.T) {
	f := newFakeProviders(t)
	r := sessionRequest("s1", "admin")
	for _, gemini := range []bool{false, true} {
		p := f.accounts(gemini).status(r).Providers
		if len(p) != 3 || p[0].ID != ProviderGemini || p[1].ID != ProviderClaude || p[2].ID != ProviderChatGPT {
			t.Fatalf("provider order = %+v, want gemini, claude, chatgpt", p)
		}
		if p[0].Configured != gemini || p[0].Available != gemini || p[1].Available || !p[2].Configured {
			t.Fatalf("gemini configured=%v: providers = %+v", gemini, p)
		}
	}
	started, err := f.accounts(false).start(r, ProviderChatGPT)
	if err != nil || started.ExpiresIn != int(attemptTTL/time.Second) {
		t.Fatalf("start = %+v, %v; want expires_in %d", started, err, int(attemptTTL/time.Second))
	}
}

func TestGeminiAccountFlowAndSessionEnd(t *testing.T) {
	f := newFakeProviders(t)
	a := f.accounts(true)
	r := sessionRequest("s1", "admin")
	ctx := context.Background()
	if p := a.status(sessionRequest("", "")).Providers; p[0].Available || p[1].Available || p[2].Available {
		t.Fatalf("providers enabled without a dashboard session: %+v", p)
	}
	started, err := a.start(r, ProviderGemini)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(strings.SplitN(started.AuthorizeURL, "?", 2)[1])
	if q.Get("access_type") != "offline" || q.Get("prompt") != "consent" || q.Get("client_id") != "google-client" || !strings.HasSuffix(started.Callback, "/") {
		t.Fatalf("google authorize = %v", q)
	}
	if _, err := a.start(r, ProviderClaude); err == nil {
		t.Fatal("Claude sign-in started without an integration")
	}
	status, err := a.finish(ctx, r, started.Attempt, f.approve(t, started.AuthorizeURL, nil))
	if err != nil {
		t.Fatal(err)
	}
	if status.Connection.Label != "project synthetic-project" {
		t.Fatalf("status = %+v", status.Connection)
	}
	use, err := a.use(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	models, err := a.models(ctx, use)
	if err != nil || fmt.Sprint(models) != "[{models/gemini-a Gemini A} {models/gemini-b Gemini B}]" {
		t.Fatalf("models = %v, %v", models, err)
	}
	answer, err := a.review(ctx, use, "models/gemini-a", []byte(`{}`), "Check.")
	if err != nil || answer.text != "Gemini says ok." || !answer.truncated {
		t.Fatalf("review = %+v, %v", answer, err)
	}
	if _, err := a.review(ctx, use, "models/../x", []byte(`{}`), "Check."); err == nil {
		t.Fatal("path-like Gemini model accepted")
	}
	for _, project := range f.userProject {
		if project != "synthetic-project" {
			t.Fatalf("x-goog-user-project = %q", project)
		}
	}
	a.EndSession("s1")
	if a.status(r).Connection != nil || len(f.revoked) != 1 || f.revoked[0] != "/google/revoke:refresh-1" {
		t.Fatalf("session end did not clear and revoke: %v", f.revoked)
	}
}

func TestChatGPTPlanLimitAndTruncation(t *testing.T) {
	f := newFakeProviders(t)
	a := f.accounts(false)
	use := accountUse{provider: ProviderChatGPT, token: "t"}
	f.sse = "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"subscription_sharing_usage_limit_exceeded\"}}}\n\n"
	if _, err := a.review(context.Background(), use, "gpt-x", []byte(`{}`), "p"); !errors.Is(err, errPlanLimit) {
		t.Fatalf("plan limit error = %v", err)
	}
	chunk := strings.Repeat("x", 40<<10)
	f.sse = fmt.Sprintf("data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", chunk, chunk)
	answer, err := a.review(context.Background(), use, "gpt-x", []byte(`{}`), "p")
	if err != nil || !answer.truncated || len(answer.text) != len(chunk) {
		t.Fatalf("truncation = %d %v %v", len(answer.text), answer.truncated, err)
	}
}

func TestAccountHandlerRoutes(t *testing.T) {
	f := newFakeProviders(t)
	a := f.accounts(false)
	handler, err := NewHandler(func(context.Context) (Snapshot, error) { return Snapshot{Source: "demo"}, nil }, a)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "http://dashboard"+path, strings.NewReader(string(raw)))
		req.Header.Set("Origin", "http://dashboard")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Vyview-AI", "1")
		req.Header.Set("X-Test-Session", "s1")
		req.Header.Set("X-Test-User", "admin")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	rec := post("/api/ai/models", map[string]any{"account": true})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "No account is connected") {
		t.Fatalf("models without account = %d %s", rec.Code, rec.Body)
	}
	if rec := post("/api/ai/models", map[string]any{"account": true, "key": "sk-x"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("account request with key = %d", rec.Code)
	}
	rec = post("/api/ai/oauth/start", map[string]string{"provider": "chatgpt"})
	var started startResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &started) != nil {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	rec = post("/api/ai/oauth/finish", map[string]string{"attempt": started.Attempt, "callback": f.approve(t, started.AuthorizeURL, nil)})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"method":"OAuth 2.0"`) {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	rec = post("/api/ai/models", map[string]any{"account": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"names":{"gpt-x":"GPT X","gpt-y":"gpt-y"}`) {
		t.Fatalf("account models = %d %s", rec.Code, rec.Body)
	}
	a.accounts["s1"].token.Expiry = time.Now().Add(-time.Minute)
	f.refreshErr = "invalid_grant"
	rec = post("/api/ai/models", map[string]any{"account": true})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "ChatGPT sign-in expired") {
		t.Fatalf("revoked account models = %d %s", rec.Code, rec.Body)
	}
	rec = post("/api/ai/disconnect", map[string]any{})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked":false`) {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
	}
	req := httptest.NewRequest("POST", "http://dashboard/api/ai/oauth/start", strings.NewReader(`{"provider":"chatgpt"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("X-Test-Session", "s1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin start = %d", rec.Code)
	}
}
