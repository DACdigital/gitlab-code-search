<!-- Repo copy of the landing spec (owner GIT-8, document `spec`), per knowledge/decisions/specs-in-repo.md.
     Changes only by MR. Implementation-truth edits by GIT-15 are listed in "Changes since GIT-8" at the end. -->

# Landing page spec: copy and layout

Static landing page served at `/`, separate from the search app at `/app`. This document has the final English copy, the layout for each breakpoint, the screenshot slots, the "how it works" SVG spec, and implementation constraints for the Frontend Engineer ([GIT-15](/GIT/issues/GIT-15)).

**Product name:** GitLab Code Search (written exactly like that; never "GCS").
**Tone:** plain, technical, confident. No hype words ("revolutionary", "blazing"). Use second person ("your code"). Sentence case for all headings and buttons.

---

## 0. Global constraints (must)

- One static HTML file (`index.html`), one CSS file, optional tiny JS file (theme toggle and mobile nav only). The page must be fully readable with JS disabled.
- **No external requests**: no web fonts, CDNs, analytics, trackers, cookie banners or embedded third-party media. Every asset is served from the same origin. Use the system font stack (see tokens).
- Images: screenshots as local `.webp` with `.png` fallback via `<picture>`, explicit `width`/`height` to avoid layout shift, `loading="lazy"` on every screenshot (light/dark switching pattern in §3.3).
- The diagram is inline SVG (no image request; inherits theme colours through `currentColor` and CSS variables).
- Light/dark: follow `prefers-color-scheme` by default; a manual toggle in the header stores `light` | `dark` | `system` in `localStorage` key `gcs-theme` (the same key as the app, so the choice carries over to `/app`). Apply with `data-theme` on `<html>`; an inline script in `<head>` sets it before first paint to avoid a flash.
- Accessibility: WCAG 2.2 AA contrast in both themes, one `<h1>`, landmarks (`header`, `nav`, `main`, `footer`), skip link "Skip to content", visible focus ring (token `--focus-ring`), all decorative SVG `aria-hidden="true"`, diagram has `role="img"` + `<title>` + `<desc>`.
- Respect `prefers-reduced-motion`: no animation at all in that case. Otherwise only 150 ms colour/opacity transitions on hover/focus. No scroll-triggered animations.
- Page weight budget: HTML+CSS+JS ≤ 40 KB gzipped, excluding screenshots. Lighthouse (local) Performance and Accessibility ≥ 95.
- `<title>`: `GitLab Code Search — fast, permission-aware code search for GitLab CE`
- `<meta name="description">`: `Self-hosted code search for GitLab CE. Search every repository you can read, with regex, filters and an MCP server for AI assistants.`
- No Open Graph images that point to external hosts. `<meta name="robots" content="noindex">` is configurable at build time (default: absent).

---

## 1. Design tokens (shared with the app)

