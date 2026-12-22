// Command indexer keeps the Zoekt index in sync with GitLab (ADR-6 in docs/architecture.md).
//
//	indexer          run the service: full resync at startup, every INDEXER_RESYNC_INTERVAL and
//	                 on POST /admin/resync; /hooks/gitlab queues per-project syncs (GIT-10); /healthz, /status, /metrics
//	indexer resync   ask the running service for a full resync and wait for its summary
//	                 (docker compose exec indexer service resync)
//	indexer register-hook
//	                 create or update the GitLab system hook (or a project webhook) that points
//	                 at /hooks/gitlab (GIT-10; see README)
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "resync" {
		os.Exit(resyncCLI(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "register-hook" {
		os.Exit(registerHookCLI(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 {
		fmt.Fprintf(os.Stderr, "unknown command %q; usage: indexer [resync [-addr URL] [-no-wait] | register-hook -h]\n", os.Args[1])
		os.Exit(2)
	}
	os.Exit(serve())
}

func serve() int {
	var cfg config.Loader
	addr := cfg.String("LISTEN_ADDR", ":8081")
	log := httpx.NewLogger("indexer", cfg.String("LOG_LEVEL", "info"))
	slog.SetDefault(log) // the Zoekt library logs through slog's default logger
	hookSecret := cfg.String("GITLAB_HOOK_SECRET", "")
	gitlabURL := cfg.String("GITLAB_URL", "")
	internalURL := cfg.String("GITLAB_INTERNAL_URL", gitlabURL)
	token := cfg.String("GITLAB_INDEXER_TOKEN", "")
	interval := cfg.Duration("INDEXER_RESYNC_INTERVAL", time.Hour)
	concurrency := cfg.Int("INDEXER_CONCURRENCY", 2)
	maxFileSize := cfg.Int("INDEXER_MAX_FILE_SIZE", 2<<20)
	maxRepoSize := cfg.Int("INDEXER_MAX_REPO_SIZE", 2<<30)
	indexDir := cfg.String("INDEX_DIR", "/data/index")
	if token != "" && internalURL == "" {
		cfg.Required("GITLAB_URL") // records the error
	}
	if err := cfg.Err(); err != nil {
		log.Error("config", "err", err)
		return 2
	}
	if err := checkHookSecret(hookSecret); err != nil {
		log.Error("config", "err", err)
		return 2
	}
	if hookSecret == "" {
		log.Warn("GITLAB_HOOK_SECRET is not set; /hooks/gitlab answers 503")
	}
	shardDir := filepath.Join(indexDir, "shards")
	if err := os.MkdirAll(shardDir, 0o755); err != nil {
		log.Error("create shard dir", "dir", shardDir, "err", err)
		return 1
	}
	// Temporary clones (gitFetcher.cloneDir). Leftovers of a crashed run are removed at start.
	cloneDir := filepath.Join(indexDir, "clones")
	if err := os.RemoveAll(cloneDir); err != nil {
		log.Error("clean clone dir", "dir", cloneDir, "err", err)
		return 1
	}
	if err := os.MkdirAll(cloneDir, 0o755); err != nil {
		log.Error("create clone dir", "dir", cloneDir, "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var syncer *Syncer
	var sink hookSink
	hooks := &hookStats{c: &hookCounters{}}
	var adminToken *bool
	if token == "" {
		// Degraded, not fatal: the dev stack and the e2e route smoke test run without a token.
		log.Error("GITLAB_INDEXER_TOKEN is not set; resync disabled (see /status)")
	} else {
		gl, err := gitlab.New(internalURL, token, nil)
		if err != nil {
			log.Error("config", "err", err)
			return 2
		}
		if u, err := gl.CurrentUser(ctx); err != nil {
			log.Warn("could not check the indexer token", "err", err)
		} else {
			adminToken = &u.IsAdmin
			if !u.IsAdmin {
				log.Warn("GITLAB_INDEXER_TOKEN is not an admin token; only projects it can see are indexed", "user", u.Username)
			}
		}
		syncer = newSyncer(gl, gitFetcher{token: token, cloneDir: cloneDir, sizeMax: maxFileSize}, shardDir, gl.BaseURL(), maxFileSize, int64(maxRepoSize), concurrency, log)
		go syncer.Loop(ctx, interval)
		hooks.q = newHookSync(syncer, concurrency, log)
		hooks.q.Start(ctx)
		sink = hookIndexer{q: hooks.q, s: syncer}
		log.Info("resync enabled", "gitlab", gl.BaseURL(), "interval", interval.String(),
			"concurrency", concurrency, "max_file_size", maxFileSize, "max_repo_size", maxRepoSize, "shards", shardDir)
	}

	mux := http.NewServeMux()
	httpx.Health(mux, "indexer")
	mux.Handle("POST /hooks/gitlab", hookHandler(hookSecret, sink, hooks.c, log))
	mux.Handle("POST /admin/resync", adminResyncHandler(syncer))
	var src statusSource
	if syncer != nil {
		src = syncer
	}
	mux.Handle("GET /status", statusHandler(src, adminToken, hooks))
	mux.Handle("GET /metrics", metricsHandler(src, shardDir, adminToken, hooks))
	if err := httpx.Serve(log, addr, mux); err != nil {
		log.Error("serve", "err", err)
		return 1
	}
	return 0
}

// minHookSecretLen is the shortest accepted GITLAB_HOOK_SECRET. The secret is the only thing
// that authenticates /hooks/gitlab, which the proxy exposes publicly (ADR-4).
const minHookSecretLen = 16

// checkHookSecret rejects a GITLAB_HOOK_SECRET that is set but too short to resist guessing.
// Empty is allowed: /hooks/gitlab then answers 503.
func checkHookSecret(secret string) error {
	if secret != "" && len(secret) < minHookSecretLen {
		return fmt.Errorf("GITLAB_HOOK_SECRET must be at least %d characters (it is %d); generate one with `openssl rand -base64 32`",
			minHookSecretLen, len(secret))
	}
	return nil
}

// resyncCLI triggers POST /admin/resync on the running service.
func resyncCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("resync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	def := os.Getenv("LISTEN_ADDR")
	if def == "" {
		def = ":8081"
	}
	addr := fs.String("addr", localURL(def), "base URL of the running indexer")
	noWait := fs.Bool("no-wait", false, "only queue the resync")
	timeout := fs.Duration("timeout", 2*time.Hour, "how long to wait for the run")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	u := strings.TrimRight(*addr, "/") + "/admin/resync"
	if !*noWait {
		u += "?wait=true"
	}
	client := &http.Client{Timeout: *timeout}
	resp, err := client.Post(u, "application/json", nil)
	if err != nil {
		fmt.Fprintf(stderr, "resync: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var pretty any
	if json.Unmarshal(body, &pretty) == nil {
		out, _ := json.MarshalIndent(pretty, "", "  ")
		body = out
	}
	fmt.Fprintln(stdout, string(body))
	if resp.StatusCode >= 300 {
		fmt.Fprintf(stderr, "resync: HTTP %d\n", resp.StatusCode)
		return 1
	}
	return 0
}

// localURL turns a listen address (":8081", "0.0.0.0:8081") into a loopback URL.
func localURL(listen string) string {
	host, port, ok := strings.Cut(listen, ":")
	if !ok {
		return "http://" + listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	return "http://" + host + ":" + port
}
