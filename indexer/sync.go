package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sourcegraph/zoekt/index"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

// gitlabAPI is the part of the GitLab client the syncer uses (faked in tests).
type gitlabAPI interface {
	ListAllProjects(ctx context.Context) ([]gitlab.Project, error)
	GetBranch(ctx context.Context, projectID int, branch string) (*gitlab.Branch, error)
	GetProjectWithStatistics(ctx context.Context, idOrPath string) (*gitlab.Project, error)
}

// Outcome of syncing one project.
type outcome string

const (
	outIndexed   outcome = "indexed"   // shards (re)built
	outUnchanged outcome = "unchanged" // shard on disk already matches SHA, metadata and options
	outEmpty     outcome = "empty"     // no commits on the default branch; shards removed
	outFailed    outcome = "failed"    // error; old shards (if any) kept
	outRemoved   outcome = "removed"   // project gone or excluded; shards deleted (SyncOne only)
	// outTooLarge: the content to index exceeded INDEXER_MAX_REPO_SIZE; shards deleted.
	outTooLarge outcome = "too_large"
)

// reasonTooLarge is the exclusion reason of repositories over INDEXER_MAX_REPO_SIZE.
const reasonTooLarge = "too_large"

// exclusion returns why a project is not indexed, or "" if it is. maxRepoSize is
// INDEXER_MAX_REPO_SIZE; a project without statistics (token below Reporter) is not excluded
// for size here, the content cap in buildShards still applies.
func exclusion(p gitlab.Project, maxRepoSize int64) string {
	switch {
	case p.Archived:
		return "archived"
	case p.MarkedForDeletionOn != nil && *p.MarkedForDeletionOn != "":
		return "pending_deletion"
	case p.EmptyRepo:
		return "empty"
	case p.DefaultBranch == "":
		return "no_default_branch"
	case p.RepositoryAccessLevel == "disabled":
		return "repository_disabled"
	case maxRepoSize > 0 && p.Statistics != nil && p.Statistics.RepositorySize > maxRepoSize:
		return reasonTooLarge
	}
	return ""
}

// Summary is the result of one full resync.
type Summary struct {
	Trigger    string         `json:"trigger"`
	Started    time.Time      `json:"started"`
	Finished   time.Time      `json:"finished"`
	DurationS  float64        `json:"duration_seconds"`
	Projects   int            `json:"projects"`
	Indexed    int            `json:"indexed"`
	Unchanged  int            `json:"unchanged"`
	Empty      int            `json:"empty"`
	Excluded   map[string]int `json:"excluded"`
	Removed    int            `json:"removed_repos"`
	Failed     int            `json:"failed"`
	Errors     []string       `json:"errors,omitempty"`
	Error      string         `json:"error,omitempty"`
	FilesTotal int            `json:"files"`
	// FilesLarge counts files indexed by name only: over INDEXER_MAX_FILE_SIZE, or with a line
	// over maxLineBytes.
	FilesLarge int `json:"files_skipped_too_large"`
	// TooLarge lists (up to maxSummaryErrors) the projects skipped because they exceed
	// INDEXER_MAX_REPO_SIZE; Excluded["too_large"] has the count.
	TooLarge []string `json:"repos_too_large,omitempty"`
}

func (s *Summary) noteTooLarge(p gitlab.Project) {
	if len(s.TooLarge) < maxSummaryErrors {
		s.TooLarge = append(s.TooLarge, fmt.Sprintf("%s (id %d)", p.PathWithNamespace, p.ID))
	}
}

// OK reports whether the run finished without any error.
func (s Summary) OK() bool { return s.Error == "" && s.Failed == 0 }

const maxSummaryErrors = 20

// Syncer keeps the shard directory in sync with GitLab.
type Syncer struct {
	api         gitlabAPI
	fetch       Fetcher
	shardDir    string
	cloneBase   string // GITLAB_INTERNAL_URL; clone URLs are built on it
	sizeMax     int
	maxRepoSize int64 // INDEXER_MAX_REPO_SIZE
	concurrency int
	log         *slog.Logger

	runMu sync.Mutex // one full resync at a time
	locks keyedMutex // no concurrent (re)index of the same project (shared with GIT-10's queue)

	mu       sync.Mutex
	tooLarge map[uint32]string // project ID -> SHA whose content exceeded maxRepoSize (not refetched)
	running  bool
	last     *Summary
	lastOK   time.Time
	counters map[string]int64 // cumulative, for /metrics

	reqs chan resyncRequest
}

