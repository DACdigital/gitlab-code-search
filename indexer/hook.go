package main

import (
	"crypto/subtle"
	"net/http"

	"github.com/DACdigital/gitlab-code-search/internal/httpx"
)

// hookHandler accepts GitLab system hook and webhook calls (ADR-6). It compares
// X-Gitlab-Token with the configured secret in constant time: no secret configured -> 503,
// wrong or missing token -> 401, otherwise 202. GIT-10 adds parsing and queueing.
func hookHandler(secret string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret == "" {
			httpx.Error(w, http.StatusServiceUnavailable, "hook secret not configured")
			return
		}
		got := r.Header.Get("X-Gitlab-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			httpx.Error(w, http.StatusUnauthorized, "invalid X-Gitlab-Token")
			return
		}
		httpx.JSON(w, http.StatusAccepted, map[string]string{
			"status": "accepted",
			"note":   "event not processed yet (GIT-10)",
		})
	})
}
