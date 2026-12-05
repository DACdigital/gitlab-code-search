package main

// GitLab sign-in (GIT-11): OAuth2 authorization code flow with PKCE (S256) and state,
// server-side sessions, token refresh, sign-out and /app/api/me. Routes: docs/auth.md.

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/DACdigital/gitlab-code-search/internal/httpx"
	"github.com/DACdigital/gitlab-code-search/internal/session"
)

const (
	sessionCookie = "gcs_session"
	stateCookie   = "gcs_oauth_state"
	cookiePath    = "/app"
	statePath     = "/app/api/auth"
	stateTTL      = 10 * time.Minute
	// Refresh the access token when it expires within this window.
	refreshLeeway = 60 * time.Second
	defaultReturn = "/app/"
)

// authConfig is the sign-in configuration, read from the environment in main (ADR-7).
type authConfig struct {
	PublicURL         string // external base URL of this product
	GitLabURL         string // browser-facing GitLab (authorize redirect)
	GitLabInternalURL string // server-to-server GitLab (token, revoke, REST)
	ClientID          string
	ClientSecret      string
	Scopes            []string
	SessionTTL        time.Duration
	CookieSecure      bool
}

type auth struct {
	cfg        authConfig
	log        *slog.Logger
	oauth      *oauth2.Config
	store      *session.Store
	state      *session.Sealer
	httpClient *http.Client
	now        func() time.Time
	refreshMu  sync.Mutex // GitLab rotates refresh tokens: refresh one session at a time
	// onSignOut is called with the access token of a session that ends (sign-out, revoked
	// token); the search API drops its cached permissions (ADR-5).
	onSignOut func(token string)
}

func newAuth(cfg authConfig, log *slog.Logger, store *session.Store, secret []byte) (*auth, error) {
	state, err := session.NewSealer(secret, "gitlab-code-search oauth state v1")
	if err != nil {
		return nil, err
	}
	pub := strings.TrimRight(cfg.PublicURL, "/")
	gl := strings.TrimRight(cfg.GitLabURL, "/")
	internal := strings.TrimRight(cfg.GitLabInternalURL, "/")
	if internal == "" {
		internal = gl
	}
	cfg.PublicURL, cfg.GitLabURL, cfg.GitLabInternalURL = pub, gl, internal
	return &auth{
		cfg: cfg,
		log: log,
		oauth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Scopes:       cfg.Scopes,
			RedirectURL:  pub + "/app/api/auth/callback",
			Endpoint: oauth2.Endpoint{
				AuthURL:   gl + "/oauth/authorize",
				TokenURL:  internal + "/oauth/token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
		},
		store:      store,
		state:      state,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		now:        time.Now,
	}, nil
}

func (a *auth) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/api/auth/login", a.handleLogin)
	mux.HandleFunc("GET /app/api/auth/callback", a.handleCallback)
	mux.HandleFunc("POST /app/api/auth/logout", a.handleLogout)
	mux.Handle("GET /app/api/me", a.requireSession(http.HandlerFunc(a.handleMe)))
}

// ---- login -------------------------------------------------------------------

type pendingLogin struct {
	State    string    `json:"s"`
	Verifier string    `json:"v"`
	ReturnTo string    `json:"r"`
	Expires  time.Time `json:"e"`
}

func (a *auth) handleLogin(w http.ResponseWriter, r *http.Request) {
	p := pendingLogin{
		State:    session.RandomToken(32),
		Verifier: oauth2.GenerateVerifier(),
		ReturnTo: safeReturnTo(r.URL.Query().Get("return_to")),
		Expires:  a.now().Add(stateTTL),
	}
	plain, _ := json.Marshal(p)
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookie,
		Value:    base64.RawURLEncoding.EncodeToString(a.state.Seal(plain, []byte(stateCookie))),
		Path:     statePath,
		MaxAge:   int(stateTTL / time.Second),
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode, // must survive the top-level redirect back from GitLab
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, a.oauth.AuthCodeURL(p.State, oauth2.S256ChallengeOption(p.Verifier)), http.StatusFound)
}

