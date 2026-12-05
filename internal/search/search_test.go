package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sourcegraph/zoekt"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
	gt "github.com/DACdigital/gitlab-code-search/internal/gitlab/gitlabtest"
	"github.com/DACdigital/gitlab-code-search/internal/search/searchtest"
)

type env struct {
	gl  *gt.Server
	zk  *searchtest.Server
	svc *Service
	r   *authz.Resolver
}

func newEnv(t *testing.T) *env {
	t.Helper()
	gl := gt.New(nil)
	t.Cleanup(gl.Close)
	zk := searchtest.New(t, nil)
	r, err := authz.NewResolver(authz.Config{GitLabURL: gl.URL, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{
		Backend:    &HTTPBackend{URL: zk.URL},
		GitLabURL:  "http://gitlab.test",
		Timeout:    5 * time.Second,
		MaxMatches: 500,
	}
	return &env{gl: gl, zk: zk, svc: svc, r: r}
}

func (e *env) search(t *testing.T, u gt.User, req Request) (*Response, error) {
	t.Helper()
	acc, err := e.r.Resolve(context.Background(), u.Token)
	if err != nil {
		t.Fatalf("resolve %s: %v", u.Username, err)
	}
	return e.svc.Search(context.Background(), acc, req)
}

func body(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestFixtureMatrixMarkers is the acceptance test of GIT-12: searching for every marker,
// outsider-carol and guest-bob never get private markers; dev-alice gets private-alpha's,
// never private-delta's; the admin gets all.
func TestFixtureMatrixMarkers(t *testing.T) {
	e := newEnv(t)
	want := map[string][]string{
		"dev-alice":      {"MARKER_PUBLIC_GAMMA", "MARKER_INTERNAL_BETA", "MARKER_PRIVATE_ALPHA"},
		"guest-bob":      {"MARKER_PUBLIC_GAMMA", "MARKER_INTERNAL_BETA"},
		"outsider-carol": {"MARKER_PUBLIC_GAMMA", "MARKER_INTERNAL_BETA"},
		"admin-user":     {"MARKER_PUBLIC_GAMMA", "MARKER_INTERNAL_BETA", "MARKER_PRIVATE_ALPHA", "MARKER_PRIVATE_DELTA"},
	}
	for _, u := range []gt.User{gt.Alice, gt.Bob, gt.Carol, gt.Admin} {
		for _, req := range []Request{
			{Query: "MARKER_"},
			{Query: "marker_.*_(GO|PY)", Regex: true},
			{Query: "MARKER_PRIVATE"},
			{Query: "MARKER_PRIVATE_ALPHA", Repos: []string{"acme/private-alpha"}},
			{Query: "MARKER_PRIVATE_DELTA", Repos: []string{"admin-user/private-delta"}},
		} {
			res, err := e.search(t, u, req)
			if err != nil {
				t.Fatalf("%s %+v: %v", u.Username, req, err)
			}
			got := searchtest.Markers(body(t, res))
			for _, m := range got {
				if !contains(want[u.Username], m) {
					t.Errorf("%s query %q: LEAK of %s", u.Username, req.Query, m)
				}
			}
			if req.Query == "MARKER_" && strings.Join(got, ",") != strings.Join(want[u.Username], ",") {
				t.Errorf("%s: markers %v, want %v", u.Username, got, want[u.Username])
			}
		}
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestNoReadableReposSkipsZoekt(t *testing.T) {
	e := newEnv(t)
	res, err := e.search(t, gt.Bob, Request{Query: "MARKER", Repos: []string{"acme/private-alpha"}})
	if err != nil || len(res.Results) != 0 {
		t.Fatalf("want empty result, got %+v, %v", res, err)
	}
	if e.zk.Requests != 0 {
		t.Fatal("Zoekt was asked although nothing is readable")
	}
	// The allow-list is always sent for non-admins, never for admins.
	if _, err := e.search(t, gt.Carol, Request{Query: "x"}); err != nil {
		t.Fatal(err)
	}
	if e.zk.LastRepoIDs == nil || len(*e.zk.LastRepoIDs) != 2 {
		t.Fatalf("carol allow-list = %v, want 2 ids", e.zk.LastRepoIDs)
	}
	if _, err := e.search(t, gt.Admin, Request{Query: "x"}); err != nil {
		t.Fatal(err)
	}
	if e.zk.LastRepoIDs != nil {
		t.Fatal("admin search sent an allow-list")
	}
}

// TestDefenseInDepth: even if Zoekt ignored the allow-list, private files never leave.
func TestDefenseInDepth(t *testing.T) {
	e := newEnv(t)
	e.zk.Leak = true
	for _, u := range []gt.User{gt.Bob, gt.Carol} {
		res, err := e.search(t, u, Request{Query: "MARKER_PRIVATE"})
		if err != nil {
			t.Fatal(err)
		}
		if m := searchtest.Markers(body(t, res)); len(m) != 0 {
			t.Fatalf("%s: leaked %v", u.Username, m)
		}
	}
}

func TestResultShape(t *testing.T) {
	e := newEnv(t)
	res, err := e.search(t, gt.Alice, Request{Query: "marker_private_alpha_go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Results) != 1 {
		t.Fatalf("want 1 file, got %s", body(t, res))
	}
	r := res.Results[0]
	if r.ProjectID != gt.AlphaP.ID || r.Repo != "acme/private-alpha" || r.Path != "go/main.go" ||
		r.Branch != "master" || r.Commit != searchtest.Commit || r.Language != "Go" || r.MatchCount != 1 {
		t.Fatalf("result = %+v", r)
	}
	wantURL := "http://gitlab.test/acme/private-alpha/-/blob/" + searchtest.Commit + "/go/main.go"
	if r.URL != wantURL {
		t.Fatalf("url = %s", r.URL)
	}
	m := r.Matches[0]
	if m.Line != 3 || m.URL != wantURL+"#L3" || m.Snippet != "// MARKER_PRIVATE_ALPHA_GO" {
		t.Fatalf("match = %+v", m)
	}
	if len(m.Ranges) != 1 || m.Snippet[m.Ranges[0].Start:m.Ranges[0].End] != "MARKER_PRIVATE_ALPHA_GO" {
		t.Fatalf("ranges = %+v", m.Ranges)
	}
}

func TestCaseRegexAndFilters(t *testing.T) {
	e := newEnv(t)
	count := func(req Request) int {
		t.Helper()
		res, err := e.search(t, gt.Carol, req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		return len(res.Results)
	}
	// Carol reads gamma + beta, 6 files each with a marker.
	cases := []struct {
		req  Request
		want int
	}{
		{Request{Query: "MARKER_"}, 12},
		{Request{Query: "marker_"}, 12},
		{Request{Query: "marker_", CaseSensitive: true}, 0},
		{Request{Query: "MARKER_.*_GO", Regex: false}, 0}, // literal: no regex meaning
		{Request{Query: "MARKER_.*_GO", Regex: true}, 2},
		{Request{Query: "MARKER_", Repos: []string{"acme/public-gamma"}}, 6},
		{Request{Query: "MARKER_", Repos: []string{"ACME/PUBLIC-GAMMA", "acme/internal-beta"}}, 12},
		{Request{Query: "MARKER_", Repos: []string{"acme/public"}}, 0}, // exact path only
		{Request{Query: "MARKER_", Langs: []string{"go"}}, 2},
		{Request{Query: "MARKER_", Langs: []string{"Go", "python"}}, 4},
		{Request{Query: "MARKER_", Paths: []string{"docs/"}}, 2},
		{Request{Query: "MARKER_", Paths: []string{"^(go|ts)/"}, Regex: true}, 4},
		{Request{Query: "MARKER_", Paths: []string{".md"}}, 4}, // literal: README.md, docs/notes.md
		{Request{Query: `"quoted" content:x or repo:y`}, 0},    // no query injection
	}
	for _, c := range cases {
		if err := c.req.Validate(); err != nil {
			t.Fatalf("%+v: %v", c.req, err)
		}
		if got := count(c.req); got != c.want {
			t.Errorf("%+v: %d files, want %d", c.req, got, c.want)
		}
	}
}

func TestPagination(t *testing.T) {
	e := newEnv(t)
	seen := map[string]bool{}
	for page := 1; ; page++ {
		res, err := e.search(t, gt.Carol, Request{Query: "MARKER_", Page: page, PerPage: 5})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Results {
			k := r.Repo + "/" + r.Path
			if seen[k] {
				t.Fatalf("page %d repeats %s", page, k)
			}
			seen[k] = true
		}
		if !res.HasMore {
			if page != 3 || len(res.Results) != 2 {
				t.Fatalf("last page %d has %d results", page, len(res.Results))
			}
			break
		}
	}
	if len(seen) != 12 {
		t.Fatalf("paged %d files, want 12", len(seen))
	}
	if _, err := e.search(t, gt.Carol, Request{Query: "x", Page: 6, PerPage: 100}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("page beyond the cap: %v", err)
	}
}

func TestValidation(t *testing.T) {
	bad := map[string]url.Values{
		"q is required":               {},
		"invalid regex in q":          {"q": {"a(b"}, "regex": {"true"}},
		"invalid regex in path":       {"q": {"a"}, "regex": {"1"}, "path": {"[z-a]"}},
		"unknown language":            {"q": {"a"}, "lang": {"klingon"}},
		"regex must be true or false": {"q": {"a"}, "regex": {"maybe"}},
		"page must be 1 or more":      {"q": {"a"}, "page": {"0"}},
		"page must be an integer":     {"q": {"a"}, "page": {"x"}},
		"per_page must be between":    {"q": {"a"}, "per_page": {"101"}},
		"q is longer than":            {"q": {strings.Repeat("a", MaxQueryLength+1)}},
		"at most 20 values":           {"q": {"a"}, "repo": strings.Split(strings.Repeat("r,", 21), ",")[:21]},
	}
	for want, v := range bad {
		_, err := ParseQuery(v)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: got %v, want %q", v, err, want)
		}
	}
	// Backreferences are PCRE, not RE2.
	if _, err := ParseQuery(url.Values{"q": {`(a)\1`}, "regex": {"true"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("backreference accepted: %v", err)
	}
	// In literal mode, regex metacharacters are fine.
	r, err := ParseQuery(url.Values{"q": {"a(b"}, "lang": {"golang"}, "page": {"2"}})
	if err != nil || r.Langs[0] != "Go" || r.Page != 2 || r.PerPage != DefaultPerPage {
		t.Fatalf("ParseQuery = %+v, %v", r, err)
	}
}

func TestZoektErrors(t *testing.T) {
	acc := &authz.Access{Admin: true}
	srv := &Service{Backend: &HTTPBackend{URL: "http://127.0.0.1:1"}, Timeout: time.Second, MaxMatches: 500}
	if _, err := srv.Search(context.Background(), acc, Request{Query: "x"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unreachable Zoekt: %v", err)
	}
	if _, err := srv.Search(context.Background(), nil, Request{Query: "x"}); err == nil {
		t.Fatal("nil access accepted")
	}
}

func TestSnippet(t *testing.T) {
	// "\u00e9" is 2 bytes / 1 UTF-16 unit; "\U0001F600" is 4 bytes / 2 units; 0xff is invalid UTF-8.
	line := []byte("\u00e9\U0001F600\xffabc")
	s, r, cut := snippetOf(zoekt.LineMatch{Line: line, LineFragments: []zoekt.LineFragmentMatch{{LineOffset: 7, MatchLength: 3}}})
	if s != "\u00e9\U0001F600\uFFFDabc" || cut || len(r) != 1 || r[0] != (Range{4, 7}) {
		t.Fatalf("snippet = %q %v %v", s, r, cut)
	}
	long := []byte(strings.Repeat("x", 1000) + "NEEDLE" + strings.Repeat("y", 1000))
	s, r, cut = snippetOf(zoekt.LineMatch{Line: long, LineFragments: []zoekt.LineFragmentMatch{{LineOffset: 1000, MatchLength: 6}}})
	if !cut || len([]rune(s)) != MaxSnippetRunes || len(r) != 1 || s[r[0].Start:r[0].End] != "NEEDLE" || r[0].Start != snippetLeadRunes {
		t.Fatalf("long snippet: cut=%v len=%d ranges=%v", cut, len(s), r)
	}
}

func TestBlobURL(t *testing.T) {
	got := BlobURL("http://gl/", "g/sub/p", "feature/x", "dir/a b#c.go")
	if got != "http://gl/g/sub/p/-/blob/feature/x/dir/a%20b%23c.go" {
		t.Fatal(got)
	}
}

// TestOpenAPIMatchesLimits keeps docs/openapi.yaml in sync with the limits in this package
// (knowledge/procedures/machine-check-numeric-specs.md).
func TestOpenAPIMatchesLimits(t *testing.T) {
	spec, err := os.ReadFile("../../docs/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(spec)
	for name, v := range map[string]int{
		"x-max-query-length":   MaxQueryLength,
		"x-max-filter-values":  MaxFilterValues,
		"x-default-per-page":   DefaultPerPage,
		"x-max-per-page":       MaxPerPage,
		"x-max-lines-per-file": MaxLinesPerFile,
		"x-max-snippet-chars":  MaxSnippetRunes,
		"x-max-file-bytes":     MaxFileBytes,
	} {
		re := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(name) + `:\s*(\d+)\s*$`)
		m := re.FindStringSubmatch(s)
		if m == nil {
			t.Errorf("docs/openapi.yaml: %s missing", name)
			continue
		}
		if n, _ := strconv.Atoi(m[1]); n != v {
			t.Errorf("docs/openapi.yaml: %s = %d, code says %d", name, n, v)
		}
	}
}

func TestIsBinary(t *testing.T) {
	cut := []byte("h\u00e9llo")[:2] // "h" + first byte of "\u00e9"
	for _, c := range []struct {
		data      []byte
		truncated bool
		want      bool
	}{
		{[]byte("plain text\n"), false, false},
		{[]byte("\x89PNG\r\n\x1a\n\x00\x00"), false, true},
		{[]byte("bad \xff utf8"), false, true},
		{cut, true, false},
		{cut, false, true},
	} {
		if got := isBinary(c.data, c.truncated); got != c.want {
			t.Errorf("isBinary(%q, %v) = %v", c.data, c.truncated, got)
		}
	}
	if got := trimPartialRune(cut); string(got) != "h" {
		t.Errorf("trimPartialRune = %q", got)
	}
}
