package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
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
}

// Fetcher produces a snapshot of a project's branch.
type Fetcher interface {
	Fetch(ctx context.Context, cloneURL, branch string) (*Snapshot, error)
}

// gitFetcher clones the branch tip (depth 1) into memory with go-git. Nothing is written to
// disk and no git binary is needed. The token travels as HTTP basic auth (a header), never in
// the URL (ADR-6).
type gitFetcher struct {
	token     string
	noShallow bool // tests only: go-git's in-process server cannot serve shallow clones
}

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
	repo, err := git.CloneContext(ctx, memory.NewStorage(), nil, opts)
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
