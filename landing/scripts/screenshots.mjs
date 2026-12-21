// Browser checks and screenshots of the landing page (GIT-15). Usage, from the repo root:
//   (cd web && npm ci && npx playwright install chromium)   # once; reuses the web app's Playwright + axe-core
//   node landing/scripts/screenshots.mjs [--skip-s3]
//
// 1. Captures screenshot S3 (GIT-8 §3.3) from landing/scripts/s3-mcp.html, light + dark,
//    1440x900 @2x, PNG + WebP -> landing/screenshots/ (committed; skip with --skip-s3).
// 2. Runs landing/build.mjs and loads landing/dist in headless Chromium under a fake origin.
// 3. Checks (exit 1 on failure):
//    - no request to any other origin (spec §0)
//    - axe-core: 0 violations of any impact at 390 / 768 / 1440 px
//    - no horizontal page scroll at 320, 360, 390, 768, 1024, 1280, 1440 px (spec §5)
//    - exactly one diagram variant visible; the three WebP screenshots are downloaded
//    - install tabs switch with click and arrow keys
//    - diagram implementer check (spec §4) at 1024 and 390 px: real getBBox() of every <text>
//      stays inside the viewBox, inside its label box, and never overlaps another text
//    - without JS: nav links and both install methods visible, copy buttons hidden
// 4. Full-page screenshots at 390 / 768 / 1440 px -> landing/screenshots/out/ (gitignored).
import { createRequire } from "node:module";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, extname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const landing = join(here, "..");
const repo = join(landing, "..");
const dist = join(landing, "dist");
const outShots = join(landing, "screenshots");
const outPage = join(outShots, "out");
const webRequire = createRequire(join(repo, "web", "package.json"));
const { chromium } = webRequire("playwright");
const axeSource = readFileSync(webRequire.resolve("axe-core/axe.min.js"), "utf8");
const ORIGIN = "http://gcs.test";
const failures = [];
const fail = (msg) => { failures.push(msg); console.error(`FAIL ${msg}`); };

mkdirSync(outPage, { recursive: true });
const browser = await chromium.launch();

async function toWebp(page, pngPath) {
  const b64 = readFileSync(pngPath).toString("base64");
  const webp = await page.evaluate(async (data) => {
    const img = new Image();
    img.src = `data:image/png;base64,${data}`;
    await img.decode();
    const c = document.createElement("canvas");
    c.width = img.naturalWidth;
    c.height = img.naturalHeight;
    c.getContext("2d").drawImage(img, 0, 0);
    // Highest quality that fits the 250 KB budget of spec §3.3.
    for (let q = 0.9; q > 0.5; q -= 0.05) {
      const out = c.toDataURL("image/webp", q).split(",")[1];
      if (out.length * 0.75 <= 250 * 1024 || q < 0.55) return out;
    }
  }, b64);
  writeFileSync(pngPath.replace(/\.png$/, ".webp"), Buffer.from(webp, "base64"));
}

// ---------- 1. S3 ----------
if (!process.argv.includes("--skip-s3")) {
  for (const theme of ["light", "dark"]) {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: theme });
    const page = await ctx.newPage();
    await page.goto(pathToFileURL(join(here, "s3-mcp.html")).href);
    const png = join(outShots, `s3-mcp-${theme}.png`);
    await page.screenshot({ path: png, animations: "disabled", caret: "hide" });
    await toWebp(page, png);
    console.log(`saved landing/screenshots/s3-mcp-${theme}.{png,webp}`);
    await ctx.close();
  }
}

// ---------- 2. build ----------
execFileSync(process.execPath, [join(landing, "build.mjs")], { stdio: "inherit", env: { ...process.env, VERSION: process.env.VERSION || "1.0.0" } });

// ---------- 3. checks ----------
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".webp": "image/webp", ".woff2": "font/woff2" };

