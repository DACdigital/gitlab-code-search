package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// git runs git in dir with an isolated config; the test fails on error.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(gitEnv(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeRepo creates a git repo with the given files committed on master and returns its
// file:// URL. The repo serves partial clones, like GitLab.
func makeRepo(t *testing.T, files map[string]string, symlink bool) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}
	dir := t.TempDir()
	git(t, dir, "init", "--quiet", "--initial-branch=master")
	git(t, dir, "config", "uploadpack.allowFilter", "true")
	if len(files) == 0 {
		return "file://" + dir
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
	git(t, dir, "add", ".")
	git(t, dir, "commit", "--quiet", "-m", "init")
	return "file://" + dir
}

// walk returns path → content (or size, for files over sizeMax) of every file of snap.
func walk(t *testing.T, snap *Snapshot, sizeMax int) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := snap.Walk(func(f File) error {
		if f.Size > int64(sizeMax) {
			if _, err := f.Read(); err == nil {
				t.Errorf("%s: a filtered-out blob was readable", f.Path)
			}
			got[f.Path] = "too large"
			return nil
		}
		b, err := f.Read()
		if err != nil {
			return err
		}
		if int64(len(b)) != f.Size {
			t.Errorf("%s: size %d, read %d", f.Path, f.Size, len(b))
		}
		got[f.Path] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestGitFetcherWalksRegularFiles(t *testing.T) {
	url := makeRepo(t, map[string]string{"README.md": "MARKER\n", "go/a.go": "package a\n", "run.sh": "#!/bin/sh\n"}, true)
	f := gitFetcher{cloneDir: t.TempDir(), sizeMax: 1 << 20}
	snap, err := f.Fetch(context.Background(), url, "master")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if len(snap.SHA) != 40 {
		t.Fatalf("sha %q", snap.SHA)
	}
	got := walk(t, snap, f.sizeMax)
	want := []string{"README.md", "go/a.go", "run.sh"} // link.md (symlink) skipped
	if strings.Join(keys(got), ",") != strings.Join(want, ",") {
		t.Fatalf("files %v, want %v", keys(got), want)
	}
	if got["README.md"] != "MARKER\n" || got["go/a.go"] != "package a\n" {
		t.Fatalf("contents %q", got)
	}
}

// Blobs over sizeMax stay on the server: they are listed (name-only entries) but not in the
// clone. A file of exactly sizeMax is still fetched.
func TestGitFetcherFiltersLargeBlobs(t *testing.T) {
	url := makeRepo(t, map[string]string{
		"small.txt": "0123456789",                     // 10 bytes = sizeMax
		"big.bin":   strings.Repeat("x", 4096) + "\n", // over sizeMax
	}, false)
	f := gitFetcher{cloneDir: t.TempDir(), sizeMax: 10}
	snap, err := f.Fetch(context.Background(), url, "master")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	got := walk(t, snap, f.sizeMax)
	if got["small.txt"] != "0123456789" || got["big.bin"] != "too large" || len(got) != 2 {
		t.Fatalf("files %q", got)
	}
	entries, _ := os.ReadDir(f.cloneDir)
	clone := filepath.Join(f.cloneDir, entries[0].Name())
	if objs := git(t, clone, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectsize)"); strings.Contains(objs, "blob 4097") {
		t.Fatalf("large blob was fetched:\n%s", objs)
	}
}

func TestGitFetcherEmptyRepo(t *testing.T) {
	url := makeRepo(t, nil, false)
	_, err := gitFetcher{cloneDir: t.TempDir()}.Fetch(context.Background(), url, "master")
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

// The clone lives on disk while the snapshot is in use and is gone after Close, also when the
// fetch fails.
func TestGitFetcherCloneDir(t *testing.T) {
	src := makeRepo(t, map[string]string{"README.md": "MARKER\n"}, false)
	cloneDir := t.TempDir()
	f := gitFetcher{cloneDir: cloneDir, sizeMax: 1 << 20}
	snap, err := f.Fetch(context.Background(), src, "master")
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(cloneDir); len(entries) != 1 {
		t.Fatalf("clone dir entries %d, want 1", len(entries))
	}
	if got := walk(t, snap, f.sizeMax); len(got) != 1 || got["README.md"] != "MARKER\n" {
		t.Fatalf("files %q", got)
	}
	snap.Close()
	if entries, _ := os.ReadDir(cloneDir); len(entries) != 0 {
		t.Fatalf("clone dir not cleaned: %d entries", len(entries))
	}

	empty := makeRepo(t, nil, false)
	if _, err := f.Fetch(context.Background(), empty, "master"); !errors.Is(err, errEmptyRepo) {
		t.Fatalf("want errEmptyRepo, got %v", err)
	}
	if _, err := f.Fetch(context.Background(), src, "no-such-branch"); err == nil {
		t.Fatal("fetch of a missing branch succeeded")
	}
	if entries, _ := os.ReadDir(cloneDir); len(entries) != 0 {
		t.Fatalf("clone dir not cleaned after a failed clone: %d entries", len(entries))
	}
}

// A walk stopped by fn's error returns it and leaves no git process behind.
func TestGitFetcherWalkStops(t *testing.T) {
	url := makeRepo(t, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c"}, false)
	f := gitFetcher{cloneDir: t.TempDir(), sizeMax: 1 << 20}
	snap, err := f.Fetch(context.Background(), url, "master")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	stop := errors.New("stop")
	n := 0
	err = snap.Walk(func(file File) error {
		if _, err := file.Read(); err != nil {
			return err
		}
		n++
		return stop
	})
	if !errors.Is(err, stop) || n != 1 {
		t.Fatalf("err %v after %d files", err, n)
	}
}