**The single source of truth is the app spec, [GIT-7 §10](/GIT/issues/GIT-7#document-spec): one `shared/tokens.css` that both `/` and `/app` import.** This page does not define token values. If anything here disagrees with GIT-7 §10, GIT-7 wins.

The v2 reconciliation kept every name and value this page was laid out with: `--color-bg`, `--color-bg-subtle`, `--color-bg-inset`, `--color-border`, `--color-fg`, `--color-fg-muted`, `--color-accent` (violet `#5b3cc4` / `#a78bfa`), `--color-accent-hover`, `--color-on-accent`, `--color-match`, `--color-success`, `--color-danger`, `--font-sans`, `--font-mono`, `--text-xs` … `--text-5xl`, spacing `--space-1…12` (4, 8, 12, 16, 24, 32, 48, 64, 96 px), `--radius-sm/md/lg` (4 / 8 / 12 px), `--shadow-sm/md` and `--container-max` 1120px. Three things changed on this page:

- **Focus:** `--focus-ring` is now a solid ring (`0 0 0 2px var(--color-bg), 0 0 0 4px var(--focus-ring-color)`), because the old 40 %-alpha ring failed 3:1. The default `:focus-visible` style is the shared outline rule in GIT-7 §10.3.
- **Secondary button border:** `--color-border-strong` instead of `--color-border`, because a button outline needs ≥ 3:1. The button component is defined once, in GIT-7 §10.8 (44px, `--radius-md`, padding `0 var(--space-5)`).
- **Header height:** `--header-h` (64px), the same on `/` and `/app`.

Shared beyond tokens (GIT-7 §10):
- **Breakpoints (§10.6):** mobile < 768px; tablet 768–1023px; desktop ≥ 1024px. The app also uses 1280px for its own content cap. Mobile first, `min-width` queries.
- **Logo and wordmark (§10.7):** `shared/logo.svg` (magnifier over angle brackets, `currentColor` = `--color-accent`, 24px) plus the wordmark "GitLab Code Search".
- **Theme (§10.1):** `localStorage["gcs-theme"]` = `system` | `light` | `dark`, `data-theme` on `<html>`, set by an inline script in `<head>` before first paint.
- Motion `--duration-fast` (150ms) and the contrast table (76 pairs checked, 0 failures) are in §10.2 and §10.5.

---

## 2. Page structure (top to bottom)

1. Header (sticky)
2. Hero
3. Screenshot (hero screenshot, slot S1)
4. Features (4 cards)
5. Permission-aware explainer, with slot S2
6. How it works (SVG diagram)
7. MCP for AI assistants, with slot S3
8. Quick start
9. Final CTA band
10. Footer

Background alternates: sections 2–3 `--color-bg`; 4 `--color-bg-subtle`; 5 `--color-bg`; 6 `--color-bg-subtle`; 7 `--color-bg`; 8 `--color-bg-subtle`; 9 `--color-bg`; 10 `--color-bg-subtle` with a top border. Vertical section padding: `--space-10` mobile, `--space-12` ≥ 768px.

Anchors (stable, used by links and README): `#features`, `#permissions`, `#how-it-works`, `#mcp`, `#quick-start`.

---

## 3. Section copy and layout

### 3.1 Header

- Left: logo mark (inline SVG magnifier over angle brackets, 24px, `--color-accent`) + wordmark "GitLab Code Search" (`--text-base`, 600). Links to `/`.
- Nav links (desktop/tablet): **Features** → `#features` · **How it works** → `#how-it-works` · **MCP** → `#mcp` · **Quick start** → `#quick-start`
- Right: theme toggle and a primary button **Sign in** → `/app`.
  - **Theme toggle** (as in GIT-7 §10.1): icon button that cycles System → Light → Dark. Its icon and its `aria-label` show the current mode: `aria-label="Theme: system"` / `"Theme: light"` / `"Theme: dark"`, updated by the script on every change, with the same text as `title` for the tooltip. No separate visually hidden text. The button is rendered with the `hidden` attribute and the script removes it, so without JS it does not appear (the page still follows `prefers-color-scheme`).
  - **Sign in** uses the shared button (GIT-7 §10.8), primary: size `sm` (`--control-h-sm`, 32px) at ≥ 1024px, size `md` (44px) from 768 to 1023px. Below 768px it moves into the mobile menu (see next line).
- Mobile (< 768px): logo + theme toggle + menu button (`aria-label="Open menu"`, `aria-expanded`). The menu opens a full-width panel under the header with the four nav links stacked and a full-width **Sign in with GitLab** button. Without JS, the nav links are shown in a horizontally scrollable row under the logo instead.
- Height `--header-h`, background `--color-bg` at 90% opacity with `backdrop-filter: blur(8px)` (fallback: solid), bottom border `--color-border`.

### 3.2 Hero

- Eyebrow (`--text-sm`, `--color-accent`, 600, uppercase not allowed; sentence case): **Self-hosted code search for GitLab CE**
- H1: **Find any line of code across all your GitLab projects.**
- Subtitle (`--text-lg`, `--color-fg-muted`): **GitLab Code Search indexes every repository on your GitLab CE instance and shows each person only the code they can already read. Search with plain text or regex, from the browser or from your AI assistant.**
- Primary CTA: **[GitLab mark] Sign in with GitLab** → `/app`. The GitLab mark is GitLab's tanuki as an inline SVG, 18px, monochrome `fill="currentColor"` (so it takes `--color-on-accent` on the primary button), `aria-hidden="true"`, `--space-2` gap before the text. Never in GitLab orange. The same button with the mark is used in the mobile menu and the final CTA band.
- Secondary CTA: **Install it in 10 minutes** → `#quick-start`
- Reassurance line under the buttons (`--text-sm`, `--color-fg-muted`): **Runs on your infrastructure. Uses your existing GitLab accounts. No data leaves your network.**

Layout:
- Mobile: single column, left-aligned, buttons stacked full-width (primary first), 12px gap.
- Tablet: single column, centred text, buttons side by side and centred.
- Desktop: single column, centred, max text width 760px; buttons side by side.
- The hero screenshot (S1) follows directly below, full container width, overlapping the next section by 64px on desktop (negative bottom margin) to create depth.

### 3.3 Screenshot slots

**This section owns the list of landing page screenshots.** [GIT-14](/GIT/issues/GIT-14) captures them and [GIT-15](/GIT/issues/GIT-15) places them from the table below; any other list (including the last line of the [GIT-7 spec](/GIT/issues/GIT-7#document-spec)) points here.

Screenshots are taken from the real app (once [GIT-14](/GIT/issues/GIT-14) exists) against the local fixture data and fixture users from GIT-7 §13, never with real customer code. Until then each slot renders a **placeholder**: a `--color-bg-inset` box with the exact aspect ratio, a dashed 2px `--color-border` outline, and the centred text "Screenshot: {slot name}" in `--color-fg-muted`. The build must fail lint (TODO grep) if a placeholder ships in a release build.

**Light and dark versions (one pattern).** Every slot has a light and a dark screenshot. Each slot contains **two `<picture>` elements**, one light and one dark. Each has a `.webp` `<source>` and a `.png` `<img>` fallback, **no `media` attribute**, `loading="lazy"`, explicit `width`/`height`, and the same `alt`. The dark one also has the class `shot--dark`, the light one `shot--light`. CSS shows exactly one of them, following the same rule as the tokens (GIT-7 §10.1):

```css
.shot--dark { display: none; }
:root[data-theme="dark"] .shot--light { display: none; }
:root[data-theme="dark"] .shot--dark  { display: block; }
@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]) .shot--light { display: none; }
  :root:not([data-theme="light"]) .shot--dark  { display: block; }
}
```

The manual toggle changes `data-theme`, so the visible screenshot follows it immediately. A lazy image inside a `display: none` element is not fetched, so only the visible variant is downloaded; the other loads only if the user switches theme. Only the visible picture is exposed to assistive technology (`display: none` hides the other), so the alt text is read once. S1 is lazy too; the hero heading, not S1, is the intended LCP element.

Frame: `--radius-lg`, 1px `--color-border`, `--shadow-md`, a 28px faux window bar in `--color-bg-subtle` with three 8px `--color-border` dots (decorative, CSS only). Caption under the frame, `--text-sm`, `--color-fg-muted`, centred, max 60ch, in a `<figcaption>`.

| Slot | Where | Captured view | Viewport / ratio | Alt text | Caption |
|---|---|---|---|---|---|
| **S1** | Hero | Results page signed in as fixture user `dev-alice`, for the regex query `func\s+\w+Handler` with Regex on, results grouped by repo/file, two highlighted snippets visible, filter bar visible | 1440×900 @2x, 16:10 | "GitLab Code Search results for a regex query, grouped by repository and file, with matching lines highlighted." | "Regex search across every project you can access, grouped by repository and file." |
| **S2** | Permissions section | Same query and filters as S1, signed in as fixture user **`outsider-carol`** (no membership in the private fixture projects): fewer repositories, result count visible | 1440×900 @2x, 16:10 | "The same search as a user with less access shows fewer repositories." | "Two people, same query: each sees only the projects GitLab lets them read." |
| **S3** | MCP section | An AI assistant chat (any local MCP client, signed in with `dev-alice`'s token) showing a `search_code` tool call and its result with file paths and line numbers | 1440×900 @2x, 16:10 | "An AI assistant calling the search_code tool and receiving matching files and line numbers." | "Your AI assistant searches the same index, with your permissions." |
| **S4** | Features card "Plain text or regex" (optional, small) | Filter bar close-up, cropped from the S1 capture: repo, language, path filters and the Regex / Case toggles | 800×300 @2x, 8:3 (crop) | "Search filters for repository, language and path, with regex and case-sensitivity toggles." | none (decorative context inside card) |

All captures use the same 1440×900 viewport so they match the app's desktop layout (GIT-7 §4.1). The app's signed-out screen is not used on the landing page. File names: `assets/screens/s1-results-light.webp`, `s1-results-dark.webp`, `s2-permissions-{light,dark}.webp`, `s3-mcp-{light,dark}.webp`, `s4-filters-{light,dark}.webp` (+ `.png` fallbacks). Max 250 KB each.

Responsive: S1 full container width at all sizes. S2 and S3 take 100% on mobile, and the right/left half of a two-column split on desktop (see their sections).

### 3.4 Features (`#features`)

- H2: **Built for teams that live in GitLab**
- Lead: **Everything you expect from code search, wired into the permissions you already manage.**

Four cards (icon 24px `--color-accent`, h3, body). Order is fixed:

1. **Permission-aware by default** — "Results are filtered by your GitLab access on every query. Private projects stay private, and nobody needs to manage a second set of permissions."
2. **Plain text or regex** — "Switch between literal and regular-expression search, match case when you need to, and narrow results by repository, language or path. Every hit links straight to the file and line in GitLab."
3. **MCP for AI assistants** — "A built-in MCP server lets assistants such as Claude search your code and read files with your GitLab identity, so they find real examples instead of guessing."
4. **Self-hosted, no lock-in** — "Ships as Docker images with Docker Compose and a Helm chart. Runs next to GitLab CE, needs no external services, and sends no telemetry."

Layout: mobile 1 column; tablet (768–1023px) 2×2 grid; desktop (≥ 1024px) 4 columns with equal card heights (grid `align-items: stretch`). No other breakpoints (GIT-7 §10.6). Cards: `--color-bg`, 1px `--color-border`, `--radius-lg`, padding `--space-5`, gap `--space-5`. Cards are not links.

Icons (inline SVG, 1.75px stroke, `currentColor`): 1 shield with check, 2 `.*` text glyph in mono, 3 plug/connector, 4 server rack.

### 3.5 Permission-aware explainer (`#permissions`)

- H2: **Everyone sees exactly what GitLab lets them see**
- Body (two short paragraphs):
  - "You sign in with your GitLab account. On every search, GitLab Code Search checks which projects you can read and only returns matches from those projects — public, internal and private alike."
  - "When someone loses access in GitLab, they lose it in search too. There is no separate user list to keep in sync."
- Checklist (✓ icon in `--color-success`, text `--color-fg`):
  - "Sign-in through GitLab (OAuth 2.0 with PKCE)"
  - "Project visibility and membership respected per query"
  - "Index updates on push through GitLab system hooks"
- Media: slot **S2**.

Layout: mobile stacked (text, then S2). Desktop: 2 columns 5/7 split, text left, S2 right, vertically centred. Tablet: stacked like mobile but S2 max-width 640px centred.

### 3.6 How it works (`#how-it-works`)

- H2: **How it works**
- Lead: **GitLab stays the source of truth. GitLab Code Search keeps a fast index next to it.**
- The diagram (spec in §4).
- Below the diagram, a numbered list (always visible; it is also the text alternative for the diagram):
  1. "**GitLab** sends a system hook whenever code is pushed."
  2. "The **indexer** fetches the changed repositories and updates the **Zoekt** index."
  3. "The **search API** runs your query against the index and drops every result you cannot read in GitLab."
  4. "You see results in the **web app**, or your AI assistant gets them through the **MCP server**."

Layout: the **horizontal** diagram is used only at ≥ 1024px (`--bp-lg`), full container width. Below 1024px (mobile and tablet) the **vertical** variant is used, centred, `max-width: 440px` (see §4 for the scale this gives). The list is 4 columns on desktop, 2×2 on tablet, 1 column on mobile.

### 3.7 MCP for AI assistants (`#mcp`)

- H2: **Give your AI assistant real code search**
- Body: "GitLab Code Search includes an MCP server. Connect any MCP-capable assistant and it can search across your repositories and open files — always with your own GitLab permissions, never a shared service account."
- Tool list (definition list, tool names in `--font-mono`):
  - `search_code` — "Search all readable repositories with text or regex, filtered by repo, language or path."
  - `get_file` — "Read a file (or a line range) at a specific branch or commit."
- Small code block (`--text-code`: 13/20 mono, `--color-bg-subtle`, `--radius-md`, copy button with `aria-label="Copy configuration"`, label changes to "Copied" for 2 s):

```json
{
  "mcpServers": {
    "gitlab-code-search": {
      "url": "https://search.example.internal/mcp",
      "headers": { "Authorization": "Bearer <your GitLab personal access token>" }
    }
  }
}
```

  Note under the block (`--text-sm`, muted): "Use a personal access token with the `read_api` scope. See the README for client-specific setup." — "README" links to the README MCP section (§3.8 URL + `#mcp`).
- Media: slot **S3**.

Layout: mirror of §3.5 — desktop 2 columns 7/5 with S3 left, text right; mobile/tablet stacked (text first, then code block, then S3). Note to implementer: the URL and auth header in the example must match the final MCP auth design from [GIT-13](/GIT/issues/GIT-13); update the snippet if it differs, keep the copy.

### 3.8 Quick start (`#quick-start`)

- H2: **Quick start**
- Lead: **You need a GitLab CE instance you administer and a host with Docker.**
- Three numbered steps (step number in a 32px circle, `--color-accent` border):
  1. **Create a GitLab OAuth application** — "In GitLab, go to Admin Area → Applications and create an application with the `openid`, `profile` and `read_api` scopes. Set the callback URL to `https://<your-host>/app/api/auth/callback`."
  2. **Configure and start** — "Copy `.env.example` to `.env`, fill in your GitLab URL and OAuth credentials, then run:" followed by a code block:
     ```
     git clone <repo-url> gitlab-code-search
     cd gitlab-code-search
     cp .env.example .env
     docker compose up -d
     ```
  3. **Add the system hook** — "In GitLab, go to Admin Area → System hooks, add `https://<your-host>/hooks/gitlab` with the secret token from `.env`, and enable push events. The first full index starts automatically."
- Link row under the steps: **Read the full install guide →** (to the README install section) · **Install with Helm →** (README Helm section).
- README link targets: the `#installation` and `#helm` sections of `README.md` in the project. All README and project links are built from one build-time value, `PROJECT_URL` (the GitLab project URL of `factory/gitlab-code-search`), e.g. `${PROJECT_URL}/-/blob/master/README.md#installation`. Never hard-code a hostname in the HTML source.

Implementer note: step texts (callback path, hook path, scopes, env file name) must match the README ([GIT-19](/GIT/issues/GIT-19)) and the auth/hook implementation ([GIT-10](/GIT/issues/GIT-10), [GIT-11](/GIT/issues/GIT-11)). If they differ, the implementation wins; update this copy and tell UX on this issue.

Layout: mobile 1 column; tablet and desktop 3 columns. Code blocks use the same style as §3.7 (`--text-code`, `--color-bg-subtle`, `--radius-md`), scroll horizontally, never wrap, and have a copy button (`aria-label="Copy commands"`, "Copied" for 2 s).

### 3.9 Final CTA band

- H2 (centred): **Search your GitLab like you mean it.**
- Sub: "Sign in with the GitLab account you already have."
- Buttons: primary **Sign in with GitLab** → `/app`; secondary **Read the docs** → README URL.

### 3.10 Footer

- Left: logo + "GitLab Code Search" + one line "Self-hosted code search for GitLab CE."
- Link columns (desktop 3 columns, mobile stacked):
  - **Product:** Features (`#features`), How it works (`#how-it-works`), MCP (`#mcp`), Open the app (`/app`)
  - **Docs:** Quick start (`#quick-start`), Install guide (README), Configuration (README `#configuration`), Operations (README `#operations`)
  - **Project:** Source code (GitLab project URL), Report an issue (project issues URL), License (project `LICENSE`)
- Bottom row (`--text-xs`, muted): "© {year} GitLab Code Search contributors. GitLab is a trademark of GitLab Inc. This project is not affiliated with or endorsed by GitLab Inc." and on the right the version string `v{VERSION}` injected at build time.
- No social links, no newsletter, no cookie notice (there are no cookies on `/`).

---

## 4. "How it works" diagram — SVG spec

Inline SVG, two variants in the same markup, toggled by CSS: **horizontal** (`viewBox="0 0 1120 400"`) at ≥ 1024px only, **vertical** (`viewBox="0 0 400 712"`) below 1024px. `role="img"`, `aria-labelledby` pointing to `<title>` "How GitLab Code Search works" and `<desc>` with the same text as the numbered list in §3.6. The hidden variant is `display: none`, so it is not read twice.

**Rendered text size.** Every text in the SVG is ≥ 13px in viewBox units except node labels (16px). Rendered scale and smallest text:

| Width | Variant | Drawn width | Scale | 13px text renders at |
|---|---|---|---|---|
| 360 | vertical | 360 − 2×16 page padding − 2×8 panel padding = 312 | 0.78 | 10.1px |
| 390 | vertical | 342 | 0.86 | 11.1px |
| 768 | vertical | capped at 440 | 1.10 | 14.3px |
| 1024 | horizontal | 1024 − 2×32 − 2×24 = 912 | 0.81 | 10.6px |
| ≥ 1280 | horizontal | 1120 − 2×24 = 1072 | 0.96 | 12.4px |

(Page side padding: `--space-4` < 768px, `--space-6` ≥ 768px. Diagram panel padding: `--space-2` < 768px, `--space-5` ≥ 768px.) No text renders below 10px at any test width (§5); below 360px the numbered list under the diagram carries the same content in body text.

### Nodes

Rounded rectangles: `rx=12`, fill `var(--color-bg)`, stroke `var(--color-border)` 1.5px. Label `--font-sans` 16px weight 600 `var(--color-fg)`; sublabel 13px `var(--color-fg-muted)`. Inside a node: 12px padding left and right; where a node has an icon, the 20px icon (stroke `var(--color-accent)`) sits at the left with an 8px gap before the text, so the text area is node width − 52px; without an icon the text is centred and the text area is node width − 24px. Label baseline at node y + 30, sublabel at y + 50 (pill: + 21 and + 38).

| ID | Label | Sublabel | Icon | Note |
|---|---|---|---|---|
| `gitlab` | GitLab CE | repos & access | GitLab mark, monochrome `currentColor` | stroke `var(--color-accent)` 2px (source of truth) |
| `hooks` | System hooks | push events | none (text centred) | pill shape (`rx=24`), height 48 |
| `indexer` | Indexer | fetch & update | arrows-in-circle | |
| `zoekt` | Zoekt index | trigram search | none (the cylinder is the icon) | cylinder (database) shape |
| `api` | Search API | access check | shield with check, `var(--color-success)` | |
| `web` | Web app | /app | browser window | |
| `mcp` | MCP server | AI assistants | plug | tool names are listed in §3.7, not in the diagram |

**Text budget** (estimate: 0.55 em per character for 13px text, 0.6 em for 16px semibold; widest string per node):

| Node | Width (h / v) | Text area (h / v) | Widest text | Est. width |
|---|---|---|---|---|
| gitlab | 176 / 180 | 124 / 128 | "repos & access" 13px | 100 |
| hooks | 144 / 144 | 120 / 120 | "System hooks" 16px | 115 |
| indexer | 160 / 180 | 108 / 128 | "fetch & update" 13px | 100 |
| zoekt | 160 / 180 | 136 / 156 | "trigram search" 13px | 100 |
| api | 160 / 180 | 108 / 128 | "Search API" 16px | 96 |
| web | 160 / 160 | 108 / 108 | "Web app" 16px | 67 |
| mcp | 160 / 160 | 108 / 108 | "MCP server" 16px | 96 |

### Edges

Stroke `var(--color-fg-muted)` 1.5px, arrowhead marker (6×6 triangle, fill same colour), orthogonal paths with 8px rounded corners. Edge labels 13px `var(--color-fg-muted)` on a `var(--color-bg-inset)` rect (the panel colour) with 4px padding, centred on the segment given below, so the label box hides the line behind it. A label box is about 7.15px × characters + 8px wide and 21px high.

| From → To | Label | Style |
|---|---|---|
| gitlab → hooks | "push" | solid |
| hooks → indexer | "notify" | solid |
| indexer → gitlab | "git fetch" | dashed `4 4`, routed above the nodes (horizontal) / left of the column (vertical) |
| indexer → zoekt | "write shards" | solid |
| api → zoekt | "query" | solid |
| api → gitlab | "who can read what?" | dashed `4 4`, routed below the group (horizontal) / right of the column (vertical) |
| web ↔ api | "search" | solid, arrowheads on both ends |
| mcp ↔ api | "search" | solid, arrowheads on both ends |

**Group:** a dashed (`4 4`) 1.5px `var(--color-border)` rectangle, `rx=16`, encloses `hooks`, `indexer`, `zoekt`, `api`, `web` and `mcp` with ≥ 16px between it and every enclosed node, and ≥ 16px between it and the viewBox edge. Its label "GitLab Code Search (your infrastructure)" is 13px `var(--color-fg-muted)`, about 290px wide. `gitlab` sits outside the group; the two dashed edges and the "push" edge cross the group outline, which is expected.

### Horizontal layout (viewBox 1120 × 400, ≥ 1024px)

Columns (left edge → right edge): gitlab 16–192 · gap 72 · hooks 264–408 · gap 64 · indexer/zoekt 472–632 · gap 64 · api 696–856 · gap 72 · web/mcp 928–1088. Rows: top 80–152, middle 164–236 (centre y 200), bottom 248–320.

| Element | x, y | w × h |
|---|---|---|
| `gitlab` | 16, 164 | 176 × 72 |
| `hooks` | 264, 176 | 144 × 48 |
| `indexer` | 472, 80 | 160 × 72 |
| `zoekt` | 472, 248 | 160 × 72 |
| `api` | 696, 164 | 160 × 72 |
| `web` | 928, 80 | 160 × 72 |
| `mcp` | 928, 248 | 160 × 72 |
| group rect | 248, 40 | 856 × 320 (right edge 1104, 16px from the viewBox edge) |
| group label | `text-anchor="end"` at x 1088, baseline y 60 (top-right, inside the group; spans about x 800–1088, y 48–64, above `web` at y 80) | |

Edge paths and label centres:

| Edge | Path | Label centre | Room for label |
|---|---|---|---|
| push | (192,200) → (264,200) | (220,200) | 192 → group edge 248 = 56px; label 37px |
| notify | (408,200) → (440,200) → (440,116) → (472,116) | (440,158) | gap 64px; label 51px |
| write shards | (552,152) → (552,248) | (552,200) | column 160px wide, gap 96px high; label 94 × 21 |
| query | (696,200) → (664,200) → (664,284) → (632,284) | (664,242) | gap 64px; label 44px |
| search (web) | (856,200) → (892,200) → (892,116) → (928,116) | (892,158) | gap 72px; label 51px |
| search (mcp) | (856,200) → (892,200) → (892,284) → (928,284) | (892,242) | gap 72px; label 51px |
| git fetch | (552,80) → (552,20) → (104,20) → (104,164) | (328,20) | label 72 × 21 at y 9.5–30.5, above the group top (40); the group label is at x ≥ 800, so they never meet |
| who can read what? | (776,236) → (776,380) → (104,380) → (104,236) | (440,380) | label 137 × 21 at y 369.5–390.5, below the group bottom (360), inside the viewBox (400) |

### Vertical layout (viewBox 400 × 712, < 1024px)

Main column x 110–290 (centre 200). The two dashed edges run outside the column: "git fetch" at x 60 (left), "who can read what?" at x 340 (right).

| Element | x, y | w × h |
|---|---|---|
| `gitlab` | 110, 16 | 180 × 72 |
| `hooks` | 128, 144 | 144 × 48 |
| `indexer` | 110, 232 | 180 × 72 |
| `zoekt` | 110, 344 | 180 × 72 |
| `api` | 110, 456 | 180 × 72 |
| `web` | 32, 584 | 160 × 72 |
| `mcp` | 208, 584 | 160 × 72 |
| group rect | 16, 120 | 368 × 576 (x 16–384, y 120–696; 16px from both side edges and the bottom edge) |
| group label | `text-anchor="middle"` at x 200, baseline y 680 (below `web`/`mcp`, spans about x 55–345, y 668–684) | |

Edge paths and label centres:

| Edge | Path | Label centre | Room for label |
|---|---|---|---|
| push | (200,88) → (200,144) | (200,104) | label y 93.5–114.5, above the group top (120) |
| notify | (200,192) → (200,232) | (200,212) | gap 40px high; label 21px |
| write shards | (200,304) → (200,344) | (200,324) | gap 40px; label 94 × 21, inside the column width |
| query | (200,456) → (200,416) | (200,436) | gap 40px; label 44 × 21 |
| search (web + mcp) | (200,528) → (200,556), then branches (200,556) → (112,556) → (112,584) and (200,556) → (288,556) → (288,584) | one shared label at (200,542) | stub 28px high; label 51 × 21 (y 531.5–552.5) |
| git fetch | (110,268) → (60,268) → (60,52) → (110,52) | (60,190) | label 72px wide: x 24–96, clear of the group edge (16) and `hooks` (128) |
| who can read what? | (290,492) → (340,492) → (340,52) → (290,52) | (340,300), **two lines**: "who can" / "read what?" | label 80 × 37 (x 300–380): clear of the column (290) and inside the group (384) |

### Panel

The SVG sits on a `var(--color-bg-inset)` panel, `--radius-lg`, padding as in the size table above. No animation. All colours come from CSS variables, so the diagram follows the theme automatically.

**Implementer check:** in a browser at 1024px and 390px, for each `<text>` compare `getBBox()` (+ 8px padding for edge labels) with the room listed above; nothing may overlap a node, another label or the group outline, and nothing may cross the viewBox edge. If a string ends up wider than its budget, shorten the copy here first (tell UX on this issue) rather than shrinking the font.

---

## 5. Responsive summary

| Section | Mobile < 768 | Tablet 768–1023 | Desktop ≥ 1024 |
|---|---|---|---|
| Header | logo, theme, menu button | logo, nav, theme, Sign in (`md`) | logo, nav, theme, Sign in (`sm`) |
| Hero | left-aligned, stacked full-width buttons, h1 `--text-3xl` | centred, inline buttons, h1 `--text-4xl` | centred, h1 `--text-5xl` |
| S1 | full width | full width | full width, 64px overlap into Features |
| Features | 1 col | 2×2 | 4 cols |
| Permissions | stacked | stacked, S2 ≤ 640px | 5/7 text-left |
| How it works | vertical SVG, 1-col list | vertical SVG (max 440px, centred), 2×2 list | horizontal SVG (from 1024px), 4-col list |
| MCP | stacked | stacked | 7/5 S3-left |
| Quick start | 1 col | 3 cols | 3 cols |
| Footer | stacked | 3 cols | 3 cols + brand column |

Test widths: 360, 390, 768, 1024, 1280, 1440. No horizontal page scroll at any width ≥ 320px.

---

## 6. ASCII wireframe (desktop)

```
┌──────────────────────────────────────────────────────────────────────┐
│ [◎] GitLab Code Search   Features  How it works  MCP  Quick start  ◐ [Sign in] │
├──────────────────────────────────────────────────────────────────────┤
│                Self-hosted code search for GitLab CE                 │
│        Find any line of code across all your GitLab projects.        │
│   GitLab Code Search indexes every repository ... from your AI ...   │
│        [ Sign in with GitLab ]   [ Install it in 10 minutes ]        │
│        Runs on your infrastructure. Uses your existing GitLab ...    │
│  ┌────────────────────────────────────────────────────────────────┐  │
│  │ ● ● ●                                                          │  │
│  │                     S1 results screenshot                      │  │
│  └────────────────────────────────────────────────────────────────┘  │
│        Regex search across every project you can access, ...         │
├──────────────────────── Built for teams that live in GitLab ─────────┤
│  [Permission-aware] [Plain text or regex] [MCP for AI] [Self-hosted] │
├──────────────────────────────────────────────────────────────────────┤
│  Everyone sees exactly what GitLab   │  ┌───────── S2 ──────────┐    │
│  lets them see. ✓ ✓ ✓                │  └───────────────────────┘    │
├────────────────────────────── How it works ──────────────────────────┤
│  [GitLab]→(hooks)→[Indexer]→[Zoekt]←[Search API]⇄[Web app]/[MCP]     │
│   1 ...          2 ...           3 ...           4 ...               │
├──────────────────────────────────────────────────────────────────────┤
│  ┌───────── S3 ──────────┐  │ Give your AI assistant real code search│
│  └───────────────────────┘  │ search_code / get_file   { json }      │
├────────────────────────────── Quick start ───────────────────────────┤
│  (1) OAuth app        (2) Configure & start      (3) System hook     │
│  Read the full install guide →   Install with Helm →                 │
├──────────────────────────────────────────────────────────────────────┤
│          Search your GitLab like you mean it.  [Sign in] [Docs]      │
├──────────────────────────────────────────────────────────────────────┤
│ brand            Product        Docs          Project                │
│ © … not affiliated with GitLab Inc.                          v1.0.0  │
└──────────────────────────────────────────────────────────────────────┘
```

---

## 7. Acceptance checklist for [GIT-15](/GIT/issues/GIT-15)

- [ ] All copy matches this spec word for word (except the implementation-truth exceptions noted in §3.7 and §3.8).
- [ ] "Sign in with GitLab" (hero, mobile menu, CTA band) and "Sign in" (header) go to `/app`; secondary hero CTA goes to `#quick-start`.
- [ ] Quick start links resolve to the README install and Helm sections.
- [ ] S1–S3 contain real light and dark screenshots from the app with the captions and alt text above; no placeholders in release builds.
- [ ] Diagram is inline SVG, both variants (horizontal ≥ 1024px, vertical below), themed via CSS variables, with title/desc, and passes the §4 implementer check at 1024 and 390px.
- [ ] `tokens.css` is shared with `/app`; no hard-coded colours in the landing CSS.
- [ ] Light/dark follows the system and the manual toggle (`gcs-theme`), no flash on load; screenshots switch with the toggle (§3.3) and only the visible variant is downloaded; the toggle's `aria-label` names the current mode and the toggle is hidden without JS.
- [ ] Zero external network requests: the browser devtools Network tab shows only same-origin requests, and `grep -rE "https?://" dist/` matches only (a) the build-injected `PROJECT_URL` links, (b) the SVG namespace `http://www.w3.org/2000/svg` in `xmlns` attributes, and (c) the example URL `https://search.example.internal/mcp` in the MCP code block (§3.7). Anything else fails the check.
- [ ] Works without JS; reduced-motion honoured; Lighthouse Performance and Accessibility ≥ 95 on mobile and desktop.
- [ ] Screenshots of the finished page at 390, 768 and 1440 widths in both themes attached to [GIT-15](/GIT/issues/GIT-15).

---

## Changes since GIT-8 (GIT-15)

- §3.8 step 1: scopes are `openid`, `profile`, `read_api` (the default `OAUTH_SCOPES` in `.env.example`, GIT-11 `docs/auth.md`) and the callback is `/app/api/auth/callback` (GIT-11). The spec's `read_user` and `/app/auth/callback` did not match the implementation, so the implementation wins (§3.8 implementer note).
- §3.3 S3: no third-party MCP client is installed on this VM. S3 is rendered from `landing/scripts/s3-mcp.html`, a minimal MCP client chat whose tool call follows `docs/mcp.md` and whose tool result is the text form of `mcp/server.go` `renderSearch()` for the same fixture-shaped results as S1 (blob URLs shortened).
- §3.3 S4 (optional) is not placed: the four feature cards stay text-only so their heights match at 1024px.
- §3.3 file size: the 250 KB limit is enforced by the build for the WebP files (what every current browser loads). The PNG fallbacks of S1/S2 from GIT-14 are about 260 KB.
