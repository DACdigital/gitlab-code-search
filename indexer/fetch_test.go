package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
)

// The default file:// transport shells out to git-upload-pack; serve it in-process instead so
// the test needs no git binary (the production path is HTTP).
func init() {
	client.InstallProtocol("file", server.NewClient(server.DefaultLoader))
}

// makeRepo creates a non-bare git repo with the given files committed on master.
func makeRepo(t *testing.T, files map[string]string, symlink bool) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		return filepath.Join(dir, ".git")
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	for p, c := range files {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if filepath.Ext(p) == ".sh" {
			mode = 0o755
		}
		if err := os.WriteFile(full, []byte(c), mode); err != nil {
			t.Fatal(err)
		}
	}
	if symlink {
		if err := os.Symlink("README.md", filepath.Join(dir, "link.md")); err != nil {
			t.Fatal(err)
		}
	}
	if err := wt.AddGlob("."); err != nil {
		t.Fatal(err)
	}
	sig := &object.Signature{Name: "t", Email: "t@example.invalid", When: time.Unix(0, 0)}
	if _, err := wt.Commit("init", &git.CommitOptions{Author: sig, Committer: sig}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, ".git")
}

func TestGitFetcherWalksRegularFiles(t *testing.T) {
	dir := makeRepo(t, map[string]string{"README.md": "MARKER\n", "go/a.go": "package a\n", "run.sh": "#!/bin/sh\n"}, true)
	snap, err := gitFetcher{noShallow: true}.Fetch(context.Background(), "file://"+dir, "master")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.SHA) != 40 {
		t.Fatalf("sha %q", snap.SHA)
	}
	var got []string
	err = snap.Walk(func(f File) error {
		b, err := f.Read()
		if err != nil {
			return err
		}
		if int64(len(b)) != f.Size {
			t.Errorf("%s: size %d, read %d", f.Path, f.Size, len(b))
		}
		got = append(got, f.Path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	want := []string{"README.md", "go/a.go", "run.sh"} // link.md (symlink) skipped
	if len(got) != len(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("files %v, want %v", got, want)
		}
	}
}

func TestGitFetcherEmptyRepo(t *testing.T) {
	dir := makeRepo(t, nil, false)
	_, err := gitFetcher{noShallow: true}.Fetch(context.Background(), "file://"+dir, "master")
	if !errors.Is(err, errEmptyRepo) {
		t.Fatalf("want errEmptyRepo, got %v", err)
	}
}

func TestScrub(t *testing.T) {
	err := scrub(errors.New("auth failed for glpat-SECRET at host"), "glpat-SECRET")
	if err.Error() != "auth failed for [REDACTED] at host" {
		t.Fatal(err)
	}
}

// With cloneDir the clone lives on disk while the snapshot is in use and is gone after Close,
// also when the clone fails.
func TestGitFetcherCloneDir(t *testing.T) {
	src := makeRepo(t, map[string]string{"README.md": "MARKER\n"}, true)
	cloneDir := t.TempDir()
	f := gitFetcher{cloneDir: cloneDir, noShallow: true}
	snap, err := f.Fetch(context.Background(), "file://"+src, "master")
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(cloneDir); len(entries) != 1 {
		t.Fatalf("clone dir entries %d, want 1", len(entries))
	}
	var got []string
	if err := snap.Walk(func(f File) error {
		b, err := f.Read()
		if err != nil {
			return err
		}
		got = append(got, f.Path+":"+string(b))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "README.md:MARKER\n" {
		t.Fatalf("files %v", got)
	}
	snap.Close()
	if entries, _ := os.ReadDir(cloneDir); len(entries) != 0 {
		t.Fatalf("clone dir not cleaned: %d entries", len(entries))
	}

	empty := makeRepo(t, nil, false)
	if _, err := f.Fetch(context.Background(), "file://"+empty, "master"); !errors.Is(err, errEmptyRepo) {
		t.Fatalf("want errEmptyRepo, got %v", err)
	}
	if entries, _ := os.ReadDir(cloneDir); len(entries) != 0 {
		t.Fatalf("clone dir not cleaned after a failed clone: %d entries", len(entries))
	}
}
