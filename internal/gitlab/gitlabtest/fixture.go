// Package gitlabtest is an in-memory fake of the GitLab REST endpoints the product calls as a
// user. Its data mirrors the GIT-5 fixtures and access matrix (test/fixtures/README.md, the
// single source of truth): same users, projects, visibilities, memberships and markers.
// If that matrix changes, change Fixture here in the same MR.
package gitlabtest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
)

// Access levels as in GitLab.
const (
	Guest     = 10
	Reporter  = 20
	Developer = 30
	Owner     = 50
)

// User is a fake GitLab user. Token is the bearer token tests send for them.
type User struct {
	ID       int
	Username string
	Token    string
	Admin    bool
	Blocked  bool
	External bool
	// NoAdminMode: an admin whose token has no admin access (Admin Mode on, no admin_mode
	// scope). GitLab treats them as a regular user.
	NoAdminMode bool
	// ReadUserOnly: a token with only the read_user scope: GET /user works, the rest is 403.
	ReadUserOnly bool
}

// adminNow reports whether GitLab grants u administrator access with their token.
func adminNow(u User) bool { return u.Admin && !u.NoAdminMode && !u.ReadUserOnly }

// Project is a fake GitLab project with its files on the default branch.
type Project struct {
	ID                int
	Path              string // path_with_namespace
	Visibility        string // public, internal, private
	RepoAccess        string // enabled, private, disabled
	Branch            string
	Members           map[string]int // username -> access level
	Files             map[string]string
	Marker            string // fixture marker, e.g. MARKER_PRIVATE_ALPHA
	MarkedForDeletion bool
}

// Fixture users and projects (test/fixtures/README.md). Project IDs are arbitrary but fixed.
var (
	Admin = User{ID: 2, Username: "admin-user", Token: "tok-admin", Admin: true}
	Alice = User{ID: 3, Username: "dev-alice", Token: "tok-alice"}
	Bob   = User{ID: 4, Username: "guest-bob", Token: "tok-bob"}
	Carol = User{ID: 5, Username: "outsider-carol", Token: "tok-carol"}
	Dave  = User{ID: 6, Username: "blocked-dave", Token: "tok-dave", Blocked: true}
	// Not seeded on the live fixture GitLab (test/fixtures/README.md): fake only.
	Erin        = User{ID: 7, Username: "external-erin", Token: "tok-erin", External: true}
	AdminNoMode = User{ID: 8, Username: "admin-nomode", Token: "tok-admin-nomode", Admin: true, NoAdminMode: true}
	AdminRU     = User{ID: 9, Username: "admin-readuser", Token: "tok-admin-readuser", Admin: true, ReadUserOnly: true}
	Users       = []User{Admin, Alice, Bob, Carol, Dave, Erin, AdminNoMode, AdminRU}
	Gamma       = Project{ID: 11, Path: "acme/public-gamma", Visibility: "public", Marker: "MARKER_PUBLIC_GAMMA"}.full(nil)
	Beta        = Project{ID: 12, Path: "acme/internal-beta", Visibility: "internal", Marker: "MARKER_INTERNAL_BETA"}.full(map[string]int{"external-erin": Guest})
	AlphaP      = Project{ID: 13, Path: "acme/private-alpha", Visibility: "private", Marker: "MARKER_PRIVATE_ALPHA"}.full(map[string]int{"dev-alice": Developer, "guest-bob": Guest, "blocked-dave": Developer})
	DeltaP      = Project{ID: 14, Path: "admin-user/private-delta", Visibility: "private", Marker: "MARKER_PRIVATE_DELTA"}.full(map[string]int{"admin-user": Owner})
	Fixture     = []Project{Gamma, Beta, AlphaP, DeltaP}
)

// full fills in the fixture defaults: repository enabled, branch master, members and files.
func (p Project) full(members map[string]int) Project {
	p.RepoAccess = "enabled"
	p.Branch = "master"
	p.Members = members
	m := p.Marker
	p.Files = map[string]string{
		"README.md":      "# " + p.Path + "\n\n" + m + "\n",
		"go/main.go":     "package main\n\n// " + m + "_GO\nfunc main() {}\n",
		"python/app.py":  "# " + m + "_PY\nprint('hello')\n",
		"ts/index.ts":    "// " + m + "_TS\nexport const x = 1;\n",
		"docs/notes.md":  "Notes: " + m + "_DOCS\n",
		"java/Main.java": "// " + m + "_JAVA\nclass Main {}\n",
	}
	return p
}

// Server is a running fake GitLab.
type Server struct {
	*httptest.Server
	Projects []Project
	// Calls counts requests to /api/v4/user (cache tests).
	Calls atomic.Int64
	// Requests counts every request, including rejected ones.
	Requests atomic.Int64
	// Down makes every request fail with 502.
	Down atomic.Bool
}

