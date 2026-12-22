package authz

import (
	"context"
	"errors"
	"testing"
	"time"

	gt "github.com/DACdigital/gitlab-code-search/internal/gitlab/gitlabtest"
)

func newTestResolver(t *testing.T, gl *gt.Server) *Resolver {
	t.Helper()
	r, err := NewResolver(Config{GitLabURL: gl.URL, TTL: time.Minute, MaxEntries: 3})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestFixtureMatrix checks R(user) against the GIT-5 access matrix (test/fixtures/README.md).
// A blocked user cannot authenticate at all.
func TestFixtureMatrix(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	want := map[string]map[int]bool{
		"dev-alice":      {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: true, gt.DeltaP.ID: false},
		"guest-bob":      {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
		"outsider-carol": {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
		"admin-user":     {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: true, gt.DeltaP.ID: true},
		// External Guest on an internal project: listed by GitLab, but no code (review finding).
		"external-erin": {gt.Gamma.ID: true, gt.Beta.ID: false, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
		// is_admin without admin access for this token: a regular user.
		"admin-nomode": {gt.Gamma.ID: true, gt.Beta.ID: true, gt.AlphaP.ID: false, gt.DeltaP.ID: false},
	}
	for _, u := range gt.Users {
		a, err := r.Resolve(context.Background(), u.Token)
		if u.Blocked || u.ReadUserOnly {
			if !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("%s: want ErrUnauthenticated, got %v", u.Username, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", u.Username, err)
		}
		for id, can := range want[u.Username] {
			if a.CanRead(id) != can {
				t.Errorf("%s CanRead(%d) = %v, want %v", u.Username, id, !can, can)
			}
		}
		ids, all := a.RepoIDs()
		if all != (u.Admin && !u.NoAdminMode) {
			t.Errorf("%s: all=%v", u.Username, all)
		}
		if !all {
			for _, id := range ids {
				if !want[u.Username][int(id)] {
					t.Errorf("%s: allow-list contains %d", u.Username, id)
				}
			}
		}
	}
}

func TestLookup(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	a, err := newTestResolver(t, gl).Resolve(context.Background(), gt.Alice.Token)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"13", "acme/private-alpha", "ACME/Private-Alpha", "/acme/private-alpha/"} {
		if p, ok := a.Lookup(s); !ok || p.ID != gt.AlphaP.ID || p.DefaultBranch != "master" {
			t.Errorf("Lookup(%q) = %+v, %v", s, p, ok)
		}
	}
	for _, s := range []string{"14", "admin-user/private-delta", "", "0", "-1", "acme"} {
		if _, ok := a.Lookup(s); ok {
			t.Errorf("Lookup(%q) found a project", s)
		}
	}
}

func TestRepoAccessLevelAndDeletion(t *testing.T) {
	disabled := gt.Gamma
	disabled.ID, disabled.Path, disabled.RepoAccess = 21, "acme/no-repo", "disabled"
	membersOnly := gt.Beta
	membersOnly.ID, membersOnly.Path, membersOnly.RepoAccess = 22, "acme/members-only", "private"
	membersOnly.Members = map[string]int{"dev-alice": gt.Reporter, "guest-bob": gt.Guest}
	deleted := gt.Gamma
	deleted.ID, deleted.Path, deleted.MarkedForDeletion = 23, "acme/deleted", true
	gl := gt.New([]gt.Project{disabled, membersOnly, deleted})
	defer gl.Close()
	r := newTestResolver(t, gl)
	alice, _ := r.Resolve(context.Background(), gt.Alice.Token)
	bob, _ := r.Resolve(context.Background(), gt.Bob.Token)
	if alice.CanRead(21) || bob.CanRead(21) {
		t.Error("repository_access_level=disabled must not be readable")
	}
	if !alice.CanRead(22) || bob.CanRead(22) {
		t.Errorf("members-only repo: alice(Reporter)=%v want true, bob(Guest)=%v want false", alice.CanRead(22), bob.CanRead(22))
	}
	if alice.CanRead(23) {
		t.Error("project marked for deletion must not be readable")
	}
}

func TestCacheTTLForgetAndLRU(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	now := time.Unix(1000, 0)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	resolve := func(tok string) {
		t.Helper()
		if _, err := r.Resolve(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	resolve(gt.Alice.Token)
	resolve(gt.Alice.Token)
	if n := gl.Calls.Load(); n != 1 {
		t.Fatalf("cached resolve called GitLab %d times, want 1", n)
	}
	now = now.Add(time.Minute) // TTL reached: never serve a stale set
	resolve(gt.Alice.Token)
	if n := gl.Calls.Load(); n != 2 {
		t.Fatalf("after TTL: %d calls, want 2", n)
	}
	r.Forget(gt.Alice.Token)
	resolve(gt.Alice.Token)
	if n := gl.Calls.Load(); n != 3 {
		t.Fatalf("after Forget: %d calls, want 3", n)
	}
	// MaxEntries = 3: a fourth user evicts the least recently used (alice).
	resolve(gt.Bob.Token)
	resolve(gt.Carol.Token)
	resolve(gt.Admin.Token)
	if len(r.items) != 3 || r.lru.Len() != 3 {
		t.Fatalf("cache holds %d/%d entries, want 3", len(r.items), r.lru.Len())
	}
	before := gl.Calls.Load()
	resolve(gt.Alice.Token)
	if gl.Calls.Load() != before+1 {
		t.Fatal("evicted entry was served from cache")
	}
	for k := range r.items {
		for _, u := range gt.Users {
			if string(k[:]) == u.Token {
				t.Fatal("token used as cache key")
			}
		}
	}
}

func TestFailClosed(t *testing.T) {
	gl := gt.New(nil)
	defer gl.Close()
	r := newTestResolver(t, gl)
	if _, err := r.Resolve(context.Background(), ""); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("empty token: %v", err)
	}
	if _, err := r.Resolve(context.Background(), "revoked"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("revoked token: %v", err)
	}
	gl.Down.Store(true)
	if _, err := r.Resolve(context.Background(), gt.Alice.Token); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("GitLab down: want ErrUnavailable, got %v", err)
	}
	var nilAccess *Access
	if nilAccess.CanRead(gt.Gamma.ID) {
		t.Fatal("nil Access can read")
	}
}
