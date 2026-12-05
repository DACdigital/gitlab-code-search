// Package searchtest serves a real Zoekt index of the gitlabtest fixture projects over the
// same JSON API as zoekt-webserver -rpc (POST /api/search), for tests of the API and MCP.
// Shards are built like the indexer does (ADR-6): repo ID = project ID, Name =
// path_with_namespace, one branch = the default branch, every document on that branch.
package searchtest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/sourcegraph/zoekt"
	"github.com/sourcegraph/zoekt/index"
	"github.com/sourcegraph/zoekt/query"
	zsearch "github.com/sourcegraph/zoekt/search"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab/gitlabtest"
)

// Commit is the fake commit SHA every fixture shard is indexed at.
const Commit = "50539cab0000000000000000000000000000abcd"

// Server is a fake zoekt-webserver.
type Server struct {
	*httptest.Server
	// LastRepoIDs is the allow-list of the last request (nil = none sent).
	LastRepoIDs *[]uint32
	// Leak, when set, makes the server ignore the allow-list (defense-in-depth tests).
	Leak bool
	// Requests counts search requests.
	Requests int
}

// New indexes projects (nil = gitlabtest.Fixture) and serves them.
func New(t testing.TB, projects []gitlabtest.Project) *Server {
	t.Helper()
	if projects == nil {
		projects = gitlabtest.Fixture
	}
	dir := t.TempDir()
	for _, p := range projects {
		opts := index.Options{
			IndexDir:     dir,
			DisableCTags: true,
			RepositoryDescription: zoekt.Repository{
				ID:       uint32(p.ID),
				Name:     p.Path,
				URL:      "http://gitlab.test/" + p.Path,
				Branches: []zoekt.RepositoryBranch{{Name: p.Branch, Version: Commit}},
			},
		}
		opts.SetDefaults()
		b, err := index.NewBuilder(opts)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(p.Files))
		for n := range p.Files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if err := b.Add(index.Document{Name: n, Content: []byte(p.Files[n]), Branches: []string{p.Branch}}); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.Finish(); err != nil {
			t.Fatal(err)
		}
	}
	searcher, err := zsearch.NewDirectorySearcher(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	t.Cleanup(searcher.Close)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serve(w, r, searcher)
	}))
	t.Cleanup(s.Close)
	return s
}

// serve mirrors zoekt's internal/json handler.
func (s *Server) serve(w http.ResponseWriter, r *http.Request, searcher zoekt.Searcher) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"Error": msg})
	}
	if r.Method != http.MethodPost || r.URL.Path != "/api/search" {
		fail(http.StatusNotFound, "not found")
		return
	}
	var args struct {
		Q       string
		RepoIDs *[]uint32
		Opts    *zoekt.SearchOptions
	}
	if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	s.Requests++
	s.LastRepoIDs = args.RepoIDs
	q, err := query.Parse(args.Q)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	if args.RepoIDs != nil && !s.Leak {
		q = query.NewAnd(q, query.NewRepoIDs(*args.RepoIDs...))
	}
	if args.Opts == nil {
		args.Opts = &zoekt.SearchOptions{}
	}
	res, err := searcher.Search(context.Background(), q, args.Opts)
	if err != nil {
		fail(http.StatusInternalServerError, err.Error())
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"Result": res})
}

// Markers returns every fixture marker that appears in body.
func Markers(body string) []string {
	var out []string
	for _, p := range gitlabtest.Fixture {
		if strings.Contains(body, p.Marker) {
			out = append(out, p.Marker)
		}
	}
	return out
}
