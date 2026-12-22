package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gt "github.com/DACdigital/gitlab-code-search/internal/gitlab/gitlabtest"
	"github.com/DACdigital/gitlab-code-search/internal/search"
	"github.com/DACdigital/gitlab-code-search/internal/search/searchtest"
	"github.com/DACdigital/gitlab-code-search/internal/session"
)

// searchHarness runs the API against the fixture GitLab (gitlabtest) and a real Zoekt index
// of the fixture repos (searchtest).
type searchHarness struct {
	t     *testing.T
	gl    *gt.Server
	zk    *searchtest.Server
	store *session.Store
	mux   *http.ServeMux
	sa    *searchAPI
}

func newSearchHarness(t *testing.T) *searchHarness {
	t.Helper()
	gl := gt.New(nil)
	t.Cleanup(gl.Close)
	zk := searchtest.New(t, nil)
	secret := bytes.Repeat([]byte{9}, 32)
	store, err := session.Open(filepath.Join(t.TempDir(), "sessions.db"), secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	a, err := newAuth(authConfig{
		PublicURL: "http://app.test", GitLabURL: "http://gitlab.test", GitLabInternalURL: gl.URL,
		ClientID: "cid", ClientSecret: "csecret", SessionTTL: time.Hour,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), store, secret)
	if err != nil {
		t.Fatal(err)
	}
	sa, err := newSearchAPI(a, gl.URL, time.Minute, zk.URL, 5*time.Second, 500)
	if err != nil {
		t.Fatal(err)
	}
	return &searchHarness{t: t, gl: gl, zk: zk, store: store, mux: newMux(a, sa), sa: sa}
}

// sessionFor stores a signed-in session for u, as the OAuth callback would.
func (h *searchHarness) sessionFor(u gt.User) *http.Cookie {
	h.t.Helper()
	now := time.Now()
	id, err := h.store.Create(&session.Session{
		User:        session.User{ID: int64(u.ID), Username: u.Username, IsAdmin: u.Admin},
		AccessToken: u.Token, TokenExpiry: now.Add(time.Hour), CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return &http.Cookie{Name: sessionCookie, Value: id}
}

func (h *searchHarness) get(target string, c *http.Cookie, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "http://app.test"+target, nil)
	if c != nil {
		req.AddCookie(c)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func markersIn(rec *httptest.ResponseRecorder) string {
	return strings.Join(searchtest.Markers(rec.Body.String()), ",")
}

// TestSearchFixtureMatrix: the GIT-12 acceptance test at the HTTP level, with sessions and
// with bearer tokens. outsider-carol and guest-bob never get private markers; dev-alice does.
func TestSearchFixtureMatrix(t *testing.T) {
	h := newSearchHarness(t)
	want := map[string]string{
		"dev-alice":      "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA,MARKER_PRIVATE_ALPHA",
		"guest-bob":      "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA",
		"outsider-carol": "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA",
		"admin-user":     "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA,MARKER_PRIVATE_ALPHA,MARKER_PRIVATE_DELTA",
	}
	for _, u := range []gt.User{gt.Alice, gt.Bob, gt.Carol, gt.Admin} {
		for name, auth := range map[string]func(string) *httptest.ResponseRecorder{
			"session": func(t string) *httptest.ResponseRecorder { return h.get(t, h.sessionFor(u), "") },
			"bearer":  func(t string) *httptest.ResponseRecorder { return h.get(t, nil, u.Token) },
		} {
			rec := auth("/app/api/search?q=MARKER_&per_page=100")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s/%s: %d %s", u.Username, name, rec.Code, rec.Body)
			}
			if got := markersIn(rec); got != want[u.Username] {
				t.Errorf("%s/%s: markers %s, want %s", u.Username, name, got, want[u.Username])
			}
			// Targeted queries for private markers.
			for _, q := range []string{"q=MARKER_PRIVATE_ALPHA", "q=MARKER_PRIVATE_ALPHA&repo=acme/private-alpha",
				"q=marker_private.*&regex=true", "q=MARKER_PRIVATE_DELTA&repo=admin-user/private-delta"} {
				rec := auth("/app/api/search?" + q)
				for _, m := range searchtest.Markers(rec.Body.String()) {
					if !strings.Contains(want[u.Username], m) {
						t.Errorf("%s/%s %s: LEAK of %s", u.Username, name, q, m)
					}
				}
			}
		}
	}
	// The blocked user cannot use the API at all (GitLab rejects the token).
	if rec := h.get("/app/api/search?q=MARKER_", nil, gt.Dave.Token); rec.Code != http.StatusUnauthorized {
		t.Errorf("blocked-dave bearer: %d", rec.Code)
	}
	c := h.sessionFor(gt.Dave)
	rec := h.get("/app/api/search?q=MARKER_", c, "")
	if rec.Code != http.StatusUnauthorized || cookie(rec, sessionCookie) == nil || cookie(rec, sessionCookie).MaxAge >= 0 {
		t.Errorf("blocked-dave session: %d, want 401 and the cookie cleared", rec.Code)
	}
	if _, err := h.store.Get(c.Value); err == nil {
		t.Error("blocked user's session survived")
	}
}

func TestSearchResponseAndErrors(t *testing.T) {
	h := newSearchHarness(t)
	c := h.sessionFor(gt.Alice)
	rec := h.get("/app/api/search?q=MARKER_PRIVATE_ALPHA_PY&lang=python", c, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var res search.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Results) != 1 || res.Page != 1 || res.PerPage != 20 || res.HasMore {
		t.Fatalf("response = %s", rec.Body)
	}
	r := res.Results[0]
	if r.Repo != "acme/private-alpha" || r.Path != "python/app.py" || r.Branch != "master" ||
		r.Matches[0].Line != 1 || r.Matches[0].URL != "http://gitlab.test/acme/private-alpha/-/blob/"+searchtest.Commit+"/python/app.py#L1" {
		t.Fatalf("result = %+v", r)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("search response is cacheable")
	}

	for target, want := range map[string]int{
		"/app/api/search":                            http.StatusBadRequest,
		"/app/api/search?q=a(&regex=true":            http.StatusBadRequest,
		"/app/api/search?q=a&lang=nope":              http.StatusBadRequest,
		"/app/api/search?q=a&page=26":                http.StatusBadRequest, // 26*20 > SEARCH_MAX_MATCHES
		"/app/api/search?q=a(":                       http.StatusOK,         // literal mode
		"/app/api/search?q=a&repo=acme/nope":         http.StatusOK,
		"/app/api/search?q=x&path=%5Bz-a%5D&regex=1": http.StatusBadRequest,
	} {
		rec := h.get(target, c, "")
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d (%s)", target, rec.Code, want, rec.Body)
		}
	}
	rec = h.get("/app/api/search?q=a(&regex=true", c, "")
	var e map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if !strings.HasPrefix(e["error"], "invalid regex in q: missing closing )") {
		t.Errorf("regex error message = %q", e["error"])
	}

	// Auth failures.
	for _, hdr := range []string{"Basic abc", "Bearer ", "Bearer revoked"} {
		req := httptest.NewRequest("GET", "http://app.test/app/api/search?q=a", nil)
		req.Header.Set("Authorization", hdr)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("Authorization %q: %d", hdr, rec.Code)
		}
	}
	// GitLab down: fail closed with 503 (Bob is not cached yet).
	h.gl.Down.Store(true)
	if rec := h.get("/app/api/search?q=a", nil, gt.Bob.Token); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GitLab down: %d", rec.Code)
	}
	h.gl.Down.Store(false)
	// Zoekt down: 503.
	h.zk.Close()
	if rec := h.get("/app/api/search?q=a", nil, gt.Bob.Token); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("Zoekt down: %d %s", rec.Code, rec.Body)
	}
}

