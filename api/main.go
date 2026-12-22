// Command api serves sign-in (GIT-11) and the permission-aware search API (GIT-12) under
// /app/api. The proxy does not strip the prefix.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
	"github.com/DACdigital/gitlab-code-search/internal/search"
	"github.com/DACdigital/gitlab-code-search/internal/session"
)

func main() {
	var cfg config.Loader
	addr := cfg.String("LISTEN_ADDR", ":8080")
	log := httpx.NewLogger("api", cfg.String("LOG_LEVEL", "info"))
	gitlabURL := cfg.Required("GITLAB_URL")
	ac := authConfig{
		PublicURL:         cfg.String("PUBLIC_URL", "http://localhost:8080"),
		GitLabURL:         gitlabURL,
		GitLabInternalURL: cfg.String("GITLAB_INTERNAL_URL", gitlabURL),
		ClientID:          cfg.Required("OAUTH_CLIENT_ID"),
		ClientSecret:      cfg.Secret("OAUTH_CLIENT_SECRET"),
		Scopes:            strings.Fields(cfg.String("OAUTH_SCOPES", "openid profile read_api")),
		SessionTTL:        cfg.Duration("SESSION_TTL", 8*time.Hour),
		CookieSecure:      cfg.Bool("COOKIE_SECURE", false),
	}
	// A browser on an https PUBLIC_URL must never send the session cookie over plain HTTP, so
	// Secure is implied there; COOKIE_SECURE=true only matters for a non-https PUBLIC_URL.
	ac.CookieSecure = ac.CookieSecure || strings.HasPrefix(strings.ToLower(ac.PublicURL), "https://")
	cacheTTL := cfg.Duration("PERMISSION_CACHE_TTL", 60*time.Second)
	zoektURL := cfg.String("ZOEKT_URL", "http://zoekt-webserver:6070")
	searchTimeout := cfg.Duration("SEARCH_TIMEOUT", 10*time.Second)
	maxMatches := cfg.Int("SEARCH_MAX_MATCHES", 500)
	rawSecret := cfg.Secret("SESSION_SECRET")
	storePath := cfg.String("SESSION_STORE_PATH", "/data/sessions/sessions.db")
	if err := cfg.Err(); err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	secret, err := session.DecodeSecret(rawSecret)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	store, err := session.Open(storePath, secret)
	if err != nil {
		log.Error("session store", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	a, err := newAuth(ac, log, store, secret)
	if err != nil {
		log.Error("auth", "err", err)
		os.Exit(1)
	}
	sa, err := newSearchAPI(a, ac.GitLabInternalURL, cacheTTL, zoektURL, searchTimeout, maxMatches)
	if err != nil {
		log.Error("search", "err", err)
		os.Exit(1)
	}
	go sweep(log, store)
	// Bounded answers only (no streaming): sign-in redirects, search (SEARCH_TIMEOUT plus the
	// permission lookup, at most 60 s) and file reads (30 s GitLab timeout).
	if err := httpx.Serve(log, addr, httpx.WriteDeadline(writeDeadline, newMux(a, sa))); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}

// writeDeadline bounds the time to answer one request (httpx.WriteDeadline).
const writeDeadline = 2 * time.Minute

// newSearchAPI wires the permission resolver, Zoekt and GitLab file access (GIT-12).
func newSearchAPI(a *auth, gitlabInternal string, cacheTTL time.Duration, zoektURL string, timeout time.Duration, maxMatches int) (*searchAPI, error) {
	resolver, err := authz.NewResolver(authz.Config{GitLabURL: gitlabInternal, TTL: cacheTTL})
	if err != nil {
		return nil, err
	}
	a.onSignOut = resolver.Forget
	return &searchAPI{
		auth:  a,
		authz: resolver,
		search: &search.Service{
			Backend:    &search.HTTPBackend{URL: zoektURL, Client: &http.Client{Timeout: timeout + 10*time.Second}},
			GitLabURL:  a.cfg.GitLabURL,
			Timeout:    timeout,
			MaxMatches: maxMatches,
			Log:        a.log,
		},
		files: &search.Files{
			GitLabInternalURL: gitlabInternal,
			GitLabURL:         a.cfg.GitLabURL,
			HTTPClient:        &http.Client{Timeout: 30 * time.Second},
		},
		limit: search.NewLimiter(search.MaxConcurrentPerToken),
	}, nil
}

func newMux(a *auth, s *searchAPI) *http.ServeMux {
	mux := http.NewServeMux()
	httpx.Health(mux, "api")
	mux.HandleFunc("GET /app/api/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "api"})
	})
	a.routes(mux)
	s.routes(mux)
	// Any other /app/api path: 401 without a session, 404 with one.
	mux.Handle("/app/api/", a.requireSession(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotFound, "not found")
	})))
	return mux
}

// sweep removes expired sessions from the store every 10 minutes.
func sweep(log *slog.Logger, store *session.Store) {
	for range time.Tick(10 * time.Minute) {
		if n, err := store.Sweep(); err != nil {
			log.Warn("session sweep", "err", err)
		} else if n > 0 {
			log.Info("session sweep", "removed", n)
		}
	}
}
