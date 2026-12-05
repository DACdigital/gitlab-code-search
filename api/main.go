// Command api serves sign-in (GIT-11) and the permission-aware search API (GIT-12) under
// /app/api. The proxy does not strip the prefix. Skeleton from GIT-6.
package main

import (
	"net/http"
	"os"

	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

func main() {
	var cfg config.Loader
	addr := cfg.String("LISTEN_ADDR", ":8080")
	log := httpx.NewLogger("api", cfg.String("LOG_LEVEL", "info"))
	if err := cfg.Err(); err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	if err := httpx.Serve(log, addr, newMux()); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}

func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	httpx.Health(mux, "api")
	mux.HandleFunc("GET /app/api/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "api"})
	})
	mux.HandleFunc("/app/api/", func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotImplemented, "not implemented yet (GIT-11, GIT-12)")
	})
	return mux
}
