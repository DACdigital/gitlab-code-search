# Landing page (`/`)

The project's public page (https://code-search.dac.digital), in the DAC.digital brand. Plain HTML, CSS
and a small JS file; no framework, no dependencies, no external requests. Caddy serves `landing/dist/`
at `/` (`deploy/compose/Caddyfile`). It describes the project and how to install it; every call to action
goes to the GitHub repository or the install section. The web app stays at `/app` and is not linked.

| Command (repo root) | What |
|---|---|
| `node landing/build.mjs` (also `make build-web`) | build `landing/dist/` |
| `node landing/scripts/screenshots.mjs` | capture S3, build, run the browser checks, save page screenshots (needs `cd web && npm ci && npx playwright install chromium` once) |

**Build-time values:** `PROJECT_URL` (GitHub project URL; all docs/project links are built from it),
`VERSION` (footer, default `git describe`; its `X.Y.Z` pins the install commands to that release),
`LANDING_NOINDEX=1` (adds `<meta name="robots" content="noindex">`).

**Files:** `src/index.html` (copy, inline diagram SVG, `@PROJECT_URL@`-style build markers),
`src/brand.css` (DAC.digital tokens and the self-hosted Nunito Sans, `src/fonts/`, SIL OFL 1.1),
`src/styles.css` (only `var(--dac-…)` from `brand.css`), `src/landing.js` (mobile menu, install tabs,
copy buttons; the page works without it), `src/brand/` (DAC.digital logo, icon, particle visual,
footer flow line).

**Screenshots:** S1 and S2 come from the web app's capture (`web/screenshots/landing/`), S3 from
`landing/screenshots/` (rendered from `scripts/s3-mcp.html`). The build copies the light variants to
`assets/screens/s{1,2,3}-…-light.{webp,png}`.

**The build fails** on a missing asset or screenshot, a placeholder or leftover build marker, a resource
from another origin, an absolute URL other than `PROJECT_URL` links, `https://dac.digital`, the SVG
namespace and the `https://<your-host>` / `https://<your-gitlab>` placeholders, a WebP screenshot over
250 KB, or HTML+CSS+JS over 40 KB gzipped.

**Browser checks** (`scripts/screenshots.mjs`): no external requests; axe-core 0 violations at
390/768/1440; no horizontal scroll 320–1440; one diagram variant visible and three WebP screenshots
downloaded; install tabs; mobile menu; the `getBBox()` diagram check at 1024 and 390; no-JS fallback.
The diagram geometry is also checked statically by `scripts/checks/svg_layout.py`.
