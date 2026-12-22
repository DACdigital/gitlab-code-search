package main

// MCP tools search_code and get_file (GIT-13). Permission model: ADR-5 in
// docs/architecture.md. The tools call internal/authz and internal/search exactly like the
// API's /app/api/search and /app/api/file handlers; there is no MCP-specific permission logic.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
	"github.com/DACdigital/gitlab-code-search/internal/search"
)

const (
	serverName    = "gitlab-code-search"
	serverVersion = "0.1.0"
	tokenKey      = "gitlab_token" // auth.TokenInfo.Extra key of the caller's GitLab token
	// maxRequestBody caps POST /mcp bodies (the SDK default is 4 MiB).
	maxRequestBody = 1 << 20
)

// tools holds what both tools need. One instance serves every user: the user is identified
// per call, by the bearer token (HTTP) or by stdioToken (stdio).
type tools struct {
	authz  *authz.Resolver
	search *search.Service
	files  *search.Files
	limit  *search.Limiter // concurrent search_code calls per token
	log    *slog.Logger
	// stdioToken is GITLAB_TOKEN in stdio mode; always empty in HTTP mode.
	stdioToken string
}

// errAuth is returned to the client when GitLab rejects the token during a call.
var errAuth = errors.New("authentication failed: GitLab rejected the token (invalid, expired, revoked, or the user is blocked)")

// ---- tool inputs ---------------------------------------------------------------------

type searchInput struct {
	Query         string   `json:"query" jsonschema:"Text to search for in file contents. Literal text by default (special characters have no meaning); an RE2 regular expression when regex is true. Max 1000 bytes."`
	Regex         bool     `json:"regex,omitempty" jsonschema:"Treat query (and path) as RE2 regular expressions. Default false."`
	CaseSensitive bool     `json:"case_sensitive,omitempty" jsonschema:"Match case exactly. Default false (case-insensitive)."`
	Repo          []string `json:"repo,omitempty" jsonschema:"Only search these projects, by full path with namespace (e.g. acme/backend), exact and case-insensitive. Several values are OR-combined. Max 20."`
	Language      []string `json:"language,omitempty" jsonschema:"Only search files in these languages, by name or alias (e.g. Go, python, TypeScript). Several values are OR-combined. Max 20."`
	Path          []string `json:"path,omitempty" jsonschema:"Only search files whose path contains this substring (an RE2 regex when regex is true), e.g. src/ or _test.go. Several values are OR-combined. Max 20."`
	Limit         int      `json:"limit,omitempty" jsonschema:"Files per page, 1 to 100. Default 20. Each file lists up to 20 matching lines."`
	Page          int      `json:"page,omitempty" jsonschema:"1-based page number. Default 1. Use the next page while has_more is true."`
}

type fileInput struct {
	Project string `json:"project" jsonschema:"Project as numeric ID or full path with namespace (e.g. acme/backend), as returned in project_id or repo by search_code."`
	Path    string `json:"path" jsonschema:"File path inside the repository, relative to its root (e.g. src/main.go)."`
	Ref     string `json:"ref,omitempty" jsonschema:"Branch, tag or commit SHA. Default: the project's default branch."`
}

const searchDescription = `Search source code in the GitLab projects the authenticated user can read.

Returns matching files ranked by relevance, each with its project (repo, project_id), path, branch, commit, a GitLab link and up to 20 matching lines (line number, snippet, link). Only projects where the user may read code (GitLab Reporter or higher, or public/internal projects with readable repositories) are searched; results from other projects are never returned.

Literal search by default; set regex=true for RE2 regular expressions. Narrow with repo, language and path. Paginate with page and limit while has_more is true. Use get_file to read a whole file from a result.`

const fileDescription = `Read one file from a GitLab repository the authenticated user can read.

Returns the file content (up to 1 MiB; truncated=true when longer, binary=true and no content for binary files), its language, ref and a GitLab link. A project, ref or file that does not exist and one the user may not read give the same "not found" error.`

// newServer returns an MCP server with both tools.
func (t *tools) newServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: serverName, Title: "GitLab Code Search", Version: serverVersion}, &mcp.ServerOptions{
		Instructions: "Permission-aware code search over a GitLab instance. Use search_code to find code, then get_file to read a file. Results only include projects the user's GitLab token can read.",
	})
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	mcp.AddTool(s, &mcp.Tool{Name: "search_code", Title: "Search code", Description: searchDescription, Annotations: readOnly}, t.searchCode)
	mcp.AddTool(s, &mcp.Tool{Name: "get_file", Title: "Get file", Description: fileDescription, Annotations: readOnly}, t.getFile)
	return s
}

