package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DACdigital/gitlab-code-search/internal/session"
)

// fakeGitLab implements the parts of GitLab's OAuth provider and REST API the API uses.
// /oauth/token verifies PKCE exactly like GitLab: BASE64URL(SHA256(code_verifier)) must
// equal the code_challenge sent to /oauth/authorize.
type fakeGitLab struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	codes         map[string]string // code -> code_challenge
	access        map[string]bool   // valid access tokens
	refresh       map[string]bool   // valid refresh tokens
	expiresIn     int
	tokenCalls    int
	refreshCalls  int
	revoked       []string
	userStatus    int // override for /api/v4/user (0 = normal)
	lastAuthorize url.Values
	n             int
}

func newFakeGitLab(t *testing.T) *fakeGitLab {
	f := &fakeGitLab{t: t, codes: map[string]string{}, access: map[string]bool{}, refresh: map[string]bool{}, expiresIn: 7200}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		// The real GitLab shows a consent page; the test drives approve() instead.
		f.mu.Lock()
		f.lastAuthorize = r.URL.Query()
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /oauth/token", f.token)
	mux.HandleFunc("POST /oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.revoked = append(f.revoked, r.Form.Get("token"))
		delete(f.access, r.Form.Get("token"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.userStatus != 0 {
			w.WriteHeader(f.userStatus)
			return
		}
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !f.access[tok] {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 42, "username": "alice", "name": "Alice", "avatar_url": "http://gl/a.png",
			"web_url": "http://gl/alice", "is_admin": false, "state": "active",
		})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// approve simulates the user approving consent: it issues a code bound to the challenge.
func (f *fakeGitLab) approve(challenge string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	code := "code-" + string(rune('a'+f.n))
	f.codes[code] = challenge
	return code
}

func (f *fakeGitLab) issue(w http.ResponseWriter) {
	f.n++
	at, rt := "at-"+time.Now().Format("150405.000000")+string(rune('a'+f.n)), "rt-"+string(rune('a'+f.n))
	f.access[at], f.refresh[rt] = true, true
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": at, "refresh_token": rt, "token_type": "Bearer", "expires_in": f.expiresIn,
	})
}

func (f *fakeGitLab) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokenCalls++
	w.Header().Set("Content-Type", "application/json")
	if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csecret" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
		return
	}
	bad := func() {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
	}
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		challenge, ok := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || r.Form.Get("code_verifier") == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge ||
			r.Form.Get("redirect_uri") != "http://app.test/app/api/auth/callback" {
			bad()
			return
		}
		f.issue(w)
	case "refresh_token":
		f.refreshCalls++
		rt := r.Form.Get("refresh_token")
		if !f.refresh[rt] {
			bad()
			return
		}
		delete(f.refresh, rt) // GitLab rotates refresh tokens
		f.issue(w)
	default:
		bad()
	}
}

type harness struct {
	t     *testing.T
	gl    *fakeGitLab
	a     *auth
	mux   *http.ServeMux
	store *session.Store
	now   time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	gl := newFakeGitLab(t)
	secret := bytes.Repeat([]byte{7}, 32)
	store, err := session.Open(filepath.Join(t.TempDir(), "sessions.db"), secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	a, err := newAuth(authConfig{
		PublicURL:         "http://app.test/",
		GitLabURL:         "http://gitlab.browser.test",
		GitLabInternalURL: gl.srv.URL,
		ClientID:          "cid",
		ClientSecret:      "csecret",
		Scopes:            []string{"openid", "profile", "read_api"},
		SessionTTL:        8 * time.Hour,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), store, secret)
	if err != nil {
		t.Fatal(err)
	}
	sa, err := newSearchAPI(a, gl.srv.URL, time.Minute, "http://127.0.0.1:1", time.Second, 500)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, gl: gl, a: a, mux: newMux(a, sa), store: store, now: time.Now()}
	a.now = func() time.Time { return h.now }
	return h
}