// safeReturnTo accepts only local paths under /app, so sign-in cannot be used as an open redirect.
func safeReturnTo(s string) string {
	if s == "" || strings.HasPrefix(s, "//") || strings.ContainsAny(s, "\\\r\n\t") {
		return defaultReturn
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !strings.HasPrefix(u.Path, "/") {
		return defaultReturn
	}
	clean := path.Clean(u.Path)
	if clean != "/app" && !strings.HasPrefix(clean, "/app/") {
		return defaultReturn
	}
	if strings.HasPrefix(clean, "/app/api/") || clean == "/app/api" {
		return defaultReturn
	}
	return s
}

// ---- callback ----------------------------------------------------------------

// Login error codes passed to the web app as /app/?login_error=<code> (docs/auth.md).
const (
	errAccessDenied   = "access_denied"
	errAuthorization  = "authorization_failed"
	errInvalidState   = "invalid_state"
	errInvalidRequest = "invalid_request"
	errExchange       = "token_exchange_failed"
	errGitLab         = "gitlab_unavailable"
	errInternal       = "internal_error"
)

func (a *auth) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pending, stateErr := a.readPending(r)
	a.clearCookie(w, stateCookie, statePath) // single use, whatever happens next

	if e := q.Get("error"); e != "" {
		code := errAuthorization
		if e == "access_denied" {
			code = errAccessDenied
		}
		a.log.Info("login: authorization error from GitLab", "error", e)
		a.loginFailed(w, r, code)
		return
	}
	if stateErr != nil {
		a.log.Warn("login: state cookie rejected", "reason", stateErr.Error())
		a.loginFailed(w, r, errInvalidState)
		return
	}
	if got := q.Get("state"); got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(pending.State)) != 1 {
		a.log.Warn("login: state mismatch")
		a.loginFailed(w, r, errInvalidState)
		return
	}
	code := q.Get("code")
	if code == "" {
		a.loginFailed(w, r, errInvalidRequest)
		return
	}

	ctx, cancel := context.WithTimeout(a.oauthCtx(r.Context()), 15*time.Second)
	defer cancel()
	tok, err := a.oauth.Exchange(ctx, code, oauth2.VerifierOption(pending.Verifier))
	if err != nil {
		a.log.Warn("login: token exchange failed", "err", redactOAuthErr(err))
		a.loginFailed(w, r, errExchange)
		return
	}
	user, err := a.fetchUser(ctx, tok.AccessToken)
	if err != nil {
		a.log.Warn("login: GET /api/v4/user failed", "err", err)
		if errors.Is(err, errUnauthorized) {
			a.loginFailed(w, r, errExchange)
		} else {
			a.loginFailed(w, r, errGitLab)
		}
		return
	}

	// Session fixation: always issue a fresh ID and drop any previous session.
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = a.store.Delete(c.Value)
	}
	now := a.now()
	id, err := a.store.Create(&session.Session{
		User:         *user,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenExpiry:  a.expiry(tok),
		CreatedAt:    now,
		ExpiresAt:    now.Add(a.cfg.SessionTTL),
	})
	if err != nil {
		a.log.Error("login: store session", "err", err)
		a.loginFailed(w, r, errInternal)
		return
	}
	http.SetCookie(w, a.sessionCookie(id))
	a.log.Info("login: signed in", "user_id", user.ID, "username", user.Username)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, pending.ReturnTo, http.StatusFound)
}

