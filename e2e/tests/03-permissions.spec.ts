// "User does not see private repo" (GIT-5 access matrix): outsider-carol and guest-bob find nothing
// for the private markers and cannot read private files directly; dev-alice can.
import { expect, test, type Page } from "@playwright/test";
import { accessMatrix, isFixtureRepo, MARKERS, PRIVATE_REPOS } from "../lib/fixtures";
import { disposeAll, getFile, search } from "../lib/api";
import { signedInPage } from "../lib/gitlab";

const MATRIX = accessMatrix();
const USERS = ["dev-alice", "guest-bob", "outsider-carol", "admin-user"];
test.afterAll(disposeAll);

/** Fixture repos the UI shows for the query currently in the URL. */
async function uiSearch(page: Page, url: string) {
  const resp = page.waitForResponse((r) => r.url().includes("/app/api/search"));
  await page.goto(url);
  const r = await resp;
  expect(r.status()).toBe(200);
  const body = await r.json();
  await page.locator("#results").waitFor();
  await page.waitForTimeout(200);
  const shown = await page.locator("section.repo[data-repo]").evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.repo!));
  const apiRepos = [...new Set<string>(body.results.map((f: { repo: string }) => f.repo))];
  return { shown, apiRepos };
}

test.describe("search API honours the access matrix", () => {
  for (const name of USERS) {
    test(`${name}: every marker is visible exactly where the matrix says`, async () => {
      for (const [repo, marker] of Object.entries(MARKERS)) {
        const r = await search(name, { q: marker });
        expect(r.status, `${name} search ${marker}`).toBe(200);
        const found = r.body.results.filter((f) => isFixtureRepo(f.repo)).map((f) => f.repo);
        const expected = MATRIX[name][repo];
        if (expected) expect(found, `${name} should see ${repo}`).toContain(repo);
        // Never any fixture result from a repo the user may not read, for any marker.
        for (const f of found) expect(MATRIX[name][f], `${name} must not see ${f}`).toBe(true);
        if (!expected) expect(found, `${name} must not see ${repo}`).not.toContain(repo);
      }
    });
  }

  test("a blocked user's token and no token get 401", async () => {
    expect((await search("blocked-dave", { q: "MARKER_PUBLIC_GAMMA" })).status).toBe(401);
    expect((await search(null, { q: "MARKER_PUBLIC_GAMMA" })).status).toBe(401);
  });
});

test.describe("UI: private markers", () => {
  for (const name of ["outsider-carol", "guest-bob"]) {
    test(`${name} sees no private repo and gets "No results" inside it`, async ({ page }) => {
      await signedInPage(page, name);
      for (const repo of PRIVATE_REPOS) {
        const marker = MARKERS[repo];
        const all = await uiSearch(page, `/app/?q=${marker}`);
        for (const r of PRIVATE_REPOS) {
          expect(all.shown, `${name} UI for ${marker}`).not.toContain(r);
          expect(all.apiRepos, `${name} API response for ${marker}`).not.toContain(r);
        }
        expect(all.shown.filter(isFixtureRepo), `${name}: no fixture results for ${marker}`).toEqual([]);
        // Scoped to the private repo itself: the user gets the plain "No results" state.
        const scoped = await uiSearch(page, `/app/?q=${marker}&repo=${encodeURIComponent(repo)}`);
        expect(scoped.shown).toEqual([]);
        await expect(page.getByRole("heading", { name: /No results for/ })).toBeVisible();
      }
      await page.goto(`/app/?q=${MARKERS["acme/private-alpha"]}`);
      await page.locator("#results").waitFor();
      await page.screenshot({ path: test.info().outputPath(`${name}-private-alpha.png`) });
    });
  }

  test("dev-alice sees the private-alpha marker in the UI, but not private-delta", async ({ page }) => {
    await signedInPage(page, "dev-alice");
    const alpha = await uiSearch(page, `/app/?q=MARKER_PRIVATE_ALPHA`);
    expect(alpha.shown).toContain("acme/private-alpha");
    await expect(page.locator('section.repo[data-repo="acme/private-alpha"]')).toContainText("MARKER_PRIVATE_ALPHA");
    await page.screenshot({ path: test.info().outputPath("dev-alice-private-alpha.png") });
    const delta = await uiSearch(page, `/app/?q=MARKER_PRIVATE_DELTA`);
    expect(delta.shown).not.toContain("admin-user/private-delta");
  });
});

test.describe("direct file access", () => {
  test("bob and carol get 404 for private files, by path and by numeric ID; alice reads them", async () => {
    const alice = await search("dev-alice", { q: "MARKER_PRIVATE_ALPHA", repo: "acme/private-alpha" });
    const alphaId = alice.body.results[0]?.project_id;
    expect(alphaId, "project ID of acme/private-alpha from alice's results").toBeGreaterThan(0);
    const admin = await search("admin-user", { q: "MARKER_PRIVATE_DELTA", repo: "admin-user/private-delta" });
    const deltaId = admin.body.results[0]?.project_id;
    expect(deltaId).toBeGreaterThan(0);

    for (const project of ["acme/private-alpha", alphaId]) {
      const ok = await getFile("dev-alice", project, "README.md");
      expect(ok.status, `alice reads ${project}`).toBe(200);
      expect(ok.body).toContain("MARKER_PRIVATE_ALPHA");
      for (const name of ["guest-bob", "outsider-carol"]) {
        const denied = await getFile(name, project, "README.md");
        expect(denied.status, `${name} reads ${project}`).toBe(404);
        expect(denied.body).not.toContain("MARKER_PRIVATE_ALPHA");
      }
    }
    for (const project of ["admin-user/private-delta", deltaId]) {
      for (const name of ["dev-alice", "guest-bob", "outsider-carol"]) {
        const denied = await getFile(name, project, "README.md");
        expect(denied.status, `${name} reads ${project}`).toBe(404);
        expect(denied.body).not.toContain("MARKER_PRIVATE_DELTA");
      }
    }
    // Forbidden looks exactly like missing.
    const missing = await getFile("outsider-carol", "acme/does-not-exist", "README.md");
    expect(missing.status).toBe(404);
    expect((await getFile("outsider-carol", "acme/private-alpha", "README.md")).body).toBe(missing.body);
    // No session or token at all.
    expect((await getFile(null, "acme/public-gamma", "README.md")).status).toBe(401);
  });

  test("carol's browser session cannot fetch a private file either", async ({ page }) => {
    await signedInPage(page, "outsider-carol");
    const res = await page.evaluate(async () => {
      const r = await fetch("/app/api/file?project=acme%2Fprivate-alpha&path=README.md");
      return { status: r.status, body: await r.text() };
    });
    expect(res.status).toBe(404);
    expect(res.body).not.toContain("MARKER_PRIVATE_ALPHA");
    const pub = await page.evaluate(async () => (await fetch("/app/api/file?project=acme%2Fpublic-gamma&path=README.md")).status);
    expect(pub).toBe(200);
  });
});
