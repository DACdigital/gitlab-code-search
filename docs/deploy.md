# Deploying with Docker Compose (GIT-16)

Owner: GIT-16 (images, `deploy/compose/`). Architecture and config names: [architecture.md](architecture.md)
(ADR-4 routing, ADR-7 variables). Kubernetes: the Helm chart in
[deploy/helm/gitlab-code-search](../deploy/helm/gitlab-code-search/README.md) (GIT-17) deploys the same images.

## Images

`make images` builds all seven images with `docker compose build`. The names come from
`deploy/compose/docker-compose.yml`:

| Image | Dockerfile | Contents | Port |
|---|---|---|---|
| `${IMAGE_REGISTRY}/zoekt-webserver:${IMAGE_TAG}` | `deploy/docker/zoekt.Dockerfile` | `zoekt-webserver` from the pinned Zoekt module | 6070 |
| `${IMAGE_REGISTRY}/indexer:${IMAGE_TAG}` | `deploy/docker/go-service.Dockerfile` (`SERVICE=indexer`) | indexer, `/hooks/gitlab` | 8081 |
| `${IMAGE_REGISTRY}/api:${IMAGE_TAG}` | `deploy/docker/go-service.Dockerfile` (`SERVICE=api`) | sign-in, search API (`/app/api/*`) | 8080 |
| `${IMAGE_REGISTRY}/mcp:${IMAGE_TAG}` | `deploy/docker/go-service.Dockerfile` (`SERVICE=mcp`) | MCP server (`/mcp`) | 8082 |
| `${IMAGE_REGISTRY}/web:${IMAGE_TAG}` | `deploy/docker/static.Dockerfile` (`SITE=web`) | web app under `/app/` (Caddy) | 8080 |
| `${IMAGE_REGISTRY}/landing:${IMAGE_TAG}` | `deploy/docker/static.Dockerfile` (`SITE=landing`) | landing page at `/` (Caddy) | 8080 |
| `${IMAGE_REGISTRY}/proxy:${IMAGE_TAG}` | `deploy/docker/proxy.Dockerfile` | reverse proxy, `deploy/compose/Caddyfile` baked in | 8080 |

- The defaults are `IMAGE_REGISTRY=gitlab-code-search` and `IMAGE_TAG=dev`, so you get
  `gitlab-code-search/api:dev` and so on. For a release, run
  `IMAGE_REGISTRY=registry.example.com/gcs IMAGE_TAG=1.0.0 make images`, then
  `docker compose ... push`. `IMAGE_TAG` is also the version in the landing page footer.
- **Multi-stage builds:** Go and Node build stages; the runtime is Alpine (Go services:
  static binary plus busybox `wget` for healthchecks) or Caddy (static sites and proxy). Go
  images are about 45–60 MB. The Caddy-based images share their base layers.
- **Pinned bases:** every `FROM` uses `name:tag@sha256:digest`. To bump one, change the tag,
  run `docker buildx imagetools inspect name:tag`, and update the digest.
- **Non-root:** every image runs as uid/gid `10001`. Compose adds a read-only root filesystem,
  `cap_drop: ALL`, `no-new-privileges` and a tmpfs `/tmp`.
- **No secrets in images:** all configuration is read from the environment at run time.
  `.dockerignore` keeps `.env`, `*.token`, `.git`, caches and build output out of the build
  context.
- **Check:** `scripts/checks/dockerfiles.py` (`make check`) verifies digest pins, a numeric
  non-root `USER` and no secret-named `ENV`/`ARG` or secret files. It also checks that every
  built compose service names its `image:`. `tools/verify-compose.sh` inspects the built images.

## Run

```sh
cp .env.example .env        # fill in the values; secrets are listed below
make images                 # build (or pull images you pushed)
make up                     # docker compose up -d --wait: returns once every healthcheck is green
make ps / make logs / make down
```