func (h *harness) do(method, target string, cookies []*http.Cookie, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://app.test"+target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func cookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// login starts a sign-in and returns the authorize URL query and the state cookie.
func (h *harness) login(returnTo string) (url.Values, *http.Cookie) {
	h.t.Helper()
	target := "/app/api/auth/login"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	rec := h.do("GET", target, nil)
	if rec.Code != http.StatusFound {
		h.t.Fatalf("login = %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if got := loc.Scheme + "://" + loc.Host + loc.Path; got != "http://gitlab.browser.test/oauth/authorize" {
		h.t.Fatalf("login redirects to %s, want the browser-facing GITLAB_URL", got)
	}
	sc := cookie(rec, stateCookie)
	if sc == nil {
		h.t.Fatal("no state cookie")
	}
	return loc.Query(), sc
}

// signIn runs the whole flow and returns the session cookie.
func (h *harness) signIn() *http.Cookie {
	h.t.Helper()
	q, sc := h.login("")
	code := h.gl.approve(q.Get("code_challenge"))
	rec := h.do("GET", "/app/api/auth/callback?code="+code+"&state="+q.Get("state"), []*http.Cookie{sc})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/app/" {
		h.t.Fatalf("callback = %d -> %s", rec.Code, rec.Header().Get("Location"))
	}
	c := cookie(rec, sessionCookie)
	if c == nil {
		h.t.Fatal("no session cookie")
	}
	return c
}

func loginError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	if rec.Code != http.StatusFound {
		t.Fatalf("status %d, want 302", rec.Code)
	}
	if cookie(rec, sessionCookie) != nil {
		t.Fatal("a failed login set a session cookie")
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Path != "/app/" {
		t.Fatalf("redirect to %s, want /app/", loc)
	}
	return loc.Query().Get("login_error")
}

func TestRoutes(t *testing.T) {
	h := newHarness(t)
	for path, want := range map[string]int{
		"/healthz":         http.StatusOK,
		"/app/api/healthz": http.StatusOK,
		"/app/api/me":      http.StatusUnauthorized,
		"/app/api/search":  http.StatusUnauthorized,
		"/app/api/nope":    http.StatusUnauthorized,
	} {
		rec := h.do("GET", path, nil)
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
		if want == http.StatusUnauthorized && !strings.Contains(rec.Body.String(), `"unauthenticated"`) {
			t.Errorf("GET %s body = %s", path, rec.Body)
		}
	}
	// A bogus session cookie is unauthenticated too, and gets cleared.
	rec := h.do("GET", "/app/api/me", []*http.Cookie{{Name: sessionCookie, Value: "forged"}})
	if rec.Code != http.StatusUnauthorized || cookie(rec, sessionCookie).MaxAge >= 0 {
		t.Errorf("forged session: %d", rec.Code)
	}
}

func TestLoginRedirectUsesPKCEAndState(t *testing.T) {
	h := newHarness(t)
	q, sc := h.login("")
	checks := map[string]string{
		"response_type":         "code",
		"client_id":             "cid",
		"redirect_uri":          "http://app.test/app/api/auth/callback",
		"scope":                 "openid profile read_api",
		"code_challenge_method": "S256",
	}
	for k, want := range checks {
		if got := q.Get(k); got != want {
			t.Errorf("authorize %s = %q, want %q", k, got, want)
		}
	}
	if len(q.Get("state")) < 43 {
		t.Errorf("state %q is too short (want 32 random bytes)", q.Get("state"))
	}
	if len(q.Get("code_challenge")) != 43 {
		t.Errorf("code_challenge %q is not a base64url SHA-256", q.Get("code_challenge"))
	}
	if q.Get("client_secret") != "" || strings.Contains(sc.Value, q.Get("state")) {
		t.Error("secret or plain state leaked into the redirect or cookie")
	}
	if !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/app/api/auth" || sc.MaxAge != 600 {
		t.Errorf("state cookie attributes: %+v", sc)
	}
	q2, _ := h.login("")
	if q2.Get("state") == q.Get("state") || q2.Get("code_challenge") == q.Get("code_challenge") {
		t.Error("state or PKCE challenge reused between logins")
	}
}

