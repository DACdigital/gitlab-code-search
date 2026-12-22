package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sourcegraph/zoekt"
	"github.com/sourcegraph/zoekt/query"
	"github.com/sourcegraph/zoekt/search"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

// fakeAPI is an in-memory GitLab: projects plus the current branch SHA per project.
type fakeAPI struct {
	mu       sync.Mutex
	projects []gitlab.Project
	listErr  error
	branchOf map[int]string // project ID -> SHA ("" = branch missing)
}

func (f *fakeAPI) ListAllProjects(context.Context) ([]gitlab.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]gitlab.Project(nil), f.projects...), nil
}

func (f *fakeAPI) GetBranch(_ context.Context, id int, branch string) (*gitlab.Branch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sha := f.branchOf[id]
	if sha == "" {
		return nil, gitlab.ErrNotFound
	}
	b := &gitlab.Branch{Name: branch}
	b.Commit.ID = sha
	return b, nil
}

func (f *fakeAPI) GetProjectWithStatistics(_ context.Context, idOrPath string) (*gitlab.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	for _, p := range f.projects {
		if strconv.Itoa(p.ID) == idOrPath || p.PathWithNamespace == idOrPath {
			return &p, nil
		}
	}
	return nil, gitlab.ErrNotFound
}

// fakeFetcher serves file trees keyed by clone URL and counts fetches.
type fakeFetcher struct {
	mu      sync.Mutex
	trees   map[string]map[string][]byte // clone URL -> path -> content
	shas    map[string]string
	fetches map[string]int
	fail    map[string]error
}

