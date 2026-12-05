// Command api serves sign-in (GIT-11) and the permission-aware search API (GIT-12) under
// /app/api. The proxy does not strip the prefix.
package main

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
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
	go sweep(log, store)
	if err := httpx.Serve(log, addr, newMux(a)); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}

func newMux(a *auth) *http.ServeMux {
	mux := http.NewServeMux()
	httpx.Health(mux, "api")
	mux.HandleFunc("GET /app/api/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "api"})
	})
	a.routes(mux)
	// Everything else under /app/api needs a session; the search routes come with GIT-12.
	mux.Handle("/app/api/", a.requireSession(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotImplemented, "not implemented yet (GIT-12)")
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
