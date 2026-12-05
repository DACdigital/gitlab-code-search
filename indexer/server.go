package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

// statusSource is implemented by *Syncer; nil means resync is disabled (no token).
type statusSource interface{ Status() Status }

// adminResyncHandler serves POST /admin/resync (internal port only; the proxy does not route
// it, ADR-4). Default: queue a run and answer 202. With ?wait=true: answer when that run has
// finished, 200 if it succeeded, 500 otherwise, with the summary as body.
func adminResyncHandler(s *Syncer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s == nil {
			httpx.Error(w, http.StatusServiceUnavailable, "resync disabled: GITLAB_INDEXER_TOKEN is not set")
			return
		}
		done, err := s.Request(r.Context())
		if err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "could not queue resync")
			return
		}
		if r.URL.Query().Get("wait") != "true" {
			httpx.JSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
			return
		}
		select {
		case sum := <-done:
			code := http.StatusOK
			if !sum.OK() {
				code = http.StatusInternalServerError
			}
			httpx.JSON(w, code, sum)
		case <-r.Context().Done():
		}
	})
}

// hookStats exposes the hook queue and event counters (GIT-10); q is nil without a token.
type hookStats struct {
	q *projectQueue
	c *hookCounters
}

func (h *hookStats) fill(st *Status) {
	if h == nil {
		return
	}
	if h.c != nil {
		st.HookEvents = h.c.snapshot()
	}
	if h.q != nil {
		qs := h.q.Status()
		st.HookQueue = &qs
	}
}

// statusHandler serves GET /status: last resync summary, counters, hook queue as JSON.
func statusHandler(src statusSource, adminToken *bool, hooks *hookStats) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		st := Status{ResyncEnabled: false, Counters: map[string]int64{}}
		if src != nil {
			st = src.Status()
			st.AdminToken = adminToken
		}
		hooks.fill(&st)
		httpx.JSON(w, http.StatusOK, st)
	})
}

// metricsHandler serves GET /metrics in the Prometheus text format (no client library needed).
func metricsHandler(src statusSource, shardDir string, adminToken *bool, hooks *hookStats) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		writeMetrics(w, src, shardDir, adminToken)
		writeHookMetrics(w, hooks)
	})
}

// writeHookMetrics writes the gcs_indexer_hook_* series (GIT-10).
func writeHookMetrics(w io.Writer, hooks *hookStats) {
	var st Status
	hooks.fill(&st)
	g := func(name, help, typ string, lines ...string) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
		for _, l := range lines {
			fmt.Fprintf(w, "%s%s\n", name, l)
		}
	}
	keys := make([]string, 0, len(st.HookEvents))
	for k := range st.HookEvents {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		event, action, _ := strings.Cut(k, "/")
		lines = append(lines, fmt.Sprintf(`{event=%q,action=%q} %d`, event, action, st.HookEvents[k]))
	}
	g("gcs_indexer_hook_events_total", "Hook calls by event and action (rejected = bad token or payload).", "counter", lines...)
	if q := st.HookQueue; q != nil {
		g("gcs_indexer_hook_queue", "Hook-triggered project syncs by state.", "gauge",
			fmt.Sprintf(`{state="queued"} %d`, q.Queued),
			fmt.Sprintf(`{state="running"} %d`, q.Running),
			fmt.Sprintf(`{state="retrying"} %d`, q.Retrying))
		g("gcs_indexer_hook_syncs_total", "Hook-triggered project syncs by result.", "counter",
			fmt.Sprintf(`{result="ok"} %d`, q.Counters["synced"]),
			fmt.Sprintf(`{result="failed"} %d`, q.Counters["failed"]),
			fmt.Sprintf(`{result="gave_up"} %d`, q.Counters["gave_up"]))
	}
}

func writeMetrics(w io.Writer, src statusSource, shardDir string, adminToken *bool) {
	g := func(name, help, typ string, lines ...string) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
		for _, l := range lines {
			fmt.Fprintf(w, "%s%s\n", name, l)
		}
	}
	b := func(v bool) string {
		if v {
			return " 1"
		}
		return " 0"
	}
	n, size := shardStats(shardDir)
	g("gcs_indexer_shards", "Zoekt shard files on disk.", "gauge", fmt.Sprintf(" %d", n))
	g("gcs_indexer_shard_bytes", "Total size of the shard files.", "gauge", fmt.Sprintf(" %d", size))
	g("gcs_indexer_resync_enabled", "1 if GITLAB_INDEXER_TOKEN is set.", "gauge", b(src != nil))
	if adminToken != nil {
		g("gcs_indexer_token_is_admin", "1 if the indexer token belongs to an admin (sees all projects).", "gauge", b(*adminToken))
	}
	if src == nil {
		return
	}
	st := src.Status()
	g("gcs_indexer_resync_running", "1 while a full resync runs.", "gauge", b(st.Running))
	g("gcs_indexer_resync_runs_total", "Finished full resyncs.", "counter",
		fmt.Sprintf(`{result="ok"} %d`, st.Counters["runs_ok"]),
		fmt.Sprintf(`{result="error"} %d`, st.Counters["runs_error"]))
	g("gcs_indexer_repos_indexed_total", "Repositories (re)indexed.", "counter", fmt.Sprintf(" %d", st.Counters["indexed"]))
	g("gcs_indexer_repos_removed_total", "Repositories removed from the index.", "counter", fmt.Sprintf(" %d", st.Counters["removed"]))
	g("gcs_indexer_repo_failures_total", "Repository index failures.", "counter", fmt.Sprintf(" %d", st.Counters["failed"]))
	if !st.LastSuccess.IsZero() {
		g("gcs_indexer_resync_last_success_timestamp_seconds", "End of the last resync without errors.", "gauge",
			fmt.Sprintf(" %d", st.LastSuccess.Unix()))
	}
	if l := st.Last; l != nil {
		g("gcs_indexer_resync_last_duration_seconds", "Duration of the last resync.", "gauge", fmt.Sprintf(" %.3f", l.DurationS))
		lines := []string{
			fmt.Sprintf(`{state="indexed"} %d`, l.Indexed),
			fmt.Sprintf(`{state="unchanged"} %d`, l.Unchanged),
			fmt.Sprintf(`{state="empty"} %d`, l.Empty),
			fmt.Sprintf(`{state="failed"} %d`, l.Failed),
		}
		reasons := make([]string, 0, len(l.Excluded))
		for k := range l.Excluded {
			reasons = append(reasons, k)
		}
		sort.Strings(reasons)
		for _, k := range reasons {
			lines = append(lines, fmt.Sprintf(`{state="excluded_%s"} %d`, k, l.Excluded[k]))
		}
		g("gcs_indexer_last_resync_projects", "Projects by outcome in the last resync.", "gauge", lines...)
	}
}

func shardStats(dir string) (n int, size int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".zoekt") {
			continue
		}
		n++
		if fi, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
			size += fi.Size()
		}
	}
	return n, size
}