Without make: `docker compose --env-file .env -f deploy/compose/docker-compose.yml up -d --wait`.
`make up ENV_FILE=/path/to/file` uses an env file outside the repo, for example in
`~/.secrets` (mode 0600).

| Service | Healthcheck | Depends on (healthy) |
|---|---|---|
| `zoekt-webserver` | `GET :6070/healthz` | — |
| `indexer` | `GET :8081/healthz` | — |
| `api`, `mcp` | `GET :8080/healthz`, `GET :8082/healthz` | `zoekt-webserver` |
| `web`, `landing` | `GET :8080/app/`, `GET :8080/` | — |
| `proxy` | `GET :8080/` | all of the above except zoekt |

**Routing** (ADR-4): `/` → landing, `/app/` → web, `/app/api/*` → api, `/mcp` → mcp,
`/hooks/gitlab` → indexer. Nothing else is published. Only the proxy port
`HTTP_BIND:HTTP_PORT` is exposed on the host.

**Volumes:** `index` holds the Zoekt shards. The indexer writes them and zoekt-webserver mounts
them read-only. Losing the volume only costs a full resync. `sessions` holds the bbolt session
store; losing it signs everybody out. `make down` keeps both volumes;
`docker compose ... down -v` deletes them.

## Configuration

Every variable is in `.env.example` (ADR-7). The minimum for a working product:

| Variable | Example | Note |
|---|---|---|
| `PUBLIC_URL` | `http://192.0.2.10:8080` | Must match the OAuth redirect URI `PUBLIC_URL/app/api/auth/callback` |
| `GITLAB_URL` | `http://gitlab.example.com` | **Must be GitLab's `external_url`**, see below |
| `GITLAB_INTERNAL_URL` | `http://192.0.2.10` | How containers reach GitLab (MagicDNS does not resolve inside containers) |
| `HTTP_BIND` / `HTTP_PORT` | `192.0.2.10` / `8080` | Bind to an address GitLab can reach, so hooks work |
| `OAUTH_CLIENT_ID`, `OAUTH_CLIENT_SECRET` | secret | GitLab OAuth app ([procedure](../knowledge/procedures/gitlab-oauth-app.md)) |
| `SESSION_SECRET` | secret | `openssl rand -base64 32` |
| `GITLAB_INDEXER_TOKEN` | secret | Admin PAT, `read_api` + `read_repository` |
| `GITLAB_HOOK_SECRET` | secret | Same value as the system hook's secret token |

**Pitfall: `GITLAB_URL` must be GitLab's `external_url`.** The browser starts OAuth at
`GITLAB_URL/oauth/authorize`. When the user is signed out, GitLab redirects to the sign-in page
on its own `external_url` host. If `GITLAB_URL` uses a different host (for example the IP instead
of the hostname), the session cookie that holds the pending authorization is on the other host.
After sign-in, the user then lands on the GitLab dashboard instead of returning to the app.

## Verify end to end

```sh
make up ENV_FILE=~/.secrets/gcs.env
(cd web && npm ci)                            # Playwright for the browser check
tools/verify-compose.sh ~/.secrets/gcs.env
```

The script uses the running stack and the GIT-5 fixtures. It checks that:
1. the images run as non-root and contain no secrets;
2. the route smoke test (`e2e/smoke.sh`, the first step of `make e2e`) passes;
3. a headless browser can sign in through GitLab OAuth as `dev-alice` and `outsider-carol` and
   search, and the access matrix holds (alice sees `acme/private-alpha`, carol does not);
4. the MCP tools work through `/mcp` and over stdio for every fixture user (`tools/verify_mcp.py`);
5. `/hooks/gitlab` rejects a wrong token and accepts the configured secret;
6. the index volume survives `docker compose down` and `up`.

The full end-to-end suite (sign-in, permissions, search, MCP, incremental sync, landing page) is
`make e2e ENV_FILE=~/.secrets/gcs.env`; see [e2e/README.md](../e2e/README.md).
