# GitLab Code Search

> **Where things live (DAC):** this repository builds the images
> (`ghcr.io/dacdigital/gitlab-code-search/<service>:<short-sha>`) and publishes
> the Helm chart to its Helm package registry (`/api/v4/projects/2506/packages/helm/stable`) on `master`.
> Production (code-search.dac.digital, cluster the production cluster) is deployed from
> [gitlab-code-search-deployment](https://gitlab.example.com/infra/gitlab-code-search-deployment)
> on gitlab.com: it pins the chart version and `image.tag` and deploys through the GitLab agent.
> Bump `version` in `deploy/helm/gitlab-code-search/Chart.yaml` on every chart change.

Fast, permission-aware code search for **GitLab CE**, self-hosted next to your GitLab. You sign in with
GitLab and search every repository you may read, using literal text or regular expressions with
repository, language and path filters. Results link straight to the line in GitLab. AI assistants
get the same search through an **MCP server**, with the same permissions.

- **Permission-aware:** GitLab decides what each user may read. Nobody sees code from a project they
  cannot open in GitLab, not even in result counts.
- **Always current:** a GitLab system hook updates the index within seconds of a push, rename,
  move, archive, visibility change or deletion. An hourly full resync is the safety net.
- **Self-contained:** seven small containers, no external services, no GitLab plugin, works with
  any GitLab CE (or EE) instance. Install with Docker Compose or Helm.

| Search results (`/app`) | Same query, another user | Through MCP in an AI assistant |
|---|---|---|
| ![Regex search with a language filter across three repositories](web/screenshots/landing/S1-results-light.png) | ![The same search for a user who may not read the private project](web/screenshots/landing/S2-permissions-light.png) | ![An assistant calling search_code (illustration)](landing/screenshots/s3-mcp-light.png) |

Screenshots of the web app against the test fixtures; the MCP picture illustrates a generic chat client.

## Contents

- [Architecture](#architecture)
- [Installation](#installation) → [docs/install.md](docs/install.md)
- [Configuration](#configuration) → [docs/configuration.md](docs/configuration.md)
- [Operations](#operations) → [docs/operations.md](docs/operations.md)
- [MCP clients](#mcp-clients) → [docs/mcp.md](docs/mcp.md)
- [Development and testing](#development-and-testing)
- [Documentation map](#documentation-map)

## Architecture

```mermaid
flowchart LR
  user([Browser]) -->|HTTPS| proxy
  ai([MCP client]) -->|Bearer GitLab token| proxy
  subgraph product[GitLab Code Search]
    proxy[proxy<br/>Caddy]
    landing[landing<br/>static]
    web[web<br/>SPA]
    api[api<br/>Go]
    mcp[mcp<br/>Go]
    indexer[indexer<br/>Go]
    zoekt[zoekt-webserver]
    index[(index volume)]
    sessions[(sessions volume)]
    proxy -->|/| landing
    proxy -->|/app| web
    proxy -->|/app/api| api
    proxy -->|/mcp| mcp
    proxy -->|/hooks/gitlab| indexer
    api --> zoekt
    mcp --> zoekt
    api --- sessions
    indexer -->|writes shards| index
    zoekt -->|reads| index
  end
  gitlab[(GitLab CE)]
  user -.->|OAuth sign-in| gitlab
  api -->|user token: identity, readable projects, files| gitlab
  mcp -->|user token| gitlab
  indexer -->|admin token: list projects, git clone| gitlab
  gitlab -->|system hook| proxy
```

| Component | What it does |
|---|---|
| **proxy** (Caddy) | The only published port. Routes `/` → landing, `/app` → web, `/app/api/*` → api, `/mcp` → mcp, `/hooks/gitlab` → indexer. Adds security headers, streams MCP responses unbuffered. |
| **landing** | Static product page at `/`. |
| **web** | Search UI at `/app` (Preact SPA): search box, regex and case toggles, repository/language/path filters, results grouped by repository with links to GitLab. |
| **api** (Go) | GitLab sign-in (OAuth 2 + PKCE), server-side encrypted sessions, `/app/api/search` and `/app/api/file` ([OpenAPI](docs/openapi.yaml)). |
| **mcp** (Go) | MCP server at `/mcp` with the tools `search_code` and `get_file`. Authenticates each request with the caller's GitLab token. |
| **indexer** (Go) | Lists every GitLab project with an admin token, clones default branches (depth 1, to a temporary directory on the index volume) and writes [Zoekt](https://github.com/sourcegraph/zoekt) shards. It also receives GitLab hooks and resyncs single projects through a deduplicating queue. |
| **zoekt-webserver** | Trigram search over the shards (read-only). |

**How permissions work.** The index holds every repository and has no ACLs. On each search, api or
mcp asks GitLab, with the user's own token, which projects the user may read (Reporter or higher,
plus public and internal projects), caches that for 60 s, and passes it to Zoekt as an allow-list.
Ranking and limits only ever see readable repositories. Files are fetched from GitLab with the
user's token. If GitLab is unreachable, the request fails. Details:
[security model](docs/operations.md#security-model), ADR-5 in [docs/architecture.md](docs/architecture.md).

All design decisions (components, languages, repo layout, routing, permissions, indexing, config):
[docs/architecture.md](docs/architecture.md).

## Installation

Full guide: **[docs/install.md](docs/install.md)**. In short:

1. **In GitLab** (as an administrator):
   - an **OAuth application** with redirect URI `PUBLIC_URL/app/api/auth/callback`, confidential,
     scopes `openid profile read_api` → `OAUTH_CLIENT_ID`, `OAUTH_CLIENT_SECRET`;
   - a **service token** of an admin user with scopes `read_api` + `read_repository` →
     `GITLAB_INDEXER_TOKEN`;
   - two random secrets (`openssl rand -base64 32`) → `SESSION_SECRET`, `GITLAB_HOOK_SECRET`;
   - if the product runs on a private network: *Admin area → Settings → Network → Outbound requests →
     Allow requests to the local network from system hooks*.
2. **Docker Compose:**
   ```sh
   cp .env.example ~/.secrets/gcs.env          # set PUBLIC_URL, GITLAB_URL, the five secrets, HTTP_BIND
   make images ENV_FILE=~/.secrets/gcs.env
   make up ENV_FILE=~/.secrets/gcs.env         # proxy on HTTP_BIND:HTTP_PORT
   ```
   **Helm:** `helm install gcs deploy/helm/gitlab-code-search --set publicUrl=… --set gitlab.url=… --set secrets.existingSecret=…`
   ([install § 5](docs/install.md#5-install-with-helm), [chart README](deploy/helm/gitlab-code-search/README.md)).
3. **System hook** to `PUBLIC_URL/hooks/gitlab` with secret token `GITLAB_HOOK_SECRET` and push, tag push
   and repository update events, created in the admin UI or with
   `docker compose … run --rm -T indexer register-hook < admin.token`
   ([install § 6](docs/install.md#6-register-the-system-hook)).
4. Open `PUBLIC_URL`, sign in with GitLab and search ([install § 7](docs/install.md#7-verify-the-installation)).

`GITLAB_URL` must be exactly GitLab's `external_url`, or sign-in ends on the GitLab dashboard.

## Configuration

Everything is set through environment variables (compose env file) or Helm values. There are no
config files. Every variable and every Helm value, with defaults and guidance:
**[docs/configuration.md](docs/configuration.md)**. The annotated template is [.env.example](.env.example).

## Operations

**[docs/operations.md](docs/operations.md)** covers:
- [full resync](docs/operations.md#full-resync) (`docker compose … exec indexer service resync`);
- [monitoring and health](docs/operations.md#monitoring-and-health): healthchecks, `/status`, Prometheus metrics, alerts;
- [backups](docs/operations.md#backups): only the secrets matter, the index is rebuilt from GitLab;
- [upgrades](docs/operations.md#upgrades) and rollback;
- [scaling](docs/operations.md#scaling);
- [credential rotation](docs/operations.md#rotate-credentials);
- [security model](docs/operations.md#security-model);
- [troubleshooting](docs/operations.md#troubleshooting).

## MCP clients

Endpoint `PUBLIC_URL/mcp` (streamable HTTP). Each user authenticates with their own GitLab personal
access token (scope `read_api`) and sees exactly what they could see in GitLab. Example for Claude Code:

```sh
claude mcp add --transport http gitlab-code-search https://search.example.com/mcp \
  --header "Authorization: Bearer $GITLAB_TOKEN"
```

VS Code, Cursor, Codex CLI, Claude Desktop, stdio mode, the tool reference and a `curl` smoke test:
**[docs/mcp.md](docs/mcp.md)**.

## Development and testing

Requirements: Docker with compose and Node 24. Go and Helm run in pinned containers when they are not
installed.

```sh
make hooks                 # once after cloning: pre-commit and pre-push checks
make build test lint       # Go binaries, static builds, unit tests, gofmt/vet/compose/Caddy checks
make images                # the 7 production images
make up ENV_FILE=<env>     # start the stack; make ps / make logs / make down
make e2e ENV_FILE=<env>    # end-to-end suite against the running stack (~2 min)
make e2e-stable ENV_FILE=<env>   # QA gate: every e2e test 3 times
make helm-check            # helm lint, template, kubeconform, rendered Caddyfile
make check                 # repository harness checks; must be green before every push
```

**`make e2e`** runs a route smoke test, then the Playwright suite against the real GitLab: landing
page, SSO sign-in and sign-out through GitLab's login and consent pages, the permission matrix
(private, internal and public projects; Guest, outsider and blocked users), search features,
MCP and incremental sync through the system hook. It needs the test fixtures seeded on the GitLab
instance ([test/fixtures/README.md](test/fixtures/README.md)) and an OAuth application for the stack's
`PUBLIC_URL`. Coverage, prerequisites and the report: [e2e/README.md](e2e/README.md).

Unit tests run against a fake GitLab that encodes the same access matrix and a real Zoekt index
(`go test ./...`). More end-to-end scripts for single components are in `tools/` (`verify-indexer.sh`,
`verify-hooks.sh`, `verify-search.sh`, `verify-mcp.sh`, `verify-compose.sh`).

Contributing: branch from `develop` (`feature/GIT-<n>-<slug>`), `make check` green, merge request into
`develop`. `master` changes only through release MRs. Agent rules: [CLAUDE.md](CLAUDE.md) and
[knowledge/](knowledge/README.md).

## Documentation map

| Document | Contents |
|---|---|
| [docs/install.md](docs/install.md) | Installation on any GitLab CE: OAuth app, tokens, hook, compose, Helm, verification |
| [docs/configuration.md](docs/configuration.md) | Every environment variable and Helm value |
| [docs/operations.md](docs/operations.md) | Resync, monitoring, backups, upgrades, scaling, rotation, security, troubleshooting |
| [docs/mcp.md](docs/mcp.md) | MCP tools and client setup |
| [docs/architecture.md](docs/architecture.md) | Architecture decisions (ADR-1 … ADR-8) |
| [docs/deploy.md](docs/deploy.md) | Images and the compose stack in detail |
| [docs/auth.md](docs/auth.md) | Sign-in flow, sessions, `login_error` codes |
| [docs/openapi.yaml](docs/openapi.yaml) | Search API contract |
| [deploy/helm/gitlab-code-search/README.md](deploy/helm/gitlab-code-search/README.md) | Helm chart design and validation |
| [e2e/README.md](e2e/README.md) | End-to-end test suite |