func (a *auth) readPending(r *http.Request) (*pendingLogin, error) {
	c, err := r.Cookie(stateCookie)
	if err != nil {
		return nil, errors.New("missing state cookie")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil, errors.New("malformed state cookie")
	}
	plain, err := a.state.Open(sealed, []byte(stateCookie))
	if err != nil {
		return nil, errors.New("state cookie does not authenticate")
	}
	var p pendingLogin
	if err := json.Unmarshal(plain, &p); err != nil || p.State == "" || p.Verifier == "" {
		return nil, errors.New("malformed state cookie payload")
	}
	if !a.now().Before(p.Expires) {
		return nil, errors.New("state cookie expired")
	}
	p.ReturnTo = safeReturnTo(p.ReturnTo)
	return &p, nil
}

func (a *auth) loginFailed(w http.ResponseWriter, r *http.Request, code string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, defaultReturn+"?login_error="+url.QueryEscape(code), http.StatusFound)
}

// ---- logout ------------------------------------------------------------------

func (a *auth) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !a.sameOrigin(r) {
		httpx.Error(w, http.StatusForbidden, "cross-origin request")
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		if sess, err := a.store.Get(c.Value); err == nil {
			a.revoke(r.Context(), sess.AccessToken)
			a.signedOut(sess.AccessToken)
		}
		if err := a.store.Delete(c.Value); err != nil {
			a.log.Error("logout: delete session", "err", err)
		}
	}
	a.clearCookie(w, sessionCookie, cookiePath)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// sameOrigin is CSRF defense in depth for state-changing requests (the cookie is already
// SameSite=Lax): a present Origin header must match PUBLIC_URL.
func (a *auth) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	pu, err := url.Parse(a.cfg.PublicURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(o, pu.Scheme+"://"+pu.Host)
}

// revoke asks GitLab to revoke the access token (and with it the refresh token). Best effort:
// sign-out succeeds locally even if GitLab is unreachable.
func (a *auth) revoke(ctx context.Context, token string) {
	if token == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	form := url.Values{"token": {token}, "client_id": {a.cfg.ClientID}, "client_secret": {a.cfg.ClientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.GitLabInternalURL+"/oauth/revoke", strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		a.log.Warn("logout: token revoke failed", "err", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		a.log.Warn("logout: token revoke failed", "status", resp.StatusCode)
	}
}

// ---- session middleware, refresh, /me ------------------------------------------

type ctxKey struct{}

// authed is the signed-in session attached to the request context by requireSession.
type authed struct {
	ID      string
	Session *session.Session
}

// sessionFrom returns the session set by requireSession. GIT-12 handlers use
// sessionFrom(r.Context()).Session.AccessToken to call GitLab as the user.
func sessionFrom(ctx context.Context) *authed {
	s, _ := ctx.Value(ctxKey{}).(*authed)
	return s
}

// requireSession answers 401 without a live session and refreshes the GitLab access token
// when it is about to expire. A failed refresh ends the session (401).
func (a *auth) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			unauthenticated(w)
			return
		}
		sess, err := a.store.Get(c.Value)
		if err != nil {
			a.clearCookie(w, sessionCookie, cookiePath)
			unauthenticated(w)
			return
		}
		if a.needsRefresh(sess) {
			sess, err = a.refresh(r.Context(), c.Value)
			if errors.Is(err, errUnauthorized) {
				a.clearCookie(w, sessionCookie, cookiePath)
				unauthenticated(w)
				return
			}
			if err != nil {
				httpx.Error(w, http.StatusServiceUnavailable, "gitlab unavailable")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &authed{ID: c.Value, Session: sess})))
	})
}

func (a *auth) needsRefresh(s *session.Session) bool {
	return !s.TokenExpiry.IsZero() && !a.now().Add(refreshLeeway).Before(s.TokenExpiry)
}