func TestFileEndpoint(t *testing.T) {
	h := newSearchHarness(t)
	file := func(u gt.User, q url.Values) *httptest.ResponseRecorder {
		return h.get("/app/api/file?"+q.Encode(), h.sessionFor(u), "")
	}
	alpha := url.Values{"project": {"acme/private-alpha"}, "path": {"go/main.go"}}
	byID := url.Values{"project": {"13"}, "path": {"README.md"}, "ref": {"master"}}
	delta := url.Values{"project": {"admin-user/private-delta"}, "path": {"README.md"}}
	gamma := url.Values{"project": {"acme/public-gamma"}, "path": {"docs/notes.md"}}

	rec := file(gt.Alice, alpha)
	var f search.File
	_ = json.Unmarshal(rec.Body.Bytes(), &f)
	if rec.Code != http.StatusOK || f.ProjectID != 13 || f.Ref != "master" || f.Binary || f.Language != "Go" ||
		!strings.Contains(f.Content, "MARKER_PRIVATE_ALPHA_GO") || f.URL != "http://gitlab.test/acme/private-alpha/-/blob/master/go/main.go" {
		t.Fatalf("alice alpha: %d %s", rec.Code, rec.Body)
	}
	if rec := file(gt.Alice, byID); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "MARKER_PRIVATE_ALPHA") {
		t.Errorf("alice by id: %d %s", rec.Code, rec.Body)
	}
	if rec := file(gt.Admin, delta); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "MARKER_PRIVATE_DELTA") {
		t.Errorf("admin delta: %d %s", rec.Code, rec.Body)
	}
	for _, u := range []gt.User{gt.Bob, gt.Carol} {
		for _, q := range []url.Values{alpha, byID, delta} {
			rec := file(u, q)
			if rec.Code != http.StatusNotFound || len(searchtest.Markers(rec.Body.String())) != 0 {
				t.Errorf("%s %v: %d %s, want 404 without content", u.Username, q, rec.Code, rec.Body)
			}
		}
		if rec := file(u, gamma); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "MARKER_PUBLIC_GAMMA_DOCS") {
			t.Errorf("%s gamma: %d", u.Username, rec.Code)
		}
	}
	if rec := file(gt.Alice, delta); rec.Code != http.StatusNotFound {
		t.Errorf("alice delta: %d", rec.Code)
	}
	for _, q := range []url.Values{
		{"path": {"a"}}, {"project": {"13"}}, {"project": {"13"}, "path": {"../etc/passwd"}}, {"project": {"13"}, "path": {"dir/"}},
	} {
		if rec := file(gt.Alice, q); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: %d, want 400", q, rec.Code)
		}
	}
	for _, q := range []url.Values{
		{"project": {"13"}, "path": {"nope.go"}}, {"project": {"13"}, "path": {"README.md"}, "ref": {"nope"}},
	} {
		if rec := file(gt.Alice, q); rec.Code != http.StatusNotFound {
			t.Errorf("%v: %d, want 404", q, rec.Code)
		}
	}
	if rec := h.get("/app/api/file?project=13&path=README.md", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session: %d", rec.Code)
	}
}

