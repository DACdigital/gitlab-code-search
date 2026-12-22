// Build of the static landing page (GIT-15; DAC.digital brand, landing/src/brand.css): `make build-web`
// runs `node landing/build.mjs`. No dependencies; output landing/dist/ (served at / by Caddy).
//
// Build-time values (environment):
//   PROJECT_URL      GitHub project URL; every docs/project link is built from it
//   VERSION          version string for the footer (default: `git describe`, else "dev"). Its release
//                    part (X.Y.Z of "X.Y.Z" or "X.Y.Z-N-gSHA") pins the install commands to that release;
//                    without one they use the `main` images and the newest chart.
//   LANDING_NOINDEX  "1" adds <meta name="robots" content="noindex"> (spec §0; default: absent)
//
// The build fails if an inline script is not allowed by the CSP of deploy/docker/caddy/landing.Caddyfile
// (shared/csp.mjs), if a referenced asset or screenshot is missing, a placeholder or template
// marker is left, the page loads anything from another origin, an absolute URL other than the
// allowed ones appears, or the page-weight budget (HTML+CSS+JS <= 40 KB gzipped) is exceeded.
import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";
import { checkHtml } from "../shared/csp.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, "..");
const src = join(here, "src");
const dist = join(here, "dist");
const assets = join(dist, "assets");
const screens = join(assets, "screens");

