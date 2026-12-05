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
