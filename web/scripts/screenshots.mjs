// Screenshots and browser checks of the built app (GIT-14). Usage: npm run build && npm run screenshots
//
// Drives the real web/dist bundle in headless Chromium. The API (/app/api/*) is mocked with data
// shaped like the fixture projects of GIT-5 (test/fixtures/README.md) and their access matrix:
// dev-alice reads acme/public-gamma, acme/internal-beta and acme/private-alpha; outsider-carol
// only the first two. Nothing is fetched from the network.
//
// Outputs:
//   screenshots/landing/  S1, S2, S4 (GIT-8 §3.3) and the signed-out screen, light + dark, PNG + WebP
//   screenshots/out/      every state from GIT-7 §6.6 for the issue (gitignored)
// Checks (exit 1 on failure):
//   - axe-core: 0 serious/critical violations, light and dark, on the states in GIT-7 §13
//   - no request to any origin other than the app
//   - no Content-Security-Policy violation: every response carries the headers of the web image
//     (deploy/docker/caddy/web.Caddyfile, read by shared/csp.mjs), and every state above plus a deep
//     link, the sign-in navigation and sign-out run under that policy
import { chromium } from "playwright";
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, existsSync } from "node:fs";
import { dirname, extname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const dist = join(here, "..", "dist");
const outLanding = join(here, "..", "screenshots", "landing");
const outStates = join(here, "..", "screenshots", "out");
const ORIGIN = "http://gcs.test";
const GITLAB = "http://gitlab.test";
const { siteHeaders } = await import(new URL("../../shared/csp.mjs", import.meta.url).href);
const HEADERS = siteHeaders("web");
const cspFailures = [];
const axeSource = readFileSync(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");

if (!existsSync(join(dist, "index.html"))) {
  console.error("web/dist is missing: run `npm run build` first");
  process.exit(1);
}
mkdirSync(outLanding, { recursive: true });
mkdirSync(outStates, { recursive: true });

// ---------- mock data ----------
const users = {
  alice: { id: 3, username: "dev-alice", name: "Alice Dev", avatar_url: "", web_url: `${GITLAB}/dev-alice` },
  carol: { id: 5, username: "outsider-carol", name: "Carol Outsider", avatar_url: "", web_url: `${GITLAB}/outsider-carol` },
};
const commits = { "acme/private-alpha": "50539cab4e1f0f4d8a2f0d7b2e8c1a6f3b9d0e21", "acme/internal-beta": "9c1e2f0a7b3d4c5e6f708192a3b4c5d6e7f80912", "acme/public-gamma": "e4d2c1b0a9f8e7d6c5b4a3928170f6e5d4c3b2a1" };

function f(repo, path, language, lines) {
  const url = `${GITLAB}/${repo}/-/blob/${commits[repo]}/${path}`;
  return {
    project_id: Object.keys(commits).indexOf(repo) + 10,
    repo, path, branch: "master", commit: commits[repo], language, url,
    match_count: lines.length,
    matches: lines.map(([line, snippet]) => {
      const m = /func\s+\w+Handler/.exec(snippet);
      return { line, url: `${url}#L${line}`, snippet, ranges: m ? [{ start: m.index, end: m.index + m[0].length }] : [] };
    }),
  };
}

const handlerResults = [
  f("acme/private-alpha", "go/server/routes.go", "Go", [
    [24, "func healthHandler(w http.ResponseWriter, r *http.Request) {"],
    [31, "func searchHandler(w http.ResponseWriter, r *http.Request) {"],
    [58, "func fileHandler(w http.ResponseWriter, r *http.Request) {"],
    [91, "func metricsHandler(w http.ResponseWriter, _ *http.Request) {"],
  ]),
  f("acme/private-alpha", "go/server/auth.go", "Go", [
    [17, "func loginHandler(w http.ResponseWriter, r *http.Request) {"],
    [42, "func callbackHandler(w http.ResponseWriter, r *http.Request) {"],
  ]),
  f("acme/internal-beta", "go/api/webhook.go", "Go", [
    [12, "func pushHandler(ctx context.Context, ev *PushEvent) error {"],
    [36, "func mergeRequestHandler(ctx context.Context, ev *MergeRequestEvent) error {"],
  ]),
  f("acme/internal-beta", "go/api/router.go", "Go", [[8, "func notFoundHandler(w http.ResponseWriter, r *http.Request) {"]]),
  f("acme/public-gamma", "go/cmd/serve.go", "Go", [
    [40, "func staticHandler(root string) http.HandlerFunc {"],
    [55, "func redirectHandler(target string) http.HandlerFunc {"],
  ]),
];

function searchResponse(user, params) {
  const q = params.get("q") ?? "";
  if (params.get("regex") === "true" && /\($/.test(q)) return [400, { error: "invalid regex in q: missing closing ): `" + q + "`" }];
  if (q === "unavailable") return [503, { error: "search unavailable" }];
  if (q === "timeout") return [504, { error: "search timed out" }];
  if (!/Handler/.test(q)) return [200, { page: 1, per_page: 20, has_more: false, stats: { files: 0, matches: 0, duration_ms: 4, truncated: false }, results: [] }];
  const results = handlerResults.filter((r) => user === users.alice || r.repo !== "acme/private-alpha");
  const matches = results.reduce((n, r) => n + r.match_count, 0);
  return [200, { page: 1, per_page: 20, has_more: false, stats: { files: results.length, matches, duration_ms: user === users.alice ? 38 : 31, truncated: false }, results }];
}

// ---------- browser ----------
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml" };
const external = [];
const axeFailures = [];
const browser = await chromium.launch();

async function open({ user = users.alice, theme = "light", width = 1440, height = 900, scale = 2, url = "/app/", hang = false, me401 = false, search401 = false }) {
  const ctx = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: scale, colorScheme: theme, reducedMotion: "reduce" });
  await ctx.addInitScript((t) => localStorage.setItem("gcs-theme", t), theme);
  // CSP violations: the DOM event (reported through a binding, which the CSP does not affect) and
  // Chromium's console message.
  const label = `${url} ${theme} ${width}px`;
  await ctx.exposeBinding("__cspViolation", (_, v) => cspFailures.push(`${label}: ${v}`));
  await ctx.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (e) => {
      window.__cspViolation(`${e.effectiveDirective} blocked ${e.blockedURI || "inline"} (${e.sourceFile || ""}:${e.lineNumber})`);
    });
  });
  await ctx.route("**/*", async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== ORIGIN) {
      external.push(u.href);
      return route.abort();
    }
    const json = (status, body) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    if (u.pathname === "/app/api/auth/login") {
      // The API redirects to GitLab (Playwright cannot fulfil a redirect of a navigation): a stand-in page.
      return route.fulfill({ status: 200, contentType: "text/html", body: "<!doctype html><title>GitLab</title><h1>GitLab sign-in</h1>" });
    }
    if (u.pathname === "/app/api/auth/logout") {
      if (route.request().method() !== "POST") return json(405, { error: "method not allowed" });
      return route.fulfill({ status: 204 });
    }
    if (u.pathname === "/app/api/me") return me401 ? json(401, { error: "unauthenticated" }) : json(200, user);
    if (u.pathname === "/app/api/search") {
      if (search401) return json(401, { error: "unauthenticated" });
      if (hang) return; // never answers: loading states
      const [status, body] = searchResponse(user, u.searchParams);
      return json(status, body);
    }
    if (u.pathname.startsWith("/app/api/")) return json(404, { error: "not found" });
    let p = u.pathname.replace(/^\/app\/?/, "");
    if (!p || !existsSync(join(dist, p))) p = "index.html";
    return route.fulfill({ status: 200, headers: { ...HEADERS, "Content-Type": types[extname(p)] ?? "application/octet-stream" }, body: readFileSync(join(dist, p)) });
  });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => {
    console.error("page error:", e.message);
    process.exitCode = 1;
  });
  page.on("console", (m) => { if (/Content.Security.Policy/i.test(m.text())) cspFailures.push(`${label}: ${m.text()}`); });
  await page.goto(ORIGIN + url);
  return { ctx, page };
}