async function open({ width = 1440, height = 900, js = true, scale = 1 } = {}) {
  const ctx = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: scale, reducedMotion: "reduce", javaScriptEnabled: js });
  const requests = [];
  await ctx.route("**/*", async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== ORIGIN) {
      fail(`external request: ${u.href}`);
      return route.abort();
    }
    requests.push(u.pathname);
    let p = u.pathname === "/" ? "index.html" : u.pathname.slice(1);
    if (!existsSync(join(dist, p))) return route.fulfill({ status: 404, body: "not found" });
    return route.fulfill({ status: 200, contentType: types[extname(p)] ?? "application/octet-stream", body: readFileSync(join(dist, p)) });
  });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => fail(`page error: ${e.message}`));
  await page.goto(ORIGIN + "/", { waitUntil: "load" });
  return { ctx, page, requests };
}

async function axe(page, label) {
  await page.addScriptTag({ content: axeSource });
  const res = await page.evaluate(async () => {
    // eslint-disable-next-line no-undef
    const r = await axe.run(document, { resultTypes: ["violations"] });
    return r.violations.map((v) => `${v.id} (${v.impact}) ${v.nodes.map((n) => n.target.join(" ")).slice(0, 3).join(", ")}`);
  });
  for (const v of res) fail(`axe ${label}: ${v}`);
  console.log(`axe ${label}: ${res.length} violation(s)`);
}

async function scrollAll(page) {
  // Bring every lazy image into view so the network log shows what a reader downloads.
  await page.evaluate(async () => {
    for (let y = 0; y < document.body.scrollHeight; y += 500) { window.scrollTo(0, y); await new Promise((r) => setTimeout(r, 30)); }
    window.scrollTo(0, 0);
  });
  await page.waitForLoadState("networkidle");
}

// Horizontal scroll
for (const width of [320, 360, 390, 768, 1024, 1280, 1440]) {
  const { ctx, page } = await open({ width });
  const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  if (over > 0) fail(`horizontal scroll of ${over}px at ${width}px`);
  await ctx.close();
}
console.log("horizontal scroll: checked 320–1440 px");

// Axe, visibility rules, downloads (the landing page is light only)
for (const width of [390, 768, 1440]) {
  const { ctx, page, requests } = await open({ width });
  await axe(page, `${width}px`);
  const vis = await page.evaluate(() => {
    const shown = (el) => getComputedStyle(el).display !== "none" && el.offsetParent !== null;
    return { diagrams: [...document.querySelectorAll(".diagram")].filter(shown).map((e) => e.classList[1]) };
  });
  const wantDiagram = width >= 1024 ? "diagram-h" : "diagram-v";
  if (vis.diagrams.join() !== wantDiagram) fail(`${width}px: visible diagrams ${vis.diagrams} (want ${wantDiagram})`);
  await scrollAll(page);
  const shots = requests.filter((p) => p.includes("/screens/"));
  if (shots.length !== 3 || shots.some((p) => !p.endsWith(".webp"))) fail(`${width}px: expected 3 WebP screenshots, got ${shots}`);
  await ctx.close();
}

// Install tabs: Compose shown first, Helm after a click or ArrowRight
{
  const { ctx, page } = await open({ width: 1440 });
  const visible = () => page.evaluate(() => [...document.querySelectorAll(".tab-panel")].filter((p) => !p.hidden).map((p) => p.id).join());
  if ((await visible()) !== "panel-compose") fail(`tabs: initially visible ${await visible()}`);
  await page.locator("#tab-helm").click();
  if ((await visible()) !== "panel-helm") fail(`tabs: after click visible ${await visible()}`);
  await page.keyboard.press("ArrowRight");
  if ((await visible()) !== "panel-compose") fail(`tabs: ArrowRight did not wrap to Compose`);
  await ctx.close();
  console.log("install tabs: click and arrow keys switch panels");
}

