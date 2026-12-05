package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"

	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

// maxHookBody bounds a hook payload. GitLab caps push payloads at 20 commits; 5 MiB is ample.
const maxHookBody = 5 << 20

// hookEvent holds the fields of GitLab system hook and webhook payloads that the indexer uses.
// System hooks name the event in event_name; webhooks in object_kind (push webhooks set both).
type hookEvent struct {
	EventName  string `json:"event_name"`
	ObjectKind string `json:"object_kind"`
	ProjectID  int    `json:"project_id"`
	Ref        string `json:"ref"`
	Project    struct {
		ID            int    `json:"id"`
		DefaultBranch string `json:"default_branch"`
	} `json:"project"`
}

// hookAction is what an event asks the indexer to do.
type hookAction struct {
	Kind      string // "sync" (one project), "resync" (everything) or "ignore"
	ProjectID int
	Reason    string
}

// classify maps an event to an action (ADR-6):
//   - push to the default branch, repository_update, project_create/destroy/rename/transfer/
//     update → sync that project (the sync reads the project's current state from GitLab, so
//     delete, rename, transfer, archive and visibility changes all take the same path);
//   - push to another branch, tag_push → ignore (only the default branch is indexed);
//   - group_rename, group_destroy, user_rename → full resync (paths of many projects change and
//     the payload does not list them);
//   - everything else → ignore.
func classify(e hookEvent) hookAction {
	name := e.EventName
	if name == "" {
		name = e.ObjectKind
	}
	pid := e.ProjectID
	if pid == 0 {
		pid = e.Project.ID
	}
	needProject := func(reason string) hookAction {
		if pid <= 0 {
			return hookAction{Kind: "ignore", Reason: name + " without project_id"}
		}
		return hookAction{Kind: "sync", ProjectID: pid, Reason: reason}
	}
	switch name {
	case "push":
		if e.Project.DefaultBranch != "" && e.Ref != "refs/heads/"+e.Project.DefaultBranch {
			return hookAction{Kind: "ignore", ProjectID: pid, Reason: "push to a non-default branch"}
		}
		return needProject("push to the default branch")
	case "tag_push":
		return hookAction{Kind: "ignore", ProjectID: pid, Reason: "tags are not indexed"}
	case "repository_update", "project_create", "project_destroy", "project_rename",
		"project_transfer", "project_update":
		return needProject(name)
	case "group_rename", "group_destroy", "user_rename":
		return hookAction{Kind: "resync", Reason: name}
	case "":
		return hookAction{Kind: "ignore", Reason: "no event_name or object_kind"}
	}
	return hookAction{Kind: "ignore", Reason: "event " + name + " is not used"}
}

// knownEvents bounds the event label of the hook counters (payloads are client input).
var knownEvents = map[string]bool{
	"push": true, "tag_push": true, "repository_update": true, "project_create": true,
	"project_destroy": true, "project_rename": true, "project_transfer": true,
	"project_update": true, "group_rename": true, "group_destroy": true, "user_rename": true,
}

func metricEvent(name string) string {
	if knownEvents[name] {
		return name
	}
	return "other"
}

// hookSink receives the actions of accepted events; nil means indexing is disabled.
type hookSink interface {
	Enqueue(id int) string
	RequestResync()
}

// hookCounters counts accepted events by name and outcome for /status and /metrics.
type hookCounters struct {
	mu sync.Mutex
	m  map[string]int64 // "<event>/<action>"
}

func (c *hookCounters) inc(key string) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]int64{}
	}
	c.m[key]++
	c.mu.Unlock()
}

func (c *hookCounters) snapshot() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int64, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	return out
}

// hookHandler accepts GitLab system hook and webhook calls (ADR-6). It compares X-Gitlab-Token
// with the configured secret in constant time: no secret configured → 503, wrong or missing
// token → 401, unreadable body → 400, otherwise 202 with what was done. Work is queued; the
// answer never waits for indexing (GitLab times hooks out after a few seconds).
func hookHandler(secret string, sink hookSink, counters *hookCounters, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret == "" {
			httpx.Error(w, http.StatusServiceUnavailable, "hook secret not configured")
			return
		}
		got := r.Header.Get("X-Gitlab-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			counters.inc("rejected/invalid_token")
			httpx.Error(w, http.StatusUnauthorized, "invalid X-Gitlab-Token")
			return
		}
		var e hookEvent
		body := http.MaxBytesReader(w, r.Body, maxHookBody)
		if err := json.NewDecoder(body).Decode(&e); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				httpx.Error(w, http.StatusRequestEntityTooLarge, "payload too large")
				return
			}
			counters.inc("rejected/bad_payload")
			httpx.Error(w, http.StatusBadRequest, "payload is not a JSON object")
			return
		}
		_, _ = io.Copy(io.Discard, body)
		a := classify(e)
		name := e.EventName
		if name == "" {
			name = e.ObjectKind
		}
		resp := map[string]any{"event": name, "action": a.Kind, "reason": a.Reason}
		if a.ProjectID > 0 {
			resp["project_id"] = a.ProjectID
		}
		if sink == nil && a.Kind != "ignore" {
			a = hookAction{Kind: "ignore", ProjectID: a.ProjectID, Reason: "indexing disabled: GITLAB_INDEXER_TOKEN is not set"}
			resp["action"], resp["reason"] = a.Kind, a.Reason
		}
		switch a.Kind {
		case "sync":
			resp["queue"] = sink.Enqueue(a.ProjectID)
		case "resync":
			sink.RequestResync()
		}
		counters.inc(metricEvent(name) + "/" + a.Kind)
		log.Info("hook", "event", name, "action", a.Kind, "project_id", a.ProjectID, "reason", a.Reason,
			"gitlab_event", r.Header.Get("X-Gitlab-Event"))
		httpx.JSON(w, http.StatusAccepted, resp)
	})
}

// hookIndexer connects the hook handler to the project queue and the full resync loop.
type hookIndexer struct {
	q *projectQueue
	s *Syncer
}

func (h hookIndexer) Enqueue(id int) string { return h.q.Enqueue(id) }

// RequestResync queues a full resync without waiting (coalesced with other requests).
func (h hookIndexer) RequestResync() { h.s.RequestAsync() }

// newHookSync builds the queue that runs Syncer.SyncOne for hook events.
func newHookSync(s *Syncer, workers int, log *slog.Logger) *projectQueue {
	return newProjectQueue(func(ctx context.Context, id int) error {
		out, name, err := s.SyncOne(ctx, id)
		s.recordHookSync(out)
		if err != nil {
			return err
		}
		log.Info("hook sync", "project_id", id, "outcome", string(out), "detail", name)
		return nil
	}, workers, log)
}
