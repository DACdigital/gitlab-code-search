# Operations

Owner: GIT-19. Day-2 runbook for an installed product ([install.md](install.md)). Commands are for the
Docker Compose install, run from the repository directory. They use this shorthand:

```sh
ENV=~/.secrets/gcs.env
dc() { docker compose --env-file "$ENV" -f deploy/compose/docker-compose.yml "$@"; }
```

On Kubernetes, use `kubectl -n <ns> exec deploy/<release>-gitlab-code-search-search -c indexer -- …`
for indexer commands, and the PVCs instead of the volumes.

## Full resync

The indexer compares every project's default-branch commit with its shard and rebuilds only what
changed, so a resync is cheap when little changed. It runs at startup, every
`INDEXER_RESYNC_INTERVAL`, and on demand:

```sh
dc exec indexer service resync              # waits and prints the summary
dc exec indexer service resync -no-wait     # only queues it: {"status": "queued"}
```

Summary fields: `projects` (listed), `indexed` (rebuilt), `unchanged`, `empty`, `excluded`
(archived, marked for deletion, repository disabled, no default branch), `removed_repos`, `failed`,
`files`, `files_skipped_too_large`. Only one resync runs at a time; requests during a run are merged
into the next one. If listing projects fails, nothing is deleted.

**Rebuild from scratch** (for example after a suspected corrupt index): stop the stack, delete the
index volume, start again. Search is empty until the first resync finishes.

```sh
dc down && docker volume rm gitlab-code-search_index && make up ENV_FILE="$ENV"
```

## Monitoring and health

| What | Where | Healthy |
|---|---|---|
| Container health | `make ps ENV_FILE=$ENV` (compose healthchecks; Helm probes) | every service `healthy` |
| External probe | `GET PUBLIC_URL/app/api/healthz` (routed, no auth) | `200 {"service":"api","status":"ok"}` |
| Liveness per service | `GET /healthz` on 8080 (api), 8081 (indexer), 8082 (mcp), 6070 (zoekt); internal only | `200` |
| Indexer state | `dc exec indexer wget -qO- http://127.0.0.1:8081/status` | `resync_enabled: true`, `admin_token: true`, `last.failed: 0`, recent `last_success` |
| Indexer metrics | `GET http://indexer:8081/metrics` (Prometheus text, internal network) | see below |
| Hook delivery | GitLab: *Admin area → System hooks → Edit → Recent events* | `202` |
| Logs | `make logs ENV_FILE=$ENV` (JSON lines; secrets are never logged) | no `"level":"ERROR"` |

Prometheus metrics of the indexer (`gcs_indexer_*`). Scrape them from a container on the compose
network `gitlab-code-search_internal`, or in Kubernetes from the `<release>-gitlab-code-search-indexer`
Service. Suggested alerts:

| Metric | Alert when |
|---|---|
| `gcs_indexer_resync_last_success_timestamp_seconds` | older than 3 × `INDEXER_RESYNC_INTERVAL` |
| `gcs_indexer_resync_enabled`, `gcs_indexer_token_is_admin` | `0` (token missing, expired or not admin) |
| `gcs_indexer_repo_failures_total` | increasing |
| `gcs_indexer_hook_syncs_total{result="gave_up"}` | increasing (a project failed 8 retries; the next resync retries it) |
| `gcs_indexer_hook_queue{state="retrying"}` | above 0 for more than 15 min |
| `gcs_indexer_hook_events_total{action="invalid_token"}` | increasing (wrong hook secret) |

Also exported: `gcs_indexer_resync_running`, `gcs_indexer_resync_runs_total`,
`gcs_indexer_resync_last_duration_seconds`, `gcs_indexer_last_resync_projects`,
`gcs_indexer_repos_indexed_total`, `gcs_indexer_repos_removed_total`, `gcs_indexer_shards`,
`gcs_indexer_shard_bytes` (index size: watch it against the volume size).

## Backups

