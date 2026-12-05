// Command indexer keeps the Zoekt index in sync with GitLab: full resync (GIT-9) and the
// hook endpoint /hooks/gitlab (GIT-10). Skeleton from GIT-6: only the hook token check exists.
package main

import (
	"net/http"
	"os"

	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

func main() {
	var cfg config.Loader
	addr := cfg.String("LISTEN_ADDR", ":8081")
	log := httpx.NewLogger("indexer", cfg.String("LOG_LEVEL", "info"))
	hookSecret := cfg.String("GITLAB_HOOK_SECRET", "")
	if err := cfg.Err(); err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	if hookSecret == "" {
		log.Warn("GITLAB_HOOK_SECRET is not set; /hooks/gitlab answers 503")
	}
	mux := http.NewServeMux()
	httpx.Health(mux, "indexer")
	mux.Handle("POST /hooks/gitlab", hookHandler(hookSecret))
	if err := httpx.Serve(log, addr, mux); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