func ptr[T any](v T) *T { return &v }

// ---- tool handlers -----------------------------------------------------------------

func (t *tools) searchCode(ctx context.Context, req *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, *search.Response, error) {
	if in.Page < 0 {
		return nil, nil, errors.New("invalid request: page must be 1 or more")
	}
	if in.Limit < 0 {
		return nil, nil, fmt.Errorf("invalid request: limit must be between 1 and %d", search.MaxPerPage)
	}
	token, acc, err := t.caller(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	release, ok := t.limit.Acquire(token)
	if !ok {
		return nil, nil, t.toolError(search.ErrBusy)
	}
	defer release()
	sr := search.Request{
		Query:         in.Query,
		Regex:         in.Regex,
		CaseSensitive: in.CaseSensitive,
		Repos:         nonEmpty(in.Repo),
		Langs:         nonEmpty(in.Language),
		Paths:         nonEmpty(in.Path),
		Page:          in.Page,
		PerPage:       in.Limit,
	}
	res, err := t.search.Search(ctx, acc, sr)
	if err != nil {
		return nil, nil, t.toolError(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: renderSearch(res)}}}, res, nil
}

func (t *tools) getFile(ctx context.Context, req *mcp.CallToolRequest, in fileInput) (*mcp.CallToolResult, *search.File, error) {
	token, acc, err := t.caller(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	f, err := t.files.Get(ctx, acc, token, search.FileRequest{Project: in.Project, Path: in.Path, Ref: in.Ref})
	if errors.Is(err, search.ErrUnauthenticated) {
		t.authz.Forget(token)
		return nil, nil, errAuth
	}
	if err != nil {
		return nil, nil, t.toolError(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: renderFile(f)}}}, f, nil
}

// caller returns the GitLab token of this call and the user's readable-project set.
func (t *tools) caller(ctx context.Context, req *mcp.CallToolRequest) (string, *authz.Access, error) {
	token := t.stdioToken
	if req != nil && req.Extra != nil && req.Extra.TokenInfo != nil {
		token, _ = req.Extra.TokenInfo.Extra[tokenKey].(string)
	}
	if token == "" {
		return "", nil, errAuth
	}
	acc, err := t.authz.Resolve(ctx, token)
	switch {
	case errors.Is(err, authz.ErrUnauthenticated):
		t.authz.Forget(token)
		return "", nil, errAuth
	case err != nil:
		t.log.Warn("authz: resolve failed", "err", err)
		return "", nil, errors.New("GitLab is unavailable, try again later")
	}
	return token, acc, nil
}

// toolError maps service errors to messages for the client, like the API's fail(). Request
// errors keep their message; internal details are logged, not returned.
func (t *tools) toolError(err error) error {
	switch {
	case errors.Is(err, search.ErrInvalid):
		return err // "invalid request: ..."
	case errors.Is(err, search.ErrNotFound):
		return errors.New("not found: the project, ref or file does not exist, or you may not read it")
	case errors.Is(err, search.ErrBusy):
		return search.ErrBusy
	case errors.Is(err, search.ErrTooLarge):
		t.log.Warn("search: reply too large", "err", err)
		return search.ErrTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		t.log.Warn("search: timeout", "err", err)
		return errors.New("search timed out; narrow the query")
	case errors.Is(err, search.ErrUnavailable):
		t.log.Warn("search: backend unavailable", "err", err)
		return errors.New("search is unavailable, try again later")
	}
	t.log.Error("search: internal error", "err", err)
	return errors.New("internal error")
}

func nonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---- text content -------------------------------------------------------------------

