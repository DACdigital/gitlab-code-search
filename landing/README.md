# Landing page (`/`) — GIT-15

Static page per [docs/specs/landing.md](../docs/specs/landing.md) (owner GIT-8). Plain HTML, CSS and a
small JS file; no framework, no dependencies, no external requests. Caddy serves `landing/dist/` at `/`
(`deploy/compose/Caddyfile`); "Sign in" and "Sign in with GitLab" go to `/app`.

| Command (repo root) | What |
|---|---|
| `node landing/build.mjs` (also `make build-web`) | build `landing/dist/` |
| `node landing/scripts/screenshots.mjs` | capture S3, build, run the browser checks, save page screenshots (needs `cd web && npm ci && npx playwright install chromium` once) |

**Build-time values:** `PROJECT_URL` (GitLab project URL; all README/project links are built from it),
`VERSION` (footer, default `git describe`), `LANDING_NOINDEX=1` (adds `<meta name="robots" content="noindex">`).

**Files:** `src/index.html` (copy, inline diagram SVG, `@PROJECT_URL@`-style build markers), `src/styles.css`
(only `var(--…)` from `shared/tokens.css`), `src/landing.js` (theme toggle `gcs-theme`, mobile menu,
copy buttons; the page works without it). The build copies `shared/tokens.css` and `shared/logo.svg`.

**Screenshots (spec §3.3):** S1 and S2 come from the web app's capture (`web/screenshots/landing/`, GIT-14),
S3 from `landing/screenshots/` (rendered from `scripts/s3-mcp.html`). The build renames them to
`assets/screens/s{1,2,3}-…-{light,dark}.{webp,png}`.

**The build fails** on a missing asset or screenshot, a placeholder or leftover build marker, a resource
from another origin, an absolute URL other than `PROJECT_URL` links / the SVG namespace / the MCP example /
the `https://<your-host>/` placeholders, a WebP screenshot over 250 KB, or HTML+CSS+JS over 40 KB gzipped.

**Browser checks** (`scripts/screenshots.mjs`): no external requests; axe-core 0 violations light/dark at
390/768/1440; no horizontal scroll 320–1440; one diagram and one screenshot variant visible, only visible
screenshots downloaded; theme toggle cycle and storage; mobile menu; the spec §4 `getBBox()` diagram check
at 1024 and 390; no-JS fallback. The diagram geometry is also checked statically by `scripts/checks/svg_layout.py`.