func TestSignInMeAndSignOut(t *testing.T) {
	h := newHarness(t)
	sc := h.signIn()
	if !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/app" || sc.MaxAge != 8*3600 || sc.Secure {
		t.Errorf("session cookie attributes: %+v", sc)
	}
	rec := h.do("GET", "/app/api/me", []*http.Cookie{sc})
	if rec.Code != http.StatusOK {
		t.Fatalf("me = %d %s", rec.Code, rec.Body)
	}
	var me map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &me)
	if me["username"] != "alice" || me["id"] != float64(42) {
		t.Errorf("me = %v", me)
	}
	if strings.Contains(rec.Body.String(), "token") {
		t.Errorf("me leaks a token: %s", rec.Body)
	}
	// Other API routes now pass the session check.
	if rec := h.do("GET", "/app/api/nope", []*http.Cookie{sc}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown route with session = %d, want 404", rec.Code)
	}

	// Cross-origin sign-out is refused.
	if rec := h.do("POST", "/app/api/auth/logout", []*http.Cookie{sc}, "Origin", "http://evil.test"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin logout = %d", rec.Code)
	}
	rec = h.do("POST", "/app/api/auth/logout", []*http.Cookie{sc}, "Origin", "http://app.test")
	if rec.Code != http.StatusNoContent || cookie(rec, sessionCookie).MaxAge >= 0 {
		t.Fatalf("logout = %d", rec.Code)
	}
	if len(h.gl.revoked) != 1 {
		t.Errorf("token not revoked at GitLab: %v", h.gl.revoked)
	}
	if rec := h.do("GET", "/app/api/me", []*http.Cookie{sc}); rec.Code != http.StatusUnauthorized {
		t.Errorf("me after logout = %d", rec.Code)
	}
	if rec := h.do("POST", "/app/api/auth/logout", nil); rec.Code != http.StatusNoContent {
		t.Errorf("logout without session = %d", rec.Code)
	}
}

