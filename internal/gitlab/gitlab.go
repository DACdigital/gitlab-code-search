// Package gitlab is a minimal GitLab REST v4 client. GIT-9 created it with what the indexer
// needs (project enumeration, branch lookup, current user); GIT-10 added single-project lookup
// and hook management; GIT-11/12 extend it by MR.
//
// All requests go to the server-to-server base URL (GITLAB_INTERNAL_URL, ADR-6). The token is
// sent in the PRIVATE-TOKEN header and never appears in URLs, errors or logs.
package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound is returned when GitLab answers 404.
var ErrNotFound = errors.New("gitlab: not found")

// ErrUnauthorized is returned when GitLab answers 401: the token is invalid, expired or
// revoked, or its user is blocked.
var ErrUnauthorized = errors.New("gitlab: unauthorized (401)")

// ErrForbidden is returned when GitLab answers 403 (for example a token without the scope).
var ErrForbidden = errors.New("gitlab: forbidden (403)")

// Client talks to one GitLab instance with one token.
type Client struct {
	base   *url.URL // e.g. http://192.0.2.10 (no /api/v4)
	token  string
	bearer bool // send "Authorization: Bearer" (OAuth tokens) instead of PRIVATE-TOKEN
	http   *http.Client
}

// New returns a client for baseURL (scheme://host[/relative_root]) and a personal, group,
// project or service token, sent as PRIVATE-TOKEN.
func New(baseURL, token string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("gitlab: invalid base URL %q", baseURL)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	// Never follow redirects: Go forwards the PRIVATE-TOKEN header to any redirect target, so a
	// redirecting GitLab URL could leak the token to another host. GitLab's API does not redirect.
	noRedirect := *hc
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{base: u, token: token, http: &noRedirect}, nil
}

// NewUser returns a client that acts as a signed-in user. The token is sent as
// "Authorization: Bearer", which GitLab accepts for OAuth access tokens and PATs alike (GIT-12).
func NewUser(baseURL, token string, hc *http.Client) (*Client, error) {
	c, err := New(baseURL, token, hc)
	if err != nil {
		return nil, err
	}
	c.bearer = true
	return c, nil
}

// BaseURL returns the base URL without a trailing slash.
func (c *Client) BaseURL() string { return c.base.String() }

// Project holds the project fields the product uses.
type Project struct {
	ID                    int       `json:"id"`
	Name                  string    `json:"name"`
	PathWithNamespace     string    `json:"path_with_namespace"`
	Visibility            string    `json:"visibility"`
	DefaultBranch         string    `json:"default_branch"`
	WebURL                string    `json:"web_url"`
	HTTPURLToRepo         string    `json:"http_url_to_repo"`
	Archived              bool      `json:"archived"`
	EmptyRepo             bool      `json:"empty_repo"`
	RepositoryAccessLevel string    `json:"repository_access_level"`
	MarkedForDeletionOn   *string   `json:"marked_for_deletion_on"`
	LastActivityAt        time.Time `json:"last_activity_at"`
	// Statistics is only filled by ListAllProjects and GetProjectWithStatistics, and only when
	// the token may see statistics (Reporter or higher, or admin); nil otherwise.
	Statistics *ProjectStatistics `json:"statistics,omitempty"`
}

// ProjectStatistics is the subset of a project's statistics the indexer uses.
type ProjectStatistics struct {
	// RepositorySize is the size of the Git repository in bytes, as GitLab last computed it
	// (updated asynchronously after pushes).
	RepositorySize int64 `json:"repository_size"`
}

// User is the subset of GET /user the product uses.
type User struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
	// External users read internal projects only where they are members (GitLab's rule).
	External bool   `json:"external"`
	State    string `json:"state"`
}

// Branch is the subset of a branch the indexer uses.
type Branch struct {
	Name   string `json:"name"`
	Commit struct {
		ID string `json:"id"`
	} `json:"commit"`
}