// New starts a fake GitLab with the given projects (nil = Fixture).
func New(projects []Project) *Server {
	if projects == nil {
		projects = Fixture
	}
	s := &Server{Projects: projects}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

func (s *Server) user(r *http.Request) (User, bool) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == "" {
		tok = r.Header.Get("PRIVATE-TOKEN")
	}
	for _, u := range Users {
		if u.Token == tok && !u.Blocked { // GitLab answers 401 for a blocked user's token
			return u, true
		}
	}
	return User{}, false
}

// level is the user's effective access level in p (0 = none).
func level(u User, p Project) int { return p.Members[u.Username] }

// visible: can the user see the project at all (GitLab's project visibility rules).
func visible(u User, p Project) bool {
	if p.MarkedForDeletion && !adminNow(u) {
		return false
	}
	return adminNow(u) || p.Visibility == "public" || (p.Visibility == "internal" && !u.External) || level(u, p) > 0
}

// canReadCode applies GitLab's rule: Guests on private projects get no code.
func canReadCode(u User, p Project) bool {
	if !visible(u, p) || p.RepoAccess == "disabled" {
		return false
	}
	if adminNow(u) {
		return true
	}
	if p.Visibility == "private" || p.RepoAccess == "private" || (p.Visibility == "internal" && u.External) {
		return level(u, p) >= Reporter
	}
	return true
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.Requests.Add(1)
	if s.Down.Load() {
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}
	u, ok := s.user(r)
	if !ok {
		http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4")
	if u.ReadUserOnly && p != "/user" {
		http.Error(w, `{"error":"insufficient_scope"}`, http.StatusForbidden)
		return
	}
	switch {
	case p == "/user":
		s.Calls.Add(1)
		writeJSON(w, map[string]any{"id": u.ID, "username": u.Username, "is_admin": u.Admin, "external": u.External, "state": "active"})
	case p == "/application/statistics":
		if !adminNow(u) {
			http.Error(w, `{"message":"403 Forbidden"}`, http.StatusForbidden)
			return
		}
		writeJSON(w, map[string]any{"projects": strconv.Itoa(len(s.Projects))})
	case p == "/projects":
		s.listProjects(w, r, u)
	case strings.HasPrefix(p, "/projects/"):
		s.project(w, u, strings.TrimPrefix(p, "/projects/"), r.URL.Query())
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request, u User) {
	q := r.URL.Query()
	minLevel, _ := strconv.Atoi(q.Get("min_access_level"))
	out := []map[string]any{}
	for _, p := range s.Projects {
		if !visible(u, p) {
			continue
		}
		if v := q.Get("visibility"); v != "" && p.Visibility != v {
			continue
		}
		if minLevel > 0 && level(u, p) < minLevel {
			continue
		}
		out = append(out, projectJSON(p))
	}
	writeJSON(w, out)
}

func (s *Server) project(w http.ResponseWriter, u User, rest string, q url.Values) {
	idPart, sub, _ := strings.Cut(rest, "/")
	idStr, _ := url.PathUnescape(idPart)
	var p *Project
	for i := range s.Projects {
		if strconv.Itoa(s.Projects[i].ID) == idStr || s.Projects[i].Path == idStr {
			p = &s.Projects[i]
		}
	}
	if p == nil || !visible(u, *p) {
		http.Error(w, `{"message":"404 Project Not Found"}`, http.StatusNotFound)
		return
	}
	if sub == "" {
		writeJSON(w, projectJSON(*p))
		return
	}
	// repository/files/<escaped path>/raw
	if !strings.HasPrefix(sub, "repository/files/") || !strings.HasSuffix(sub, "/raw") {
		http.NotFound(w, nil)
		return
	}
	if !canReadCode(u, *p) {
		http.Error(w, `{"message":"403 Forbidden"}`, http.StatusForbidden)
		return
	}
	file, _ := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(sub, "repository/files/"), "/raw"))
	if ref := q.Get("ref"); ref != "" && ref != p.Branch {
		http.Error(w, `{"message":"404 Commit Not Found"}`, http.StatusNotFound)
		return
	}
	body, ok := p.Files[file]
	if !ok {
		http.Error(w, `{"message":"404 File Not Found"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

func projectJSON(p Project) map[string]any {
	m := map[string]any{
		"id": p.ID, "path_with_namespace": p.Path, "visibility": p.Visibility,
		"default_branch": p.Branch, "web_url": "http://gitlab.test/" + p.Path,
		"repository_access_level": p.RepoAccess,
	}
	if p.MarkedForDeletion {
		m["marked_for_deletion_on"] = "2026-12-01"
	}
	return m
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