func TestCallbackErrorPaths(t *testing.T) {
	cases := []struct {
		name string
		run  func(h *harness) *httptest.ResponseRecorder
		want string
		// whether GitLab's token endpoint may be called
		tokenCall bool
	}{
		{"denied consent", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			return h.do("GET", "/app/api/auth/callback?error=access_denied&error_description=denied&state="+q.Get("state"), []*http.Cookie{sc})
		}, errAccessDenied, false},
		{"other authorization error", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			return h.do("GET", "/app/api/auth/callback?error=invalid_scope&state="+q.Get("state"), []*http.Cookie{sc})
		}, errAuthorization, false},
		{"bad state", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			code := h.gl.approve(q.Get("code_challenge"))
			return h.do("GET", "/app/api/auth/callback?code="+code+"&state=attacker", []*http.Cookie{sc})
		}, errInvalidState, false},
		{"missing state param", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			return h.do("GET", "/app/api/auth/callback?code="+h.gl.approve(q.Get("code_challenge")), []*http.Cookie{sc})
		}, errInvalidState, false},
		{"missing state cookie (login CSRF)", func(h *harness) *httptest.ResponseRecorder {
			q, _ := h.login("")
			return h.do("GET", "/app/api/auth/callback?code="+h.gl.approve(q.Get("code_challenge"))+"&state="+q.Get("state"), nil)
		}, errInvalidState, false},
		{"state cookie from another login", func(h *harness) *httptest.ResponseRecorder {
			q, _ := h.login("")
			_, other := h.login("")
			return h.do("GET", "/app/api/auth/callback?code="+h.gl.approve(q.Get("code_challenge"))+"&state="+q.Get("state"), []*http.Cookie{other})
		}, errInvalidState, false},
		{"tampered state cookie", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			b := []byte(sc.Value)
			b[len(b)/2] ^= 1
			sc.Value = string(b)
			return h.do("GET", "/app/api/auth/callback?code="+h.gl.approve(q.Get("code_challenge"))+"&state="+q.Get("state"), []*http.Cookie{sc})
		}, errInvalidState, false},
		{"expired state cookie", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			h.now = h.now.Add(stateTTL + time.Second)
			return h.do("GET", "/app/api/auth/callback?code="+h.gl.approve(q.Get("code_challenge"))+"&state="+q.Get("state"), []*http.Cookie{sc})
		}, errInvalidState, false},
		{"missing code", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			return h.do("GET", "/app/api/auth/callback?state="+q.Get("state"), []*http.Cookie{sc})
		}, errInvalidRequest, false},
		{"PKCE mismatch (code bound to another verifier)", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			other, _ := h.login("")
			code := h.gl.approve(other.Get("code_challenge"))
			return h.do("GET", "/app/api/auth/callback?code="+code+"&state="+q.Get("state"), []*http.Cookie{sc})
		}, errExchange, true},
		{"unknown code", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			return h.do("GET", "/app/api/auth/callback?code=nope&state="+q.Get("state"), []*http.Cookie{sc})
		}, errExchange, true},
		{"GitLab user API down", func(h *harness) *httptest.ResponseRecorder {
			q, sc := h.login("")
			h.gl.userStatus = http.StatusBadGateway
			return h.do("GET", "/app/api/auth/callback?code="+h.gl.approve(q.Get("code_challenge"))+"&state="+q.Get("state"), []*http.Cookie{sc})
		}, errGitLab, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			rec := tc.run(h)
			if got := loginError(t, rec); got != tc.want {
				t.Errorf("login_error = %q, want %q", got, tc.want)
			}
			if c := cookie(rec, stateCookie); c == nil || c.MaxAge >= 0 {
				t.Error("state cookie not cleared after callback")
			}
			if !tc.tokenCall && h.gl.tokenCalls != 0 {
				t.Errorf("token endpoint called %d times, want 0", h.gl.tokenCalls)
			}
		})
	}
}

func TestStateCookieIsSingleUse(t *testing.T) {
	h := newHarness(t)
	q, sc := h.login("")
	code := h.gl.approve(q.Get("code_challenge"))
	rec := h.do("GET", "/app/api/auth/callback?code="+code+"&state="+q.Get("state"), []*http.Cookie{sc})
	if cookie(rec, sessionCookie) == nil {
		t.Fatal("first callback failed")
	}
	// Replaying the same code fails at GitLab (codes are single use) even with the old cookie.
	rec = h.do("GET", "/app/api/auth/callback?code="+code+"&state="+q.Get("state"), []*http.Cookie{sc})
	if got := loginError(t, rec); got != errExchange {
		t.Errorf("replay login_error = %q", got)
	}
}

