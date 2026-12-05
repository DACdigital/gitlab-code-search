package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

type fakeSink struct {
	mu      sync.Mutex
	synced  []int
	resyncs int
}

func (f *fakeSink) Enqueue(id int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.synced = append(f.synced, id)
	return "queued"
}

func (f *fakeSink) RequestResync() { f.mu.Lock(); f.resyncs++; f.mu.Unlock() }

func TestHookHandlerAuth(t *testing.T) {
	cases := []struct {
		name, secret, token string
		want                int
	}{
		{"no secret configured", "", "anything", http.StatusServiceUnavailable},
		{"missing token", "s3", "", http.StatusUnauthorized},
		{"wrong token", "s3", "nope", http.StatusUnauthorized},
		{"prefix of secret", "s3cret", "s3", http.StatusUnauthorized},
		{"valid token", "s3", "s3", http.StatusAccepted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sink := &fakeSink{}
			req := httptest.NewRequest(http.MethodPost, "/hooks/gitlab", strings.NewReader(`{"event_name":"project_create","project_id":5}`))
			if c.token != "" {
				req.Header.Set("X-Gitlab-Token", c.token)
			}
			rec := httptest.NewRecorder()
			hookHandler(c.secret, sink, &hookCounters{}, discard).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d", rec.Code, c.want)
			}
			if wantSync := c.want == http.StatusAccepted; (len(sink.synced) == 1) != wantSync {
				t.Fatalf("synced = %v, want queued: %t", sink.synced, wantSync)
			}
		})
	}
}

func TestClassify(t *testing.T) {
	push := func(ref, def string) string {
		return `{"object_kind":"push","event_name":"push","ref":"` + ref + `","project_id":7,"project":{"id":7,"default_branch":"` + def + `"}}`
	}
	cases := []struct {
		name, body, kind string
		id               int
	}{
		{"system push to default branch", push("refs/heads/main", "main"), "sync", 7},
		{"webhook push without event_name", `{"object_kind":"push","ref":"refs/heads/main","project":{"id":9,"default_branch":"main"}}`, "sync", 9},
		{"push to another branch", push("refs/heads/feature", "main"), "ignore", 7},
		{"push to a branch named like the default as a tag", push("refs/tags/main", "main"), "ignore", 7},
		{"push with unknown default branch", push("refs/heads/x", ""), "sync", 7},
		{"tag push", `{"event_name":"tag_push","ref":"refs/tags/v1","project_id":7}`, "ignore", 7},
		{"repository update", `{"event_name":"repository_update","project_id":3,"refs":["refs/heads/main"]}`, "sync", 3},
		{"project create", `{"event_name":"project_create","project_id":4}`, "sync", 4},
		{"project destroy", `{"event_name":"project_destroy","project_id":4}`, "sync", 4},
		{"project rename", `{"event_name":"project_rename","project_id":4,"old_path_with_namespace":"a/b"}`, "sync", 4},
		{"project transfer", `{"event_name":"project_transfer","project_id":4}`, "sync", 4},
		{"project update (visibility)", `{"event_name":"project_update","project_id":4,"project_visibility":"public"}`, "sync", 4},
		{"project event without id", `{"event_name":"project_create"}`, "ignore", 0},
		{"group rename", `{"event_name":"group_rename","group_id":2}`, "resync", 0},
		{"user rename", `{"event_name":"user_rename","user_id":2}`, "resync", 0},
		{"unrelated event", `{"event_name":"user_create","user_id":2}`, "ignore", 0},
		{"merge request webhook", `{"object_kind":"merge_request","project":{"id":4}}`, "ignore", 0},
		{"no event name", `{"project_id":4}`, "ignore", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var e hookEvent
			if err := json.Unmarshal([]byte(c.body), &e); err != nil {
				t.Fatal(err)
			}
			a := classify(e)
			if a.Kind != c.kind || (c.kind == "sync" && a.ProjectID != c.id) {
				t.Fatalf("classify = %+v, want %s %d", a, c.kind, c.id)
			}
		})
	}
}

