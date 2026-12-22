package main

// Permission-aware search API (GIT-12): GET /app/api/search and GET /app/api/file.
// Contract: docs/openapi.yaml. Permission model: ADR-5 in docs/architecture.md.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
	"github.com/DACdigital/gitlab-code-search/internal/httpx"
	"github.com/DACdigital/gitlab-code-search/internal/search"
)

type searchAPI struct {
	auth   *auth
	authz  *authz.Resolver
	search *search.Service
	files  *search.Files
	limit  *search.Limiter // concurrent searches per token
}

func (s *searchAPI) routes(mux *http.ServeMux) {
	mux.Handle("GET /app/api/search", s.requireUser(s.handleSearch))
	mux.Handle("GET /app/api/file", s.requireUser(s.handleFile))
}

type userCtxKey struct{}

// caller is the authenticated user of a search or file request.
type caller struct {
	token     string
	sessionID string // empty for bearer-token requests
	access    *authz.Access
}

// requireUser authenticates with the session cookie or, for scripts and tests, with
// "Authorization: Bearer <GitLab token>" (a PAT or OAuth token; no cookie is involved, so
// there is no CSRF exposure). It then resolves the readable-project set. A token GitLab
// rejects ends the session (401); a GitLab outage is 503.
func (s *searchAPI) requireUser(h func(http.ResponseWriter, *http.Request, *caller)) http.Handler {
	withAccess := func(w http.ResponseWriter, r *http.Request, c *caller) {
		acc, err := s.authz.Resolve(r.Context(), c.token)
		switch {
		case errors.Is(err, authz.ErrUnauthenticated):
			s.unauthenticated(w, c)
			return
		case err != nil:
			s.auth.log.Warn("authz: resolve failed", "err", err)
			httpx.Error(w, http.StatusServiceUnavailable, "gitlab unavailable")
			return
		}
		c.access = acc
		h(w, r, c)
	}
	sessionHandler := s.auth.requireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := sessionFrom(r.Context())
		withAccess(w, r, &caller{token: a.Session.AccessToken, sessionID: a.ID})
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("Authorization"); h != "" {
			tok, ok := strings.CutPrefix(h, "Bearer ")
			if !ok || strings.TrimSpace(tok) == "" {
				unauthenticated(w)
				return
			}
			withAccess(w, r, &caller{token: strings.TrimSpace(tok)})
			return
		}
		sessionHandler.ServeHTTP(w, r)
	})
}

// unauthenticated ends the session of a token GitLab no longer accepts (revoked token,
// blocked user) and answers 401.
func (s *searchAPI) unauthenticated(w http.ResponseWriter, c *caller) {
	s.authz.Forget(c.token)
	if c.sessionID != "" {
		_ = s.auth.store.Delete(c.sessionID)
		s.auth.clearCookie(w, sessionCookie, cookiePath)
	}
	unauthenticated(w)
}

func (s *searchAPI) handleSearch(w http.ResponseWriter, r *http.Request, c *caller) {
	req, err := search.ParseQuery(r.URL.Query())
	if err != nil {
		s.fail(w, err)
		return
	}
	release, ok := s.limit.Acquire(c.token)
	if !ok {
		s.fail(w, search.ErrBusy)
		return
	}
	defer release()
	res, err := s.search.Search(r.Context(), c.access, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (s *searchAPI) handleFile(w http.ResponseWriter, r *http.Request, c *caller) {
	q := r.URL.Query()
	f, err := s.files.Get(r.Context(), c.access, c.token, search.FileRequest{
		Project: q.Get("project"), Path: q.Get("path"), Ref: q.Get("ref"),
	})
	if errors.Is(err, search.ErrUnauthenticated) {
		s.unauthenticated(w, c)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, f)
}

// fail maps service errors to HTTP statuses. Messages of 400s are meant for users; others
// are logged and replaced by a generic text.
func (s *searchAPI) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, search.ErrInvalid):
		httpx.Error(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), search.ErrInvalid.Error()+": "))
	case errors.Is(err, search.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "not found")
	case errors.Is(err, search.ErrBusy):
		w.Header().Set("Retry-After", "1")
		httpx.Error(w, http.StatusTooManyRequests, search.ErrBusy.Error())
	case errors.Is(err, search.ErrTooLarge):
		s.auth.log.Warn("search: reply too large", "err", err)
		httpx.Error(w, http.StatusBadGateway, search.ErrTooLarge.Error())
	case errors.Is(err, context.DeadlineExceeded):
		s.auth.log.Warn("search: timeout", "err", err)
		httpx.Error(w, http.StatusGatewayTimeout, "search timed out")
	case errors.Is(err, search.ErrUnavailable):
		s.auth.log.Warn("search: backend unavailable", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "search unavailable")
	default:
		s.auth.log.Error("search: internal error", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
	}
}
