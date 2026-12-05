// GIT-16: browser check of the running compose stack through the reverse proxy.
// For each fixture user: open /app/, "Sign in with GitLab", sign in on the real local GitLab,
// approve the OAuth consent, search MARKER_PRIVATE_ALPHA and check the result against the GIT-5
// access matrix (dev-alice sees acme/private-alpha, outsider-carol does not). Screenshots go to
// e2e/report/ (gitignored). Passwords come from the fixture users file and are never printed.
// Usage: node tools/verify_compose_ui.mjs <PUBLIC_URL> <fixture users JSON>  (needs web/node_modules)
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const repo = join(dirname(fileURLToPath(import.meta.url)), "..");
const { chromium } = createRequire(join(repo, "web", "package.json"))("playwright");
const [base, usersFile] = process.argv.slice(2);
const users = JSON.parse(readFileSync(usersFile, "utf8"));
const out = join(repo, "e2e", "report");
mkdirSync(out, { recursive: true });

const CASES = [
  { user: "dev-alice", query: "MARKER_PRIVATE_ALPHA", expect: ["acme/private-alpha"], forbid: [] },
  { user: "outsider-carol", query: "MARKER_PRIVATE_ALPHA", expect: [], forbid: ["acme/private-alpha"] },
  { user: "outsider-carol", query: "MARKER_PUBLIC_GAMMA", expect: ["acme/public-gamma"], forbid: [] },
];

let failed = 0;
const browser = await chromium.launch();
const sessions = {};
async function signIn(user) {
  if (sessions[user]) return sessions[user];
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const page = await ctx.newPage();
  await page.goto(`${base}/app/`);
  await page.getByRole("button", { name: /Sign in with GitLab/ }).first().click();
  await page.waitForURL(/\/users\/sign_in/);
  await page.fill("#user_login", user);
  await page.fill("#user_password", users[user].password);
  await page.locator('button[type="submit"], input[type="submit"]').first().click();
  // OAuth consent (the dev app is not trusted, GIT-11); skipped when already authorized.
  await page.waitForURL((u) => u.pathname.startsWith("/oauth/authorize") || u.pathname.startsWith("/app"));
  if (new URL(page.url()).pathname.startsWith("/oauth/authorize")) {
    // A Playwright click hangs on "scrolling into view" on this GitLab page; a DOM click submits it.
    await page.locator("[data-testid=authorization-button]").evaluate((b) => b.click());
  }
  await page.waitForURL((u) => u.href.startsWith(`${base}/app/`));
  const me = await page.evaluate(async () => (await fetch("/app/api/me")).json());
  if (me.username !== user) throw new Error(`/app/api/me returned ${me.username}, want ${user}`);
  console.log(`ok   ${user}: signed in through GitLab OAuth, /app/api/me -> ${me.username}`);
  return (sessions[user] = page);
}

for (const c of CASES) {
  try {
    const page = await signIn(c.user);
    const box = page.getByPlaceholder("Search code…");
    await box.fill(c.query);
    await box.press("Enter");
    const resp = await page.waitForResponse((r) => r.url().includes("/app/api/search"));
    const body = await resp.json();
    await page.waitForTimeout(300);
    const repos = [...new Set((body.files || body.results || []).map((f) => f.repo || f.project_path || f.project))];
    const shown = await page.locator("section.repo[data-repo]").evaluateAll((els) => els.map((e) => e.dataset.repo));
    const shot = join(out, `compose-${c.user}-${c.query}.png`);
    await page.screenshot({ path: shot, fullPage: false });
    const miss = c.expect.filter((r) => !shown.includes(r));
    const leak = c.forbid.filter((r) => shown.includes(r) || repos.includes(r));
    if (resp.status() !== 200 || miss.length || leak.length) {
      failed++;
      console.log(`FAIL ${c.user} "${c.query}": status ${resp.status()}, shown ${JSON.stringify(shown)}, missing ${miss}, leaked ${leak}`);
    } else {
      console.log(`ok   ${c.user} "${c.query}": shown ${JSON.stringify(shown)} (${shot.slice(repo.length + 1)})`);
    }
  } catch (e) {
    failed++;
    for (const p of browser.contexts().flatMap((x) => x.pages())) {
      await p.screenshot({ path: join(out, `compose-${c.user}-error.png`) }).catch(() => {});
      console.log(`     at ${p.url().replace(/[?#].*/, "")}`);
    }
    console.log(`FAIL ${c.user} "${c.query}": ${e.message.split("\n")[0]}`);
  }
}
await browser.close();
if (failed) { console.log(`ui: FAILED (${failed})`); process.exit(1); }
console.log(`ui: OK (${CASES.length} checks)`);