func TestHookHandlerActions(t *testing.T) {
	sink := &fakeSink{}
	counters := &hookCounters{}
	h := hookHandler("s3", sink, counters, discard)
	post := func(body string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/hooks/gitlab", strings.NewReader(body))
		req.Header.Set("X-Gitlab-Token", "s3")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, out := post(`{"event_name":"project_destroy","project_id":12}`); code != 202 || out["action"] != "sync" || out["queue"] != "queued" {
		t.Fatalf("destroy: %d %v", code, out)
	}
	if code, out := post(`{"event_name":"group_rename"}`); code != 202 || out["action"] != "resync" {
		t.Fatalf("group rename: %d %v", code, out)
	}
	if code, out := post(`{"event_name":"key_create"}`); code != 202 || out["action"] != "ignore" {
		t.Fatalf("ignored: %d %v", code, out)
	}
	if code, _ := post(`not json`); code != http.StatusBadRequest {
		t.Fatalf("bad json: %d", code)
	}
	if code, _ := post(`{"event_name":"push","x":"` + strings.Repeat("a", maxHookBody) + `"}`); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", code)
	}
	if len(sink.synced) != 1 || sink.synced[0] != 12 || sink.resyncs != 1 {
		t.Fatalf("sink = %+v", sink)
	}
	c := counters.snapshot()
	if c["project_destroy/sync"] != 1 || c["other/ignore"] != 1 || c["rejected/bad_payload"] != 1 {
		t.Fatalf("counters = %v", c)
	}

	// Without an indexer token the hook is accepted but nothing is queued.
	req := httptest.NewRequest(http.MethodPost, "/hooks/gitlab", strings.NewReader(`{"event_name":"project_create","project_id":1}`))
	req.Header.Set("X-Gitlab-Token", "s3")
	rec := httptest.NewRecorder()
	hookHandler("s3", nil, &hookCounters{}, discard).ServeHTTP(rec, req)
	if rec.Code != 202 || !strings.Contains(rec.Body.String(), "indexing disabled") {
		t.Fatalf("no sink: %d %s", rec.Code, rec.Body)
	}
}

