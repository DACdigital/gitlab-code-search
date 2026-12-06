package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// errEmptyRepo means the branch has no commits (or the repository is empty).
var errEmptyRepo = errors.New("repository is empty")

// File is one blob of a snapshot. Read is only called for files the indexer keeps.
type File struct {
	Path string
	// Size is the blob size. For a blob the server filtered out it is sizeMax+1, a lower bound.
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

// gitFetcher fetches the branch tip (depth 1) with the git binary into a bare repository in its
// own temporary directory under cloneDir (os.TempDir when empty), removed by Snapshot.Close.
//
// The fetch is a partial clone: --filter=blob:limit leaves every blob over sizeMax on the
// server, because the indexer keeps such files as name-only entries anyway. Large binaries
// (images, archives, models) are never downloaded, and memory does not grow with them. go-git,
// used before, inflated every object of the pack in memory while indexing it, and two
// repositories with ~1 GB of large blobs OOM-killed the indexer at its 2 GiB limit.
//
// The token travels as an HTTP basic auth header (http.extraHeader in the environment), never
// in the URL or the command line (ADR-6), and redirects are not followed.
type gitFetcher struct {
	token    string
	cloneDir string
	sizeMax  int
}

// gitEnv is the environment of every git command: no system or global config, no prompts and
// no lazy fetch of filtered-out blobs. Extra config goes in as GIT_CONFIG_KEY_n/VALUE_n.
func gitEnv(config ...string) []string {
	env := []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_LAZY_FETCH=1"}
	for _, kv := range os.Environ() {
		// Keep PATH, HOME, TMPDIR and the like; drop the caller's git settings.
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(config)/2))
	for i := 0; i+1 < len(config); i += 2 {
		n := strconv.Itoa(i / 2)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+config[i], "GIT_CONFIG_VALUE_"+n+"="+config[i+1])
	}
	return env
}

func (g gitFetcher) Fetch(ctx context.Context, cloneURL, branch string) (*Snapshot, error) {
	dir, err := os.MkdirTemp(g.cloneDir, "clone-")
	if err != nil {
		return nil, fmt.Errorf("clone dir: %w", err)
	}
	release := func() { _ = os.RemoveAll(dir) }
	snap, err := g.snapshot(ctx, dir, cloneURL, branch)
	if err != nil {
		release()
		return nil, err
	}
	snap.Close = release
	return snap, nil
}

// run runs git in dir and returns its stdout; the error carries git's stderr.
func (g gitFetcher) run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, scrub(fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String())), g.token)
	}
	return stdout.Bytes(), nil
}

func (g gitFetcher) snapshot(ctx context.Context, dir, cloneURL, branch string) (*Snapshot, error) {
	env := gitEnv()
	if _, err := g.run(ctx, dir, env, "init", "--quiet", "--bare"); err != nil {
		return nil, err
	}
	config := []string{"http.followRedirects", "false", "gc.auto", "0"}
	if g.token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("oauth2:" + g.token))
		config = append(config, "http.extraHeader", "Authorization: Basic "+basic)
	}
	ref := "refs/heads/" + branch
	args := []string{"fetch", "--quiet", "--no-tags", "--depth=1"}
	if g.sizeMax > 0 {
		// blob:limit=n omits blobs of n bytes or more; files of exactly sizeMax are still indexed.
		args = append(args, "--filter=blob:limit="+strconv.Itoa(g.sizeMax+1))
	}
	args = append(args, "--", cloneURL, "+"+ref+":"+ref)
	if _, err := g.run(ctx, dir, gitEnv(config...), args...); err != nil {
		// The syncer only fetches a branch the API reported, so a missing ref means the
		// repository is empty (or the branch went away in between).
		if strings.Contains(err.Error(), "couldn't find remote ref") {
			return nil, errEmptyRepo
		}
		return nil, fmt.Errorf("clone: %w", err)
	}
	out, err := g.run(ctx, dir, env, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", branch, err)
	}
	sha := strings.TrimSpace(string(out))

	// Sizes of the blobs that were fetched; a blob of the tree missing here was filtered out.
	out, err = g.run(ctx, dir, env, "cat-file", "--batch-all-objects", "--unordered",
		"--batch-check=%(objecttype) %(objectname) %(objectsize)")
	if err != nil {
		return nil, fmt.Errorf("list objects: %w", err)
	}
	sizes := map[string]int64{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[0] != "blob" {
			continue
		}
		n, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("list objects: %q", line)
		}
		sizes[f[1]] = n
	}

	return &Snapshot{SHA: sha, Walk: func(fn func(File) error) error {
		return g.walk(ctx, dir, env, sha, sizes, fn)
	}}, nil
}