async function axe(page, label) {
  // Injected through DevTools (page.evaluate), not a <script> tag, so the page's CSP stays in force.
  await page.evaluate(axeSource);
  const res = await page.evaluate(async () => {
    // eslint-disable-next-line no-undef
    const r = await axe.run(document, { resultTypes: ["violations"] });
    return r.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.map((n) => n.target.join(" ")).slice(0, 3) }));
  });
  const bad = res.filter((v) => v.impact === "serious" || v.impact === "critical");
  for (const v of bad) axeFailures.push(`${label}: ${v.id} (${v.impact}) ${v.nodes.join(", ")}`);
  console.log(`axe ${label}: ${bad.length} serious/critical, ${res.length - bad.length} minor`);
}

async function shot(page, dir, name, clip) {
  const png = join(dir, `${name}.png`);
  await page.screenshot({ path: png, clip, animations: "disabled", caret: "hide" });
  if (dir === outLanding) {
    // WebP twin for <picture> (GIT-8 §3.3), encoded by Chromium itself.
    const b64 = readFileSync(png).toString("base64");
    const webp = await page.evaluate(async (data) => {
      const img = new Image();
      img.src = `data:image/png;base64,${data}`;
      await img.decode();
      const c = document.createElement("canvas");
      c.width = img.naturalWidth;
      c.height = img.naturalHeight;
      c.getContext("2d").drawImage(img, 0, 0);
      return c.toDataURL("image/webp", 0.9).split(",")[1];
    }, b64);
    const { writeFileSync } = await import("node:fs");
    writeFileSync(join(dir, `${name}.webp`), Buffer.from(webp, "base64"));
  }
  console.log(`saved ${name}`);
}