func waitIdle(t *testing.T, q *projectQueue) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !q.Idle() {
		if time.Now().After(deadline) {
			t.Fatalf("queue not idle: %+v", q.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestQueueCoalescesAndSerializes(t *testing.T) {
	var mu sync.Mutex
	calls := map[int]int{}
	var active, maxActive atomic.Int32
	release := make(chan struct{})
	q := newProjectQueue(func(_ context.Context, id int) error {
		if n := active.Add(1); n > maxActive.Load() {
			maxActive.Store(n)
		}
		defer active.Add(-1)
		mu.Lock()
		calls[id]++
		first := calls[id] == 1
		mu.Unlock()
		if id == 1 && first {
			<-release // hold project 1 while more events arrive
		}
		return nil
	}, 4, discard)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Start(ctx)

	q.Enqueue(1)
	for q.Status().Running == 0 {
		time.Sleep(time.Millisecond)
	}
	// Three events while running: coalesce into exactly one more run.
	for range 3 {
		if st := q.Enqueue(1); st != "queued_after_running" {
			t.Fatalf("enqueue while running = %s", st)
		}
	}
	close(release)
	waitIdle(t, q)
	if calls[1] != 2 {
		t.Fatalf("project 1 ran %d times, want 2", calls[1])
	}
	if maxActive.Load() != 1 {
		t.Fatalf("concurrent runs of one project: %d", maxActive.Load())
	}
	st := q.Status()
	if st.Counters["synced"] != 2 || st.Counters["coalesced"] != 3 {
		t.Fatalf("status = %+v", st)
	}
}

func TestQueueDedupesWaitingItems(t *testing.T) {
	q := newProjectQueue(func(context.Context, int) error { return nil }, 1, discard)
	// Not started: items wait in the queue.
	if q.Enqueue(5) != "queued" || q.Enqueue(5) != "already_queued" || q.Enqueue(6) != "queued" {
		t.Fatal("dedupe")
	}
	if st := q.Status(); st.Queued != 2 {
		t.Fatalf("queued = %d", st.Queued)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Start(ctx)
	waitIdle(t, q)
}

func TestQueueRetriesWithBackoffThenGivesUp(t *testing.T) {
	var n atomic.Int32
	var times []time.Time
	var mu sync.Mutex
	q := newProjectQueue(func(context.Context, int) error {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		if n.Add(1) < 3 {
			return errors.New("gitlab down")
		}
		return nil
	}, 1, discard)
	q.retryBase, q.retryMax = 20*time.Millisecond, 50*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Start(ctx)
	q.Enqueue(9)
	waitIdle(t, q)
	if n.Load() != 3 {
		t.Fatalf("attempts = %d", n.Load())
	}
	if d := times[2].Sub(times[1]); d < 35*time.Millisecond {
		t.Fatalf("second backoff %v, want about 40ms (doubled)", d)
	}
	if st := q.Status(); st.Counters["retries"] != 2 || st.Counters["synced"] != 1 {
		t.Fatalf("status = %+v", st)
	}

	// Permanent failure: stop after maxAttempts.
	n.Store(-1000)
	q.maxAttempts = 3
	q.Enqueue(10)
	waitIdle(t, q)
	if st := q.Status(); st.Counters["gave_up"] != 1 {
		t.Fatalf("status = %+v", st)
	}
	if q.backoff(1) != 20*time.Millisecond || q.backoff(2) != 40*time.Millisecond || q.backoff(10) != 50*time.Millisecond {
		t.Fatal("backoff schedule")
	}
}

func TestQueueEventDuringBackoffRunsNow(t *testing.T) {
	var n atomic.Int32
	q := newProjectQueue(func(context.Context, int) error {
		if n.Add(1) == 1 {
			return errors.New("transient")
		}
		return nil
	}, 1, discard)
	q.retryBase = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.Start(ctx)
	q.Enqueue(3)
	for q.Status().Retrying == 0 {
		time.Sleep(time.Millisecond)
	}
	q.Enqueue(3) // a new event must not wait an hour
	waitIdle(t, q)
	if n.Load() != 2 {
		t.Fatalf("runs = %d", n.Load())
	}
}

// TestSyncOneLifecycle drives the hook path end to end on real shards: create, push,
// visibility change, rename, archive, delete.
func TestSyncOneLifecycle(t *testing.T) {
	e := newEnv(t)
	p := project(21, "g/app", "private")
	e.api.projects = []gitlab.Project{p}
	e.put(p, "s1", map[string]string{"a.go": "package a // MARKER_HOOK_V1\n"})
	ctx := context.Background()

	sync1 := func(want outcome) {
		t.Helper()
		out, _, err := e.s.SyncOne(ctx, 21)
		if err != nil || out != want {
			t.Fatalf("SyncOne = %s, %v; want %s", out, err, want)
		}
	}
	sync1(outIndexed)
	sync1(outUnchanged) // idempotent: no fetch
	if e.fetch.count(base+"/g/app.git") != 1 {
		t.Fatal("unchanged project fetched again")
	}
	if hits, _ := e.search("MARKER_HOOK_V1"); len(hits["g/app"]) != 1 {
		t.Fatalf("hits = %v", hits)
	}

	e.put(p, "s2", map[string]string{"a.go": "package a // MARKER_HOOK_V2\n"})
	sync1(outIndexed)
	if hits, _ := e.search("MARKER_HOOK_V1"); len(hits) != 0 {
		t.Fatalf("old content still found: %v", hits)
	}

	p.Visibility = "public"
	e.api.projects = []gitlab.Project{p}
	sync1(outIndexed)
	if _, repos := e.search("MARKER_HOOK_V2"); repos["g/app"].RawConfig[metaVisibility] != "public" {
		t.Fatalf("visibility not updated: %v", repos["g/app"].RawConfig)
	}

	files := e.fetch.trees[base+"/g/app.git"]
	p.PathWithNamespace, p.WebURL = "other/app2", "http://gitlab.example/other/app2"
	e.api.projects = []gitlab.Project{p}
	e.fetch.trees[base+"/other/app2.git"] = files
	e.fetch.shas[base+"/other/app2.git"] = "s2"
	sync1(outIndexed)
	if hits, repos := e.search("MARKER_HOOK_V2"); len(hits) != 1 || len(hits["other/app2"]) != 1 || repos["g/app"] != nil {
		t.Fatalf("after transfer: hits %v repos %v", hits, keys(repos))
	}

	p.Archived = true
	e.api.projects = []gitlab.Project{p}
	sync1(outRemoved)
	if hits, _ := e.search("MARKER_HOOK_V2"); len(hits) != 0 {
		t.Fatalf("archived still found: %v", hits)
	}
	sync1(outUnchanged) // removing again is a no-op

	p.Archived = false
	e.api.projects = []gitlab.Project{p}
	sync1(outIndexed)
	e.api.projects = nil // destroyed: 404
	sync1(outRemoved)
	if hits, _ := e.search("MARKER_HOOK_V2"); len(hits) != 0 {
		t.Fatalf("deleted still found: %v", hits)
	}

	// GitLab errors are returned (and retried by the queue); shards are kept.
	e.api.projects = []gitlab.Project{p}
	sync1(outIndexed)
	e.api.listErr = errors.New("502")
	if out, _, err := e.s.SyncOne(ctx, 21); err == nil || out != outFailed {
		t.Fatalf("SyncOne on API error = %s, %v", out, err)
	}
	e.api.listErr = nil
	if hits, _ := e.search("MARKER_HOOK_V2"); len(hits) != 1 {
		t.Fatal("shard lost on API error")
	}
}

func TestHookStatusAndMetrics(t *testing.T) {
	e := newEnv(t)
	q := newHookSync(e.s, 1, discard)
	hooks := &hookStats{q: q, c: &hookCounters{}}
	hooks.c.inc("push/sync")
	rec := httptest.NewRecorder()
	statusHandler(e.s, nil, hooks).ServeHTTP(rec, httptest.NewRequest("GET", "/status", nil))
	if !strings.Contains(rec.Body.String(), `"hook_events":{"push/sync":1}`) || !strings.Contains(rec.Body.String(), `"hook_queue":`) {
		t.Fatalf("status = %s", rec.Body)
	}
	rec = httptest.NewRecorder()
	metricsHandler(e.s, e.dir, nil, hooks).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	for _, want := range []string{`gcs_indexer_hook_events_total{event="push",action="sync"} 1`, `gcs_indexer_hook_queue{state="queued"} 0`, `gcs_indexer_hook_syncs_total{result="ok"} 0`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("metrics lack %q:\n%s", want, rec.Body)
		}
	}
}
