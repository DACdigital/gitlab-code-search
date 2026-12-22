# Architecture (ADR set) — GitLab Code Search

Owner: GIT-6. This file is the single source for the **repo layout, service boundaries, routing and
config variable names**.
Change it only by MR; issues that need a new variable or route add it here and in `.env.example`
in the same MR.

Status of every ADR below: **accepted** (2026-12-05, GIT-6).

## Overview

```
            browser / MCP client                        GitLab CE (any instance)
                    |                                    |   ^   system hook / push webhook
                    v                                    |   |   (X-Gitlab-Token)
   +------------------------------------+                |   |
   | proxy (Caddy)       :80 -> HTTP_PORT|<--------------+---|----------------------+
   |  /             -> landing (static)  |                    |                      |
   |  /app/api/*    -> api   :8080       |    user token      |                      |
   |  /app/*        -> web   (static SPA)|  ----------------->| REST /api/v4         |
   |  /mcp          -> mcp   :8082       |                    |                      |
   |  /hooks/gitlab -> indexer :8081     |                    | git clone (indexer   |
   +------------------------------------+                    |  service token)      |
        |                 |                                   |                      |
        v                 v                                   |                      |
   +---------+      +---------+   in-process: internal/search |  +-----------------+ |
   |   api   |      |   mcp   |   + internal/authz (same code)|  |    indexer      |-+
   +---------+      +---------+                               +--|  full resync +  |
        |  JSON /api/search with RepoIDs allow-list              |  hook queue     |
        v                 v                                      +-----------------+
   +-------------------------------+   reads shards  (ro)              | writes shards (rw)
   | zoekt-webserver :6070         |<------------ volume index --------+
   +-------------------------------+
```

## ADR-1 Components

| Component | Dir | Runtime | Responsibility | Owner issue |
|---|---|---|---|---|
| reverse proxy | `deploy/compose/Caddyfile` (+ Helm Ingress) | Caddy 2.11 | Only public entry point; routes below; serves the two static builds | GIT-6 (skeleton), GIT-16 |
| landing page | `landing/` | static HTML/CSS | Marketing page at `/` | GIT-15 |
| web app | `web/` | static SPA | Search UI at `/app` | GIT-14 |
| search API + SSO | `api/` | Go | OAuth2 + PKCE sign-in, sessions, `/app/api/*` | GIT-11, GIT-12 |
| MCP server | `mcp/` | Go | `search_code`, `get_file` over streamable HTTP at `/mcp` (and stdio); tools and client setup: [mcp.md](mcp.md) | GIT-13 |
| indexer / sync | `indexer/` | Go + Zoekt `gitindex` library | Enumerates all GitLab projects, clones, builds Zoekt shards; full resync + hook queue | GIT-9, GIT-10 |
| Zoekt webserver | `deploy/docker/zoekt.Dockerfile` | `zoekt-webserver` (built from the Go module) | Serves search over the shards (read-only) | GIT-9 |
| shared Go code | `internal/` | Go | `config`, `httpx`, `gitlab` (REST client, GIT-9; extended by GIT-11/12), `authz` (readable-project set), `search` (Zoekt query + filtering) | per package, see below |

**There is no `zoekt-indexserver`.** Upstream `zoekt-indexserver` mirrors repos with its own
config and knows nothing about GitLab visibility, project IDs or our hooks. Our `indexer` takes its
place and calls the Zoekt indexing library directly, so one process owns cloning, shard metadata
and the hook queue. The Zoekt webserver stays the stock upstream binary.

**Upstream Zoekt images are stale** (`sourcegraph/zoekt-*` last pushed 2025-05), the Go module is
current. We build `zoekt-webserver` from a pinned module version in `deploy/docker/zoekt.Dockerfile`
and the indexer links the same version, so index format and server always match.

## ADR-2 Languages and frameworks

