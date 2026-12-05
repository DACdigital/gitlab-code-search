// Literal and regex search, repo/language/path filters, and links to the GitLab file and line.
import { expect, test, type Page } from "@playwright/test";
import { env, user } from "../lib/env";
import { disposeAll, search, type FileResult } from "../lib/api";
import { isFixtureRepo } from "../lib/fixtures";
import { signedInPage } from "../lib/gitlab";

test.afterAll(disposeAll);
const ALICE = "dev-alice";
const fixtures = (rs: FileResult[]) => rs.filter((f) => isFixtureRepo(f.repo));
const ext = (p: string) => p.split(".").pop();

test.describe("search API (dev-alice)", () => {
  test("literal search finds the marker and treats regex characters literally", async () => {
    const r = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA_GO", repo: "acme/public-gamma" });
    expect(r.status).toBe(200);
    expect(r.body.results.length).toBeGreaterThan(0);
    for (const f of r.body.results) {
      expect(f.repo).toBe("acme/public-gamma");
      expect(f.matches.some((m) => m.snippet.includes("MARKER_PUBLIC_GAMMA_GO"))).toBe(true);
    }
    const lit = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA_(GO|PY)", repo: "acme/public-gamma" });
    expect(lit.status).toBe(200);
    expect(lit.body.results).toEqual([]);
  });

  test("regex search matches alternatives and rejects an invalid pattern", async () => {
    const r = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA_(GO|PY)\\b", regex: true, repo: "acme/public-gamma" });
    expect(r.status).toBe(200);
    const exts = new Set(r.body.results.map((f) => ext(f.path)));
    expect([...exts].sort()).toEqual(["go", "py"]);
    for (const f of r.body.results) for (const m of f.matches) expect(m.snippet).toMatch(/MARKER_PUBLIC_GAMMA_(GO|PY)\b/i);
    const bad = await search(ALICE, { q: "a(", regex: true });
    expect(bad.status).toBe(400);
  });

  test("case sensitivity is off by default and on with case=true", async () => {
    const lower = "marker_public_gamma_go";
    expect(fixtures((await search(ALICE, { q: lower })).body.results).length).toBeGreaterThan(0);
    expect(fixtures((await search(ALICE, { q: lower, case: true })).body.results)).toEqual([]);
  });

  test("repo filter, one value and two values (OR)", async () => {
    const one = await search(ALICE, { q: "MARKER_", repo: "acme/internal-beta" });
    expect(one.body.results.length).toBeGreaterThan(0);
    expect(new Set(one.body.results.map((f) => f.repo))).toEqual(new Set(["acme/internal-beta"]));
    const two = await search(ALICE, { q: "MARKER_", repo: ["acme/internal-beta", "acme/private-alpha"] });
    expect(new Set(two.body.results.map((f) => f.repo))).toEqual(new Set(["acme/internal-beta", "acme/private-alpha"]));
  });

  test("language filter, one value and two values (OR)", async () => {
    const py = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA", repo: "acme/public-gamma", lang: "python" });
    expect(py.body.results.length).toBeGreaterThan(0);
    for (const f of py.body.results) {
      expect(f.language?.toLowerCase()).toBe("python");
      expect(ext(f.path)).toBe("py");
    }
    const two = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA", repo: "acme/public-gamma", lang: ["go", "TypeScript"] });
    expect(new Set(two.body.results.map((f) => ext(f.path)))).toEqual(new Set(["go", "ts"]));
  });

  test("path filter, substring and regex", async () => {
    const docs = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA", repo: "acme/public-gamma", path: "docs/" });
    expect(docs.body.results.map((f) => f.path)).toEqual(["docs/notes.md"]);
    const re = await search(ALICE, { q: "MARKER_PUBLIC_GAMMA", regex: true, repo: "acme/public-gamma", path: "^java/.*\\.java$" });
    expect(re.body.results.length).toBeGreaterThan(0);
    for (const f of re.body.results) expect(f.path).toMatch(/^java\/.*\.java$/);
  });

  for (const repo of ["acme/public-gamma", "acme/private-alpha"]) {
    test(`links point to the right GitLab file and line (${repo})`, async ({ playwright }) => {
      const marker = repo === "acme/public-gamma" ? "MARKER_PUBLIC_GAMMA" : "MARKER_PRIVATE_ALPHA";
      const r = await search(ALICE, { q: marker, repo });
      expect(r.body.results.length).toBeGreaterThan(0);
      const gl = await playwright.request.newContext({
        baseURL: env.gitlabApiURL,
        extraHTTPHeaders: { "PRIVATE-TOKEN": user(ALICE).token },
      });
      try {
        for (const f of r.body.results) {
          const fileUrl = `${env.gitlabURL}/${f.repo}/-/blob/${f.commit}/${f.path}`;
          expect(f.url).toBe(fileUrl);
          expect(f.commit).toMatch(/^[0-9a-f]{40}$/);
          // The file at the linked commit, read from GitLab as alice.
          const raw = await gl.get(
            `/api/v4/projects/${f.project_id}/repository/files/${encodeURIComponent(f.path)}/raw?ref=${f.commit}`,
          );
          expect(raw.status(), `GitLab raw ${f.repo}/${f.path}@${f.commit}`).toBe(200);
          const lines = (await raw.text()).split("\n");
          for (const m of f.matches) {
            expect(m.url).toBe(`${fileUrl}#L${m.line}`);
            expect(lines[m.line - 1]?.toLowerCase(), `${f.path}#L${m.line}`).toContain(marker.toLowerCase());
          }
        }
      } finally {
        await gl.dispose();
      }
    });
  }
});