// renderSearch is the human/LLM-readable form of a result page; structuredContent carries
// the full JSON (schema SearchResponse in docs/openapi.yaml).
func renderSearch(r *search.Response) string {
	var b strings.Builder
	if len(r.Results) == 0 {
		b.WriteString("No matches.")
		if r.Page > 1 {
			fmt.Fprintf(&b, " (page %d)", r.Page)
		}
		return b.String()
	}
	fmt.Fprintf(&b, "Page %d: %d file(s)", r.Page, len(r.Results))
	if r.HasMore {
		fmt.Fprintf(&b, ", more on page %d", r.Page+1)
	}
	if r.Stats.Truncated {
		b.WriteString(" (search stopped early at its limits; narrow the query for complete results)")
	}
	b.WriteString("\n")
	for _, f := range r.Results {
		fmt.Fprintf(&b, "\n%s:%s (project_id %d, %s", f.Repo, f.Path, f.ProjectID, f.Branch)
		if f.Commit != "" {
			fmt.Fprintf(&b, "@%.12s", f.Commit)
		}
		fmt.Fprintf(&b, ") %s\n", f.URL)
		for _, m := range f.Matches {
			fmt.Fprintf(&b, "  %d: %s\n", m.Line, m.Snippet)
		}
		if extra := f.MatchCount - len(f.Matches); extra > 0 {
			fmt.Fprintf(&b, "  … %d more matching line(s)\n", extra)
		}
	}
	return b.String()
}

func renderFile(f *search.File) string {
	head := fmt.Sprintf("%s:%s @ %s (%d bytes) %s", f.Repo, f.Path, f.Ref, f.Size, f.URL)
	switch {
	case f.Binary:
		return head + "\nBinary file; content omitted."
	case f.Truncated:
		return head + fmt.Sprintf("\nTruncated to the first %d bytes.\n\n", search.MaxFileBytes) + f.Content
	}
	return head + "\n\n" + f.Content
}

// ---- HTTP transport ----------------------------------------------------------------

// httpHandler serves MCP over streamable HTTP at /mcp. Every request must carry
// "Authorization: Bearer <GitLab PAT or OAuth token>"; the token is checked against GitLab
// (through the authz cache) before the MCP layer sees the request. Stateless: no MCP session
// outlives a request, so a token is never bound to a session another token could reuse.
func (t *tools) httpHandler() http.Handler {
	server := t.newServer()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		Logger:       t.log,
		// One JSON-RPC message; tool arguments are small (a query of at most 1000 bytes and
		// short filters). Larger bodies get 413 before they are read into memory.
		MaxRequestBodyBytes: maxRequestBody,
	})
	bearer := auth.RequireBearerToken(t.verify, &auth.RequireBearerTokenOptions{
		// GitLab PATs and OAuth tokens are opaque: the expiry is GitLab's to enforce, and it
		// does so on every Resolve after the cache TTL.
		AllowMissingExpiration: true,
	})(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Ask GitLab once here so that an outage is a 503 (the middleware would answer 500)
		// and a rejected token is not checked twice; failures are not cached by authz.
		if tok, ok := bearerToken(r); ok {
			_, err := t.authz.Resolve(r.Context(), tok)
			switch {
			case errors.Is(err, authz.ErrUnauthenticated):
				t.authz.Forget(tok)
				w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				httpx.Error(w, http.StatusUnauthorized, "invalid token: GitLab rejected the token")
				return
			case err != nil:
				t.log.Warn("authz: resolve failed", "err", err)
				httpx.Error(w, http.StatusServiceUnavailable, "gitlab unavailable")
				return
			}
		} else {
			// RFC 6750 §3 and docs/mcp.md: a 401 without credentials still names the scheme
			// (the SDK middleware sends none). Found by the e2e suite (GIT-18).
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		// The token is now cached: verify (inside the middleware) does not call GitLab again.
		bearer.ServeHTTP(w, r)
	})
}

// verify is the auth.TokenVerifier: the token is valid when GitLab accepts it (authz.Resolve).
func (t *tools) verify(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	acc, err := t.authz.Resolve(ctx, token)
	switch {
	case errors.Is(err, authz.ErrUnauthenticated):
		t.authz.Forget(token)
		return nil, fmt.Errorf("%w: GitLab rejected the token", auth.ErrInvalidToken)
	case err != nil:
		return nil, errors.New("gitlab unavailable")
	}
	return &auth.TokenInfo{
		UserID: strconv.Itoa(acc.UserID),
		Extra:  map[string]any{tokenKey: token},
	}, nil
}

func bearerToken(r *http.Request) (string, bool) {
	f := strings.Fields(r.Header.Get("Authorization"))
	if len(f) != 2 || !strings.EqualFold(f[0], "bearer") {
		return "", false
	}
	return f[1], true
}
