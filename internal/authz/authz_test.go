package authz

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gt "github.com/DACdigital/gitlab-code-search/internal/gitlab/gitlabtest"
)

func newTestResolver(t *testing.T, gl *gt.Server) *Resolver {
	t.Helper()
	r, err := NewResolver(Config{GitLabURL: gl.URL, TTL: time.Minute, MaxEntries: 3})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestFixtureMatrix checks R(user) against the GIT-5 access matrix (test/fixtures/README.md).
// A blocked user cannot authenticate at all.
func TestFixtureMatrix(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	want := map[string]map[int]bool{
		"dev-alice":      {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: true, gt.DeltaP.ID: false},
		"guest-bob":      {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
		"outsider-carol": {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
		"admin-user":     {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: true, gt.DeltaP.ID: true},
		// External Guest on an internal project: listed by GitLab, but no code (review finding).
		"external-erin": {gt.Gamma.ID: true, gt.Beta.ID: false, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
		// is_admin without admin access for this token: a regular user.
		"admin-nomode": {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
	}
	for _, u := range gt.Users {
		a, err := r.Resolve(context.Background(), u.Token)
		if u.Blocked || u.ReadUserOnly {
			if !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("%s: want ErrUnauthenticated, got %v", u.Username, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", u.Username, err)
		}
		for id, can := range want[u.Username] {
			if a.CanRead(id) != can {
				t.Errorf("%s CanRead(%d) = %v, want %v", u.Username, id, !can, can)
			}
		}
		ids, all := a.RepoIDs()
		if all != (u.Admin && !u.NoAdminMode) {
			t.Errorf("%s: all=%v", u.Username, all)
		}
		if !all {
			for _, id := range ids {
				if !want[u.Username][int(id)] {
					t.Errorf("%s: allow-list contains %d", u.Username, id)
				}
			}
		}
	}
}

func TestLookup(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	a, err := newTestResolver(t, gl).Resolve(context.Background(), gt.Alice.Token)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"13", "acme/private-alpha", "ACME/Private-Alpha", "/acme/private-alpha/"} {
		if p, ok := a.Lookup(s); !ok || p.ID != gt.AlphaP.ID || p.DefaultBranch != "master" {
			t.Errorf("Lookup(%q) = %+v, %v", s, p, ok)
		}
	}
	for _, s := range []string{"14", "admin-user/private-delta", "", "0", "-1", "acme"} {
		if _, ok := a.Lookup(s); ok {
			t.Errorf("Lookup(%q) found a project", s)
		}
	}
}

func TestRepoAccessLevelAndDeletion(t *testing.T) {
	disabled := gt.Gamma
	disabled.ID, disabled.Path, disabled.RepoAccess = 21, "acme/no-repo", "disabled"
	membersOnly := gt.Beta
	membersOnly.ID, membersOnly.Path, membersOnly.RepoAccess = 22, "acme/members-only", "private"
	membersOnly.Members = map[string]int{"dev-alice": gt.Reporter, "guest-bob": gt.Guest}
	deleted := gt.Gamma
	deleted.ID, deleted.Path, deleted.MarkedForDeletion = 23, "acme/deleted", true
	gl := gt.New([]gt.Project{disabled, membersOnly, deleted})
	defer gl.Close()
	r := newTestResolver(t, gl)
	alice, _ := r.Resolve(context.Background(), gt.Alice.Token)
	bob, _ := r.Resolve(context.Background(), gt.Bob.Token)
	if alice.CanRead(21) || bob.CanRead(21) {
		t.Error("repository_access_level=disabled must not be readable")
	}
	if !alice.CanRead(22) || bob.CanRead(22) {
		t.Errorf("members-only repo: alice(Reporter)=%v want true, bob(Guest)=%v want false", alice.CanRead(22), bob.CanRead(22))
	}
	if alice.CanRead(23) {
		t.Error("project marked for deletion must not be readable")
	}
}

func TestCacheTTLForgetAndLRU(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	now := time.Unix(1000, 0)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	resolve := func(tok string) {
		t.Helper()
		if _, err := r.Resolve(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	resolve(gt.Alice.Token)
	resolve(gt.Alice.Token)
	if n := gl.Calls.Load(); n != 1 {
		t.Fatalf("cached resolve called GitLab %d times, want 1", n)
	}
	now = now.Add(time.Minute) // TTL reached: never serve a stale set
	resolve(gt.Alice.Token)
	if n := gl.Calls.Load(); n != 2 {
		t.Fatalf("after TTL: %d calls, want 2", n)
	}
	r.Forget(gt.Alice.Token)
	resolve(gt.Alice.Token)
	if n := gl.Calls.Load(); n != 3 {
		t.Fatalf("after Forget: %d calls, want 3", n)
	}
	// MaxEntries = 3: a fourth user evicts the least recently used (alice).
	resolve(gt.Bob.Token)
	resolve(gt.Carol.Token)
	resolve(gt.Admin.Token)
	if len(r.pos.items) != 3 || r.pos.lru.Len() != 3 {
		t.Fatalf("cache holds %d/%d entries, want 3", len(r.pos.items), r.pos.lru.Len())
	}
	before := gl.Calls.Load()
	resolve(gt.Alice.Token)
	if gl.Calls.Load() != before+1 {
		t.Fatal("evicted entry was served from cache")
	}
	for k := range r.pos.items {
		for _, u := range gt.Users {
			if string(k[:]) == u.Token {
				t.Fatal("token used as cache key")
			}
		}
	}
}

func TestFailClosed(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	if _, err := r.Resolve(context.Background(), ""); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("empty token: %v", err)
	}
	if _, err := r.Resolve(context.Background(), "revoked"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("revoked token: %v", err)
	}
	gl.Down.Store(true)
	if _, err := r.Resolve(context.Background(), gt.Alice.Token); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("GitLab down: want ErrUnavailable, got %v", err)
	}
	var nilAccess *Access
	if nilAccess.CanRead(gt.Gamma.ID) {
		t.Fatal("nil Access can read")
	}
}

// TestNegativeCache: a token GitLab rejected is answered from memory for NegativeTTL, so retries
// and floods of the same bad token do not reach GitLab; after NegativeTTL GitLab is asked again.
// Forget (what callers do after a rejection) keeps the rejection.
func TestNegativeCache(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	now := time.Unix(1000, 0)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	for i := range 50 {
		if _, err := r.Resolve(ctx, "glpat-revoked"); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("call %d: want ErrUnauthenticated, got %v", i, err)
		}
		r.Forget("glpat-revoked")
	}
	if n := gl.Requests.Load(); n != 1 {
		t.Fatalf("50 calls with a rejected token reached GitLab %d times, want 1", n)
	}
	if _, err := r.Resolve(ctx, gt.Alice.Token); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second) // NegativeTTL default
	before := gl.Requests.Load()
	if _, err := r.Resolve(ctx, "glpat-revoked"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("after NegativeTTL: %v", err)
	}
	if gl.Requests.Load() == before {
		t.Fatal("after NegativeTTL GitLab was not asked again")
	}
	// GitLab outages are never cached: the next call asks again.
	gl.Down.Store(true)
	for range 2 {
		if _, err := r.Resolve(ctx, gt.Bob.Token); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("GitLab down: %v", err)
		}
	}
	gl.Down.Store(false)
	if _, err := r.Resolve(ctx, gt.Bob.Token); err != nil {
		t.Fatalf("GitLab back: %v", err)
	}
}

// TestNegativeCacheBounded: the rejection cache is an LRU of MaxNegative hashes.
func TestNegativeCacheBounded(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r, err := NewResolver(Config{GitLabURL: gl.URL, TTL: time.Minute, MaxNegative: 5})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		_, _ = r.Resolve(context.Background(), "random-"+strconv.Itoa(i))
	}
	if n := len(r.neg.items); n != 5 || r.neg.lru.Len() != 5 {
		t.Fatalf("negative cache holds %d entries, want 5", n)
	}
}

// TestMalformedTokenNeverReachesGitLab: anything that cannot be a bearer token (RFC 6750) is
// rejected without a request; every GitLab token format passes the check.
func TestMalformedTokenNeverReachesGitLab(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	for _, tok := range []string{"", "a b", "tok\x00", "\u00fcnicode", "x\ny", strings.Repeat("a", 1025), "===", "a=b", "<script>"} {
		if _, err := r.Resolve(context.Background(), tok); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%q: want ErrUnauthenticated, got %v", tok, err)
		}
	}
	if n := gl.Requests.Load(); n != 0 {
		t.Fatalf("malformed tokens reached GitLab %d times", n)
	}
	// Built at run time so secret scanners do not flag the examples.
	body := strings.Repeat("Ab0", 7)[:20]
	for _, tok := range []string{
		"glpat" + "-" + body,                   // personal access token
		"glpat" + "-" + body + "Yz01.01.0x1ab", // routable token
		body,                                   // pre-15.7 personal access token
		strings.Repeat("0123456789abcdef", 4),  // OAuth access token (64 hex)
		"mycorp" + "-" + body,                  // custom instance token prefix
		"glcbt" + "-64_" + body,                // CI job token
		"a+b/c~d=", "abc==",                    // RFC 6750 b64token
	} {
		if !wellFormed(tok) {
			t.Errorf("valid token format %q rejected", tok)
		}
	}
}

