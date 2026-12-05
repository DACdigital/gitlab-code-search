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

// Client talks to one GitLab instance with one token.
type Client struct {
	base  *url.URL // e.g. http://192.0.2.10 (no /api/v4)
	token string
	http  *http.Client
}

// New returns a client for baseURL (scheme://host[/relative_root]) and token.
func New(baseURL, token string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("gitlab: invalid base URL %q", baseURL)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	return &Client{base: u, token: token, http: hc}, nil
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
}

// User is the subset of GET /user the product uses.
type User struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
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

// ListAllProjects returns every project the token can see, using keyset pagination ordered by
// id. For an admin token that is every project on the instance, of every visibility, including
// archived ones and ones marked for deletion (callers decide what to do with those).
// It returns an error, and no partial list, if any page fails.
func (c *Client) ListAllProjects(ctx context.Context) ([]Project, error) {
	q := url.Values{
		"pagination": {"keyset"},
		"order_by":   {"id"},
		"sort":       {"asc"},
		"per_page":   {"100"},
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

// GetProject returns one project by ID; ErrNotFound if it does not exist (or the token
// cannot see it).
func (c *Client) GetProject(ctx context.Context, id int) (*Project, error) {
	var p Project
	if _, err := c.get(ctx, "/projects/"+strconv.Itoa(id), nil, &p); err != nil {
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
	if _, err := c.do(ctx, method, path, nil, form, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// DeleteHook removes a system hook (projectID "") or a project webhook.
func (c *Client) DeleteHook(ctx context.Context, projectID string, id int) error {
	_, err := c.do(ctx, http.MethodDelete, hooksPath(projectID)+"/"+strconv.Itoa(id), nil, nil, nil)
	return err
}

// get performs GET /api/v4<path>?<q> and decodes the JSON body into out.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) (http.Header, error) {
	return c.do(ctx, http.MethodGet, path, q, nil, out)
}

// do performs one request on /api/v4<path>?<q> with an optional form body and decodes a JSON
// answer into out (if out is not nil). Any 2xx is success; 404 is ErrNotFound.
func (c *Client) do(ctx context.Context, method, path string, q, form url.Values, out any) (http.Header, error) {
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
	req.Header.Set("PRIVATE-TOKEN", c.token)
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, redact(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("%s %s: %w", method, path, ErrNotFound)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.Header, nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("%s %s: decode: %w", method, path, err)
	}
	return resp.Header, nil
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