func TestReturnTo(t *testing.T) {
	h := newHarness(t)
	q, sc := h.login("/app/search?q=foo")
	code := h.gl.approve(q.Get("code_challenge"))
	rec := h.do("GET", "/app/api/auth/callback?code="+code+"&state="+q.Get("state"), []*http.Cookie{sc})
	if loc := rec.Header().Get("Location"); loc != "/app/search?q=foo" {
		t.Errorf("redirect after login = %q", loc)
	}
	for in, want := range map[string]string{
		"":                       "/app/",
		"/app":                   "/app",
		"/app/x?y=1#z":           "/app/x?y=1#z",
		"https://evil.test/app/": "/app/",
		"//evil.test/app/":       "/app/",
		"/\\evil.test":           "/app/",
		"/app/../admin":          "/app/",
		"/application":           "/app/",
		"/app/api/auth/logout":   "/app/",
		"javascript:alert(1)":    "/app/",
		"app/x":                  "/app/",
	} {
		if got := safeReturnTo(in); got != want {
			t.Errorf("safeReturnTo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTokenRefresh(t *testing.T) {
	h := newHarness(t)
	sc := h.signIn()
	h.now = h.now.Add(2*time.Hour - 30*time.Second) // inside the refresh window
	if rec := h.do("GET", "/app/api/me", []*http.Cookie{sc}); rec.Code != http.StatusOK {
		t.Fatalf("me after expiry = %d %s", rec.Code, rec.Body)
	}
	if h.gl.refreshCalls != 1 {
		t.Fatalf("refresh calls = %d, want 1", h.gl.refreshCalls)
	}
	// The new token is stored: the next request does not refresh again.
	if rec := h.do("GET", "/app/api/me", []*http.Cookie{sc}); rec.Code != http.StatusOK || h.gl.refreshCalls != 1 {
		t.Fatalf("second request: %d, refresh calls %d", rec.Code, h.gl.refreshCalls)
	}

	// Concurrent requests share one refresh (GitLab rotates refresh tokens).
	h.now = h.now.Add(2 * time.Hour)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = h.do("GET", "/app/api/me", []*http.Cookie{sc}).Code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("concurrent request %d = %d", i, c)
		}
	}
	if h.gl.refreshCalls != 2 {
		t.Errorf("refresh calls = %d, want 2", h.gl.refreshCalls)
	}
}

func TestRefreshRejectedEndsSession(t *testing.T) {
	h := newHarness(t)
	sc := h.signIn()
	h.gl.mu.Lock()
	h.gl.refresh = map[string]bool{} // GitLab revoked the grant
	h.gl.mu.Unlock()
	h.now = h.now.Add(3 * time.Hour)
	rec := h.do("GET", "/app/api/me", []*http.Cookie{sc})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("me = %d, want 401", rec.Code)
	}
	if _, err := h.store.Get(sc.Value); err == nil {
		t.Error("session kept after a rejected refresh")
	}
}

func TestRevokedTokenEndsSession(t *testing.T) {
	h := newHarness(t)
	sc := h.signIn()
	h.gl.mu.Lock()
	h.gl.access = map[string]bool{} // e.g. the user was blocked or revoked the app
	h.gl.mu.Unlock()
	if rec := h.do("GET", "/app/api/me", []*http.Cookie{sc}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("me = %d, want 401", rec.Code)
	}
	if _, err := h.store.Get(sc.Value); err == nil {
		t.Error("session kept after GitLab rejected the token")
	}
	// GitLab outage is a 503, not a sign-out.
	sc = h.signIn()
	h.gl.userStatus = http.StatusInternalServerError
	if rec := h.do("GET", "/app/api/me", []*http.Cookie{sc}); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("me during outage = %d, want 503", rec.Code)
	}
	if _, err := h.store.Get(sc.Value); err != nil {
		t.Error("session dropped during a GitLab outage")
	}
}

func TestSessionExpires(t *testing.T) {
	h := newHarness(t)
	h.gl.expiresIn = 0 // no access token expiry, isolate SESSION_TTL
	sc := h.signIn()
	// Expiry itself is tested in internal/session; here: the API sets ExpiresAt = now + SESSION_TTL.
	sess, err := h.store.Get(sc.Value)
	if err != nil {
		t.Fatal(err)
	}
	if d := sess.ExpiresAt.Sub(sess.CreatedAt); d != 8*time.Hour {
		t.Errorf("session lifetime = %s, want SESSION_TTL", d)
	}
}

func TestNewLoginReplacesOldSession(t *testing.T) {
	h := newHarness(t)
	old := h.signIn()
	q, sc := h.login("")
	code := h.gl.approve(q.Get("code_challenge"))
	rec := h.do("GET", "/app/api/auth/callback?code="+code+"&state="+q.Get("state"), []*http.Cookie{sc, old})
	nc := cookie(rec, sessionCookie)
	if nc == nil || nc.Value == old.Value {
		t.Fatal("login did not rotate the session ID")
	}
	if _, err := h.store.Get(old.Value); err == nil {
		t.Error("old session still valid after re-login")
	}
}