| Data | Where | Back up? |
|---|---|---|
| Env file / Helm values and Secret (OAuth app, tokens, `SESSION_SECRET`, hook secret) | `~/.secrets/gcs.env`, your secret manager | **Yes**, the only thing you cannot recreate from GitLab. Treat the backup as a secret. |
| Index (Zoekt shards) | volume `gitlab-code-search_index` / PVC `…-index` | No. It is derived from GitLab; a full resync rebuilds it. |
| Sessions | volume `gitlab-code-search_sessions` / PVC `…-sessions` | Optional. Losing it only signs everybody out. It holds encrypted user tokens, so a backup is sensitive. |

Optional sessions backup and restore (stop the api first so the file is consistent):

```sh
dc stop api
docker run --rm -v gitlab-code-search_sessions:/data:ro -v "$PWD":/backup alpine \
  tar czf /backup/gcs-sessions.tgz -C /data .
dc start api
# restore: dc stop api; docker run --rm -v gitlab-code-search_sessions:/data -v "$PWD":/backup alpine \
#   sh -c 'rm -rf /data/* && tar xzf /backup/gcs-sessions.tgz -C /data && chown -R 10001:10001 /data'; dc start api
```

GitLab itself is backed up with GitLab's own tools; the product stores nothing GitLab needs.

## Upgrades