// CurrentUser returns GET /user for the client's token.
func (c *Client) CurrentUser(ctx context.Context) (*User, error) {
	var u User
	if _, err := c.get(ctx, "/user", nil, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// HasAdminAccess reports whether GitLab grants this token administrator access right now:
// GET /application/statistics needs an admin user, a token with the api or read_api scope and,
// on instances with Admin Mode, an admin-mode session or the admin_mode scope. is_admin from
// GET /user says none of that (it is returned even to a read_user-only token). 403 means no.
func (c *Client) HasAdminAccess(ctx context.Context) (bool, error) {
	var stats map[string]any
	_, err := c.get(ctx, "/application/statistics", nil, &stats)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrForbidden):
		return false, nil
	default:
		return false, err
	}
}

// ListAllProjects returns every project the token can see, with statistics, using keyset
// pagination ordered by id. For an admin token that is every project on the instance, of every
// visibility, including archived ones and ones marked for deletion (callers decide what to do
// with those). It returns an error, and no partial list, if any page fails.
func (c *Client) ListAllProjects(ctx context.Context) ([]Project, error) {
	return c.ListProjects(ctx, url.Values{"statistics": {"true"}})
}

// ListProjects returns every project of GET /projects with the extra filters in filter
// (for example min_access_level=20 or visibility=public), using keyset pagination ordered by
// id. It returns an error, and no partial list, if any page fails.
func (c *Client) ListProjects(ctx context.Context, filter url.Values) ([]Project, error) {
	q := url.Values{
		"pagination": {"keyset"},
		"order_by":   {"id"},
		"sort":       {"asc"},
		"per_page":   {"100"},
	}
	for k, v := range filter {
		q[k] = v
	}
	var all []Project
	for page := 0; ; page++ {
		if page > 100000 {
			return nil, errors.New("gitlab: project pagination does not terminate")
		}
		var batch []Project
		hdr, err := c.get(ctx, "/projects", q, &batch)
		if err != nil {
			return nil, fmt.Errorf("list projects: %w", err)
		}
		all = append(all, batch...)
		next := nextLink(hdr.Get("Link"))
		if next == "" {
			return all, nil
		}
		// The Link header carries GitLab's external URL, which may not resolve from here
		// (no MagicDNS in containers). Keep only its query and reuse our own base.
		nu, err := url.Parse(next)
		if err != nil {
			return nil, fmt.Errorf("list projects: bad Link header: %w", err)
		}
		q = nu.Query()
		// GitLab's Link keeps the request's parameters; keep the filters even if one did not.
		for k, v := range filter {
			if !q.Has(k) {
				q[k] = v
			}
		}
	}
}

