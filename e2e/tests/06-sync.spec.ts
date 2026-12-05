// Incremental sync (GIT-10): push a commit with a new marker; it becomes searchable through the
// GitLab hook, well before the periodic full resync. Uses a scratch project acme/e2e-sync
// (private, dev-alice Developer) so the GIT-5 fixture SHAs never change.
import { expect, test, type APIRequestContext } from "@playwright/test";
import { adminToken, env, hookSecret } from "../lib/env";
import { disposeAll, search } from "../lib/api";

const PROJECT = "acme/e2e-sync";
const SYNC_LIMIT_MS = 60_000; // GIT-10 acceptance: a push is searchable within 60 s
let gl: APIRequestContext;
let projectId: number;
let branch: string;

test.describe.configure({ timeout: 240_000 });
test.afterAll(async () => {
  await gl?.dispose();
  await disposeAll();
});

async function ok(r: Awaited<ReturnType<APIRequestContext["get"]>>, what: string) {
  if (!r.ok()) throw new Error(`${what}: HTTP ${r.status()} ${(await r.text()).slice(0, 300)}`);
  return r.json();
}

test.beforeAll(async ({ playwright }) => {
  gl = await playwright.request.newContext({
    baseURL: `${env.gitlabApiURL}/api/v4/`,
    extraHTTPHeaders: { "PRIVATE-TOKEN": adminToken() },
  });
  // System hook to the stack (what `indexer register-hook` creates; idempotent by URL).
  const hookUrl = `${env.baseURL}/hooks/gitlab`;
  const hooks = (await ok(await gl.get("hooks"), "list system hooks")) as { id: number; url: string }[];
  const hook = { url: hookUrl, token: hookSecret(), push_events: true, tag_push_events: true,
    repository_update_events: true, merge_requests_events: false, enable_ssl_verification: false };
  const existing = hooks.find((h) => h.url === hookUrl);
  if (existing) await ok(await gl.put(`hooks/${existing.id}`, { data: hook }), "update system hook");
  else await ok(await gl.post("hooks", { data: hook }), "create system hook");

  let p = await gl.get(`projects/${encodeURIComponent(PROJECT)}`);
  if (p.status() === 404) {
    const ns = await ok(await gl.get("namespaces/acme"), "acme namespace");
    await ok(await gl.post("projects", { data: { name: "e2e-sync", path: "e2e-sync", namespace_id: ns.id,
      visibility: "private", initialize_with_readme: true, description: "GIT-18 e2e scratch project" } }), "create project");
    p = await gl.get(`projects/${encodeURIComponent(PROJECT)}`);
  }
  const proj = await ok(p, "get project");
  projectId = proj.id;
  branch = proj.default_branch;
  // Remove marker files left behind by an aborted earlier run.
  const tree = await gl.get(`projects/${projectId}/repository/tree?path=sync&per_page=100&ref=${branch}`);
  const stale = tree.ok() ? ((await tree.json()) as { path: string; type: string }[]).filter((t) => t.type === "blob") : [];
  if (stale.length) {
    await ok(await gl.post(`projects/${projectId}/repository/commits`, { data: {
      branch, commit_message: "e2e: remove leftovers", actions: stale.map((t) => ({ action: "delete", file_path: t.path })),
    } }), "remove leftovers");
  }
  const alice = (await ok(await gl.get("users?username=dev-alice"), "find dev-alice"))[0];
  const member = await gl.get(`projects/${projectId}/members/${alice.id}`);
  if (member.status() === 404) {
    await ok(await gl.post(`projects/${projectId}/members`, { data: { user_id: alice.id, access_level: 30 } }), "add dev-alice");
  }
});

async function waitFor(pred: () => Promise<boolean>, limit: number): Promise<number> {
  const t0 = Date.now();
  while (Date.now() - t0 < limit) {
    if (await pred()) return Date.now() - t0;
    await new Promise((r) => setTimeout(r, 1000));
  }
  return -1;
}

test("a pushed marker becomes searchable, and disappears again when deleted", async () => {
  const marker = `MARKER_E2E_SYNC_${Date.now().toString(36).toUpperCase()}`;
  const path = `sync/${marker.toLowerCase()}.txt`;
  expect((await search("dev-alice", { q: marker })).body.results).toEqual([]);

  const commit = await ok(await gl.post(`projects/${projectId}/repository/commits`, { data: {
    branch, commit_message: `e2e: add ${marker}`, actions: [{ action: "create", file_path: path, content: `${marker}\n` }],
  } }), "commit marker");

  let hit: { commit: string; path: string; repo: string } | undefined;
  const ms = await waitFor(async () => {
    const r = await search("dev-alice", { q: marker });
    hit = r.body.results?.[0];
    return !!hit;
  }, SYNC_LIMIT_MS);
  expect(ms, `${marker} not searchable within ${SYNC_LIMIT_MS / 1000} s`).toBeGreaterThanOrEqual(0);
  test.info().annotations.push({ type: "sync latency", description: `push -> searchable in ${ms} ms` });
  expect.soft(hit!.repo).toBe(PROJECT);
  expect.soft(hit!.path).toBe(path);
  // The shard written by the hook path must carry the commit, or the GitLab links break.
  expect.soft(hit!.commit, "indexed commit of the hook-synced shard").toBe(commit.id);
  // The new content is private: outsider-carol cannot find it.
  expect((await search("outsider-carol", { q: marker })).body.results).toEqual([]);

  await ok(await gl.post(`projects/${projectId}/repository/commits`, { data: {
    branch, commit_message: `e2e: remove ${marker}`, actions: [{ action: "delete", file_path: path }],
  } }), "delete marker");
  const gone = await waitFor(async () => (await search("dev-alice", { q: marker })).body.results.length === 0, SYNC_LIMIT_MS);
  expect(gone, `${marker} still searchable ${SYNC_LIMIT_MS / 1000} s after deletion`).toBeGreaterThanOrEqual(0);
  test.info().annotations.push({ type: "delete latency", description: `delete -> gone in ${gone} ms` });
});
