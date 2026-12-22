package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

// fakeHookServer is a GitLab with system hooks and project hooks (by raw path).
type fakeHookServer struct {
	mu     sync.Mutex
	hooks  map[string][]gitlab.Hook // "/hooks" or "/projects/<escaped>/hooks"
	tokens map[int]string
	nextID int
}

func (f *fakeHookServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("PRIVATE-TOKEN") != "admintok" {
		http.Error(w, "401", http.StatusUnauthorized)
		return
	}
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4")
	coll, idStr := p, ""
	if i := strings.LastIndex(p, "/hooks/"); i >= 0 {
		coll, idStr = p[:i+len("/hooks")], p[i+len("/hooks/"):]
	}
	id, _ := strconv.Atoi(idStr)
	_ = r.ParseForm()
	hookFrom := func(id int) gitlab.Hook {
		f.tokens[id] = r.PostForm.Get("token")
		return gitlab.Hook{ID: id, URL: r.PostForm.Get("url"), PushEvents: r.PostForm.Get("push_events") == "true",
			TagPushEvents: r.PostForm.Get("tag_push_events") == "true", RepositoryUpdateEvents: r.PostForm.Get("repository_update_events") == "true",
			EnableSSLVerification: r.PostForm.Get("enable_ssl_verification") == "true"}
	}
	switch {
	case r.Method == "GET" && idStr == "":
		_ = json.NewEncoder(w).Encode(append([]gitlab.Hook{}, f.hooks[coll]...))
	case r.Method == "POST" && idStr == "":
		f.nextID++
		h := hookFrom(f.nextID)
		f.hooks[coll] = append(f.hooks[coll], h)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(h)
	case r.Method == "PUT":
		for i, h := range f.hooks[coll] {
			if h.ID == id {
				f.hooks[coll][i] = hookFrom(id)
				_ = json.NewEncoder(w).Encode(f.hooks[coll][i])
				return
			}
		}
		http.NotFound(w, r)
	case r.Method == "DELETE":
		for i, h := range f.hooks[coll] {
			if h.ID == id {
				f.hooks[coll] = append(f.hooks[coll][:i], f.hooks[coll][i+1:]...)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.Error(w, "unexpected", http.StatusBadRequest)
	}
}

func TestRegisterHookCLI(t *testing.T) {
	f := &fakeHookServer{hooks: map[string][]gitlab.Hook{}, tokens: map[int]string{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("GITLAB_INTERNAL_URL", srv.URL)
	t.Setenv("PUBLIC_URL", "http://search.example/")
	t.Setenv("GITLAB_HOOK_SECRET", "hook-value-for-tests")
	run := func(stdin string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := registerHookCLI(args, strings.NewReader(stdin), &out, &errb)
		return code, out.String(), errb.String()
	}

	// A short secret is refused before GitLab is called.
	t.Setenv("GITLAB_HOOK_SECRET", "short")
	if code, _, errOut := run("admintok\n"); code != 2 || !strings.Contains(errOut, "at least 16 characters") || len(f.hooks) != 0 {
		t.Fatalf("short secret: %d %q", code, errOut)
	}
	t.Setenv("GITLAB_HOOK_SECRET", "hook-value-for-tests")

	code, out, errOut := run("admintok\n")
	if code != 0 || !strings.Contains(out, "system hook 1 -> http://search.example/hooks/gitlab (push=true tag_push=true repository_update=true ssl_verify=false)") {
		t.Fatalf("create: %d %q %q", code, out, errOut)
	}
	if f.tokens[1] != "hook-value-for-tests" {
		t.Fatal("secret not sent as hook token")
	}
	// Idempotent: second run updates the same hook (rotating the secret).
	t.Setenv("GITLAB_HOOK_SECRET", "rotated-hook-value")
	if code, out, _ = run("admintok"); code != 0 || !strings.HasPrefix(out, "system hook 1 ") || len(f.hooks["/hooks"]) != 1 || f.tokens[1] != "rotated-hook-value" {
		t.Fatalf("update: %d %q %v", code, out, f.hooks)
	}

	// Project webhook fallback, token from a file, path with a slash.
	tf := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(tf, []byte("admintok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run("", "-project", "acme/app", "-token-file", tf, "-url", "https://s.example/hooks/gitlab")
	if code != 0 || !strings.Contains(out, "webhook of project acme/app 2 -> https://s.example/hooks/gitlab (push=true tag_push=true repository_update=false ssl_verify=true)") {
		t.Fatalf("project hook: %d %q %q", code, out, errOut)
	}
	if len(f.hooks["/projects/acme%2Fapp/hooks"]) != 1 {
		t.Fatalf("project hooks = %v", f.hooks)
	}

	// Delete.
	if code, out, _ = run("admintok", "-delete"); code != 0 || !strings.Contains(out, "deleted system hook 1") || len(f.hooks["/hooks"]) != 0 {
		t.Fatalf("delete: %d %q", code, out)
	}
	if code, out, _ = run("admintok", "-delete"); code != 0 || !strings.Contains(out, "no system hook") {
		t.Fatalf("delete again: %d %q", code, out)
	}

	// Errors: no token, no secret, wrong token.
	if code, _, errOut = run(""); code != 2 || !strings.Contains(errOut, "no GitLab token") {
		t.Fatalf("no token: %d %q", code, errOut)
	}
	if code, _, errOut = run("wrong"); code != 1 || strings.Contains(errOut, "wrong") {
		t.Fatalf("bad token: %d %q (must not echo the token)", code, errOut)
	}
	t.Setenv("GITLAB_HOOK_SECRET", "")
	if code, _, errOut = run("admintok"); code != 2 || !strings.Contains(errOut, "GITLAB_HOOK_SECRET") {
		t.Fatalf("no secret: %d %q", code, errOut)
	}
}

func TestCheckHookSecret(t *testing.T) {
	for secret, ok := range map[string]bool{"": true, "short": false, "0123456789abcde": false, "0123456789abcdef": true} {
		if err := checkHookSecret(secret); (err == nil) != ok {
			t.Errorf("checkHookSecret(%q) = %v", secret, err)
		}
	}
}
