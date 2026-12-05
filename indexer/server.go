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

// statusHandler serves GET /status: last resync summary and counters as JSON.
func statusHandler(src statusSource, adminToken *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if src == nil {
			httpx.JSON(w, http.StatusOK, Status{ResyncEnabled: false, Counters: map[string]int64{}})
			return
		}
		st := src.Status()
		st.AdminToken = adminToken
		httpx.JSON(w, http.StatusOK, st)
	})
}

// metricsHandler serves GET /metrics in the Prometheus text format (no client library needed).
func metricsHandler(src statusSource, shardDir string, adminToken *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		writeMetrics(w, src, shardDir, adminToken)
	})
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
