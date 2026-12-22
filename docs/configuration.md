# Configuration reference

Owner of this page: GIT-19. It is the operator's view of every setting. The variable **names** and
their meaning are owned by ADR-7 in [architecture.md](architecture.md#adr-7-configuration-environment-variables-only)
(GIT-6), the list of names by [`.env.example`](../.env.example), and the Helm values by
[values.yaml](../deploy/helm/gitlab-code-search/values.yaml) (GIT-17). `scripts/checks/docs.py`
(`make check`) fails when this page misses a variable or a Helm value, cites a Helm key that does
not exist, or shows a default that differs from `.env.example`.

All settings are environment variables; there are no config files. Compose reads them from the env
file (`make up ENV_FILE=…`, `docker compose --env-file …`) and gives each service only the
variables it needs. Helm renders them from values into a ConfigMap and a Secret. Durations use Go
syntax (`90s`, `15m`, `1h30m`). Services refuse to start when a required variable is missing or a
value is invalid, and never log secret values.

## Environment variables

Legend: **R** required, **S** secret (keep it out of git; Helm reads it from a Secret),
*internal* = set by compose and Helm, do not set it yourself.

| Variable | Helm value | Default | | Used by | What to set |
|---|---|---|---|---|---|
| `PUBLIC_URL` | `publicUrl` | `http://localhost:8080` | R | api, mcp, indexer | External base URL of the product, no trailing slash. The OAuth redirect URI is `PUBLIC_URL/app/api/auth/callback`, the hook URL `PUBLIC_URL/hooks/gitlab`. |
| `GITLAB_URL` | `gitlab.url` | — | R | api, mcp, indexer | Browser-facing GitLab base URL, **exactly GitLab's `external_url`** ([install](install.md#2-choose-the-urls)). Used for the OAuth authorize redirect and result links. |
| `GITLAB_INTERNAL_URL` | `gitlab.internalUrl` | — | | api, mcp, indexer | Server-to-server GitLab base URL (API, token exchange, `git` clones). Empty = `GITLAB_URL`. Set it when containers cannot reach `GITLAB_URL` (internal DNS, no hairpin NAT). |
| `LOG_LEVEL` | `logLevel` | `info` | | all Go services | `debug`, `info`, `warn` or `error`. JSON logs on stdout. |
| `IMAGE_REGISTRY` | `image.registry` | `gitlab-code-search` | | compose | Image name prefix: `<IMAGE_REGISTRY>/<service>:<IMAGE_TAG>`, for example `registry.example.com/gcs`. |
| `IMAGE_TAG` | `image.tag` | `dev` | | compose | Image tag of every service, for example a release version. Also shown in the landing page footer. Helm: empty = `Chart.appVersion`. |
| `HTTP_BIND` | — | `127.0.0.1` | | compose (proxy port) | Host address the proxy publishes on. Use an address GitLab (hooks) and your TLS terminator can reach, for example `0.0.0.0`. Helm uses the Ingress instead. |
| `HTTP_PORT` | — | `8080` | | compose (proxy port) | Host port of the proxy. |
| `GITLAB_INDEXER_TOKEN` | `secrets.gitlabIndexerToken` | — | S | indexer | Personal access token of an **administrator** with `read_api` + `read_repository` ([install 3.2](install.md#32-service-token-for-the-indexer-gitlab_indexer_token)). Empty = the indexer starts but never resyncs (`resync_enabled: false`). |
| `GITLAB_HOOK_SECRET` | `secrets.gitlabHookSecret` | — | S | indexer | Secret token of the system hook (`X-Gitlab-Token`). Empty = `/hooks/gitlab` answers `503`. At least 16 characters, or the indexer (and `register-hook`) refuse to start: `openssl rand -base64 32`. |
| `INDEXER_RESYNC_INTERVAL` | `indexer.resyncInterval` | `1h` | | indexer | How often the full resync runs (also once at startup). It is the safety net for missed hooks; shorter = more GitLab API load, unchanged projects are not cloned again. |
| `INDEXER_CONCURRENCY` | `indexer.concurrency` | `2` | | indexer | Parallel clone and index jobs (resync and hook queue). Raise it on large instances if GitLab and the indexer have CPU to spare. |
| `INDEXER_MAX_FILE_SIZE` | `indexer.maxFileSize` | `2097152` | | indexer | Files larger than this many bytes are indexed by name only (not searchable by content). |
| `INDEXER_MAX_REPO_SIZE` | `indexer.maxRepoSize` | `2147483648` | | indexer | Repositories whose GitLab repository size, or whose content to index on the default branch, exceeds this many bytes are not indexed (`excluded.too_large` and `repos_too_large` in `/status`). Bounds what one project can put on the index volume; raise it if a legitimate repository is listed. |
| `INDEX_DIR` | — | `/data/index` | *internal* | indexer | Index directory in the container; shards live in `$INDEX_DIR/shards` on the `index` volume / PVC. |
| `ZOEKT_URL` | — | `http://zoekt-webserver:6070` | | api, mcp | Zoekt webserver base URL. Compose: keep the default. Helm sets it to the release's `-zoekt` Service. |
| `OAUTH_CLIENT_ID` | `secrets.oauthClientId` | — | R | api | Application ID of the GitLab OAuth application ([install 3.1](install.md#31-oauth-application-user-sign-in)). |
| `OAUTH_CLIENT_SECRET` | `secrets.oauthClientSecret` | — | R S | api | Secret of that application. |
| `OAUTH_SCOPES` | `api.oauthScopes` | `openid profile read_api` | | api | Space-separated scopes requested at sign-in. Each must be enabled on the OAuth application. `read_api` is the minimum: permission checks and file reads use the user's token. |
| `SESSION_SECRET` | `secrets.sessionSecret` | — | R S | api | 32+ random bytes, base64 (`openssl rand -base64 32`). Encrypts the session store (users' GitLab tokens). Changing it signs everybody out. |
| `SESSION_TTL` | `api.sessionTtl` | `8h` | | api | Absolute session lifetime; users sign in again after it. |
| `COOKIE_SECURE` | `api.cookieSecure` | `false` | | api | Adds `Secure` to the session cookie. Implied when `PUBLIC_URL` is `https://`; set `true` only for another TLS setup. |
| `PERMISSION_CACHE_TTL` | `search.permissionCacheTtl` | `60s` | | api, mcp | How long a user's readable-project set is cached. Upper bound for how long a revoked membership can still return results. |
| `SEARCH_TIMEOUT` | `search.timeout` | `10s` | | api, mcp | Zoekt query timeout. |
| `SEARCH_MAX_MATCHES` | `search.maxMatches` | `500` | | api, mcp | Maximum matches per query; also caps paging (`page × limit`). |
| `SESSION_STORE_PATH` | — | `/data/sessions/sessions.db` | *internal* | api | Session database file on the `sessions` volume / PVC. |
| `MCP_TRANSPORT` | `mcp.transport` | `http` | | mcp | `http` (streamable HTTP at `/mcp`, token per request) for the server; `stdio` only for a local process ([mcp.md](mcp.md)). |
| `GITLAB_TOKEN` | — | — | S | mcp (stdio only) | The user's own token in `MCP_TRANSPORT=stdio` mode. Never set it for the HTTP server: it refuses to start. |
| `LISTEN_ADDR` | — | `:8080` (api), `:8081` (indexer), `:8082` (mcp) | *internal* | each Go service | Listen address in the container. |

## Helm values

Every key of [values.yaml](../deploy/helm/gitlab-code-search/values.yaml) that is not an
environment variable above. `<component>` is one of `proxy`, `landing`, `web`, `api`, `mcp`,
`indexer` (the pod of indexer + zoekt-webserver) and `zoekt` (only `repository` and `resources`).

| Value | Default | Meaning |
|---|---|---|
| `nameOverride` / `fullnameOverride` | `""` | Override the chart name / the resource name prefix (default `<release>-gitlab-code-search`). |
| `secrets.existingSecret` | `""` | Name of a Secret you manage. Empty = the chart creates `<fullname>-secrets` from `secrets.*`. |
| `secrets.keys.*` | the variable names | Key names inside `existingSecret` (`oauthClientId: OAUTH_CLIENT_ID`, …). |
| `image.pullPolicy` | `IfNotPresent` | Pull policy of every container. |
| `imagePullSecrets` | `[]` | For a private registry, e.g. `[{name: regcred}]`. |
| `serviceAccount.create` / `serviceAccount.name` / `serviceAccount.annotations` | `true` / `""` / `{}` | ServiceAccount of the pods. Its token is never mounted; no component talks to the Kubernetes API. |
| `podSecurityContext` | uid/gid `10001`, non-root, seccomp `RuntimeDefault` | Pod security context of every pod. |
| `containerSecurityContext` | read-only root, no capabilities, no privilege escalation | Security context of every container. |
| `tmpSizeLimit` | `64Mi` | In-memory `/tmp` of every container. |
| `podLabels` / `podAnnotations` | `{}` | Extra labels / annotations on every pod. |
| `probes.readiness` / `probes.liveness` / `probes.startup` | 10 s/3 s/3, 20 s/3 s/5, 5 s/3 s/24 | `periodSeconds` / `timeoutSeconds` / `failureThreshold` of every probe. |
| `<component>.repository` | the component name (`zoekt`: `zoekt-webserver`) | Image repository below `image.registry`. |
| `<component>.replicas` | `1` | Replicas of `proxy`, `landing`, `web` and `mcp`. `api` and `indexer` always run one replica ([scaling](operations.md#scaling)). |
| `<component>.resources` | see values.yaml | Requests and limits. The `indexer` and `zoekt` limits (2 CPU, 2 GiB each) are the ones to raise for large instances. |
| `<component>.nodeSelector` / `<component>.tolerations` / `<component>.affinity` | `{}` / `[]` / `{}` | Scheduling. |
| `proxy.enabled` | `true` | `false` = no Caddy proxy; the Ingress routes the five paths itself (then add buffering settings for `/mcp` to `ingress.annotations`). |
| `<component>.persistence.enabled` | `true` | `api` (sessions) and `indexer` (index) PVCs. `false` = emptyDir: restarts sign everybody out / cost a full resync. |
| `<component>.persistence.existingClaim` | `""` | Use an existing PVC. |
| `<component>.persistence.storageClass` | `""` | Storage class; empty = cluster default. |
| `<component>.persistence.accessModes` | `[ReadWriteOnce]` | RWO is enough: one pod per volume. |
| `<component>.persistence.size` | `1Gi` (api), `20Gi` (indexer) | Index: about 3× the indexed source text. PVCs are kept on `helm uninstall`. |
| `ingress.enabled` | `true` | Create the Ingress (the single public origin). |
| `ingress.className` | `""` | IngressClass; empty = cluster default. |
| `ingress.annotations` | `{}` | Controller annotations, e.g. body size or, without the proxy on ingress-nginx, `nginx.ingress.kubernetes.io/proxy-buffering: "off"`. |
| `ingress.host` | `""` | Host name; should be the host of `publicUrl`. |
| `ingress.tls` | `[]` | e.g. `[{secretName: gcs-tls, hosts: [search.example.com]}]`; set `api.cookieSecure` too. |
| `ingress.rateLimit.enabled` | `false` | Traefik only: create a RateLimit Middleware (`traefik.io/v1alpha1`) and attach it to the Ingress (`traefik.ingress.kubernetes.io/router.middlewares`). |
| `ingress.rateLimit.average` / `ingress.rateLimit.burst` / `ingress.rateLimit.period` | `20` / `40` / `1s` | Average requests per period and client, and the burst above it. |
| `ingress.rateLimit.sourceHeader` | `""` | Header with the client IP, e.g. `CF-Connecting-IP` behind Cloudflare; empty = the connection's source IP. |
| `networkPolicy.enabled` | `true` | Only the proxy (or the ingress controller) reaches the routed ports and the indexer port, only api/mcp reach zoekt. Needs a CNI that enforces NetworkPolicy. Without it any pod in the cluster can read the whole index from zoekt-webserver. |
| `networkPolicy.ingressNamespaceSelector` | `{}` (every namespace) | Namespace selector of your ingress controller. Narrow it, and always when `proxy.enabled: false` (it then also reaches the indexer's admin endpoints). |