| Area | Choice | Why |
|---|---|---|
| Backend (`indexer`, `api`, `mcp`, `internal`) | **Go 1.27**, one module at the repo root (`go.mod`) | Zoekt is Go: we link its indexer and query packages instead of shelling out. One module lets `api` and `mcp` share `internal/search` + `internal/authz`, so MCP cannot bypass the API's permission code path (GIT-13 AC). Static binaries, small images. |
| HTTP | stdlib `net/http` (Go 1.22+ pattern mux), `log/slog` JSON logs | No framework needed for a handful of routes. |
| OAuth2 / PKCE | `golang.org/x/oauth2` (`GenerateVerifier`, `S256ChallengeOption`) | Maintained, PKCE built in. |
| Sessions | server-side store, file-backed (`go.etcd.io/bbolt`) at `SESSION_STORE_PATH`, tokens encrypted with `SESSION_SECRET` (AES-GCM) | Survives restarts with no extra service (no Redis). One API replica, which matches the single index volume. |
| MCP | official Go SDK `github.com/modelcontextprotocol/go-sdk`, streamable HTTP + stdio | Spec-conformant, same language as the API. |
| Web app | **TypeScript + Preact + Vite**, `base: "/app/"`, output `web/dist/` | Small bundle, React-like API, fully local build (no CDN). |
| Landing page | hand-written HTML + CSS, tiny Node build script, output `landing/dist/` | Static page; no framework needed. |
| Design tokens | `shared/tokens.css` (owner GIT-7) | Used by both `web/` and `landing/`. |
| E2E | **Playwright** (TypeScript) in `e2e/` | Real browser through the real GitLab login page (GIT-18). |
| Node | Node 24 LTS | Matches the host (`v24.23`) and `node:24-alpine`. |
| Harness checks | Python 3 stdlib (`scripts/checks/`) | Existing GIT-24 convention. |

Toolchains not on the host (Go, helm) run in pinned Docker images through the `Makefile`; if a
local `go` exists it is used instead.

## ADR-3 Repo layout

```
api/            Go: main package of the API service (sign-in, sessions, /app/api/*)
indexer/        Go: main package of the indexer (resync, hooks, Zoekt shards)
mcp/            Go: main package of the MCP server
internal/       Go: shared packages (config, httpx, session (GIT-11); gitlab, authz, search added by GIT-9/12)
web/            web app (Vite + Preact); build -> web/dist
landing/        landing page; build -> landing/dist
shared/         design tokens and logo (GIT-7)
deploy/compose/ production docker-compose.yml + proxy Caddyfile (GIT-16, docs/deploy.md)
deploy/docker/  Dockerfiles for all 7 images + static-site Caddyfiles (GIT-16, docs/deploy.md)
deploy/helm/    Helm chart gitlab-code-search (GIT-17)
e2e/            end-to-end tests; `make e2e` (smoke now, Playwright by GIT-18)
test/fixtures/  GitLab seed data and access matrix (GIT-5)
docs/           architecture (this file), specs (docs/specs/), OpenAPI (docs/openapi.yaml, GIT-12)
scripts/, .githooks/, tools/   harness and ops (GIT-22, GIT-24)
```

Go import path: `github.com/DACdigital/gitlab-code-search`.

## ADR-4 Routing (one origin)

| Path | Upstream | Notes |
|---|---|---|
| `/` | `landing/dist` | static; a path that is not a file answers `404` (`404.html`), no fallback to the page |
| `/app/api/*` | `api:8080` | **prefix not stripped**; the API serves `/app/api/...` itself, so cookies (`Path=/app`) and the OAuth redirect URI stay on one origin |
| `/app`, `/app/*` | `web/dist` | SPA fallback to `/app/index.html`, except `/app/assets/*` (missing file = `404`) |
| `/mcp` | `mcp:8082` | prefix not stripped |
| `/hooks/gitlab` | `indexer:8081` | GitLab system hook and per-project webhook target |
| anything else under the services | not routed | `zoekt-webserver`, indexer admin endpoints and `/healthz` stay on the internal network |

