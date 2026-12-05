// Package gitlab is a minimal GitLab REST v4 client. GIT-9 created it with what the indexer
// needs (project enumeration, branch lookup, current user); GIT-11/12 extend it by MR.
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
	return &Client{base: u, token: token, http: hc}, nil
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
	return c.ListProjects(ctx, nil)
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

// RawFile returns up to max bytes of a file at ref (empty ref = the default branch).
// truncated reports whether the file is longer than max. ErrNotFound if the project, ref or
// file does not exist or the token cannot read it.
func (c *Client) RawFile(ctx context.Context, projectID int, filePath, ref string, max int64) (data []byte, truncated bool, err error) {
	p := "/projects/" + strconv.Itoa(projectID) + "/repository/files/" + url.PathEscape(filePath) + "/raw"
	var q url.Values
	if ref != "" {
		q = url.Values{"ref": {ref}}
	}
	resp, err := c.do(ctx, p, q)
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
	resp, err := c.do(ctx, path, q)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("GET %s: decode: %w", path, err)
	}
	return resp.Header, nil
}

// do performs GET /api/v4<path>?<q> and returns the response if the status is 200. Other
// statuses become ErrNotFound, ErrUnauthorized, ErrForbidden or a generic error.
func (c *Client) do(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	u := *c.base
	// Escaped segments (branch names with "/") must survive: set RawPath as well.
	u.RawPath = c.base.EscapedPath() + "/api/v4" + path
	if p, err := url.PathUnescape(u.RawPath); err == nil {
		u.Path = p
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if c.bearer {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else {
		req.Header.Set("PRIVATE-TOKEN", c.token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, redact(err))
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("GET %s: %w", path, ErrNotFound)
	case http.StatusUnauthorized:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("GET %s: %w", path, ErrUnauthorized)
	case http.StatusForbidden:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("GET %s: %w", path, ErrForbidden)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return nil, fmt.Errorf("GET %s: status %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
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