// walk lists the tree of sha and calls fn for every regular file. Contents are read from one
// `git cat-file --batch` process, started on the first Read.
func (g gitFetcher) walk(ctx context.Context, dir string, env []string, sha string, sizes map[string]int64, fn func(File) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ls := exec.CommandContext(ctx, "git", "-C", dir, "ls-tree", "-r", "-z", "--full-tree", sha)
	ls.Env = env
	var lsErr bytes.Buffer
	ls.Stderr = &lsErr
	lsOut, err := ls.StdoutPipe()
	if err != nil {
		return err
	}
	if err := ls.Start(); err != nil {
		return fmt.Errorf("git ls-tree: %w", err)
	}
	blobs := &blobReader{ctx: ctx, dir: dir, env: env}
	defer blobs.close()

	walkErr := func() error {
		r := bufio.NewReader(lsOut)
		for {
			entry, err := r.ReadString(0)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			// <mode> SP <type> SP <object> TAB <path> NUL
			meta, path, ok := strings.Cut(strings.TrimSuffix(entry, "\x00"), "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 3 {
				return fmt.Errorf("git ls-tree: unexpected entry %q", entry)
			}
			mode, typ, obj := f[0], f[1], f[2]
			if typ != "blob" || (mode != "100644" && mode != "100755" && mode != "100664") {
				continue // symlinks (120000); submodules are commits, not blobs
			}
			size, fetched := sizes[obj]
			if !fetched {
				size = int64(g.sizeMax) + 1
			}
			err = fn(File{Path: path, Size: size, Read: func() ([]byte, error) {
				if !fetched {
					return nil, fmt.Errorf("blob %s was not fetched (over %d bytes)", obj, g.sizeMax)
				}
				return blobs.read(obj)
			}})
			if err != nil {
				return err
			}
		}
	}()
	if walkErr != nil {
		cancel()
		_ = ls.Wait()
		return walkErr
	}
	if err := ls.Wait(); err != nil {
		return fmt.Errorf("git ls-tree: %w: %s", err, strings.TrimSpace(lsErr.String()))
	}
	return nil
}

// blobReader reads blobs through one long-running `git cat-file --batch`.
type blobReader struct {
	ctx  context.Context
	dir  string
	env  []string
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	err  bytes.Buffer
	dead error
}

func (b *blobReader) start() error {
	b.cmd = exec.CommandContext(b.ctx, "git", "-C", b.dir, "cat-file", "--batch")
	b.cmd.Env = b.env
	b.cmd.Stderr = &b.err
	in, err := b.cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := b.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := b.cmd.Start(); err != nil {
		return fmt.Errorf("git cat-file: %w", err)
	}
	b.in, b.out = in, bufio.NewReader(out)
	return nil
}

func (b *blobReader) read(obj string) ([]byte, error) {
	if b.dead != nil {
		return nil, b.dead
	}
	if b.cmd == nil {
		if err := b.start(); err != nil {
			b.dead = err
			return nil, err
		}
	}
	data, err := b.readOne(obj)
	if err != nil {
		b.dead = fmt.Errorf("git cat-file: %w: %s", err, strings.TrimSpace(b.err.String()))
		return nil, b.dead
	}
	return data, nil
}

// readOne asks for one object: "<object>\n" → "<object> <type> <size>\n<content>\n".
func (b *blobReader) readOne(obj string) ([]byte, error) {
	if _, err := io.WriteString(b.in, obj+"\n"); err != nil {
		return nil, err
	}
	header, err := b.out.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(header)
	if len(f) != 3 || f[0] != obj || f[1] != "blob" {
		return nil, fmt.Errorf("unexpected header %q", strings.TrimSpace(header))
	}
	n, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("unexpected header %q", strings.TrimSpace(header))
	}
	data := make([]byte, n+1) // content and the trailing newline
	if _, err := io.ReadFull(b.out, data); err != nil {
		return nil, err
	}
	return data[:n], nil
}

func (b *blobReader) close() {
	if b.cmd == nil {
		return
	}
	_ = b.in.Close()
	_ = b.cmd.Wait()
}

// scrub removes the token from an error message, defensively.
func scrub(err error, token string) error {
	if token == "" || !strings.Contains(err.Error(), token) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "[REDACTED]"))
}