// refresh renews the access token of session id. It re-reads the session under a lock so
// concurrent requests reuse one refresh instead of burning the rotated refresh token twice.
func (a *auth) refresh(ctx context.Context, id string) (*session.Session, error) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	sess, err := a.store.Get(id)
	if err != nil {
		return nil, errUnauthorized
	}
	if !a.needsRefresh(sess) {
		return sess, nil // another request refreshed it meanwhile
	}
	if sess.RefreshToken == "" {
		_ = a.store.Delete(id)
		return nil, errUnauthorized
	}
	ctx, cancel := context.WithTimeout(a.oauthCtx(ctx), 15*time.Second)
	defer cancel()
	tok, err := a.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: sess.RefreshToken}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode >= 400 && re.Response.StatusCode < 500 {
			a.log.Info("session: refresh rejected, signing out", "user_id", sess.User.ID, "err", redactOAuthErr(err))
			_ = a.store.Delete(id)
			return nil, errUnauthorized
		}
		a.log.Warn("session: refresh failed", "err", redactOAuthErr(err))
		return nil, err
	}
	sess.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		sess.RefreshToken = tok.RefreshToken
	}
	sess.TokenExpiry = a.expiry(tok)
	if err := a.store.Put(id, sess); err != nil {
		return nil, err
	}
	a.log.Info("session: token refreshed", "user_id", sess.User.ID)
	return sess, nil
}

// handleMe returns the signed-in user. It asks GitLab every time, so a blocked user or a
// revoked token ends the session at once (ADR-5).
func (a *auth) handleMe(w http.ResponseWriter, r *http.Request) {
	s := sessionFrom(r.Context())
	user, err := a.fetchUser(r.Context(), s.Session.AccessToken)
	if errors.Is(err, errUnauthorized) {
		a.signedOut(s.Session.AccessToken)
		_ = a.store.Delete(s.ID)
		a.clearCookie(w, sessionCookie, cookiePath)
		unauthenticated(w)
		return
	}
	if err != nil {
		a.log.Warn("me: GET /api/v4/user failed", "err", err)
		httpx.Error(w, http.StatusServiceUnavailable, "gitlab unavailable")
		return
	}
	if *user != s.Session.User {
		s.Session.User = *user
		if err := a.store.Put(s.ID, s.Session); err != nil {
			a.log.Error("me: update session", "err", err)
		}
	}
	httpx.JSON(w, http.StatusOK, user)
}

func (a *auth) signedOut(token string) {
	if a.onSignOut != nil && token != "" {
		a.onSignOut(token)
	}
}

// ---- GitLab REST -----------------------------------------------------------------

var errUnauthorized = errors.New("gitlab: unauthorized")

func (a *auth) fetchUser(ctx context.Context, token string) (*session.User, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.GitLabInternalURL+"/api/v4/user", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, errUnauthorized
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("gitlab: GET /api/v4/user: status %d", resp.StatusCode)
	}
	var u session.User
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		return nil, fmt.Errorf("gitlab: decode user: %w", err)
	}
	if u.ID == 0 {
		return nil, errors.New("gitlab: user without id")
	}
	return &u, nil
}

// ---- helpers -------------------------------------------------------------------

// expiry uses expires_in against our own clock (oauth2 stamps Expiry with time.Now).
func (a *auth) expiry(tok *oauth2.Token) time.Time {
	if tok.ExpiresIn > 0 {
		return a.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	return tok.Expiry
}

func (a *auth) oauthCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, a.httpClient)
}

func (a *auth) sessionCookie(id string) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     cookiePath,
		MaxAge:   int(a.cfg.SessionTTL / time.Second),
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

func (a *auth) clearCookie(w http.ResponseWriter, name, p string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: p, MaxAge: -1,
		HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

func unauthenticated(w http.ResponseWriter) {
	httpx.Error(w, http.StatusUnauthorized, "unauthenticated")
}

// redactOAuthErr keeps the OAuth error code but drops response bodies, which could echo
// request parameters.
func redactOAuthErr(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		if re.Response != nil {
			return fmt.Sprintf("oauth error %q (status %d)", re.ErrorCode, re.Response.StatusCode)
		}
		return fmt.Sprintf("oauth error %q", re.ErrorCode)
	}
	return err.Error()
}