func newSyncer(api gitlabAPI, f Fetcher, shardDir, cloneBase string, sizeMax int, maxRepoSize int64, concurrency int, log *slog.Logger) *Syncer {
	return &Syncer{
		api: api, fetch: f, shardDir: shardDir, cloneBase: strings.TrimRight(cloneBase, "/"),
		sizeMax: sizeMax, maxRepoSize: maxRepoSize, concurrency: max(concurrency, 1), log: log,
		counters: map[string]int64{},
		tooLarge: map[uint32]string{},
		reqs:     make(chan resyncRequest, 64),
	}
}

// cloneURL builds the clone URL on the internal base (ADR-6: never the browser-facing host).
func (s *Syncer) cloneURL(p gitlab.Project) string {
	return s.cloneBase + "/" + p.PathWithNamespace + ".git"
}

// Resync runs one full resync: list all projects, (re)index changed ones, remove shards of
// projects that are gone, archived, empty or renamed. If the project list cannot be fetched
// completely, nothing is deleted.
func (s *Syncer) Resync(ctx context.Context, trigger string) Summary {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.setRunning(true)
	defer s.setRunning(false)

	sum := Summary{Trigger: trigger, Started: time.Now().UTC(), Excluded: map[string]int{}}
	s.resync(ctx, &sum)
	sum.Finished = time.Now().UTC()
	sum.DurationS = sum.Finished.Sub(sum.Started).Seconds()
	s.record(sum)
	return sum
}