const S1_URL = "/app/?q=func%5Cs%2B%5Cw%2BHandler&regex=1&lang=Go";
const ready = (page) => page.getByRole("heading", { level: 2 }).first().waitFor();

for (const theme of ["light", "dark"]) {
  // S1: results for dev-alice (also S4 crop)
  {
    const { ctx, page } = await open({ theme, url: S1_URL });
    await ready(page);
    await page.locator("#search-input").blur();
    await shot(page, outLanding, `S1-results-${theme}`);
    const box = await page.locator(".toolbar").boundingBox();
    await shot(page, outLanding, `S4-filters-${theme}`, { x: box.x - 16, y: box.y - 16, width: 800, height: 300 });
    await axe(page, `results ${theme}`);
    // help drawer
    await page.keyboard.press("?");
    await page.getByRole("dialog").waitFor();
    await shot(page, outStates, `help-${theme}`);
    await axe(page, `help dialog ${theme}`);
    await ctx.close();
  }
  // S2: same search as outsider-carol
  {
    const { ctx, page } = await open({ theme, url: S1_URL, user: users.carol });
    await ready(page);
    await page.locator("#search-input").blur();
    await shot(page, outLanding, `S2-permissions-${theme}`);
    await ctx.close();
  }
  // signed out
  {
    const { ctx, page } = await open({ theme, url: "/app/", me401: true });
    await page.getByRole("button", { name: "Sign in with GitLab" }).waitFor();
    await page.evaluate(() => document.activeElement.blur());
    await shot(page, outLanding, `signed-out-${theme}`);
    await axe(page, `signed-out ${theme}`);
    await ctx.close();
  }
  // sign-in error
  {
    const { ctx, page } = await open({ theme, url: "/app/?login_error=access_denied", me401: true });
    await page.getByText("Sign-in cancelled").waitFor();
    await shot(page, outStates, `signin-error-${theme}`);
    await axe(page, `signin-error ${theme}`);
    await ctx.close();
  }
  // empty
  {
    const { ctx, page } = await open({ theme });
    await page.getByText("Search code across your GitLab projects").waitFor();
    await shot(page, outStates, `empty-${theme}`);
    await axe(page, `empty ${theme}`);
    await ctx.close();
  }
  // no results
  {
    const { ctx, page } = await open({ theme, url: "/app/?q=nothingmatches&case=1&lang=Go" });
    await page.getByText("Check the spelling.").waitFor();
    await shot(page, outStates, `no-results-${theme}`);
    await axe(page, `no-results ${theme}`);
    await ctx.close();
  }
  // invalid regex
  {
    const { ctx, page } = await open({ theme, url: "/app/?q=a(&regex=1" });
    await page.getByText(/Invalid regular expression/).waitFor();
    await shot(page, outStates, `invalid-regex-${theme}`);
    await axe(page, `invalid-regex ${theme}`);
    await ctx.close();
  }
  // server error
  {
    const { ctx, page } = await open({ theme, url: "/app/?q=unavailable" });
    await page.getByText("Search is unavailable right now").waitFor();
    await shot(page, outStates, `server-error-${theme}`);
    await axe(page, `server-error ${theme}`);
    await ctx.close();
  }
  // loading skeleton
  {
    const { ctx, page } = await open({ theme, url: "/app/?q=fooHandler", hang: true });
    await page.locator(".skeleton").first().waitFor();
    await shot(page, outStates, `loading-${theme}`);
    await ctx.close();
  }
  // session expired
  {
    const { ctx, page } = await open({ theme, url: "/app/?q=fooHandler", search401: true });
    await page.getByRole("dialog", { name: "Your session has expired" }).waitFor();
    await shot(page, outStates, `session-expired-${theme}`);
    await axe(page, `session-expired ${theme}`);
    await ctx.close();
  }
  // mobile results (390x844) and 320 px reflow
  {
    const { ctx, page } = await open({ theme, url: S1_URL, width: 390, height: 844, scale: 2 });
    await ready(page);
    await page.locator("#search-input").blur();
    await shot(page, outStates, `mobile-results-${theme}`);
    await axe(page, `mobile results ${theme}`);
    await page.setViewportSize({ width: 320, height: 640 });
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    if (overflow > 0) {
      axeFailures.push(`320px ${theme}: page scrolls horizontally by ${overflow}px`);
    }
    console.log(`reflow 320px ${theme}: horizontal overflow ${overflow}px`);
    await page.getByRole("button", { name: /Filters/ }).click();
    await page.getByRole("dialog", { name: "Filters" }).waitFor();
    await shot(page, outStates, `mobile-filters-${theme}`);
    await axe(page, `filter sheet ${theme}`);
    await ctx.close();
  }
}

