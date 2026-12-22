# Sign-in and sessions (GIT-11)

Owner: GIT-11. This is the contract between the API (`api/auth.go`) and the web app (GIT-14) for
sign-in. Search routes are GIT-12's (`docs/openapi.yaml`). Config names come from ADR-7 in
[architecture.md](architecture.md).

## Flow

OAuth2 authorization code flow with PKCE (S256) and `state` against GitLab:

1. The browser opens `GET /app/api/auth/login?return_to=/app/...`.
   - The API generates a random `state` (32 bytes) and a PKCE verifier.
   - It stores both, plus `return_to`, in the cookie `gcs_oauth_state`. The cookie is
     AES-GCM-sealed, httpOnly, `SameSite=Lax`, `Path=/app/api/auth` and lives 10 min.
   - It redirects with `302` to `${GITLAB_URL}/oauth/authorize`, sending `code_challenge`,
     `code_challenge_method=S256`, `state`, `scope=${OAUTH_SCOPES}` and
     `redirect_uri=${PUBLIC_URL}/app/api/auth/callback`.
2. GitLab redirects back to `GET /app/api/auth/callback?code&state` (or `?error=...`).
   - The API clears the state cookie: it is single use.
   - It checks `state` against the cookie in constant time.
   - It exchanges the code at `${GITLAB_INTERNAL_URL}/oauth/token` with the verifier.
   - It reads the user from `GET /api/v4/user`.
   - It creates a new session (the ID always rotates) and redirects with `302` to `return_to`,
     or to `/app/` by default.
3. **Open-redirect guard:** `return_to` is honoured only for local paths under `/app`, and never
   for `/app/api/*`. Anything else falls back to `/app/`.

The identity comes from `GET /api/v4/user` over the server-to-server channel, so the API does not
need to verify an ID token. `openid` stays in the default scopes for GitLab's OIDC userinfo.
`read_api` is enough for permission checks and file reads through the API (ADR-5), so
`read_repository` is not requested by default. Add it to `OAUTH_SCOPES` if needed.

## Routes

| Route | Auth | Response |
|---|---|---|
| `GET /app/api/auth/login?return_to=` | none | `302` to GitLab |
| `GET /app/api/auth/callback` | state cookie | `302` to `return_to`, or to `/app/?login_error=<code>` on failure |
| `POST /app/api/auth/logout` | session (optional) | `204`. Revokes the GitLab token (best effort), deletes the session and clears the cookie. `403` if an `Origin` header does not match `PUBLIC_URL`. |
| `GET /app/api/me` | session | `200 {"id","username","name","avatar_url","web_url","is_admin"}` |
| any other `/app/api/*` | session | `401 {"error":"unauthenticated"}` without a session |

Search routes (`/app/api/search`, `/app/api/file`, GIT-12) also accept `Authorization: Bearer <GitLab token>`
instead of the cookie; see `docs/openapi.yaml`. A token GitLab rejects there ends the session too.

`/app/api/me` asks GitLab on every call. A revoked token or a blocked user ends the session with
`401`. A GitLab outage returns `503` and keeps the session.

### `login_error` codes

| Code | Meaning |
|---|---|
| `access_denied` | The user denied consent on GitLab |
| `authorization_failed` | GitLab returned another OAuth error (for example a bad scope or client) |
| `invalid_state` | State cookie missing, expired, tampered with or from another login, or `state` mismatch |
| `invalid_request` | The callback has no `code` |
| `token_exchange_failed` | GitLab rejected the code, for example on a PKCE verifier mismatch or a reused code |
| `gitlab_unavailable` | GitLab could not be reached after the exchange |
| `internal_error` | The session could not be stored |

## Sessions

- **Cookie:** `gcs_session`. It is httpOnly, `SameSite=Lax`, `Path=/app`, has
  `Max-Age=SESSION_TTL`, and is `Secure` when `PUBLIC_URL` is `https://` or `COOKIE_SECURE=true`. Its value is a random
  32-byte ID.
- **Store:** a bbolt file at `SESSION_STORE_PATH`.
  - Records are keyed by `sha256(ID)`.
  - Each record is sealed with AES-256-GCM. The key is derived from `SESSION_SECRET`
    (`HMAC-SHA256(secret, purpose)`), and the record key is the associated data. The store
    holds the GitLab access and refresh tokens, the user and the absolute expiry.
  - Expired records are deleted on read and swept every 10 min.
  - A changed `SESSION_SECRET` invalidates every session.
- **Refresh:** a request with a session refreshes the access token when it expires within 60 s.
  Refreshes run one at a time and re-read the session first, so concurrent requests do not spend
  GitLab's rotating refresh token twice. If GitLab rejects the refresh with a `4xx`, the session
  ends with `401`. A network error returns `503`.
- **For GIT-12 handlers:** wrap them in `requireSession`, then call
  `sessionFrom(r.Context()).Session.AccessToken` to reach GitLab as the user.

## Dev OAuth application

- **App:** "GitLab Code Search (dev)" on the local GitLab (application id 2). It is
  confidential, has the scopes `openid profile read_api read_repository`, and is **not**
  trusted, so users see the real consent screen (denied consent can be tested).
- **Redirect URIs:** `http://localhost:8080/app/api/auth/callback` and
  `http://192.0.2.10:8080/app/api/auth/callback`.
- **Credentials:** keep them in your secret store, never in the repo. Put them into `.env` as `OAUTH_CLIENT_ID`
  and `OAUTH_CLIENT_SECRET`.
- **Recreate it:** create it in Admin Area → Applications with the scopes and redirect URIs above
  (see [install.md](install.md) for the production settings).
