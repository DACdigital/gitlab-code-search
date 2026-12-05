// MCP at /mcp (docs/mcp.md, GIT-13): search_code and get_file honour the GIT-5 access matrix.
import { expect, test } from "@playwright/test";
import { user } from "../lib/env";
import { disposeAll, mcp } from "../lib/api";
import { accessMatrix, isFixtureRepo, MARKERS } from "../lib/fixtures";

const MATRIX = accessMatrix();
test.afterAll(disposeAll);

async function tool(name: string, tool: string, args: object) {
  const r = await mcp(user(name).token, "tools/call", { name: tool, arguments: args });
  expect(r.status, `${name} ${tool}: ${r.text.slice(0, 200)}`).toBe(200);
  return r.json.result as { isError?: boolean; structuredContent?: any; content?: { text?: string }[] };
}
const text = (res: { content?: { text?: string }[]; structuredContent?: unknown }) =>
  (res.content ?? []).map((c) => c.text ?? "").join("") + JSON.stringify(res.structuredContent ?? {});

test("handshake and tool list", async () => {
  const init = await mcp(user("dev-alice").token, "initialize", {
    protocolVersion: "2025-06-18",
    capabilities: {},
    clientInfo: { name: "gcs-e2e", version: "1" },
  });
  expect(init.status).toBe(200);
  expect(init.json.result.serverInfo.name).toBeTruthy();
  const list = await mcp(user("dev-alice").token, "tools/list");
  const names = list.json.result.tools.map((t: { name: string }) => t.name);
  expect(names).toEqual(expect.arrayContaining(["search_code", "get_file"]));
});

test("no token, a bad token and a blocked user's token get 401", async () => {
  for (const token of [null, "glpat-invalid-e2e-token", user("blocked-dave").token]) {
    const r = await mcp(token, "tools/list");
    expect(r.status).toBe(401);
    expect(r.headers["www-authenticate"]).toMatch(/^Bearer/);
  }
});

for (const name of ["dev-alice", "guest-bob", "outsider-carol", "admin-user"]) {
  test(`${name}: search_code and get_file follow the access matrix`, async () => {
    for (const [repo, marker] of Object.entries(MARKERS)) {
      const canRead = MATRIX[name][repo];
      const s = await tool(name, "search_code", { query: marker, limit: 100 });
      expect(s.isError ?? false).toBe(false);
      const repos = (s.structuredContent.results as { repo: string }[]).map((r) => r.repo).filter(isFixtureRepo);
      for (const r of repos) expect(MATRIX[name][r], `${name} search_code ${marker} returned ${r}`).toBe(true);
      if (canRead) expect(repos).toContain(repo);
      else expect(repos).not.toContain(repo);

      const scoped = await tool(name, "search_code", { query: marker, repo: [repo] });
      if (!canRead) expect(scoped.structuredContent.results, `${name} search_code in ${repo}`).toEqual([]);

      const f = await tool(name, "get_file", { project: repo, path: "README.md" });
      if (canRead) {
        expect(f.isError ?? false, `${name} get_file ${repo}`).toBe(false);
        expect(text(f)).toContain(marker);
      } else {
        expect(f.isError, `${name} get_file ${repo}`).toBe(true);
        expect(text(f)).toMatch(/not found/i);
        expect(text(f)).not.toContain(marker);
      }
    }
  });
}
