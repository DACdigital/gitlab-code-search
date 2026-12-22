// Package authz computes which GitLab projects a user may read code in (ADR-5 in
// docs/architecture.md). GitLab is the only source of truth: every answer comes from GitLab
// with the user's own token, is cached briefly per token, and fails closed.
//
// Both the API (GIT-12) and the MCP server (GIT-13) use this package; neither has its own
// permission logic.
package authz

import (
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

var (
	// ErrUnauthenticated: GitLab rejected the token (invalid, expired, revoked, missing scope
	// or blocked user). Callers answer 401 and end the session.
	ErrUnauthenticated = errors.New("authz: unauthenticated")
	// ErrUnavailable: GitLab could not be asked (network error, timeout, 5xx). Callers
	// answer 503. A stale permission set is never used instead.
	ErrUnavailable = errors.New("authz: gitlab unavailable")
)

// readerAccessLevel is GitLab's Reporter role: the lowest role that may read code in a
// private project. Guests may not.
const readerAccessLevel = "20"

// Project is a readable project, with what search results and file links need.
type Project struct {
	ID            int
	Path          string // path_with_namespace
	DefaultBranch string
	WebURL        string
}

// Access is the readable-project set R(user) of one user.
type Access struct {
	UserID   int
	Username string
	// Admin users may read every project; Projects is then empty.
	Admin    bool
	Projects map[int]Project
	byPath   map[string]int // lower-case path_with_namespace -> ID
}

// CanRead reports whether the user may read code in project id.
func (a *Access) CanRead(id int) bool {
	if a == nil {
		return false
	}
	if a.Admin {
		return true
	}
	_, ok := a.Projects[id]
	return ok
}

// RepoIDs returns the sorted allow-list for Zoekt. all is true for admins (no allow-list);
// otherwise ids may be empty, which must mean "nothing", never "everything".
func (a *Access) RepoIDs() (ids []uint32, all bool) {
	if a.Admin {
		return nil, true
	}
	ids = make([]uint32, 0, len(a.Projects))
	for id := range a.Projects {
		ids = append(ids, uint32(id))
	}
	slices.Sort(ids)
	return ids, false
}

// Lookup finds a readable project by numeric ID or path_with_namespace (case-insensitive).
// It never finds anything for admins: they are not limited to a list, so callers ask GitLab.
func (a *Access) Lookup(idOrPath string) (Project, bool) {
	if a == nil {
		return Project{}, false
	}
	if id, err := parseID(idOrPath); err == nil {
		p, ok := a.Projects[id]
		return p, ok
	}
	id, ok := a.byPath[strings.ToLower(strings.Trim(idOrPath, "/"))]
	if !ok {
		return Project{}, false
	}
	return a.Projects[id], true
}

func newAccess(u *gitlab.User, projects []gitlab.Project) *Access {
	a := &Access{UserID: u.ID, Username: u.Username, Admin: u.IsAdmin,
		Projects: map[int]Project{}, byPath: map[string]int{}}
	if a.Admin {
		return a
	}
	for _, p := range projects {
		a.Projects[p.ID] = Project{ID: p.ID, Path: p.PathWithNamespace, DefaultBranch: p.DefaultBranch, WebURL: p.WebURL}
		a.byPath[strings.ToLower(p.PathWithNamespace)] = p.ID
	}
	return a
}

// readable applies ADR-5 to one project returned by a list call. member is true for the
// min_access_level=20 list (Reporter or higher, including inherited membership).
func readable(p gitlab.Project, member bool) bool {
	if p.MarkedForDeletionOn != nil { // GitLab CE deletes with a delay; treat as deleted
		return false
	}
	switch p.RepositoryAccessLevel {
	case "enabled":
		return true
	case "private": // "only project members": Reporter+ members only
		return member
	default: // "disabled", or a missing field: fail closed
		return false
	}
}

// Config configures a Resolver.
type Config struct {
	GitLabURL  string        // server-to-server base URL (GITLAB_INTERNAL_URL)
	TTL        time.Duration // PERMISSION_CACHE_TTL
	MaxEntries int           // LRU bound; default 1000
	HTTPClient *http.Client  // default: 10 s timeout
}

// Resolver resolves and caches Access per token.
type Resolver struct {
	cfg   Config
	now   func() time.Time
	group singleflight.Group

	mu    sync.Mutex
	lru   *list.List // front = most recently used; values are *entry
	items map[[32]byte]*list.Element
}

type entry struct {
	key     [32]byte
	access  *Access
	expires time.Time
}

// NewResolver returns a Resolver. It does not contact GitLab.
func NewResolver(cfg Config) (*Resolver, error) {
	if _, err := gitlab.New(cfg.GitLabURL, "", nil); err != nil {
		return nil, err
	}
	if cfg.TTL <= 0 {
		cfg.TTL = 60 * time.Second
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 1000
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Resolver{cfg: cfg, now: time.Now, lru: list.New(), items: map[[32]byte]*list.Element{}}, nil
}

// key is the cache key: a hash, so tokens never sit in the cache as map keys.
func key(token string) [32]byte { return sha256.Sum256([]byte("gcs-authz\x00" + token)) }

// Resolve returns R(user) for token, from the cache if it is younger than the TTL.
// Errors are ErrUnauthenticated or ErrUnavailable (wrapped).
func (r *Resolver) Resolve(ctx context.Context, token string) (*Access, error) {
	if token == "" {
		return nil, ErrUnauthenticated
	}
	k := key(token)
	if a := r.cached(k); a != nil {
		return a, nil
	}
	v, err, _ := r.group.Do(string(k[:]), func() (any, error) {
		if a := r.cached(k); a != nil {
			return a, nil
		}
		// Detach from the first caller's cancellation: other callers share this result.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.cfg.HTTPClient.Timeout+5*time.Second)
		defer cancel()
		a, err := r.fetch(ctx, token)
		if err != nil {
			return nil, err
		}
		r.store(k, a)
		return a, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*Access), nil
}

// Forget drops the cached entry of token (sign-out, revoked token).
func (r *Resolver) Forget(token string) {
	k := key(token)
	r.mu.Lock()
	defer r.mu.Unlock()
	if el, ok := r.items[k]; ok {
		r.lru.Remove(el)
		delete(r.items, k)
	}
}

func (r *Resolver) cached(k [32]byte) *Access {
	r.mu.Lock()
	defer r.mu.Unlock()
	el, ok := r.items[k]
	if !ok {
		return nil
	}
	e := el.Value.(*entry)
	if !r.now().Before(e.expires) {
		r.lru.Remove(el)
		delete(r.items, k)
		return nil
	}
	r.lru.MoveToFront(el)
	return e.access
}

func (r *Resolver) store(k [32]byte, a *Access) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if el, ok := r.items[k]; ok {
		r.lru.Remove(el)
	}
	r.items[k] = r.lru.PushFront(&entry{key: k, access: a, expires: r.now().Add(r.cfg.TTL)})
	for r.lru.Len() > r.cfg.MaxEntries {
		old := r.lru.Back()
		r.lru.Remove(old)
		delete(r.items, old.Value.(*entry).key)
	}
}

// fetch asks GitLab, with the user's token: GET /user, then (confirmed admins) nothing more, or
// the member list (Reporter+) and the public and (not for external users) internal lists as this
// user sees them.
func (r *Resolver) fetch(ctx context.Context, token string) (*Access, error) {
	c, err := gitlab.NewUser(r.cfg.GitLabURL, token, r.cfg.HTTPClient)
	if err != nil {
		return nil, err
	}
	u, err := c.CurrentUser(ctx)
	if err != nil {
		return nil, classify(err)
	}
	if u.ID == 0 || (u.State != "" && u.State != "active") {
		return nil, ErrUnauthenticated
	}
	if u.IsAdmin {
		// is_admin alone is not enough: the token may lack read_api, or Admin Mode may be off for
		// it. Without confirmed admin access the user is resolved like everyone else.
		ok, err := c.HasAdminAccess(ctx)
		if err != nil {
			return nil, classify(err)
		}
		if ok {
			return newAccess(u, nil), nil
		}
		u.IsAdmin = false
	}
	var (
		wg   sync.WaitGroup
		errs [3]error
		sets [3][]gitlab.Project
	)
	filters := []url.Values{
		{"min_access_level": {readerAccessLevel}},
		{"visibility": {"public"}},
	}
	if !u.External {
		// GitLab lists internal projects an external user is a member of (even as Guest), but
		// gives them no code there: external users read internal projects only through
		// membership, which the min_access_level list already covers.
		filters = append(filters, url.Values{"visibility": {"internal"}})
	}
	for i, f := range filters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sets[i], errs[i] = c.ListProjects(ctx, f)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, classify(err)
		}
	}
	seen := map[int]bool{}
	var keep []gitlab.Project
	for i, set := range sets {
		for _, p := range set {
			if !seen[p.ID] && readable(p, i == 0) {
				seen[p.ID] = true
				keep = append(keep, p)
			}
		}
	}
	return newAccess(u, keep), nil
}

func classify(err error) error {
	if errors.Is(err, gitlab.ErrUnauthorized) || errors.Is(err, gitlab.ErrForbidden) {
		return fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

// parseID parses a positive decimal project ID.
func parseID(s string) (int, error) {
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, errors.New("not a project id")
	}
	return id, nil
}