Every Go service answers `GET /healthz` on its own port (internal only) for compose and Helm probes.
Security headers and the per-app CSP come from the static images' own Caddyfiles
(`deploy/docker/caddy/`), so they do not depend on the proxy; the proxy adds the same non-CSP headers
([operations.md](operations.md#security-model)).
OAuth redirect URI: `${PUBLIC_URL}/app/api/auth/callback`. Sign-in routes, cookies and `login_error` codes: [auth.md](auth.md) (GIT-11).

## ADR-5 Permission enforcement

Principle: **GitLab is the only source of truth for who may read code. We ask it per user, with the
user's own token, cache the answer briefly, and fail closed.** The index itself has no ACLs; it
holds every repo, and filtering happens in `internal/authz` + `internal/search` before anything
leaves the API or MCP server.

1. **Identity.** The API takes the user's GitLab OAuth access token from the server-side session.
   `/app/api/search` and `/app/api/file` also accept `Authorization: Bearer <GitLab token>`
   (scripts, `tools/verify-search.sh`; no cookie, so no CSRF exposure; GIT-12). MCP takes `Authorization: Bearer <GitLab PAT or OAuth token>` on every request (stdio mode: `GITLAB_TOKEN`; GIT-13, [mcp.md](mcp.md)).
   `GET /api/v4/user` with that token: `401` means unauthenticated. That covers blocked users,
   whose PAT GitLab rejects,
   and revoked or expired tokens. There is **no anonymous search**: no session means `401`.
2. **Readable-project set** R(user), with the user's token:
   - `is_admin` **and** GitLab confirms admin access for this token (`GET /application/statistics`
     answers `200`: the token has `read_api` or `api` and, with Admin Mode on, admin mode) → every
     indexed project. An admin token without that (a `read_user`-only token, or Admin Mode off for
     it) is resolved like any other user, or rejected when it cannot list projects;
   - otherwise R = A ∪ B, where
     - A = `GET /projects?min_access_level=20` (Reporter or higher, including inherited group
       membership) whose `repository_access_level` is not `disabled`;
     - B = `GET /projects?visibility=public` and `visibility=internal` as seen by this user, whose
       `repository_access_level` is `enabled`. For **external users** (`external: true` in
       `GET /user`) B has no internal list: GitLab still lists internal projects they are a member
       of, even as Guest, but gives them code there only through membership, which A covers.
   - So a **Guest on a private project gets no code** (not in A, not in B). This matches the
     fixture matrix in `test/fixtures/README.md` (guest-bob, outsider-carol, blocked-dave).
3. **Cache.** In memory, keyed by `sha256(token)` (never the token itself), TTL
   `PERMISSION_CACHE_TTL` (default 60 s), bounded LRU. Sign-out drops the entry. If GitLab errors or
   times out, the request fails with `503`. A stale set is never served past its TTL.
4. **Search.** The Zoekt query carries the allow-list (`RepoIDs` = R; Zoekt repo ID = GitLab project
   ID), so ranking and limits only see readable repos. Each result is checked again against R before
   it is serialized (defense in depth).
5. **File access** (`/app/api/file`, MCP `get_file`): project ID must be in R, and the content is
   fetched from GitLab **with the user's token**, so GitLab enforces it a second time.
6. **One code path.** `api` and `mcp` both call `internal/search` and `internal/authz`; neither has
   its own permission logic. GIT-12 owns these packages, and GIT-13 reuses them.
7. **Contract and checks.** HTTP contract: [openapi.yaml](openapi.yaml). Unit tests run against a fake
   GitLab that encodes the GIT-5 access matrix (`internal/gitlab/gitlabtest`) and a real Zoekt index
   of the fixture files (`internal/search/searchtest`); MCP tests can reuse both.
   `tools/verify-search.sh` checks the whole chain (indexer, Zoekt, API) against the local GitLab
   with every fixture user's own PAT.

## ADR-6 Indexing and how hooks reach the indexer

- **Full resync** (GIT-9): on startup, every `INDEXER_RESYNC_INTERVAL`, and on demand
  (`POST /admin/resync[?wait=true]` on the internal port, or `docker compose exec indexer service resync`;
  the CLI calls that endpoint and prints the summary). One resync runs at a time; requests that
  arrive during a run are coalesced into the next one.
  - It lists **all** projects with `GITLAB_INDEXER_TOKEN` (admin, `read_api` + `read_repository`,
    keyset pagination by id). If any page fails, the run stops and **nothing is deleted**.
  - Not indexed (and their shards removed): archived, marked for deletion (GitLab CE deletes with
    a delay), empty, no default branch, `repository_access_level=disabled`, and `too_large`:
    GitLab's `statistics.repository_size` (listed with `statistics=true`) over
    `INDEXER_MAX_REPO_SIZE`, so the repository is never cloned, or content to index over the same
    limit during the build (a small pack can expand, e.g. one blob in many paths), checked even
    when statistics are missing. A too-large commit is not cloned again until the SHA changes.
    `/status` lists them in `last.repos_too_large`; `/metrics` counts them as `excluded_too_large`.
    Any GitLab user can create projects, so this bounds what one of them can put on the index volume.
  - For every other project it reads the default branch SHA (`GET /projects/:id/repository/branches/:b`)
    and compares SHA, metadata and build options with the shard on disk (Zoekt `IndexState`).
    Equal → skip. Otherwise → reindex.
  - **Fetch:** depth-1 fetch of the default branch with the `git` binary over HTTP from
    `GITLAB_INTERNAL_URL/<path_with_namespace>.git`, token as basic auth (`oauth2:<token>`) in
    `http.extraHeader` passed through the environment (not in the URL or the command line),
    redirects not followed. It is a **partial clone** (`--filter=blob:limit=INDEXER_MAX_FILE_SIZE+1`):
    blobs over the size limit stay on the server, and `GIT_NO_LAZY_FETCH=1` keeps git from
    fetching them later; they become name-only entries. Each clone is a bare repository in its
    own temporary directory in `$INDEX_DIR/clones`, deleted right after indexing (leftovers are
    removed at start). go-git, used before, inflated every object in memory, and repositories
    with ~1 GB of large binaries OOM-killed the indexer at its 2 GiB limit.
  - **Build:** Zoekt `index.Builder` (same module version as `zoekt-webserver`, enforced by
    `scripts/checks/zoekt_version.py`). Files over `INDEXER_MAX_FILE_SIZE` are not fetched and are
    kept as name-only entries, and so are files with a line over 16 KiB (minified bundles, source
    maps): Zoekt returns matching lines whole and has no line-length option, so such lines would
    put megabytes into a search reply per match. With the cap a reply of `SEARCH_MAX_MATCHES`
    lines stays far below the 32 MiB the API and MCP read from Zoekt (`search.MaxResponseBytes`;
    a larger reply is a `502`, never an out-of-memory kill). Binary files are skipped by Zoekt;
    symlinks and submodules are skipped; no ctags. Zoekt detects each file's language (`lang:` filter).
  - **Removal:** shards whose repo ID is no longer wanted are deleted after the run; after a
    rename or transfer the shard under the old name is deleted once the new one is written.
    A failed project keeps its old shards. Unreadable shard files are deleted.
  - **Ops endpoints** (internal port only, not routed): `GET /healthz` (liveness), `GET /status`
    (last run summary, counters, whether the token is admin), `GET /metrics` (Prometheus text,
    `gcs_indexer_*`).
  - **No token:** without `GITLAB_INDEXER_TOKEN` the indexer still starts (so the dev stack and
    the route smoke test run), logs an error and reports `resync_enabled: false` in `/status` and
    `gcs_indexer_resync_enabled 0`; `/admin/resync` answers `503`. Invalid values still fail fast.
  - End-to-end check against the local GitLab: `tools/verify-indexer.sh`.
- **Shard metadata (contract with GIT-12, owner GIT-9):** Zoekt repo `ID` = project ID, `Name` =
  `path_with_namespace`, `Branches` = `[{Name: default_branch, Version: <commit SHA>}]`, and
  `RawConfig` holds `project_id`, `path_with_namespace`, `visibility`, `repository_access_level`,
  `default_branch`, `web_url`, `archived` (always `0`), `shard_schema` (bumped when shard
  contents change in a way the SHA does not show, which forces one rebuild; `2` since GIT-12: every
  document is on the default branch, so results carry the branch name and commit SHA; `3`: files
  with a line over 16 KiB are name-only). `URL` = `web_url`;
  `FileURLTemplate` / `CommitURLTemplate` / `LineFragmentTemplate` render
  `<web_url>/-/blob/<sha>/<path>#L<n>` and `<web_url>/-/commit/<sha>` (Zoekt fills `RepoURLs` and
  `LineFragments` in search results). **Metadata is never used for permission decisions**; those
  always come from GitLab per user (ADR-5).
- **Hooks** (GIT-10): GitLab → `POST ${PUBLIC_URL}/hooks/gitlab` → proxy → `indexer:8081/hooks/gitlab`.
  - Register it as a **system hook** (push, tag push, repository update; GitLab always sends
    project create/destroy/rename/transfer/update to system hooks) with
    `service register-hook` (README). It is idempotent: it updates the hook with the same URL.
    A per-project push webhook to the same URL (`register-hook -project`) is the fallback.
  - The indexer compares `X-Gitlab-Token` with `GITLAB_HOOK_SECRET` in constant time:
    missing secret → `503`, wrong token → `401`, body not JSON → `400`, over 5 MiB → `413`,
    otherwise `202` with the action taken (`sync`, `resync` or `ignore`). It never waits for
    indexing.
  - **Event → action:** push to the default branch, `repository_update`, `project_create`,
    `project_destroy`, `project_rename`, `project_transfer`, `project_update` → **sync that
    project**. Push to another branch and `tag_push` → ignored (only the default branch is
    indexed). `group_rename`, `group_destroy`, `user_rename` → full resync (many paths change and
    the payload does not list them). Anything else → ignored.
  - **Project sync** (`Syncer.SyncOne`) reads the project's current state from GitLab
    (`GET /projects/:id`), so every event takes the same path. 404, archived, marked for
    deletion, empty or otherwise excluded → its shards are removed. Otherwise it is indexed as in
    the full resync: unchanged SHA, metadata and options → nothing is fetched; a new SHA,
    visibility or default branch → reindexed; a rename or transfer → written under the new name,
    and the old shard is removed. GitLab CE's delayed deletion renames the project to
    `…-deletion_scheduled-<id>`, which fires `project_rename`, so a deleted project leaves search
    results within seconds.
  - **Queue** (`indexer/queue.go`), keyed by project ID, `INDEXER_CONCURRENCY` workers. An event
    for a project that is already queued is coalesced. An event for a project that is running
    queues one more run after it (the newest state wins). The same per-project lock as the full
    resync means no project is ever indexed twice at the same time. A failed sync is retried
    with exponential backoff (2 s doubling, capped at 5 min, 8 attempts). A new event during the
    backoff retries at once. After the last attempt the project is left to the next full resync,
    which stays the safety net.
  - **Observability:** `/status` adds `hook_events` (`<event>/<action>` counts) and
    `hook_queue`. `/metrics` adds `gcs_indexer_hook_events_total{event,action}`,
    `gcs_indexer_hook_queue{state}` and `gcs_indexer_hook_syncs_total{result}`.
  - GitLab must allow local requests from hooks (Admin Area → Settings → Network → Outbound
    requests) when the hook URL is on a private network.
  - On this VM, the proxy must listen on the Tailscale IP (`HTTP_BIND=192.0.2.10`) so the
    GitLab container can reach it.
  - End-to-end check against the local GitLab: `tools/verify-hooks.sh`.
- **Network:** server-to-server calls use `GITLAB_INTERNAL_URL` (defaults to `GITLAB_URL`). Browser
  redirects and result links always use `GITLAB_URL`. MagicDNS names do not resolve inside
  containers here, so dev
  sets `GITLAB_INTERNAL_URL=http://192.0.2.10`. Clone URLs from the API are rewritten onto
  `GITLAB_INTERNAL_URL`, and the token is sent as an HTTP header, never put in a URL or on disk.

## ADR-7 Configuration: environment variables only

- Every setting is an environment variable. There are no config files for application settings,
  and nothing is hardcoded. `.env.example` lists every variable; compose passes each service
  **only the variables it needs** (the indexer's admin token never reaches the API or MCP).
- Services fail fast at startup when a required variable is missing, and never log secret values.
- Secrets (`*_SECRET`, `*_TOKEN`) are empty in `.env.example`. Real values live in your secret
  store or a local, uncommitted `.env`, never in the repo.
- Commented lines (`# NAME=`) in `.env.example` are variables a service reads but the operator
  normally does not set (container-internal paths, stdio-only).
- **Check:** `scripts/checks/config_vars.py` (`make check`):
  - every `${VAR}` in compose and every env var read by Go code must be declared in `.env.example`;
  - every uncommented variable must be used by compose;
  - no secret in `.env.example` may have a value.

| Variable | Used by | Default | Meaning |
|---|---|---|---|
| `PUBLIC_URL` | api, mcp, indexer | `http://localhost:8080` | External base URL of this product (OAuth redirect, hook URL in docs) |
| `GITLAB_URL` | api, mcp, indexer | — (required) | Browser-facing GitLab base URL (OAuth authorize, result links); must be GitLab's `external_url` ([deploy.md](deploy.md)) |
| `GITLAB_INTERNAL_URL` | api, mcp, indexer | `GITLAB_URL` | Server-to-server GitLab base URL |
| `LOG_LEVEL` | all Go services | `info` | `debug`, `info`, `warn`, `error` |
| `IMAGE_REGISTRY` | compose (image names) | `gitlab-code-search` | Image name prefix: `<IMAGE_REGISTRY>/<service>:<IMAGE_TAG>` ([deploy.md](deploy.md)) |
| `IMAGE_TAG` | compose (image tags) | `dev` | Image tag (also the landing footer version) |
| `HTTP_BIND` | proxy (compose port) | `127.0.0.1` | Host address the proxy binds to |
| `HTTP_PORT` | proxy (compose port) | `8080` | Host port of the proxy |
| `GITLAB_INDEXER_TOKEN` | indexer | — (secret) | Admin token, `read_api` + `read_repository`; unset = resync disabled (ADR-6) |
| `GITLAB_HOOK_SECRET` | indexer | — (secret) | Expected `X-Gitlab-Token` of system hooks and webhooks; at least 16 characters |
| `INDEXER_RESYNC_INTERVAL` | indexer | `1h` | Full resync period (Go duration) |
| `INDEXER_CONCURRENCY` | indexer | `2` | Parallel clone and index jobs |
| `INDEXER_MAX_FILE_SIZE` | indexer | `2097152` | Larger files are skipped (bytes; Zoekt default) |
| `INDEXER_MAX_REPO_SIZE` | indexer | `2147483648` | Larger repositories (GitLab repository size or content to index, bytes) are skipped |
| `ZOEKT_URL` | api, mcp | `http://zoekt-webserver:6070` | Zoekt webserver base URL |
| `OAUTH_CLIENT_ID` | api | — (required) | GitLab OAuth application ID |
| `OAUTH_CLIENT_SECRET` | api | — (secret) | GitLab OAuth application secret |
| `OAUTH_SCOPES` | api | `openid profile read_api` | Requested scopes |
| `SESSION_SECRET` | api | — (secret) | 32+ random bytes, base64; encrypts stored tokens |
| `SESSION_TTL` | api | `8h` | Session lifetime |
| `COOKIE_SECURE` | api | `false` | `true` behind HTTPS (this tailnet uses plain HTTP) |
| `PERMISSION_CACHE_TTL` | api, mcp | `60s` | Per-user readable-project cache |
| `SEARCH_TIMEOUT` | api, mcp | `10s` | Zoekt query timeout |
| `SEARCH_MAX_MATCHES` | api, mcp | `500` | Maximum matches returned per query |
| `MCP_TRANSPORT` | mcp | `http` | `http` (streamable HTTP at `/mcp`) or `stdio` |
| `LISTEN_ADDR` *(internal)* | each Go service | `:8080` api, `:8081` indexer, `:8082` mcp | Set by compose and Helm |
| `INDEX_DIR` *(internal)* | indexer | `/data/index` | Shards in `$INDEX_DIR/shards` (persistent volume); temporary clones in `$INDEX_DIR/clones`, emptied at start |
| `SESSION_STORE_PATH` *(internal)* | api | `/data/sessions/sessions.db` | Session database file |
| `GITLAB_TOKEN` *(stdio only)* | mcp | — (secret) | The user's own token in `MCP_TRANSPORT=stdio` mode |

## ADR-8 Build, test and run

`Makefile` targets:
- `build`: Go binaries to `bin/`, `web/dist`, `landing/dist`.
- `test`: `go test ./...`, plus web, landing and e2e unit tests once they exist.
- `lint`: `gofmt`, `go vet`, `docker compose config`, `caddy validate`.
- `images`: every production image (`docker compose build`; names, tags and hardening in [deploy.md](deploy.md)).
- `up` and `down`: the compose stack (builds missing images, waits for every healthcheck).
- `e2e`: route smoke test now; Playwright from GIT-18.
- `check`: harness checks (GIT-24).

CI runs `make check` (the merge gate) and a Go job (vet, gofmt, test, build).