// slowGitLab serves GET /user and a GET /projects list of pages pages (keyset pagination), each
// page answered after delay.
func slowGitLab(t *testing.T, pages int, delay time.Duration) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/user":
			fmt.Fprint(w, `{"id":7,"username":"many","state":"active"}`)
		case "/api/v4/projects":
			time.Sleep(delay)
			page, _ := strconv.Atoi(r.URL.Query().Get("id_after"))
			if page+1 < pages {
				w.Header().Set("Link", fmt.Sprintf(`<%s/api/v4/projects?id_after=%d>; rel="next"`, srv.URL, page+1))
			}
			fmt.Fprintf(w, `[{"id":%d,"path_with_namespace":"g/p%d","repository_access_level":"enabled"}]`, 1000+page, page)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// TestFetchTimeoutScalesWithPages: a user whose project lists take many pages, each well within
// the per-request timeout but together longer than it, still resolves; a GitLab that is too slow
// overall fails closed (ErrUnavailable) at FetchTimeout.
func TestFetchTimeoutScalesWithPages(t *testing.T) {
	srv, _ := slowGitLab(t, 12, 25*time.Millisecond) // ~300 ms per list, 100 ms per request limit
	r, err := NewResolver(Config{GitLabURL: srv.URL, TTL: time.Minute,
		HTTPClient: &http.Client{Timeout: 100 * time.Millisecond}, FetchTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	a, err := r.Resolve(context.Background(), "glpat-many")
	if err != nil {
		t.Fatalf("many pages: %v", err)
	}
	if len(a.Projects) != 12 {
		t.Fatalf("got %d projects, want 12", len(a.Projects))
	}

	r, err = NewResolver(Config{GitLabURL: srv.URL, TTL: time.Minute,
		HTTPClient: &http.Client{Timeout: 100 * time.Millisecond}, FetchTimeout: 120 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := r.Resolve(context.Background(), "glpat-many"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("over FetchTimeout: want ErrUnavailable, got %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("FetchTimeout not enforced: took %s", d)
	}
}

// TestResolveHonoursCallerContext: a caller that gives up gets an error at once; the shared
// GitLab request goes on and its result is cached for the next caller.
func TestResolveHonoursCallerContext(t *testing.T) {
	srv, calls := slowGitLab(t, 2, 150*time.Millisecond)
	r, err := NewResolver(Config{GitLabURL: srv.URL, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := r.Resolve(ctx, "glpat-many"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("canceled caller: want ErrUnavailable, got %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if a, _ := r.cached(key("glpat-many")); a != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("detached fetch did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	before := calls.Load()
	if _, err := r.Resolve(context.Background(), "glpat-many"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before {
		t.Fatal("result of the detached fetch was not cached")
	}
}