1. Read the release notes (https://github.com/DACdigital/gitlab-code-search/releases). New variables appear in
   `.env.example` and [configuration.md](configuration.md) with working defaults.
2. Get the new version: `git fetch && git checkout <tag>` and set `IMAGE_TAG` to the new
   version, then `dc pull` (or `make images ENV_FILE=$ENV` for your own builds).
3. `make up ENV_FILE=$ENV`. Compose recreates only the changed containers and waits for health. The
   volumes stay, so users stay signed in and the index is reused.
4. If a release changes the index layout (the indexer's `shard_schema`), the indexer rebuilds every
   shard once on its first resync. Search keeps answering from the old shards meanwhile.
5. Check: `make ps`, the indexer `/status` (`last.failed: 0`), one search in the UI.

Rollback: check out (or set `IMAGE_TAG` to) the previous version and `make up` again. Helm:
`helm upgrade gcs deploy/helm/gitlab-code-search -n gcs --reuse-values --set image.tag=<new>`, rollback
with `helm rollback gcs -n gcs`.

**GitLab upgrades** need no action. The product uses only the stable REST API v4, OAuth and `git`
over HTTP. After a major GitLab upgrade, run `make e2e` (development hosts) or the checks in
[install.md § 7](install.md#7-verify-the-installation).

## Scaling

| Component | Scales how | Why |
|---|---|---|
| indexer + zoekt-webserver | **vertically** (CPU, RAM, disk); one instance | One writer per index. Zoekt memory-maps the shards: give it RAM of roughly the index size for fast queries. |
| api | **vertically**; one instance | Sessions are a single-writer bbolt file. It is a thin layer over Zoekt and GitLab. |
| mcp, web, landing, proxy | horizontally (Helm `<component>.replicas`) | Stateless. |

Knobs, in order: `INDEXER_CONCURRENCY` (faster resync, more load on GitLab), the indexer and zoekt
resource limits, `PERMISSION_CACHE_TTL` (fewer GitLab API calls per user, slower reaction to
revoked access), `SEARCH_TIMEOUT` and `SEARCH_MAX_MATCHES`. Each search costs GitLab up to three
paginated `/projects` calls per user per `PERMISSION_CACHE_TTL`, so a busy instance with many
users is mostly bound by GitLab's API latency. Large monorepos: raise `INDEXER_MAX_FILE_SIZE` only
when needed, because large generated files bloat the index.

## Rotate credentials

| Credential | Steps |
|---|---|
| `OAUTH_CLIENT_SECRET` | GitLab: *Admin area → Applications → Renew secret*. Update the env file, `dc up -d --wait api`. Existing sessions keep working. |
| `GITLAB_INDEXER_TOKEN` | Create the new token ([install 3.2](install.md#32-service-token-for-the-indexer-gitlab_indexer_token)), update the env file, `dc up -d --wait indexer`, check `/status` (`admin_token: true`), revoke the old token. Do it **before** the old one expires: an expired token stops indexing. |
| `GITLAB_HOOK_SECRET` | New value in the env file, `dc up -d --wait indexer`, then re-run `register-hook` ([install 6.1](install.md#61-with-register-hook-recommended)), which updates the hook. Events in between get `401` and are caught by the next resync. |
| `SESSION_SECRET` | New value, `dc up -d --wait api`. Every user is signed out. |

## Security model

- **GitLab decides who reads what.** The index has no ACLs. On every search the api and mcp ask
  GitLab, with **the user's own token**, which projects the user may read: Reporter or higher on the
  project or its group, plus public and internal projects whose repository is enabled for everyone.
  Admins see all indexed projects, but only with a token GitLab accepts as an admin's (`read_api`
  and, with Admin Mode on, admin mode); otherwise they are treated like any other user. A Guest on
  a private project, an external user on an internal project they are not at least Reporter of, a
  blocked user and a revoked token get nothing. Full rules: ADR-5 in
  [architecture.md](architecture.md#adr-5-permission-enforcement).
- **Filtering happens inside the query.** Zoekt gets the allow-list of project IDs, so result counts
  and ranking never leak other repositories, and each result is checked again before it leaves the
  server. File contents are fetched from GitLab with the user's token.
- **Fail closed.** GitLab unreachable → `503`, never unfiltered results. No anonymous search. One
  permission lookup may take up to 60 s in total (10 s per GitLab request), so users who see
  thousands of projects are served, and a hung GitLab still fails closed.
- **Caching:** the readable-project set per user for `PERMISSION_CACHE_TTL` (default 60 s), keyed by
  a hash of the token. That is the longest a removed membership can still show results. A token
  GitLab rejected (`401`/`403`) is remembered for 30 s (bounded, also hashed), so retries and
  floods of a bad token do not each reach GitLab; a value that cannot be a bearer token at all
  (RFC 6750) is rejected without asking GitLab.
- **Limits:** at most 4 concurrent searches per token in the API (`429` with `Retry-After`) and in
  MCP (tool error). Zoekt replies are read up to 32 MiB (`502` "narrow the query" above that), and
  files with lines over 16 KiB are indexed by name only, so one query cannot exhaust the 256 MiB
  of the api or mcp container. Request bodies: 1 MiB on `/mcp`, 5 MiB on `/hooks/gitlab`; the Go
  services drop slow clients (30 s to read a request, 2 min to write an api or mcp response,
  idle keep-alive connections after 2 min).
- **Index volume:** any GitLab user can create projects, so repositories over
  `INDEXER_MAX_REPO_SIZE` (GitLab repository size or content to index, default 2 GiB) are not
  indexed and are listed in the indexer's `/status` (`last.repos_too_large`).
- **Credentials:** the indexer's admin token reaches only the indexer container. Users' GitLab
  tokens live server-side in the session store, encrypted with AES-256-GCM (`SESSION_SECRET`); the
  browser holds only a random session ID in an httpOnly, `SameSite=Lax` cookie (`Secure` with
  an https `PUBLIC_URL` or `COOKIE_SECURE=true`). Sign-out revokes the GitLab token. Sign-in is OAuth 2 with PKCE and `state`.
- **MCP** takes a GitLab token per request (`Authorization: Bearer`, `read_api` is enough) and uses
  the same permission code as the API ([mcp.md](mcp.md)).
- **Hooks** are authenticated by `GITLAB_HOOK_SECRET` (constant-time compare; at least 16
  characters, checked at startup). The hook payload is only a trigger: the indexer re-reads the
  project from GitLab before it acts.
- **Containers:** non-root (uid 10001), read-only root filesystem, all capabilities dropped,
  `no-new-privileges`, images pinned by digest, no secrets in images. Only the proxy is published.
  Zoekt, the indexer's admin endpoints (`/admin/resync`, `/status`, `/metrics`) and `/healthz` are
  never routed. Use TLS in front of the proxy for anything beyond a private network.
- **Browser headers:** the web and landing images send their own strict `Content-Security-Policy`
  (`script-src 'self'` plus the sha256 of the one inline script, no inline styles, `connect-src`,
  `form-action` and `frame-ancestors` locked down), `Permissions-Policy`, `Cross-Origin-Opener-Policy`,
  `X-Content-Type-Options`, `Referrer-Policy` and `X-Frame-Options`
  (`deploy/docker/caddy/*.Caddyfile`), so they are there with or without the proxy (`proxy.enabled=false`).
  The proxy sets the same non-CSP headers, also on API and MCP responses. HSTS is not set: add it where
  TLS terminates. Anything in front that injects scripts into pages (CDN "optimisations", analytics)
  is blocked by the CSP.
- **No soft 404s:** a path the landing page does not have answers `404` with a small 404 page;
  under `/app` only client-side routes fall back to `index.html`, a missing `/app/assets/*` file is a `404`.

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| After GitLab sign-in the browser stays on the GitLab dashboard | `GITLAB_URL` is not GitLab's `external_url` (for example the IP) | Set `GITLAB_URL` to the exact `external_url`; use `GITLAB_INTERNAL_URL` for the container route. |
| GitLab says "The redirect URI included is not valid" | The OAuth app's redirect URI differs from `PUBLIC_URL/app/api/auth/callback` | Fix the redirect URI on the application or `PUBLIC_URL` (scheme, host, port, no trailing slash). |
| Back on `/app/?login_error=<code>` | See the code | `access_denied`: the user declined. `authorization_failed`: scope not enabled on the app or wrong client. `invalid_state`: cookie lost or expired; retry, check that `PUBLIC_URL` is the address in the browser. `token_exchange_failed`: wrong `OAUTH_CLIENT_SECRET`. `gitlab_unavailable`: the api cannot reach `GITLAB_INTERNAL_URL`. Full list: [auth.md](auth.md#login_error-codes). |
| Signed in, but every search is empty | The index is empty or still building | Indexer `/status`: `resync_enabled: false` = no token; `running: true` = first resync still going; `last.failed > 0` = see the logs. |
| Some projects never appear for anyone | Not indexed | Excluded on purpose (archived, empty, no default branch, repository disabled, marked for deletion, over `INDEXER_MAX_REPO_SIZE`: see `last.repos_too_large` in `/status`), or `admin_token: false` (the indexer token is not an admin's). |
| A user misses a project others see | GitLab permissions | Needs Reporter or higher on a private project (Guest is not enough), or the project must be public/internal with the repository enabled. Changes show after `PERMISSION_CACHE_TTL`. |
| New commits appear only after up to an hour | Hooks do not arrive | GitLab hook log: connection refused/blocked → allow local requests ([install 3.5](install.md#35-network-settings-in-gitlab)), check `HTTP_BIND` and firewalls. `401` → hook secret differs from `GITLAB_HOOK_SECRET`; re-run `register-hook`. `503` → `GITLAB_HOOK_SECRET` empty. |
| Search or MCP answers `503` | GitLab or Zoekt unreachable from api/mcp | Check `GITLAB_INTERNAL_URL` from inside the container: `dc exec api wget -S -qO- http://<gitlab-internal-host>/api/v4/version` (a `401` answer means reachable). Names that resolve on the host may not resolve in containers (for example Tailscale MagicDNS): use an IP or a resolvable name. |
| MCP client gets `401` | Token missing, wrong header, expired or revoked, or the user is blocked | Send `Authorization: Bearer <token>` with `read_api`; test with the `curl` example in [mcp.md](mcp.md#client-configuration). |
| `/status` shows `last.failed > 0`, indexer log has clone errors | Indexer token lacks `read_repository` or has expired | New token with `read_api` + `read_repository` ([rotate](#rotate-credentials)). |
| A file is found by name but not by content | Larger than `INDEXER_MAX_FILE_SIZE`, a line over 16 KiB (minified or generated), or binary | Raise `INDEXER_MAX_FILE_SIZE` if needed, then run a [full resync](#full-resync). The line limit is fixed. |
| Volume or PVC full | Index outgrew the disk | Grow the volume; `gcs_indexer_shard_bytes` shows the index size. |