// Flows under the CSP: deep link, sign-in (navigation through the API) and sign-out (POST fetch).
{
  const { ctx, page } = await open({ url: "/app/some/deep/link?q=fooHandler" });
  await page.getByRole("heading", { level: 2 }).first().waitFor();
  await ctx.close();
}
{
  const { ctx, page } = await open({ url: "/app/", me401: true });
  await page.getByRole("button", { name: "Sign in with GitLab" }).click();
  await page.waitForURL(/\/app\/api\/auth\/login\?return_to=/);
  await page.getByText("GitLab sign-in").waitFor();
  await ctx.close();
}
{
  const { ctx, page } = await open({ url: S1_URL });
  await ready(page);
  const logout = page.waitForRequest((r) => r.url().endsWith("/app/api/auth/logout") && r.method() === "POST");
  await page.locator(".user-menu__button").click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await logout;
  await page.getByRole("button", { name: "Sign in with GitLab" }).waitFor();
  await ctx.close();
}
console.log("flows: deep link, sign-in navigation, sign-out");

await browser.close();
console.log(`CSP violations: ${cspFailures.length}`);
if (cspFailures.length) {
  console.error("FAIL Content-Security-Policy:\n" + cspFailures.join("\n"));
  process.exitCode = 1;
}
console.log(`external requests: ${external.length}`);
if (external.length) {
  console.error("FAIL requests to other origins:\n" + external.join("\n"));
  process.exitCode = 1;
}
if (axeFailures.length) {
  console.error("FAIL accessibility:\n" + axeFailures.join("\n"));
  process.exitCode = 1;
} else {
  console.log("OK: axe-core 0 serious/critical violations; no external requests");
}