// Mobile menu
{
  const { ctx, page } = await open({ width: 390 });
  const menu = page.locator(".menu-btn");
  if (!(await menu.isVisible())) fail("menu button not visible at 390px");
  if (await page.locator("#site-nav").isVisible()) fail("nav visible before opening the menu at 390px");
  await menu.click();
  if ((await menu.getAttribute("aria-expanded")) !== "true") fail("menu aria-expanded not true after click");
  if (!(await page.locator("#site-nav").getByRole("link", { name: "GitHub" }).isVisible())) fail("menu has no visible GitHub link");
  await page.keyboard.press("Escape");
  if ((await menu.getAttribute("aria-expanded")) !== "false") fail("Escape does not close the menu");
  await ctx.close();
  console.log("mobile menu: opens, closes with Escape");
}

// Diagram implementer check (spec §4): rendered text boxes.
for (const width of [1024, 390]) {
  const { ctx, page } = await open({ width });
  const issues = await page.evaluate(() => {
    const out = [];
    const svg = [...document.querySelectorAll(".diagram")].find((s) => getComputedStyle(s).display !== "none");
    const vb = svg.viewBox.baseVal;
    const texts = [...svg.querySelectorAll("text")].map((t) => ({ t, b: t.getBBox() }));
    const labels = [...svg.querySelectorAll("rect.dg-label-bg")].map((r) => r.getBBox());
    const nodes = [...svg.querySelectorAll("rect.dg-node")].map((r) => r.getBBox());
    const inside = (o, i, pad = 0) => i.x >= o.x - pad - 0.5 && i.y >= o.y - pad - 0.5 && i.x + i.width <= o.x + o.width + pad + 0.5 && i.y + i.height <= o.y + o.height + pad + 0.5;
    const hit = (a, b) => Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x) > 0.5 && Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y) > 0.5;
    texts.forEach(({ t, b }, i) => {
      const s = t.textContent;
      if (!inside({ x: vb.x, y: vb.y, width: vb.width, height: vb.height }, b)) out.push(`"${s}" crosses the viewBox`);
      for (const { t: t2, b: b2 } of texts.slice(i + 1)) if (hit(b, b2)) out.push(`"${s}" overlaps "${t2.textContent}"`);
      const lb = labels.find((l) => hit(l, b));
      if (lb && !inside(lb, b)) out.push(`edge label "${s}" is wider than its box`);
      for (const n of nodes) if (hit(n, b) && !inside(n, b, -4)) out.push(`"${s}" touches the edge of a node`);
    });
    const scale = svg.getBoundingClientRect().width / vb.width;
    return { out, scale, min13: 13 * scale };
  });
  for (const i of issues.out) fail(`diagram at ${width}px: ${i}`);
  console.log(`diagram at ${width}px: scale ${issues.scale.toFixed(2)}, 13px text renders at ${issues.min13.toFixed(1)}px, ${issues.out.length} issue(s)`);
  if (issues.min13 < 10) fail(`diagram at ${width}px: smallest text ${issues.min13.toFixed(1)}px < 10px`);
  await ctx.close();
}

// No JS
{
  const { ctx, page } = await open({ width: 390, js: false });
  if (!(await page.getByRole("link", { name: "Install" }).first().isVisible())) fail("no-JS: nav links not visible at 390px");
  if (await page.locator(".copy-btn").first().isVisible()) fail("no-JS: copy button visible");
  if (!(await page.locator("#panel-helm").isVisible())) fail("no-JS: Helm install panel hidden");
  await ctx.close();
  console.log("no-JS: nav row and both install methods visible, copy buttons hidden");
}

// ---------- 4. full-page screenshots ----------
for (const width of [390, 768, 1440]) {
  const { ctx, page } = await open({ width, scale: width === 390 ? 2 : 1 });
  await scrollAll(page);
  const path = join(outPage, `landing-${width}.png`);
  await page.screenshot({ path, fullPage: true, animations: "disabled", caret: "hide" });
  console.log(`saved landing/screenshots/out/landing-${width}.png`);
  await ctx.close();
}

await browser.close();
if (failures.length) {
  console.error(`\n${failures.length} check(s) failed`);
  process.exit(1);
}
console.log("\nlanding checks: OK");