// The UI fires a search per state change: a regex/case toggle or a filter re-runs the *current*
// query right away (GIT-7 spec §5.1), and a later Enter aborts that run. "The next /app/api/search
// response" is therefore a race (GIT-18 review: it failed every second run and, when green, had
// read the toggle's response for the old query). Wait for the request with exactly the expected
// params, read only its status, then assert on the settled page and compare it with the API.
type Params = [string, string][];
const sameParams = (a: URLSearchParams, want: Params) =>
  JSON.stringify([...a.entries()].sort()) === JSON.stringify([...want].sort());
const searchResponse = (page: Page, want: Params) =>
  page.waitForResponse((r) => {
    const u = new URL(r.url());
    return u.pathname === "/app/api/search" && sameParams(u.searchParams, want);
  });
async function settledPaths(page: Page, repo: string): Promise<string[]> {
  await expect(page.locator(".results")).toHaveAttribute("aria-busy", "false");
  const links = page.locator(`section.repo[data-repo="${repo}"] a.file__path`);
  return (await links.evaluateAll((els) => els.map((e) => e.getAttribute("title") ?? ""))).sort();
}
async function apiPaths(page: Page, want: Params, repo: string): Promise<string[]> {
  const r = await page.request.get(`/app/api/search?${new URLSearchParams(want)}`);
  expect(r.status()).toBe(200);
  const body = (await r.json()) as { results: FileResult[] };
  return body.results.filter((f) => f.repo === repo).map((f) => f.path).sort();
}

