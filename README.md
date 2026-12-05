# GitLab Code Search

Self-contained, permission-aware code search for GitLab CE: a Zoekt index kept in sync by
GitLab hooks, a search API and web app behind GitLab SSO, an MCP server for AI assistants, and a
static landing page.

> Work in progress. The full README (installation on any GitLab CE, configuration,
> operations) is owned by GIT-19.

- Architecture, repo layout, routing, permission model and every config variable:
  [docs/architecture.md](docs/architecture.md)
- Docker images and the production compose stack (image names, configuration, verification):
  [docs/deploy.md](docs/deploy.md)
- MCP server for AI assistants (tools, client configuration): [docs/mcp.md](docs/mcp.md)
- Rules for contributors (agents): [CLAUDE.md](CLAUDE.md), [knowledge/](knowledge/README.md)

## Dev quick start

Requires Docker (with compose) and Node 24. Go is used from a container if it isn't installed.

```sh
make hooks             # once after cloning
cp .env.example .env   # optional; without .env the stack starts with .env.example
make build test lint   # binaries, static builds, unit tests, static checks
make images            # build all 7 images (docs/deploy.md)
make up                # proxy on http://127.0.0.1:8080 (HTTP_BIND / HTTP_PORT)
make e2e               # route smoke test (Playwright suite: GIT-18)
make down
make check             # harness checks; must be green before every push and review
```

## Keeping the index in sync: GitLab hooks

The indexer runs a full resync at startup and every `INDEXER_RESYNC_INTERVAL`. GitLab hooks
apply changes within seconds: pushes to the default branch, new, deleted, renamed and
transferred projects, archived projects, and visibility changes. Details: ADR-6 in
[docs/architecture.md](docs/architecture.md).

1. Set `GITLAB_HOOK_SECRET` (e.g. `openssl rand -base64 32`) in `.env` and restart the indexer.
2. Make sure GitLab can reach `PUBLIC_URL/hooks/gitlab`. Admin → Settings → Network → Outbound
   requests must allow local requests from system hooks if the product runs on the GitLab host
   or network.
3. Register the **system hook** with an admin token that has the `api` scope. The token is read
   from stdin (or `-token-file`) and is not stored. Running the command again updates the same
   hook, which also rotates the secret:
   ```sh
   docker compose --env-file .env -f deploy/compose/docker-compose.yml run --rm -T indexer \
     register-hook < ~/.secrets/gitlab-admin.token
   # system hook 3 -> https://search.example.com/hooks/gitlab (push=true tag_push=true repository_update=true ssl_verify=true)
   ```
   Flags: `-gitlab URL` (default `GITLAB_INTERNAL_URL` / `GITLAB_URL`), `-url URL` (default
   `PUBLIC_URL/hooks/gitlab`), `-delete` to remove the hook.
4. Fallback without instance admin rights: add a per-project **push webhook** with
   `-project group/name` (needs a token with the Maintainer role on that project). Project
   webhooks only see pushes, so the full resync picks up renames and deletions.

Check: `GET /status` on the indexer (internal port 8081) shows `hook_events` and `hook_queue`;
`/metrics` exports `gcs_indexer_hook_*`. End-to-end check on the local GitLab:
`tools/verify-hooks.sh`.