// TestSignOutDropsPermissionCache: after sign-out the cached set is gone (ADR-5 item 3).
func TestSignOutDropsPermissionCache(t *testing.T) {
	h := newSearchHarness(t)
	c := h.sessionFor(gt.Alice)
	h.get("/app/api/search?q=a", c, "")
	h.get("/app/api/search?q=b", c, "")
	if n := h.gl.Calls.Load(); n != 1 {
		t.Fatalf("GitLab /user calls = %d, want 1 (cached)", n)
	}
	req := httptest.NewRequest("POST", "http://app.test/app/api/auth/logout", nil)
	req.AddCookie(c)
	h.mux.ServeHTTP(httptest.NewRecorder(), req)
	h.get("/app/api/search?q=a", nil, gt.Alice.Token)
	if n := h.gl.Calls.Load(); n != 2 {
		t.Fatalf("after sign-out: %d calls, want 2", n)
	}
}

// TestSearchConcurrencyLimit: a token already running MaxConcurrentPerToken searches gets 429
// with Retry-After; other users are not affected, and a finished search frees its slot.
func TestSearchConcurrencyLimit(t *testing.T) {
	h := newSearchHarness(t)
	var releases []func()
	for range search.MaxConcurrentPerToken {
		r, ok := h.sa.limit.Acquire(gt.Alice.Token)
		if !ok {
			t.Fatal("acquire")
		}
		releases = append(releases, r)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"bearer":  h.get("/app/api/search?q=MARKER_", nil, gt.Alice.Token),
		"session": h.get("/app/api/search?q=MARKER_", h.sessionFor(gt.Alice), ""),
	} {
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "too many concurrent searches") {
			t.Fatalf("%s: %d %v %s", name, rec.Code, rec.Header(), rec.Body)
		}
	}
	if rec := h.get("/app/api/search?q=MARKER_", nil, gt.Bob.Token); rec.Code != http.StatusOK {
		t.Fatalf("other user: %d", rec.Code)
	}
	releases[0]()
	if rec := h.get("/app/api/search?q=MARKER_", nil, gt.Alice.Token); rec.Code != http.StatusOK {
		t.Fatalf("after release: %d %s", rec.Code, rec.Body)
	}
	if rec := h.get("/app/api/search?q=MARKER_", nil, gt.Alice.Token); rec.Code != http.StatusOK {
		t.Fatal("finished search did not free its slot")
	}
	for _, r := range releases[1:] {
		r()
	}
}

// TestSearchReplyTooLarge: a Zoekt reply over search.MaxResponseBytes is a clean 502 with a hint,
// not an out-of-memory kill.
func TestSearchReplyTooLarge(t *testing.T) {
	h := newSearchHarness(t)
	chunk := strings.Repeat("QUFB", 16<<10)
	zk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"Result":{"Files":[{"LineMatches":[{"Line":"`)
		for r.Context().Err() == nil {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	}))
	defer zk.Close()
	h.sa.search.Backend = &search.HTTPBackend{URL: zk.URL}
	rec := h.get("/app/api/search?q=MARKER_", nil, gt.Alice.Token)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "narrow the query") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