test.describe("search UI (dev-alice)", () => {
  test("type a query, toggle regex, add filters; result links open the file in GitLab", async ({ page }) => {
    await signedInPage(page, ALICE);
    const box = page.getByPlaceholder("Search code…");
    const ALPHA = "acme/private-alpha";

    // Literal search from the search box.
    const literal: Params = [["q", "MARKER_PRIVATE_ALPHA_GO"]];
    await box.fill("MARKER_PRIVATE_ALPHA_GO");
    let resp = searchResponse(page, literal);
    await box.press("Enter");
    expect((await resp).status()).toBe(200);
    expect(new URL(page.url()).searchParams.get("q")).toBe("MARKER_PRIVATE_ALPHA_GO");
    await expect.poll(() => settledPaths(page, ALPHA)).toEqual(await apiPaths(page, literal, ALPHA));
    expect((await settledPaths(page, ALPHA)).length).toBeGreaterThan(0);

    // Regex toggle. The click re-runs the literal query as a regex; Enter then runs the new query.
    const regexQ = "MARKER_PRIVATE_ALPHA_(GO|PY)\\b";
    const regex: Params = [["q", regexQ], ["regex", "true"]];
    await box.fill(regexQ);
    await page.getByRole("button", { name: "Regular expression" }).click();
    await expect(page.getByRole("button", { name: "Regular expression" })).toHaveAttribute("aria-pressed", "true");
    resp = searchResponse(page, regex);
    await box.press("Enter");
    expect((await resp).status()).toBe(200);
    expect(new URL(page.url()).searchParams.get("q")).toBe(regexQ);
    const regexPaths = await apiPaths(page, regex, ALPHA);
    await expect.poll(() => settledPaths(page, ALPHA)).toEqual(regexPaths);
    // Page 1 is ranked across all repos (this repo's own files mention the markers too), so only
    // check that every private-alpha hit is a .go or .py file; the API spec checks both appear.
    expect(regexPaths.length).toBeGreaterThan(0);
    for (const path of regexPaths) expect(["go", "py"]).toContain(ext(path));

    // Language filter from the combobox (first visible copy: the inline filter bar).
    const python: Params = [...regex, ["lang", "Python"]];
    const lang = page.getByRole("combobox", { name: "Language" }).first();
    await lang.fill("Python");
    resp = searchResponse(page, python);
    await page.getByRole("option", { name: "Python", exact: true }).first().dispatchEvent("mousedown");
    expect((await resp).status()).toBe(200);
    expect(new URL(page.url()).searchParams.getAll("lang")).toEqual(["Python"]);
    const pyPaths = await apiPaths(page, python, ALPHA);
    await expect.poll(() => settledPaths(page, ALPHA)).toEqual(pyPaths);
    expect(pyPaths.length).toBeGreaterThan(0);
    for (const path of pyPaths) expect(ext(path)).toBe("py");
    // Fixture repos only: this repo's own Python tools contain the marker strings too.
    await expect(page.locator('section.repo[data-repo^="acme/"]')).toHaveCount(1);
    await page.screenshot({ path: test.info().outputPath("ui-regex-lang-filter.png") });

    // Repo + path filters through the URL state (bookmarkable, GIT-7 spec §2).
    resp = searchResponse(page, [["q", "MARKER_PRIVATE_ALPHA"], ["repo", ALPHA], ["path", "docs/"]]);
    await page.goto("/app/?q=MARKER_PRIVATE_ALPHA&repo=acme%2Fprivate-alpha&path=docs%2F");
    expect((await resp).status()).toBe(200);
    expect(await settledPaths(page, ALPHA)).toEqual(["docs/notes.md"]);
    const section = page.locator(`section.repo[data-repo="${ALPHA}"]`);
    await expect(section).toBeVisible();
    await expect(page.locator("section.repo[data-repo]")).toHaveCount(1);

    // The line link goes to GitLab's blob page at the indexed commit, and GitLab serves it to alice
    // (the browser context is signed in to GitLab from the OAuth flow).
    const lineLink = section.locator("a.snippet__lineno").first();
    const href = (await lineLink.getAttribute("href"))!;
    expect(href).toMatch(new RegExp(`^${env.gitlabURL.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}/acme/private-alpha/-/blob/[0-9a-f]{40}/docs/notes\\.md#L\\d+$`));
    expect(await lineLink.getAttribute("target")).toBe("_blank");
    const [tab] = await Promise.all([page.context().waitForEvent("page"), lineLink.click()]);
    await tab.waitForLoadState("domcontentloaded");
    expect(tab.url()).toBe(href);
    await expect(tab.getByText("MARKER_PRIVATE_ALPHA_DOCS").first()).toBeVisible({ timeout: 30_000 });
    await tab.screenshot({ path: test.info().outputPath("gitlab-blob-from-link.png") });
  });
});
