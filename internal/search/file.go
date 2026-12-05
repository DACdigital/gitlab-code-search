package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/sourcegraph/zoekt/languages"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

// MaxFileBytes is the most file content /app/api/file returns; longer files are truncated.
const MaxFileBytes = 1 << 20

// ErrNotFound: the project, ref or file does not exist, or the user may not read it. Both
// cases look the same, so the API never reveals that a private project exists.
var ErrNotFound = errors.New("not found")

// ErrUnauthenticated: GitLab rejected the user's token while reading the file.
var ErrUnauthenticated = errors.New("unauthenticated")

// Files reads single files from GitLab as the user (ADR-5 item 5).
type Files struct {
	GitLabInternalURL string // server-to-server (GITLAB_INTERNAL_URL)
	GitLabURL         string // browser-facing, for links (GITLAB_URL)
	HTTPClient        *http.Client
}

// FileRequest selects a file. Project is a numeric ID or path_with_namespace; empty Ref means
// the default branch.
type FileRequest struct {
	Project string
	Path    string
	Ref     string
}

// File is the /app/api/file response (schema File in docs/openapi.yaml).
type File struct {
	ProjectID int    `json:"project_id"`
	Repo      string `json:"repo"`
	Path      string `json:"path"`
	Ref       string `json:"ref"`
	Language  string `json:"language,omitempty"`
	URL       string `json:"url"`
	Size      int    `json:"size"`      // bytes of content returned
	Truncated bool   `json:"truncated"` // the file is longer than MaxFileBytes
	Binary    bool   `json:"binary"`    // content is omitted for binary files
	Content   string `json:"content"`
}

// Validate checks the request.
func (r *FileRequest) Validate() error {
	r.Project = strings.Trim(strings.TrimSpace(r.Project), "/")
	r.Path = strings.TrimPrefix(r.Path, "/")
	r.Ref = strings.TrimSpace(r.Ref)
	switch {
	case r.Project == "":
		return invalid("project is required")
	case r.Path == "" || strings.HasSuffix(r.Path, "/"):
		return invalid("path is required and must name a file")
	case len(r.Path) > 4096 || len(r.Ref) > 1024 || len(r.Project) > 1024:
		return invalid("parameter too long")
	case !utf8.ValidString(r.Path) || strings.ContainsRune(r.Path, 0):
		return invalid("path is not valid")
	}
	for _, seg := range strings.Split(r.Path, "/") {
		if seg == ".." || seg == "." || seg == "" {
			return invalid("path must be a clean relative path")
		}
	}
	return nil
}

// Get returns the file if the user (acc, token) may read it.
func (f *Files) Get(ctx context.Context, acc *authz.Access, token string, req FileRequest) (*File, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	c, err := gitlab.NewUser(f.GitLabInternalURL, token, f.HTTPClient)
	if err != nil {
		return nil, err
	}
	var proj authz.Project
	if acc.Admin {
		// Admins are not limited to a list; GitLab resolves (and authorizes) the project.
		p, err := c.GetProject(ctx, req.Project)
		if err != nil {
			return nil, f.classify(err)
		}
		proj = authz.Project{ID: p.ID, Path: p.PathWithNamespace, DefaultBranch: p.DefaultBranch}
	} else {
		p, ok := acc.Lookup(req.Project)
		if !ok {
			return nil, ErrNotFound // not in R(user): same answer as a missing project
		}
		proj = p
	}
	ref := req.Ref
	if ref == "" {
		ref = proj.DefaultBranch
	}
	// GitLab checks the user's permission a second time here.
	data, truncated, err := c.RawFile(ctx, proj.ID, req.Path, ref, MaxFileBytes)
	if err != nil {
		return nil, f.classify(err)
	}
	out := &File{
		ProjectID: proj.ID,
		Repo:      proj.Path,
		Path:      req.Path,
		Ref:       ref,
		URL:       BlobURL(f.GitLabURL, proj.Path, ref, req.Path),
		Size:      len(data),
		Truncated: truncated,
	}
	if isBinary(data, truncated) {
		out.Binary = true
	} else {
		if truncated {
			data = trimPartialRune(data)
			out.Size = len(data)
		}
		out.Content = string(data)
		if langs := languages.GetLanguagesFromContent(path.Base(req.Path), data); len(langs) > 0 {
			out.Language = langs[0]
		}
	}
	return out, nil
}

// isBinary: a NUL byte in the first 8 KiB (git's heuristic), or invalid UTF-8.
func isBinary(data []byte, truncated bool) bool {
	if bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
		return true
	}
	if truncated {
		data = trimPartialRune(data)
	}
	return !utf8.Valid(data)
}

// trimPartialRune drops an incomplete UTF-8 sequence (at most 3 bytes) that a cut left at
// the end of data.
func trimPartialRune(data []byte) []byte {
	for i := 0; i < 3 && len(data) > 0 && !utf8.Valid(data); i++ {
		data = data[:len(data)-1]
	}
	return data
}

func (f *Files) classify(err error) error {
	switch {
	case errors.Is(err, gitlab.ErrNotFound), errors.Is(err, gitlab.ErrForbidden):
		return ErrNotFound
	case errors.Is(err, gitlab.ErrUnauthorized):
		return ErrUnauthenticated
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}
