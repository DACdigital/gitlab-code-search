# Web app (`/app`) — GIT-14

Search UI per the UX spec on GIT-7 (§ numbers below refer to it). TypeScript + Preact + Vite,
`base: "/app/"`, output `web/dist/` (served by Caddy, `deploy/compose/Caddyfile`).

| Command (in `web/`) | What |
|---|---|
| `npm ci` | install the locked dependencies |
| `npm test` | component tests (Vitest + Testing Library, jsdom) — also `make test-web` |
| `npm run build` | typecheck + production build — also `make build-web` |
| `npm run dev` | dev server; proxies `/app/api` to `GCS_API_ORIGIN` (default `http://127.0.0.1:8080`, i.e. `make up`) |
| `npm run screenshots` | after a build: headless Chromium screenshots + axe-core + "no external requests" + no CSP violations (headers from `deploy/docker/caddy/web.Caddyfile`; also deep link, sign-in, sign-out) (needs `npx playwright install chromium` once) |

- CSP (`deploy/docker/caddy/web.Caddyfile`): `script-src 'self'` plus the sha256 of the inline theme
  script in `index.html`, no inline styles. The build fails if the built `index.html` breaks it
  (`shared/csp.mjs`, plugin in `vite.config.ts`); after editing the inline script, put the new hash the
  error prints into the Caddyfile.
- Tokens and logo: `shared/tokens.css`, `shared/logo.svg` (owner GIT-7 §10). Components use only `var(--…)`.
- Contracts: sign-in `docs/auth.md` (GIT-11), search `docs/openapi.yaml` (GIT-12). The app never builds
  GitLab URLs itself; it uses the URLs from the API.
- Landing page screenshots (GIT-8 §3.3): `screenshots/landing/` (S1, S2, S4 and the signed-out screen,
  light/dark, PNG + WebP, 1440×900 @2x; S4 is an 800×300 crop). They come from the real bundle against a
  mocked API shaped like the GIT-5 fixture projects and access matrix (`scripts/screenshots.mjs`).
  S3 (an MCP client chat) is not part of this app.

## Where the app differs from the UX spec, and why

The spec says to follow the API and not to document what does not work (§4.1, §5.4). The v1 API has:

| Spec | v1 API | App |
|---|---|---|
| Inline `repo:` / `lang:` / `path:`, `or`, `-x`, quotes in `q` (§5.3, §5.4) | `q` is one literal string or one RE2 pattern | Filters only as chips; help documents the literal/regex behaviour only |
| ±2 context lines per match (§6.2) | matching lines only, max 20 per file | Matching lines with `┄` gap rows; "Show N more" for lines in the response, then "Open file in GitLab to see all N matches" |
| Facet sidebar, repo typeahead (§4.1, §5.3) | no facets, no `/repos` | No sidebar (the spec's fallback); repo suggestions = repos in the current results, any `group/project` can be typed; static language list |
| Pages of ~50 matches (§6.4) | pages of 20 files (`per_page`) | "Load more" fetches the next 20 files |
| `index_status`, `timed_out`, `stale`, repo visibility icon, GitLab host on the sign-in screen | not returned | Not shown; `stats.truncated` drives the capped warning, `504` the timeout card |
| `/app/login`, `/app/logout`, `auth_error` codes (§2, §3.4) | `/app/api/auth/login?return_to=`, `POST /app/api/auth/logout`, `login_error` codes (`docs/auth.md`) | Uses the API's routes; every `login_error` code maps to the §3.4 copy (`src/lib/loginErrors.ts`) |
| Avatar from `avatar_url` (§3.5) | GitLab/Gravatar URL (another origin) | Initials, unless the avatar is same-origin (§13: no requests to other hosts) |
