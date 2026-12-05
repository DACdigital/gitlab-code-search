// Command mcp serves the MCP tools search_code and get_file (GIT-13) at /mcp. It reuses the
// API's permission code path (internal/authz, internal/search). Skeleton from GIT-6.
package main

import (
	"net/http"
	"os"

	"github.com/DACdigital/gitlab-code-search/internal/config"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

func main() {
	var cfg config.Loader
	addr := cfg.String("LISTEN_ADDR", ":8082")
	log := httpx.NewLogger("mcp", cfg.String("LOG_LEVEL", "info"))
	if err := cfg.Err(); err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	mux := http.NewServeMux()
	httpx.Health(mux, "mcp")
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotImplemented, "not implemented yet (GIT-13)")
	})
	if err := httpx.Serve(log, addr, mux); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
