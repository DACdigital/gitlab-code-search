# End-to-end tests (GIT-18)

Playwright suite against the **running** compose stack and the GIT-5 fixtures on the local GitLab.
Nothing is mocked: sign-in goes through GitLab's real login and consent pages.

```sh
make up ENV_FILE=~/.secrets/gcs.env          # the stack under test (docs/deploy.md)
make e2e ENV_FILE=~/.secrets/gcs.env         # smoke test + full suite, ~2 min
make e2e ENV_FILE=~/.secrets/gcs.env E2E_ARGS="tests/03-permissions.spec.ts"   # one spec
make e2e-stable ENV_FILE=~/.secrets/gcs.env  # QA gate: every test 3 times (E2E_REPEAT=N), ~2 min
```

`make e2e` fails on any failure, on a secret value in the report (`scan-report.mjs`) and on a
flaky test or `retries` > 0 (`flaky-check.mjs`). `E2E_ARGS` is word-split: no spaces inside one
argument (`--grep=search.UI`, not `--grep "search UI"`).

**Report:** `e2e/report/summary.md` (Markdown table, also printed), `e2e/report/html/index.html`
(`npx playwright show-report e2e/report/html`, with screenshots; traces are off because they record secrets),
`e2e/report/junit.xml`, `e2e/report/results.json`. The directory is gitignored.

## Prerequisites
- Node and the stack's env file. `run.sh` reads `PUBLIC_URL`, `GITLAB_URL`, `GITLAB_INTERNAL_URL`
  and `GITLAB_HOOK_SECRET` from it. Secret values are never printed.
- Seeded fixtures: `~/.secrets/gcs-fixture-users.json` (`test/fixtures/README.md`). Override
  the path with `E2E_USERS_FILE` or `GCS_SECRETS_DIR`.
- An admin PAT (api scope) for the sync spec: `E2E_ADMIN_TOKEN_FILE`, default
  `~/.secrets/gitlab-GIT-5.token`. If it is missing or rejected, `run.sh` mints one with
  `test/fixtures/mint-admin-token.sh` (needs the `docker` group). Revoke it with
  `test/fixtures/mint-admin-token.sh revoke`.
- `OAUTH_CLIENT_ID` must be an app whose redirect URI is `PUBLIC_URL/app/api/auth/callback`.

## What is covered
| Spec | Checks |
|---|---|
| `e2e/smoke.sh` | Routes through the proxy (GIT-6, ADR-4). |
| `01-landing` | `/` loads with **no request to another origin** (scrolled to the end); "Sign in with GitLab" leads to `/app` and its sign-in panel. |
| `02-sso` | Sign-in through the real GitLab login + consent page: `response_type=code`, PKCE `S256` challenge, `state`, `redirect_uri`; `gcs_session` cookie httpOnly, `Path=/app`; sign out from the account menu → `204`, `/app/api/me` `401`, the old cookie is dead on the server. A blocked user cannot sign in. |
| `03-permissions` | Access matrix parsed from `test/fixtures/README.md` (owner GIT-5, never copied). Search API per user and marker; UI for guest-bob and outsider-carol (no private repo, "No results" inside it) and dev-alice (sees private-alpha, not private-delta). `/app/api/file` by path and numeric ID: `404` for bob/carol, same body as a missing project, `200` for alice; `401` without credentials and for blocked-dave's token. |
| `04-search` | Literal (regex characters literal), regex, invalid regex → `400`, case; repo, language and path filters with one and two values; every result and line URL is `GITLAB_URL/<repo>/-/blob/<commit>/<path>#L<n>` and that line of the file at that commit contains the marker. UI: search box, regex toggle, Language combobox, repo + path from the URL, and the line link opens the right file in GitLab. |
| `05-mcp` | `/mcp` handshake and tool list; `401` + `WWW-Authenticate: Bearer…` for no, bad and blocked tokens; `search_code` and `get_file` per user follow the matrix (`not found` for unreadable projects). |
| `06-sync` | Ensures the system hook to `PUBLIC_URL/hooks/gitlab` (what `indexer register-hook` creates) and a scratch project `acme/e2e-sync` (private, dev-alice Developer, so fixture SHAs never change). Commits a new marker: searchable by alice within 60 s with the right path and commit, invisible to carol; deletes it: gone within 60 s. |

Results from projects outside `acme/` and `admin-user/` are ignored where noted: this repo itself
contains the marker strings (knowledge/pitfalls/zoekt-results.md).