func (s *Syncer) resync(ctx context.Context, sum *Summary) {
	projects, err := s.api.ListAllProjects(ctx)
	if err != nil {
		sum.Error = err.Error()
		s.log.Error("resync: list projects failed; nothing deleted", "err", err)
		return
	}
	existing, err := scanShards(s.shardDir)
	if err != nil {
		sum.Error = "scan shards: " + err.Error()
		s.log.Error("resync: scan shards failed", "err", err)
		return
	}
	sum.Projects = len(projects)

	want := map[uint32]bool{}
	var todo []gitlab.Project
	for _, p := range projects {
		if p.ID <= 0 || p.PathWithNamespace == "" {
			continue
		}
		if why := exclusion(p, s.maxRepoSize); why != "" {
			sum.Excluded[why]++
			if why == reasonTooLarge {
				sum.noteTooLarge(p)
			}
			continue
		}
		want[uint32(p.ID)] = true
		todo = append(todo, p)
	}

	type result struct {
		p     gitlab.Project
		out   outcome
		files int
		large int
		err   error
	}
	jobs := make(chan gitlab.Project)
	results := make(chan result)
	var wg sync.WaitGroup
	for range s.concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				out, files, large, err := s.SyncProject(ctx, p, existing[uint32(p.ID)])
				results <- result{p, out, files, large, err}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, p := range todo {
			select {
			case jobs <- p:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(results) }()
	for r := range results {
		sum.FilesTotal += r.files
		sum.FilesLarge += r.large
		switch r.out {
		case outIndexed:
			sum.Indexed++
		case outUnchanged:
			sum.Unchanged++
		case outEmpty:
			sum.Empty++
		case outTooLarge:
			sum.Excluded[reasonTooLarge]++
			sum.noteTooLarge(r.p)
		case outFailed:
			sum.Failed++
			if len(sum.Errors) < maxSummaryErrors {
				sum.Errors = append(sum.Errors, fmt.Sprintf("%s (id %d): %v", r.p.PathWithNamespace, r.p.ID, r.err))
			}
			s.log.Error("index project failed", "project_id", r.p.ID, "path", r.p.PathWithNamespace, "err", r.err)
		}
	}
	if err := ctx.Err(); err != nil {
		sum.Error = "canceled: " + err.Error()
		return // do not delete anything on an interrupted run
	}

	// Remove repos that are gone, archived, excluded, or unreadable shards (ID 0).
	ids := make([]uint32, 0, len(existing))
	for id := range existing {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if want[id] {
			continue
		}
		unlock := s.locks.Lock(id)
		for _, sh := range existing[id] {
			if err := removeShard(sh.Path); err != nil {
				sum.Error = "remove shard: " + err.Error()
				s.log.Error("remove shard failed", "shard", sh.Path, "err", err)
			}
		}
		unlock()
		sum.Removed++
		s.log.Info("removed repo from index", "repo_id", id, "name", existing[id][0].Name)
	}
	s.log.Info("resync done", "trigger", sum.Trigger, "projects", sum.Projects, "indexed", sum.Indexed,
		"unchanged", sum.Unchanged, "empty", sum.Empty, "excluded", sum.Excluded, "removed", sum.Removed,
		"failed", sum.Failed, "duration_s", time.Since(sum.Started).Seconds())
}

// SyncProject brings one project's shards up to date. old lists the project's shards found on
// disk before the run (used to clean up after a rename or transfer). It is safe to call
// concurrently; calls for the same project are serialized.
func (s *Syncer) SyncProject(ctx context.Context, p gitlab.Project, old []shardInfo) (out outcome, files, large int, err error) {
	unlock := s.locks.Lock(uint32(p.ID))
	defer unlock()
	return s.syncProjectLocked(ctx, p, old)
}

// syncProjectLocked is SyncProject; the caller holds s.locks for p.ID.
func (s *Syncer) syncProjectLocked(ctx context.Context, p gitlab.Project, old []shardInfo) (out outcome, files, large int, err error) {
	br, err := s.api.GetBranch(ctx, p.ID, p.DefaultBranch)
	if errors.Is(err, gitlab.ErrNotFound) {
		return outEmpty, 0, 0, s.removeAll(old)
	}
	if err != nil {
		return outFailed, 0, 0, err
	}
	if s.tooLargeAt(p.ID) == br.Commit.ID {
		return outTooLarge, 0, 0, s.removeAll(old) // same commit as last time: do not clone it again
	}
	repo := repoDescription(p, br.Commit.ID)
	opts := buildOptions(s.shardDir, repo, s.sizeMax)
	if state, _ := opts.IndexState(); state == index.IndexStateEqual {
		return outUnchanged, 0, 0, s.removeRenamed(old, p.PathWithNamespace)
	}

	s.log.Info("fetching project", "project_id", p.ID, "path", p.PathWithNamespace, "branch", p.DefaultBranch)
	snap, err := s.fetch.Fetch(ctx, s.cloneURL(p), p.DefaultBranch)
	if errors.Is(err, errEmptyRepo) {
		return outEmpty, 0, 0, s.removeAll(old)
	}
	if err != nil {
		return outFailed, 0, 0, err
	}
	if snap.Close != nil {
		defer snap.Close()
	}
	if snap.SHA != br.Commit.ID { // pushed between the API call and the clone
		repo = repoDescription(p, snap.SHA)
	}
	start := time.Now()
	files, large, err = buildShards(ctx, s.shardDir, repo, snap, s.sizeMax, s.maxRepoSize)
	if errors.Is(err, errRepoTooLarge) {
		s.log.Warn("repository skipped: over INDEXER_MAX_REPO_SIZE", "project_id", p.ID,
			"path", p.PathWithNamespace, "max_bytes", s.maxRepoSize)
		s.setTooLarge(p.ID, snap.SHA)
		return outTooLarge, files, large, s.removeAll(old)
	}
	if err != nil {
		return outFailed, files, large, fmt.Errorf("build shards: %w", err)
	}
	s.log.Info("indexed project", "project_id", p.ID, "path", p.PathWithNamespace, "branch", p.DefaultBranch,
		"sha", snap.SHA, "files", files, "skipped_too_large", large, "duration_s", time.Since(start).Seconds())
	return outIndexed, files, large, s.removeRenamed(old, p.PathWithNamespace)
}

// SyncOne brings one project's shards up to date from its current GitLab state (GIT-10 hook
// path). Gone (404), archived, marked for deletion, empty or otherwise excluded projects lose
// their shards; renamed or transferred ones are rewritten under the new name and the old
// shards removed; changed metadata (visibility, default branch) or a new SHA trigger a reindex.
// Idempotent: a second call without changes in GitLab returns outUnchanged without a fetch.
func (s *Syncer) SyncOne(ctx context.Context, id int) (outcome, string, error) {
	p, err := s.api.GetProjectWithStatistics(ctx, strconv.Itoa(id))
	if err != nil && !errors.Is(err, gitlab.ErrNotFound) {
		return outFailed, "", err
	}
	// Hold the project lock across scan and write so a concurrent full resync of the same
	// project cannot change its shards in between.
	unlock := s.locks.Lock(uint32(id))
	defer unlock()
	old, serr := s.shardsOf(uint32(id))
	if serr != nil {
		return outFailed, "", fmt.Errorf("scan shards: %w", serr)
	}
	if err != nil || exclusion(*p, s.maxRepoSize) != "" {
		why := "gone"
		if err == nil {
			why = exclusion(*p, s.maxRepoSize)
		}
		if rerr := s.removeAll(old); rerr != nil {
			return outFailed, why, fmt.Errorf("remove shards: %w", rerr)
		}
		if len(old) > 0 {
			s.log.Info("removed repo from index", "repo_id", id, "name", old[0].Name, "reason", why)
			return outRemoved, why, nil
		}
		return outUnchanged, why, nil
	}
	out, _, _, err := s.syncProjectLocked(ctx, *p, old)
	return out, p.PathWithNamespace, err
}

// shardsOf lists the shards on disk that belong to repo ID id.
func (s *Syncer) shardsOf(id uint32) ([]shardInfo, error) {
	all, err := scanShards(s.shardDir)
	if err != nil {
		return nil, err
	}
	return all[id], nil
}

// removeRenamed deletes shards of this project that were written under an older name.
func (s *Syncer) removeRenamed(old []shardInfo, name string) error {
	var errs []error
	for _, sh := range old {
		if sh.Name != name {
			errs = append(errs, removeShard(sh.Path))
			s.log.Info("removed shard of old project name", "old", sh.Name, "new", name)
		}
	}
	return errors.Join(errs...)
}

func (s *Syncer) removeAll(old []shardInfo) error {
	var errs []error
	for _, sh := range old {
		errs = append(errs, removeShard(sh.Path))
	}
	return errors.Join(errs...)
}

func (s *Syncer) tooLargeAt(id int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tooLarge[uint32(id)]
}

func (s *Syncer) setTooLarge(id int, sha string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tooLarge[uint32(id)] = sha
}

func (s *Syncer) setRunning(v bool) {
	s.mu.Lock()
	s.running = v
	s.mu.Unlock()
}

func (s *Syncer) record(sum Summary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = &sum
	if sum.Error == "" {
		s.counters["runs_ok"]++
		if sum.Failed == 0 {
			s.lastOK = sum.Finished
		}
	} else {
		s.counters["runs_error"]++
	}
	s.counters["indexed"] += int64(sum.Indexed)
	s.counters["removed"] += int64(sum.Removed)
	s.counters["failed"] += int64(sum.Failed)
}

// Status is a snapshot for /status and /metrics.
type Status struct {
	Running       bool             `json:"running"`
	Last          *Summary         `json:"last,omitempty"`
	LastSuccess   time.Time        `json:"last_success,omitzero"`
	Counters      map[string]int64 `json:"counters"`
	ShardDir      string           `json:"-"`
	ResyncEnabled bool             `json:"resync_enabled"`
	AdminToken    *bool            `json:"admin_token,omitempty"`
	HookEvents    map[string]int64 `json:"hook_events,omitempty"`
	HookQueue     *QueueStatus     `json:"hook_queue,omitempty"`
}

func (s *Syncer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := make(map[string]int64, len(s.counters))
	for k, v := range s.counters {
		c[k] = v
	}
	st := Status{Running: s.running, LastSuccess: s.lastOK, Counters: c, ShardDir: s.shardDir, ResyncEnabled: true}
	if s.last != nil {
		l := *s.last
		st.Last = &l
	}
	return st
}

// --- scheduling -------------------------------------------------------------------------

type resyncRequest struct {
	done chan Summary // buffered(1); receives the summary of a run that started after the request
}

// Request queues a resync. The returned channel receives the summary of the first run that
// starts after this call.
func (s *Syncer) Request(ctx context.Context) (<-chan Summary, error) {
	r := resyncRequest{done: make(chan Summary, 1)}
	select {
	case s.reqs <- r:
		return r.done, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// RequestAsync queues a resync without waiting for it. If the request buffer is full, runs are
// already pending and the request is dropped (it would coalesce into them anyway).
func (s *Syncer) RequestAsync() {
	select {
	case s.reqs <- resyncRequest{done: make(chan Summary, 1)}:
	default:
	}
}

// recordHookSync counts the outcome of one hook-triggered project sync.
func (s *Syncer) recordHookSync(out outcome) {
	s.mu.Lock()
	s.counters["hook_"+string(out)]++
	s.mu.Unlock()
}

// Loop runs a resync at startup, every interval, and whenever Request is called, until ctx ends.
func (s *Syncer) Loop(ctx context.Context, interval time.Duration) {
	timer := time.NewTimer(0) // startup run
	defer timer.Stop()
	for {
		var waiters []resyncRequest
		trigger := "schedule"
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if s.Status().Last == nil {
				trigger = "startup"
			}
		case r := <-s.reqs:
			waiters = append(waiters, r)
			trigger = "admin"
		}
	drain: // coalesce requests that arrived meanwhile into this run
		for {
			select {
			case r := <-s.reqs:
				waiters = append(waiters, r)
			default:
				break drain
			}
		}
		sum := s.Resync(ctx, trigger)
		for _, w := range waiters {
			w.done <- sum
		}
		timer.Reset(interval)
	}
}

// keyedMutex serializes work per project ID.
type keyedMutex struct {
	mu sync.Mutex
	m  map[uint32]*keyedEntry
}

type keyedEntry struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedMutex) Lock(id uint32) (unlock func()) {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[uint32]*keyedEntry{}
	}
	e := k.m[id]
	if e == nil {
		e = &keyedEntry{}
		k.m[id] = e
	}
	e.refs++
	k.mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		k.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(k.m, id)
		}
		k.mu.Unlock()
	}
}
