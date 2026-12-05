package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/memory"
)

// errEmptyRepo means the branch has no commits (or the repository is empty).
var errEmptyRepo = errors.New("repository is empty")

// File is one blob of a snapshot. Read is only called for files the indexer keeps.
type File struct {
	Path string
	Size int64
	Read func() ([]byte, error)
}

// Snapshot is the content of one branch at one commit.
type Snapshot struct {
	SHA string
	// Walk calls fn for every regular file (symlinks and submodules are skipped).
	Walk func(fn func(File) error) error
	// Close releases the snapshot's storage (the on-disk clone). Nil when there is nothing to release.
	Close func()
}

// Fetcher produces a snapshot of a project's branch.
type Fetcher interface {
	Fetch(ctx context.Context, cloneURL, branch string) (*Snapshot, error)
}

// gitFetcher clones the branch tip (depth 1) with go-git; no git binary is needed. The token
// travels as HTTP basic auth (a header), never in the URL (ADR-6).
//
// With cloneDir set, each clone goes to its own temporary directory under cloneDir and is
// removed by Snapshot.Close; only a bounded object cache stays in memory. A whole clone in
// memory needs several times the packed repository size, and a 1 GB repository got the
// indexer OOM-killed at a 2 GiB limit. Without cloneDir (tests) the clone stays in memory.
type gitFetcher struct {
	token     string
	cloneDir  string
	noShallow bool // tests only: go-git's in-process server cannot serve shallow clones
}

// cloneCacheSize bounds the go-git object cache of an on-disk clone.
const cloneCacheSize = 64 * cache.MiByte

func (g gitFetcher) Fetch(ctx context.Context, cloneURL, branch string) (*Snapshot, error) {
	opts := &git.CloneOptions{
		URL:           cloneURL,
		ReferenceName: plumbing.NewBranchReferenceName(branch),
		SingleBranch:  true,
		Depth:         1,
		Tags:          git.NoTags,
	}
	if g.noShallow {
		opts.Depth = 0
	}
	if g.token != "" {
		opts.Auth = &githttp.BasicAuth{Username: "oauth2", Password: g.token}
	}
	var st storage.Storer = memory.NewStorage()
	release := func() {}
	if g.cloneDir != "" {
		dir, err := os.MkdirTemp(g.cloneDir, "clone-")
		if err != nil {
			return nil, fmt.Errorf("clone dir: %w", err)
		}
		release = func() { _ = os.RemoveAll(dir) }
		st = filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRU(cloneCacheSize))
	}
	snap, err := g.snapshot(ctx, st, opts, branch)
	if err != nil {
		release()
		return nil, err
	}
	snap.Close = release
	return snap, nil
}

func (g gitFetcher) snapshot(ctx context.Context, st storage.Storer, opts *git.CloneOptions, branch string) (*Snapshot, error) {
	repo, err := git.CloneContext(ctx, st, nil, opts)
	if err != nil {
		if errors.Is(err, transport.ErrEmptyRemoteRepository) {
			return nil, errEmptyRepo
		}
		return nil, fmt.Errorf("clone: %w", scrub(err, g.token))
	}
	ref, err := repo.Reference(plumbing.NewBranchReferenceName(branch), true)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", branch, err)
	}
	commit, err := repo.CommitObject(ref.Hash())
	if err != nil {
		return nil, fmt.Errorf("commit %s: %w", ref.Hash(), err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("tree: %w", err)
	}
	return &Snapshot{SHA: ref.Hash().String(), Walk: func(fn func(File) error) error {
		return tree.Files().ForEach(func(f *object.File) error {
			if f.Mode != filemode.Regular && f.Mode != filemode.Executable && f.Mode != filemode.Deprecated {
				return nil // symlinks; submodules never show up as files
			}
			blob := f.Blob
			return fn(File{Path: f.Name, Size: f.Size, Read: func() ([]byte, error) {
				r, err := blob.Reader()
				if err != nil {
					return nil, err
				}
				defer r.Close()
				return io.ReadAll(r)
			}})
		})
	}}, nil
}

// scrub removes the token from an error message, defensively.
func scrub(err error, token string) error {
	if token == "" || !strings.Contains(err.Error(), token) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "[REDACTED]"))
}
