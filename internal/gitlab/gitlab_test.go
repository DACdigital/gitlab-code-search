package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestNextLink(t *testing.T) {
	cases := map[string]string{
		"": "",
		`<http://gl/api/v4/projects?id_after=5&pagination=keyset>; rel="next"`:                                  "http://gl/api/v4/projects?id_after=5&pagination=keyset",
		`<http://gl/a?page=1>; rel="first", <http://gl/a?page=3>; rel="next", <http://gl/a?page=9>; rel="last"`: "http://gl/a?page=3",
		`<http://gl/a?page=1>; rel="first"`:                                                                     "",
	}
	for in, want := range cases {
		if got := nextLink(in); got != want {
			t.Errorf("nextLink(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeGitLab serves n projects with keyset pagination (page size 2). Its Link header points to
// an unreachable external host, like GitLab's external_url seen from a container.
func fakeGitLab(t *testing.T, n int, failAfter int) *httptest.Server {
	t.Helper()
	calls := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "tok" {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/v4/projects":
			calls++
			if failAfter > 0 && calls > failAfter {
				http.Error(w, "boom", http.StatusBadGateway)
				return
			}
			if r.URL.Query().Get("pagination") != "keyset" || r.URL.Query().Get("order_by") != "id" {
				http.Error(w, "want keyset by id", http.StatusBadRequest)
				return
			}
			after, _ := strconv.Atoi(r.URL.Query().Get("id_after"))
			var out []Project
			for id := after + 1; id <= n && len(out) < 2; id++ {
				p := Project{ID: id, PathWithNamespace: fmt.Sprintf("g/p%d", id)}
				if r.URL.Query().Get("statistics") == "true" {
					p.Statistics = &ProjectStatistics{RepositorySize: int64(id) << 20}
				}
				out = append(out, p)
			}
			if len(out) > 0 && out[len(out)-1].ID < n {
				w.Header().Set("Link", fmt.Sprintf(`<http://external.invalid/api/v4/projects?id_after=%d&order_by=id&pagination=keyset&per_page=2&sort=asc>; rel="next"`, out[len(out)-1].ID))
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/api/v4/projects/7/repository/branches/feature/x":
			// RawPath keeps %2F; Go's mux decodes Path, so check the escaped form.
			if !strings.Contains(r.URL.RawPath, "feature%2Fx") {
				http.Error(w, "branch not escaped", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"name":"feature/x","commit":{"id":"abc123"}}`))
		case r.URL.Path == "/api/v4/user":
			_, _ = w.Write([]byte(`{"id":1,"username":"root","is_admin":true,"state":"active"}`))
		default:
			http.Error(w, `{"message":"404 Not found"}`, http.StatusNotFound)
		}
	}))
}

func TestListAllProjectsPaginates(t *testing.T) {
	srv := fakeGitLab(t, 5, 0)
	defer srv.Close()
	c, err := New(srv.URL, "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := c.ListAllProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 5 || ps[0].ID != 1 || ps[4].ID != 5 {
		t.Fatalf("got %d projects: %+v", len(ps), ps)
	}
	// statistics=true on every page, although the fake's Link header drops it.
	for _, p := range ps {
		if p.Statistics == nil || p.Statistics.RepositorySize != int64(p.ID)<<20 {
			t.Fatalf("project %d: statistics %+v", p.ID, p.Statistics)
		}
	}
}

func TestListAllProjectsFailsWhole(t *testing.T) {
	srv := fakeGitLab(t, 5, 2)
	defer srv.Close()
	c, _ := New(srv.URL, "tok", nil)
	ps, err := c.ListAllProjects(context.Background())
	if err == nil || ps != nil {
		t.Fatalf("want error and no partial list, got %d projects, err %v", len(ps), err)
	}
}

func TestBadTokenNotLeaked(t *testing.T) {
	srv := fakeGitLab(t, 1, 0)
	defer srv.Close()
	c, _ := New(srv.URL, "wrong-secret-value", nil)
	_, err := c.ListAllProjects(context.Background())
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want 401 error, got %v", err)
	}
	if strings.Contains(err.Error(), "wrong-secret-value") {
		t.Fatal("token leaked into error")
	}
}

func TestGetBranchEscapesAndNotFound(t *testing.T) {
	srv := fakeGitLab(t, 1, 0)
	defer srv.Close()
	c, _ := New(srv.URL, "tok", nil)
	b, err := c.GetBranch(context.Background(), 7, "feature/x")
	if err != nil || b.Commit.ID != "abc123" {
		t.Fatalf("GetBranch = %+v, %v", b, err)
	}
	if _, err := c.GetBranch(context.Background(), 8, "main"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	u, err := c.CurrentUser(context.Background())
	if err != nil || !u.IsAdmin {
		t.Fatalf("CurrentUser = %+v, %v", u, err)
	}
}

func TestNewRejectsBadURL(t *testing.T) {
	for _, s := range []string{"", "not a url", "/relative"} {
		if _, err := New(s, "t", nil); err == nil {
			t.Errorf("New(%q) accepted", s)
		}
	}
}

// userGitLab checks the Bearer header and serves filtered project lists, a project and a raw file.
func userGitLab(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer user-tok":
		case "Bearer scope-tok":
			http.Error(w, `{"error":"insufficient_scope"}`, http.StatusForbidden)
			return
		default:
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if r.Header.Get("PRIVATE-TOKEN") != "" {
			t.Error("user client must not send PRIVATE-TOKEN")
		}
		switch {
		case r.URL.Path == "/api/v4/projects":
			if r.URL.Query().Get("min_access_level") != "20" || r.URL.Query().Get("pagination") != "keyset" {
				http.Error(w, "missing filter", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode([]Project{{ID: 3, PathWithNamespace: "acme/private-alpha", RepositoryAccessLevel: "enabled"}})
		case r.URL.EscapedPath() == "/api/v4/projects/acme%2Fprivate-alpha":
			_ = json.NewEncoder(w).Encode(Project{ID: 3, PathWithNamespace: "acme/private-alpha", DefaultBranch: "master"})
		case r.URL.EscapedPath() == "/api/v4/projects/3/repository/files/go%2Fmain.go/raw":
			if r.URL.Query().Get("ref") != "feature/x" {
				http.Error(w, "want ref", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte("0123456789"))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestUserClient(t *testing.T) {
	srv := userGitLab(t)
	defer srv.Close()
	ctx := context.Background()
	c, err := NewUser(srv.URL, "user-tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := c.ListProjects(ctx, map[string][]string{"min_access_level": {"20"}})
	if err != nil || len(ps) != 1 || ps[0].ID != 3 {
		t.Fatalf("ListProjects = %+v, %v", ps, err)
	}
	p, err := c.GetProject(ctx, "acme/private-alpha")
	if err != nil || p.DefaultBranch != "master" {
		t.Fatalf("GetProject = %+v, %v", p, err)
	}
	data, trunc, err := c.RawFile(ctx, 3, "go/main.go", "feature/x", 4)
	if err != nil || string(data) != "0123" || !trunc {
		t.Fatalf("RawFile(max 4) = %q, %v, %v", data, trunc, err)
	}
	data, trunc, err = c.RawFile(ctx, 3, "go/main.go", "feature/x", 10)
	if err != nil || string(data) != "0123456789" || trunc {
		t.Fatalf("RawFile(max 10) = %q, %v, %v", data, trunc, err)
	}
	if _, _, err := c.RawFile(ctx, 3, "nope.go", "", 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	bad, _ := NewUser(srv.URL, "revoked", nil)
	if _, err := bad.CurrentUser(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("want ErrUnauthorized, got %v", err)
	}
	scope, _ := NewUser(srv.URL, "scope-tok", nil)
	if _, err := scope.CurrentUser(ctx); !errors.Is(err, ErrForbidden) {
		t.Fatalf("want ErrForbidden, got %v", err)
	}
}
