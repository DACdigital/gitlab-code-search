// Build of the static landing page (GIT-15, spec docs/specs/landing.md): `make build-web` runs
// `node landing/build.mjs`. No dependencies; output landing/dist/ (served at / by Caddy).
//
// Build-time values (environment):
//   PROJECT_URL      GitLab project URL; every README/project link is built from it (spec §3.8)
//   VERSION          version string for the footer (default: `git describe`, else "dev")
//   LANDING_NOINDEX  "1" adds <meta name="robots" content="noindex"> (spec §0; default: absent)
//
// The build fails if a referenced asset or screenshot is missing, a placeholder or template
// marker is left, the page loads anything from another origin, an absolute URL other than the
// allowed ones appears, or the page-weight budget (HTML+CSS+JS <= 40 KB gzipped) is exceeded.
import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, "..");
const src = join(here, "src");
const dist = join(here, "dist");
const assets = join(dist, "assets");
const screens = join(assets, "screens");

const DEFAULT_PROJECT_URL = "https://github.com/DACdigital/gitlab-code-search";
const projectUrl = (process.env.PROJECT_URL || DEFAULT_PROJECT_URL).replace(/\/+$/, "");
if (!/^https?:\/\/[^\s"'<>]+$/.test(projectUrl)) fail(`PROJECT_URL is not an http(s) URL: ${projectUrl}`);
const readmeUrl = `${projectUrl}/-/blob/master/README.md`;
const version = process.env.VERSION || gitVersion() || "dev";
if (!/^[\w.+-]+$/.test(version)) fail(`VERSION has unexpected characters: ${version}`);
const noindex = process.env.LANDING_NOINDEX === "1";

// Screenshot slots (spec §3.3): dist name -> source file. S1/S2 come from the web app's capture
// (GIT-14, web/screenshots/landing/), S3 from landing/screenshots/ (landing/scripts/screenshots.mjs).
const SHOTS = {};
for (const theme of ["light", "dark"]) {
  for (const ext of ["webp", "png"]) {
    SHOTS[`s1-results-${theme}.${ext}`] = `web/screenshots/landing/S1-results-${theme}.${ext}`;
    SHOTS[`s2-permissions-${theme}.${ext}`] = `web/screenshots/landing/S2-permissions-${theme}.${ext}`;
    SHOTS[`s3-mcp-${theme}.${ext}`] = `landing/screenshots/s3-mcp-${theme}.${ext}`;
  }
}
const MAX_SHOT_BYTES = 250 * 1024; // spec §3.3, enforced for the WebP files every current browser loads
const MAX_GZIP_BYTES = 40 * 1024;  // spec §0

rmSync(dist, { recursive: true, force: true });
mkdirSync(screens, { recursive: true });

const html = readFileSync(join(src, "index.html"), "utf8")
  .replaceAll("@README_URL@", readmeUrl)
  .replaceAll("@PROJECT_URL@", projectUrl)
  .replaceAll("@VERSION@", version)
  .replaceAll("@YEAR@", String(new Date().getUTCFullYear()))
  .replace("<!--@ROBOTS@-->", noindex ? '<meta name="robots" content="noindex">' : "");
writeFileSync(join(dist, "index.html"), html);
copyFileSync(join(src, "styles.css"), join(assets, "styles.css"));
copyFileSync(join(src, "landing.js"), join(assets, "landing.js"));
copyFileSync(join(repo, "shared", "tokens.css"), join(assets, "tokens.css"));
copyFileSync(join(repo, "shared", "logo.svg"), join(assets, "logo.svg"));

const missing = Object.entries(SHOTS).filter(([, from]) => !existsSync(join(repo, from)));
if (missing.length) fail(`missing screenshots:\n  ${missing.map(([, f]) => f).join("\n  ")}`);
for (const [name, from] of Object.entries(SHOTS)) {
  copyFileSync(join(repo, from), join(screens, name));
  const size = statSync(join(screens, name)).size;
  if (name.endsWith(".webp") && size > MAX_SHOT_BYTES) fail(`${from} is ${size} bytes (max ${MAX_SHOT_BYTES})`);
}

verify(html);
console.log(`built ${dist} (PROJECT_URL=${projectUrl}, VERSION=${version}${noindex ? ", noindex" : ""})`);

function verify(page) {
  const errors = [];
  if (/@[A-Z_]+@/.test(page)) errors.push(`template marker left: ${page.match(/@[A-Z_]+@/)[0]}`);
  if (/Screenshot:/.test(page)) errors.push("screenshot placeholder in the build (spec §3.3)");
  if (/\bTODO\b/.test(page)) errors.push("TODO in the build");
  // Every same-origin asset reference resolves to a file in dist/.
  for (const m of page.matchAll(/\b(?:src|srcset|href)="([^"]+)"/g)) {
    const ref = m[1];
    if (/^(?:https?:|#|\/app$|\/$|mailto:)/.test(ref)) continue;
    if (!existsSync(join(dist, ref.split(/[?#]/)[0]))) errors.push(`missing asset: ${ref}`);
  }
  // Nothing is loaded from another origin (spec §0).
  for (const m of page.matchAll(/<(?:script|link|img|source|iframe|video|audio|embed|object)\b[^>]*\b(?:src|srcset|href)="(?:https?:)?\/\/[^"]*"/gi)) {
    errors.push(`external resource: ${m[0]}`);
  }
  // Absolute URLs: only PROJECT_URL links, the SVG namespace, the MCP example (spec §7) and the
  // `https://<your-host>/…` placeholders in the quick start copy (spec §3.8).
  for (const file of ["index.html", "assets/styles.css", "assets/landing.js", "assets/tokens.css", "assets/logo.svg"]) {
    const text = readFileSync(join(dist, file), "utf8");
    for (const m of text.matchAll(/https?:\/\/[^\s"'<>)]+/g)) {
      const u = m[0];
      if (u.startsWith(projectUrl) || u === "http://www.w3.org/2000/svg" || u === "https://search.example.internal/mcp"
        || u.startsWith("https://&lt;your-host&gt;/")) continue;
      errors.push(`unexpected absolute URL in ${file}: ${u}`);
    }
  }
  const gz = ["index.html", "assets/styles.css", "assets/landing.js", "assets/tokens.css"]
    .reduce((n, f) => n + gzipSync(readFileSync(join(dist, f))).length, 0);
  if (gz > MAX_GZIP_BYTES) errors.push(`HTML+CSS+JS is ${gz} bytes gzipped (max ${MAX_GZIP_BYTES})`);
  if (errors.length) fail(errors.join("\n"));
  console.log(`landing: HTML+CSS+JS ${gz} bytes gzipped (budget ${MAX_GZIP_BYTES})`);
}

function gitVersion() {
  try {
    return execFileSync("git", ["describe", "--tags", "--always"], { cwd: repo, stdio: ["ignore", "pipe", "ignore"] })
      .toString().trim().replace(/^v/, "");
  } catch { return ""; }
}

function fail(msg) {
  console.error(`landing build failed:\n${msg}`);
  process.exit(1);
}
