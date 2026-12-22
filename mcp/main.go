// Command mcp serves the MCP tools search_code and get_file (GIT-13): streamable HTTP at /mcp
// (MCP_TRANSPORT=http, token per request) or stdio (MCP_TRANSPORT=stdio, token from
// GITLAB_TOKEN). It reuses the API's permission code path (internal/authz, internal/search).
// Client setup: docs/mcp.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
	"github.com/DACdigital/gitlab-code-search/internal/search"
)

func main() {
	var cfg config.Loader
	transport := strings.ToLower(cfg.String("MCP_TRANSPORT", "http"))
	level := cfg.String("LOG_LEVEL", "info")
	// stdout carries the protocol in stdio mode, so logs go to stderr there.
	log := httpx.NewLogger("mcp", level)
	if transport == "stdio" {
		log = slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel(level)})).With("service", "mcp")
	}
	addr := cfg.String("LISTEN_ADDR", ":8082")
	gitlabURL := cfg.Required("GITLAB_URL")
	gitlabInternal := cfg.String("GITLAB_INTERNAL_URL", gitlabURL)
	cacheTTL := cfg.Duration("PERMISSION_CACHE_TTL", 60*time.Second)
	zoektURL := cfg.String("ZOEKT_URL", "http://zoekt-webserver:6070")
	searchTimeout := cfg.Duration("SEARCH_TIMEOUT", 10*time.Second)
	maxMatches := cfg.Int("SEARCH_MAX_MATCHES", 500)
	var token string
	switch transport {
	case "stdio":
		token = cfg.Secret("GITLAB_TOKEN")
	case "http":
		if os.Getenv("GITLAB_TOKEN") != "" {
			// A server-wide token would let every caller act as its owner.
			log.Error("config", "err", "GITLAB_TOKEN is only for MCP_TRANSPORT=stdio; HTTP clients send their own token")
			os.Exit(2)
		}
	default:
		log.Error("config", "err", fmt.Sprintf("MCP_TRANSPORT must be http or stdio, not %q", transport))
		os.Exit(2)
	}
	if err := cfg.Err(); err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	t, err := newTools(log, gitlabURL, gitlabInternal, cacheTTL, zoektURL, searchTimeout, maxMatches)
	if err != nil {
		log.Error("init", "err", err)
		os.Exit(1)
	}

	if transport == "stdio" {
		t.stdioToken = token
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		// Fail fast on a token GitLab rejects; a GitLab outage only warns (calls retry).
		if _, err := t.authz.Resolve(ctx, token); errors.Is(err, authz.ErrUnauthenticated) {
			log.Error("GITLAB_TOKEN rejected by GitLab (invalid, expired, revoked, or the user is blocked)")
			os.Exit(2)
		} else if err != nil {
			log.Warn("GitLab not reachable at startup", "err", err)
		}
		if err := t.newServer().Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			log.Error("stdio", "err", err)
			os.Exit(1)
		}
		return
	}

	// The MCP handler is stateless with JSON responses: GET (the SSE stream) answers 405 and
	// every POST gets one bounded JSON answer, so a write deadline cannot cut a stream.
	if err := httpx.Serve(log, addr, httpx.WriteDeadline(writeDeadline, newMux(t))); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}

// writeDeadline bounds the time to answer one request (httpx.WriteDeadline): permission lookup
// (at most 60 s) plus SEARCH_TIMEOUT or a file read (30 s).
const writeDeadline = 2 * time.Minute

// newTools wires the permission resolver, Zoekt and GitLab file access exactly like the API
// (api/main.go newSearchAPI).
func newTools(log *slog.Logger, gitlabURL, gitlabInternal string, cacheTTL time.Duration, zoektURL string, timeout time.Duration, maxMatches int) (*tools, error) {
	resolver, err := authz.NewResolver(authz.Config{GitLabURL: gitlabInternal, TTL: cacheTTL})
	if err != nil {
		return nil, err
	}
	gitlabURL = strings.TrimRight(gitlabURL, "/")
	return &tools{
		authz: resolver,
		search: &search.Service{
			Backend:    &search.HTTPBackend{URL: zoektURL, Client: &http.Client{Timeout: timeout + 10*time.Second}},
			GitLabURL:  gitlabURL,
			Timeout:    timeout,
			MaxMatches: maxMatches,
			Log:        log,
		},
		files: &search.Files{
			GitLabInternalURL: gitlabInternal,
			GitLabURL:         gitlabURL,
			HTTPClient:        &http.Client{Timeout: 30 * time.Second},
		},
		limit: search.NewLimiter(search.MaxConcurrentPerToken),
		log:   log,
	}, nil
}

func newMux(t *tools) *http.ServeMux {
	mux := http.NewServeMux()
	httpx.Health(mux, "mcp")
	h := t.httpHandler()
	mux.Handle("/mcp", h)
	mux.Handle("/mcp/", h)
	return mux
}

func logLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}