const DEFAULT_PROJECT_URL = "https://github.com/DACdigital/gitlab-code-search";
const projectUrl = (process.env.PROJECT_URL || DEFAULT_PROJECT_URL).replace(/\/+$/, "");
if (!/^https?:\/\/[^\s"'<>]+$/.test(projectUrl)) fail(`PROJECT_URL is not an http(s) URL: ${projectUrl}`);
const version = process.env.VERSION || gitVersion() || "dev";
if (!/^[\w.+-]+$/.test(version)) fail(`VERSION has unexpected characters: ${version}`);
const release = (version.match(/^(\d+\.\d+\.\d+)(?:-\d+-g[0-9a-f]+)?$/) || [])[1] || "";
const noindex = process.env.LANDING_NOINDEX === "1";

// Screenshot slots: dist name -> source file. S1/S2 come from the web app's capture
// (GIT-14, web/screenshots/landing/), S3 from landing/screenshots/ (landing/scripts/screenshots.mjs).
// The landing page is light only (brand), so only the light captures ship.
const SHOTS = {};
for (const theme of ["light"]) {
  for (const ext of ["webp", "png"]) {
    SHOTS[`s1-results-${theme}.${ext}`] = `web/screenshots/landing/S1-results-${theme}.${ext}`;
    SHOTS[`s2-permissions-${theme}.${ext}`] = `web/screenshots/landing/S2-permissions-${theme}.${ext}`;
    SHOTS[`s3-mcp-${theme}.${ext}`] = `landing/screenshots/s3-mcp-${theme}.${ext}`;
  }
}
const MAX_SHOT_BYTES = 250 * 1024; // enforced for the WebP files every current browser loads
const MAX_GZIP_BYTES = 40 * 1024;  // HTML+CSS+JS budget
// Brand assets and the self-hosted font (copied as is).
const STATIC = ["brand/icon-dac.svg", "brand/logo-dac-black.svg", "brand/footer-flow-line.svg", "brand/particle.webp",
  "fonts/nunito-sans-latin-wght-normal.woff2", "fonts/nunito-sans-latin-ext-wght-normal.woff2", "fonts/OFL.txt"];

rmSync(dist, { recursive: true, force: true });
mkdirSync(screens, { recursive: true });
mkdirSync(join(assets, "brand"), { recursive: true });
mkdirSync(join(assets, "fonts"), { recursive: true });

const fill = (page) => page
  .replaceAll("@CLONE_ARGS@", release ? `--branch v${release} ` : "")
  .replaceAll("@IMAGE_TAG@", release || "main")
  .replaceAll("@CHART_VERSION_ARG@", release ? ` --version ${release}` : "")
  .replaceAll("@PROJECT_URL@", projectUrl)
  .replaceAll("@VERSION@", version)
  .replaceAll("@YEAR@", String(new Date().getUTCFullYear()))
  .replace("<!--@ROBOTS@-->", noindex ? '<meta name="robots" content="noindex">' : "");
const html = fill(readFileSync(join(src, "index.html"), "utf8"));
// 404.html: what the landing image answers, with status 404, for any path that is not a file.
const notFound = fill(readFileSync(join(src, "404.html"), "utf8"));
writeFileSync(join(dist, "index.html"), html);
writeFileSync(join(dist, "404.html"), notFound);
copyFileSync(join(src, "brand.css"), join(assets, "brand.css"));
copyFileSync(join(src, "styles.css"), join(assets, "styles.css"));
copyFileSync(join(src, "landing.js"), join(assets, "landing.js"));
for (const f of STATIC) {
  if (!existsSync(join(src, f))) fail(`missing asset: landing/src/${f}`);
  copyFileSync(join(src, f), join(assets, f));
}

const missing = Object.entries(SHOTS).filter(([, from]) => !existsSync(join(repo, from)));
if (missing.length) fail(`missing screenshots:\n  ${missing.map(([, f]) => f).join("\n  ")}`);
for (const [name, from] of Object.entries(SHOTS)) {
  copyFileSync(join(repo, from), join(screens, name));
  const size = statSync(join(screens, name)).size;
  if (name.endsWith(".webp") && size > MAX_SHOT_BYTES) fail(`${from} is ${size} bytes (max ${MAX_SHOT_BYTES})`);
}

verify(html);
verify404(notFound);
console.log(`built ${dist} (PROJECT_URL=${projectUrl}, VERSION=${version}, release=${release || "none"}${noindex ? ", noindex" : ""})`);

function verify(page) {
  const errors = [];
  if (/@[A-Z_]+@/.test(page)) errors.push(`template marker left: ${page.match(/@[A-Z_]+@/)[0]}`);
  if (/Screenshot:/.test(page)) errors.push("screenshot placeholder in the build");
  if (/\bTODO\b/.test(page)) errors.push("TODO in the build");
  // Every same-origin asset reference resolves to a file in dist/.
  for (const m of page.matchAll(/\b(?:src|srcset|href)="([^"]+)"/g)) {
    const ref = m[1];
    if (/^(?:https?:|#|\/$|mailto:)/.test(ref)) continue;
    if (!existsSync(join(dist, ref.split(/[?#]/)[0]))) errors.push(`missing asset: ${ref}`);
  }
  // Every url() in the stylesheets resolves, relative to the stylesheet (assets/), to a file in dist/.
  for (const css of ["brand.css", "styles.css"]) {
    for (const m of readFileSync(join(assets, css), "utf8").matchAll(/url\(\s*["']?([^"')]+)["']?\s*\)/g)) {
      if (/^(?:data:|#)/.test(m[1])) continue;
      if (!existsSync(join(assets, m[1].split(/[?#]/)[0]))) errors.push(`missing asset: url(${m[1]}) in assets/${css}`);
    }
  }
  // Nothing is loaded from another origin.
  for (const m of page.matchAll(/<(?:script|link|img|source|iframe|video|audio|embed|object)\b[^>]*\b(?:src|srcset|href)="(?:https?:)?\/\/[^"]*"/gi)) {
    errors.push(`external resource: ${m[0]}`);
  }
  // Absolute URLs: only PROJECT_URL links, the DAC.digital home page, the SVG namespace and the
  // `https://<your-host>` / `https://<your-gitlab>` placeholders in the install copy.
  for (const file of ["index.html", "assets/brand.css", "assets/styles.css", "assets/landing.js",
    "assets/brand/icon-dac.svg", "assets/brand/logo-dac-black.svg", "assets/brand/footer-flow-line.svg"]) {
    const text = readFileSync(join(dist, file), "utf8");
    for (const m of text.matchAll(/https?:\/\/[^\s"'<>)]+/g)) {
      const u = m[0];
      if (u.startsWith(projectUrl) || u === "https://dac.digital" || u === "http://www.w3.org/2000/svg"
        || u.startsWith("https://&lt;your-")) continue;
      errors.push(`unexpected absolute URL in ${file}: ${u}`);
    }
  }
  errors.push(...checkHtml("landing", page));
  const gz = ["index.html", "assets/brand.css", "assets/styles.css", "assets/landing.js"]
    .reduce((n, f) => n + gzipSync(readFileSync(join(dist, f))).length, 0);
  if (gz > MAX_GZIP_BYTES) errors.push(`HTML+CSS+JS is ${gz} bytes gzipped (max ${MAX_GZIP_BYTES})`);
  if (errors.length) fail(errors.join("\n"));
  console.log(`landing: HTML+CSS+JS ${gz} bytes gzipped (budget ${MAX_GZIP_BYTES})`);
}

function verify404(page) {
  const errors = checkHtml("landing", page, "404.html");
  if (/@[A-Z_]+@/.test(page)) errors.push(`404.html: template marker left: ${page.match(/@[A-Z_]+@/)[0]}`);
  // It answers at any depth, so every same-origin reference is absolute and resolves in dist/.
  for (const m of page.matchAll(/\b(?:src|srcset|href)="([^"]+)"/g)) {
    const ref = m[1];
    if (/^(?:https?:|#)/.test(ref) || ref === "/" || ref === "/app/") continue;
    if (!ref.startsWith("/")) errors.push(`404.html: relative reference ${ref} (use /assets/...)`);
    else if (!existsSync(join(dist, ref.split(/[?#]/)[0]))) errors.push(`404.html: missing asset: ${ref}`);
  }
  if (/<script\b/i.test(page)) errors.push("404.html: no scripts on the 404 page");
  if (errors.length) fail(errors.join("\n"));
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