func (f *fakeFetcher) Fetch(_ context.Context, url, _ string) (*Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetches[url]++
	if err := f.fail[url]; err != nil {
		return nil, err
	}
	tree, ok := f.trees[url]
	if !ok || len(tree) == 0 {
		return nil, errEmptyRepo
	}
	paths := make([]string, 0, len(tree))
	for p := range tree {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return &Snapshot{SHA: f.shas[url], Walk: func(fn func(File) error) error {
		for _, p := range paths {
			c := tree[p]
			if err := fn(File{Path: p, Size: int64(len(c)), Read: func() ([]byte, error) { return c, nil }}); err != nil {
				return err
			}
		}
		return nil
	}}, nil
}

func (f *fakeFetcher) count(url string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetches[url]
}

const base = "http://gitlab.internal"

func project(id int, path, vis string) gitlab.Project {
	return gitlab.Project{ID: id, PathWithNamespace: path, Visibility: vis, DefaultBranch: "master",
		WebURL: "http://gitlab.example/" + path, RepositoryAccessLevel: "enabled"}
}

type env struct {
	t     *testing.T
	api   *fakeAPI
	fetch *fakeFetcher
	s     *Syncer
	dir   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{t: t, dir: dir,
		api:   &fakeAPI{branchOf: map[int]string{}},
		fetch: &fakeFetcher{trees: map[string]map[string][]byte{}, shas: map[string]string{}, fetches: map[string]int{}, fail: map[string]error{}},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.s = newSyncer(e.api, e.fetch, dir, base+"/", 1024, 0, 2, log)
	return e
}

// put sets the content of a project at a SHA in both fakes.
func (e *env) put(p gitlab.Project, sha string, files map[string]string) {
	url := base + "/" + p.PathWithNamespace + ".git"
	tree := map[string][]byte{}
	for k, v := range files {
		tree[k] = []byte(v)
	}
	e.fetch.trees[url] = tree
	e.fetch.shas[url] = sha
	e.api.branchOf[p.ID] = sha
}

func (e *env) resync() Summary {
	e.t.Helper()
	sum := e.s.Resync(context.Background(), "test")
	if sum.Error != "" {
		e.t.Fatalf("resync error: %s", sum.Error)
	}
	return sum
}

// searchRepos returns the names of repos with a match for q, and the repo metadata.
// fileMatch returns the first file match of q, or nil.
func (e *env) fileMatch(q string) *zoekt.FileMatch {
	e.t.Helper()
	ss, err := search.NewDirectorySearcher(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	defer ss.Close()
	parsed, err := query.Parse(q)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := ss.Search(context.Background(), parsed, &zoekt.SearchOptions{})
	if err != nil || len(res.Files) == 0 {
		return nil
	}
	return &res.Files[0]
}

func (e *env) search(q string) (map[string][]string, map[string]*zoekt.Repository) {
	e.t.Helper()
	ss, err := search.NewDirectorySearcher(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	defer ss.Close()
	parsed, err := query.Parse(q)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := ss.Search(context.Background(), parsed, &zoekt.SearchOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
	hits := map[string][]string{}
	for _, fm := range res.Files {
		hits[fm.Repository] = append(hits[fm.Repository], fm.FileName)
	}
	list, err := ss.List(context.Background(), &query.Const{Value: true}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	repos := map[string]*zoekt.Repository{}
	for _, r := range list.Repos {
		repos[r.Repository.Name] = &r.Repository
	}
	return hits, repos
}

func TestResyncIndexesMetadataAndSkipsUnchanged(t *testing.T) {
	e := newEnv(t)
	pub := project(11, "acme/public-gamma", "public")
	priv := project(12, "acme/private-alpha", "private")
	e.api.projects = []gitlab.Project{pub, priv}
	e.put(pub, "aaaa", map[string]string{"go/main.go": "package main // MARKER_PUBLIC_GAMMA_GO\n", "README.md": "MARKER_PUBLIC_GAMMA\n"})
	e.put(priv, "bbbb", map[string]string{"python/app.py": "x = 'MARKER_PRIVATE_ALPHA_PY'\n"})

	sum := e.resync()
	if sum.Indexed != 2 || sum.Unchanged != 0 || sum.Failed != 0 {
		t.Fatalf("first run: %+v", sum)
	}
	hits, repos := e.search("MARKER_PUBLIC_GAMMA_GO")
	if got := hits["acme/public-gamma"]; len(got) != 1 || got[0] != "go/main.go" {
		t.Fatalf("hits = %v", hits)
	}
	r := repos["acme/private-alpha"]
	if r == nil || r.ID != 12 || r.Branches[0].Name != "master" || r.Branches[0].Version != "bbbb" {
		t.Fatalf("repo metadata = %+v", r)
	}
	for k, want := range map[string]string{
		metaProjectID: "12", metaVisibility: "private", metaDefaultBranch: "master",
		metaPathWithNamespace: "acme/private-alpha", metaWebURL: "http://gitlab.example/acme/private-alpha",
		metaRepoAccessLevel: "enabled", metaArchived: "0", metaShardSchema: shardSchema,
	} {
		if r.RawConfig[k] != want {
			t.Errorf("RawConfig[%s] = %q, want %q", k, r.RawConfig[k], want)
		}
	}
	// Every document is on the default branch, so matches carry the branch and commit (GIT-12).
	if fm := e.fileMatch("MARKER_PRIVATE_ALPHA_PY"); fm == nil || len(fm.Branches) != 1 || fm.Branches[0] != "master" || fm.Version != "bbbb" {
		t.Fatalf("file match branch/version = %+v", fm)
	}
	// Language metadata per file, usable as lang: filter.
	if hits, _ := e.search("lang:python MARKER_PRIVATE_ALPHA_PY"); len(hits["acme/private-alpha"]) != 1 {
		t.Fatalf("lang:python filter: %v", hits)
	}
	if hits, _ := e.search("lang:go MARKER_PRIVATE_ALPHA_PY"); len(hits) != 0 {
		t.Fatalf("lang:go should not match python: %v", hits)
	}

	// Second run, nothing changed: no fetch.
	sum = e.resync()
	if sum.Indexed != 0 || sum.Unchanged != 2 {
		t.Fatalf("second run: %+v", sum)
	}
	if n := e.fetch.count(base + "/acme/public-gamma.git"); n != 1 {
		t.Fatalf("unchanged repo fetched %d times", n)
	}

	// New SHA -> reindex that repo only; old content gone.
	e.put(pub, "cccc", map[string]string{"README.md": "MARKER_NEW_CONTENT\n"})
	sum = e.resync()
	if sum.Indexed != 1 || sum.Unchanged != 1 {
		t.Fatalf("third run: %+v", sum)
	}
	if hits, _ := e.search("MARKER_PUBLIC_GAMMA_GO"); len(hits) != 0 {
		t.Fatalf("stale content still searchable: %v", hits)
	}
	if hits, _ := e.search("MARKER_NEW_CONTENT"); len(hits["acme/public-gamma"]) != 1 {
		t.Fatalf("new content missing: %v", hits)
	}
}

func TestMetadataChangeReindexes(t *testing.T) {
	e := newEnv(t)
	p := project(5, "acme/internal-beta", "internal")
	e.api.projects = []gitlab.Project{p}
	e.put(p, "s1", map[string]string{"a.txt": "MARKER_X\n"})
	e.resync()
	p.Visibility = "public"
	e.api.projects = []gitlab.Project{p}
	if sum := e.resync(); sum.Indexed != 1 {
		t.Fatalf("visibility change not applied: %+v", sum)
	}
	if _, repos := e.search("MARKER_X"); repos["acme/internal-beta"].RawConfig[metaVisibility] != "public" {
		t.Fatal("visibility not updated")
	}
}

func TestRemovesDeletedArchivedAndRenamed(t *testing.T) {
	e := newEnv(t)
	a := project(1, "g/a", "public")
	b := project(2, "g/b", "public")
	c := project(3, "g/c", "public")
	e.api.projects = []gitlab.Project{a, b, c}
	e.put(a, "1", map[string]string{"f": "MARKER_A\n"})
	e.put(b, "1", map[string]string{"f": "MARKER_B\n"})
	e.put(c, "1", map[string]string{"f": "MARKER_C\n"})
	e.resync()

	// a deleted, b archived, c renamed (same ID, new path, same SHA).
	b.Archived = true
	c2 := c
	c2.PathWithNamespace = "other/c-renamed"
	c2.WebURL = "http://gitlab.example/other/c-renamed"
	e.api.projects = []gitlab.Project{b, c2}
	e.put(c2, "1", map[string]string{"f": "MARKER_C\n"})

	sum := e.resync()
	if sum.Removed != 2 || sum.Excluded["archived"] != 1 || sum.Indexed != 1 {
		t.Fatalf("summary: %+v", sum)
	}
	hits, repos := e.search("MARKER")
	if len(repos) != 1 || repos["other/c-renamed"] == nil || repos["other/c-renamed"].ID != 3 {
		t.Fatalf("repos after cleanup: %v", keys(repos))
	}
	if len(hits) != 1 || len(hits["other/c-renamed"]) != 1 {
		t.Fatalf("hits after cleanup: %v", hits)
	}
}

func TestEmptyAndMissingBranch(t *testing.T) {
	e := newEnv(t)
	empty := project(7, "g/empty", "private")
	empty.EmptyRepo = true
	empty.DefaultBranch = ""
	gone := project(8, "g/branch-gone", "private")
	e.api.projects = []gitlab.Project{empty, gone}
	// gone has a shard from an earlier run, then its default branch disappears.
	e.put(gone, "1", map[string]string{"f": "MARKER_GONE\n"})
	e.resync()
	e.api.branchOf[8] = ""
	sum := e.resync()
	if sum.Excluded["empty"] != 1 || sum.Empty != 1 || sum.Failed != 0 {
		t.Fatalf("summary: %+v", sum)
	}
	if _, repos := e.search("MARKER_GONE"); len(repos) != 0 {
		t.Fatalf("shard of repo without branch kept: %v", keys(repos))
	}
}

func TestLargeAndBinaryFilesSkipped(t *testing.T) {
	e := newEnv(t) // sizeMax = 1024
	p := project(9, "g/files", "public")
	e.api.projects = []gitlab.Project{p}
	large := strings.Repeat("x", 2000) + "\nMARKER_LARGE\n"
	binary := "\x89PNG\r\n\x1a\n\x00\x00MARKER_BINARY\x00"
	e.put(p, "1", map[string]string{"large.txt": large, "logo.bin": binary, "ok.go": "MARKER_OK\n"})
	sum := e.resync()
	if sum.Indexed != 1 || sum.FilesLarge != 1 || sum.FilesTotal != 3 {
		t.Fatalf("summary: %+v", sum)
	}
	for q, want := range map[string]int{"MARKER_OK": 1, "MARKER_LARGE": 0, "MARKER_BINARY": 0, "file:large.txt": 1} {
		hits, _ := e.search(q)
		if got := len(hits["g/files"]); got != want {
			t.Errorf("%s: %d files, want %d", q, got, want)
		}
	}
}

func TestListFailureDeletesNothing(t *testing.T) {
	e := newEnv(t)
	p := project(1, "g/a", "public")
	e.api.projects = []gitlab.Project{p}
	e.put(p, "1", map[string]string{"f": "MARKER_A\n"})
	e.resync()
	e.api.listErr = errors.New("502 bad gateway")
	sum := e.s.Resync(context.Background(), "test")
	if sum.Error == "" || sum.OK() {
		t.Fatalf("want error summary, got %+v", sum)
	}
	if _, repos := e.search("MARKER_A"); repos["g/a"] == nil {
		t.Fatal("shard deleted after a failed listing")
	}
}

func TestFetchFailureKeepsOldShard(t *testing.T) {
	e := newEnv(t)
	p := project(1, "g/a", "public")
	q := project(2, "g/b", "public")
	e.api.projects = []gitlab.Project{p, q}
	e.put(p, "1", map[string]string{"f": "MARKER_A\n"})
	e.put(q, "1", map[string]string{"f": "MARKER_B\n"})
	e.resync()
	e.put(p, "2", map[string]string{"f": "MARKER_A2\n"})
	e.fetch.fail[base+"/g/a.git"] = errors.New("connection reset")
	sum := e.s.Resync(context.Background(), "test")
	if sum.Failed != 1 || sum.Unchanged != 1 || len(sum.Errors) != 1 || sum.OK() {
		t.Fatalf("summary: %+v", sum)
	}
	if hits, _ := e.search("MARKER_A"); len(hits["g/a"]) != 1 {
		t.Fatal("old shard not kept after a failed fetch")
	}
}

func TestCorruptShardRemoved(t *testing.T) {
	e := newEnv(t)
	bad := filepath.Join(e.dir, "junk_v16.00000.zoekt")
	if err := os.WriteFile(bad, []byte("not a shard"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.resync()
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatal("corrupt shard not removed")
	}
}

func TestExclusion(t *testing.T) {
	when := "2026-12-06"
	cases := map[string]gitlab.Project{
		"":                    project(1, "g/a", "public"),
		"archived":            {ID: 1, PathWithNamespace: "g/a", DefaultBranch: "m", Archived: true},
		"pending_deletion":    {ID: 1, PathWithNamespace: "g/a", DefaultBranch: "m", MarkedForDeletionOn: &when},
		"empty":               {ID: 1, PathWithNamespace: "g/a", EmptyRepo: true},
		"no_default_branch":   {ID: 1, PathWithNamespace: "g/a"},
		"repository_disabled": {ID: 1, PathWithNamespace: "g/a", DefaultBranch: "m", RepositoryAccessLevel: "disabled"},
	}
	for want, p := range cases {
		if got := exclusion(p, 0); got != want {
			t.Errorf("exclusion(%+v) = %q, want %q", p, got, want)
		}
	}
}

func TestLinkTemplates(t *testing.T) {
	r := repoDescription(project(1, "acme/public-gamma", "public"), "abc")
	if !strings.Contains(r.FileURLTemplate, `"http://gitlab.example/acme/public-gamma" "-" "blob" .Version .Path`) ||
		r.LineFragmentTemplate != "#L{{.LineNumber}}" {
		t.Fatalf("templates: %q %q", r.FileURLTemplate, r.LineFragmentTemplate)
	}
	e := newEnv(t)
	p := project(1, "acme/public-gamma", "public")
	e.api.projects = []gitlab.Project{p}
	e.put(p, "abc", map[string]string{"dir with space/a#b.go": "MARKER_LINK\n"})
	e.resync()
	ss, _ := search.NewDirectorySearcher(e.dir)
	defer ss.Close()
	q, _ := query.Parse("MARKER_LINK")
	res, err := ss.Search(context.Background(), q, &zoekt.SearchOptions{})
	if err != nil || len(res.Files) != 1 {
		t.Fatalf("search: %v %d", err, len(res.Files))
	}
	tmpl := res.RepoURLs["acme/public-gamma"]
	if tmpl == "" {
		t.Fatalf("no file URL template in result: %+v", res.RepoURLs)
	}
}

func TestLoopStartupAndAdminTrigger(t *testing.T) {
	e := newEnv(t)
	p := project(1, "g/a", "public")
	e.api.projects = []gitlab.Project{p}
	e.put(p, "1", map[string]string{"f": "MARKER_A\n"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.s.Loop(ctx, time.Hour)

	srv := httptest.NewServer(adminResyncHandler(e.s))
	defer srv.Close()
	resp, err := http.Post(srv.URL+"?wait=true", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"trigger"`)) {
		t.Fatalf("admin resync: %d %s", resp.StatusCode, body)
	}
	st := e.s.Status()
	if !bytes.Contains(body, []byte(`"finished":"20`)) {
		t.Fatalf("wait response lacks the finish time: %s", body)
	}
	if st.Counters["runs_ok"] < 1 || st.Last == nil {
		t.Fatalf("status: %+v", st)
	}
	// Startup run plus the admin run; the admin run found nothing to do.
	if st.Last.Trigger != "admin" || st.Last.Unchanged != 1 {
		t.Fatalf("last run: %+v", st.Last)
	}

	// No-wait answers 202.
	resp, err = http.Post(srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("no-wait status %d", resp.StatusCode)
	}

	var buf bytes.Buffer
	writeMetrics(&buf, e.s, e.dir, nil)
	for _, want := range []string{`gcs_indexer_resync_runs_total{result="ok"}`, "gcs_indexer_shards 1", `gcs_indexer_last_resync_projects{state="unchanged"} 1`} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("metrics lack %q:\n%s", want, buf.String())
		}
	}
}

func TestAdminDisabledWithoutToken(t *testing.T) {
	rec := httptest.NewRecorder()
	adminResyncHandler(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/resync", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", rec.Code)
	}
	var buf bytes.Buffer
	writeMetrics(&buf, nil, t.TempDir(), nil)
	if !strings.Contains(buf.String(), "gcs_indexer_resync_enabled 0") {
		t.Fatal(buf.String())
	}
}

func TestResyncCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/admin/resync" || r.URL.Query().Get("wait") != "true" {
			http.Error(w, "bad", 400)
			return
		}
		_, _ = w.Write([]byte(`{"indexed":1}`))
	}))
	defer srv.Close()
	var out, errb bytes.Buffer
	if code := resyncCLI([]string{"-addr", srv.URL}, &out, &errb); code != 0 || !strings.Contains(out.String(), `"indexed": 1`) {
		t.Fatalf("code %d out %q err %q", code, out.String(), errb.String())
	}
	for in, want := range map[string]string{":8081": "http://127.0.0.1:8081", "0.0.0.0:9": "http://127.0.0.1:9", "10.0.0.1:8081": "http://10.0.0.1:8081"} {
		if got := localURL(in); got != want {
			t.Errorf("localURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestLongLineFilesNameOnly: a file with a line over maxLineBytes is indexed by name only, so a
// search reply never carries such a line (search.MaxResponseBytes stays far away).
func TestLongLineFilesNameOnly(t *testing.T) {
	e := newEnv(t)
	e.s.sizeMax = 4 << 20 // the line, not the file size, must decide
	p := project(9, "g/min", "public")
	e.api.projects = []gitlab.Project{p}
	long := "MARKER_LONG " + strings.Repeat("ab ", maxLineBytes/3+10) + "\nshort line\n"
	edge := "MARKER_EDGE" + strings.Repeat("x", maxLineBytes-len("MARKER_EDGE")) + "\n"
	e.put(p, "1", map[string]string{"dist/app.min.js": long, "edge.txt": edge, "ok.go": "MARKER_OK\n"})
	sum := e.resync()
	if sum.FilesLarge != 1 || sum.FilesTotal != 3 {
		t.Fatalf("summary: %+v", sum)
	}
	for q, want := range map[string]int{"MARKER_OK": 1, "MARKER_EDGE": 1, "MARKER_LONG": 0, "file:app.min.js": 1} {
		hits, _ := e.search(q)
		if got := len(hits["g/min"]); got != want {
			t.Errorf("%s: %d files, want %d", q, got, want)
		}
	}
	if longestLine([]byte("a\nbbb\ncc"), 100) != 3 || longestLine(nil, 1) != 0 || longestLine([]byte("\n\n"), 1) != 0 {
		t.Error("longestLine")
	}
}

// TestRepoSizeCap: a project whose GitLab statistics exceed INDEXER_MAX_REPO_SIZE is not cloned;
// one whose indexed content exceeds it (statistics missing, or a small pack that expands, e.g.
// one blob repeated in many paths) is dropped from the index. Both are reported in the summary
// and their old shards removed. Normal projects are unaffected.
func TestRepoSizeCap(t *testing.T) {
	e := newEnv(t)
	e.s.maxRepoSize = 4000
	huge := project(1, "g/huge", "public")
	huge.Statistics = &gitlab.ProjectStatistics{RepositorySize: 5000}
	bomb := project(2, "g/bomb", "public") // no statistics
	ok := project(3, "g/ok", "public")
	ok.Statistics = &gitlab.ProjectStatistics{RepositorySize: 3000}
	e.api.projects = []gitlab.Project{huge, bomb, ok}
	e.put(huge, "1", map[string]string{"f": "MARKER_HUGE\n"})
	same := strings.Repeat("MARKER_BOMB 0123456789\n", 40) // ~900 bytes per path
	e.put(bomb, "1", map[string]string{"a": same, "b": same, "c": same})
	e.put(ok, "1", map[string]string{"f": "MARKER_OK\n"})
	sum := e.resync()
	if sum.Excluded["too_large"] != 1 || sum.Indexed != 2 || len(sum.TooLarge) != 1 || sum.TooLarge[0] != "g/huge (id 1)" {
		t.Fatalf("summary after first run: %+v", sum)
	}
	if e.fetch.count(base+"/g/huge.git") != 0 {
		t.Fatal("repository over the cap was cloned")
	}
	// The bomb grows past the cap: its old shards go, the run is not a failure.
	e.put(bomb, "2", map[string]string{"a": same, "b": same, "c": same, "d": same, "e": same})
	sum = e.resync()
	if sum.Excluded["too_large"] != 2 || sum.Failed != 0 || !sum.OK() || len(sum.TooLarge) != 2 {
		t.Fatalf("summary after growth: %+v", sum)
	}
	hits, repos := e.search("MARKER_")
	if len(hits["g/ok"]) != 1 || repos["g/bomb"] != nil || repos["g/huge"] != nil {
		t.Fatalf("hits %v repos %v", hits, keys(repos))
	}
	// Same commit: not cloned again on the next run.
	n := e.fetch.count(base + "/g/bomb.git")
	if sum = e.resync(); sum.Excluded["too_large"] != 2 || e.fetch.count(base+"/g/bomb.git") != n {
		t.Fatalf("too-large commit cloned again: %+v", sum)
	}
	// The hook path applies the same caps.
	if out, why, err := e.s.SyncOne(context.Background(), 1); err != nil || why != "too_large" || out != outUnchanged {
		t.Fatalf("SyncOne(huge) = %s %q %v", out, why, err)
	}
	if out, _, err := e.s.SyncOne(context.Background(), 2); err != nil || out != outTooLarge {
		t.Fatalf("SyncOne(bomb) = %s %v", out, err)
	}
}