// GetBranch returns one branch of a project; ErrNotFound if it does not exist.
func (c *Client) GetBranch(ctx context.Context, projectID int, branch string) (*Branch, error) {
	var b Branch
	p := "/projects/" + strconv.Itoa(projectID) + "/repository/branches/" + url.PathEscape(branch)
	if _, err := c.get(ctx, p, nil, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

// GetProject returns one project by numeric ID or path_with_namespace; ErrNotFound if it does
// not exist or the token cannot see it.
func (c *Client) GetProject(ctx context.Context, idOrPath string) (*Project, error) {
	var p Project
	if _, err := c.get(ctx, "/projects/"+url.PathEscape(idOrPath), nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// GetProjectWithStatistics is GetProject with the project's statistics (indexer token).
func (c *Client) GetProjectWithStatistics(ctx context.Context, idOrPath string) (*Project, error) {
	var p Project
	q := url.Values{"statistics": {"true"}}
	if _, err := c.get(ctx, "/projects/"+url.PathEscape(idOrPath), q, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Hook is a system hook (GET /hooks) or a project webhook (GET /projects/:id/hooks).
type Hook struct {
	ID                     int    `json:"id"`
	URL                    string `json:"url"`
	PushEvents             bool   `json:"push_events"`
	TagPushEvents          bool   `json:"tag_push_events"`
	RepositoryUpdateEvents bool   `json:"repository_update_events"`
	EnableSSLVerification  bool   `json:"enable_ssl_verification"`
}

// hooksPath is /hooks for system hooks (projectID "") or /projects/:id/hooks.
func hooksPath(projectID string) string {
	if projectID == "" {
		return "/hooks"
	}
	return "/projects/" + url.PathEscape(projectID) + "/hooks"
}

// ListHooks lists the system hooks (projectID "") or the webhooks of a project (ID or
// URL-unescaped path_with_namespace). Needs an admin token with the api scope for system hooks.
func (c *Client) ListHooks(ctx context.Context, projectID string) ([]Hook, error) {
	var hooks []Hook
	q := url.Values{"per_page": {"100"}}
	if _, err := c.get(ctx, hooksPath(projectID), q, &hooks); err != nil {
		return nil, err
	}
	return hooks, nil
}

// SaveHook creates a hook (id 0) or updates hook id with the given form fields (url, token,
// push_events, …) and returns the saved hook.
func (c *Client) SaveHook(ctx context.Context, projectID string, id int, form url.Values) (*Hook, error) {
	var h Hook
	method, path := http.MethodPost, hooksPath(projectID)
	if id > 0 {
		method, path = http.MethodPut, path+"/"+strconv.Itoa(id)
	}
	if _, err := c.call(ctx, method, path, form, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// DeleteHook removes a system hook (projectID "") or a project webhook.
func (c *Client) DeleteHook(ctx context.Context, projectID string, id int) error {
	_, err := c.call(ctx, http.MethodDelete, hooksPath(projectID)+"/"+strconv.Itoa(id), nil, nil)
	return err
}

// RawFile returns up to max bytes of a file at ref (empty ref = the default branch).
// truncated reports whether the file is longer than max. ErrNotFound if the project, ref or
// file does not exist or the token cannot read it.
func (c *Client) RawFile(ctx context.Context, projectID int, filePath, ref string, max int64) (data []byte, truncated bool, err error) {
	p := "/projects/" + strconv.Itoa(projectID) + "/repository/files/" + url.PathEscape(filePath) + "/raw"
	var q url.Values
	if ref != "" {
		q = url.Values{"ref": {ref}}
	}
	resp, err := c.send(ctx, http.MethodGet, p, q, nil)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	data, err = io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, false, fmt.Errorf("GET %s: read: %w", p, redact(err))
	}
	if int64(len(data)) > max {
		return data[:max], true, nil
	}
	return data, false, nil
}

// get performs GET /api/v4<path>?<q> and decodes the JSON body into out.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) (http.Header, error) {
	resp, err := c.send(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("GET %s: decode: %w", path, err)
	}
	return resp.Header, nil
}

// call performs a write request (POST/PUT/DELETE) with an optional form body and decodes a
// JSON answer into out unless out is nil or the status is 204.
func (c *Client) call(ctx context.Context, method, path string, form url.Values, out any) (http.Header, error) {
	resp, err := c.send(ctx, method, path, nil, form)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.Header, nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("%s %s: decode: %w", method, path, err)
	}
	return resp.Header, nil
}

// send performs one request on /api/v4<path>?<q> with an optional form body and returns the
// response (caller closes the body) if the status is 2xx. Other statuses become ErrNotFound,
// ErrUnauthorized, ErrForbidden or a generic error.
func (c *Client) send(ctx context.Context, method, path string, q, form url.Values) (*http.Response, error) {
	u := *c.base
	// Escaped segments (branch names with "/") must survive: set RawPath as well.
	u.RawPath = c.base.EscapedPath() + "/api/v4" + path
	if p, err := url.PathUnescape(u.RawPath); err == nil {
		u.Path = p
	}
	u.RawQuery = q.Encode()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if c.bearer {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else {
		req.Header.Set("PRIVATE-TOKEN", c.token)
	}
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, redact(err))
	}
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return resp, nil
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("%s %s: %w", method, path, ErrNotFound)
	case http.StatusUnauthorized:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("%s %s: %w", method, path, ErrUnauthorized)
	case http.StatusForbidden:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("%s %s: %w", method, path, ErrForbidden)
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return nil, fmt.Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
}

// redact strips the URL from *url.Error so query strings never reach logs.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// nextLink returns the rel="next" target of an RFC 8288 Link header, or "".
func nextLink(h string) string {
	for _, part := range strings.Split(h, ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		target := strings.TrimSpace(segs[0])
		if !strings.HasPrefix(target, "<") || !strings.HasSuffix(target, ">") {
			continue
		}
		for _, p := range segs[1:] {
			p = strings.ReplaceAll(strings.TrimSpace(p), " ", "")
			if p == `rel="next"` || p == "rel=next" {
				return target[1 : len(target)-1]
			}
		}
	}
	return ""
}
