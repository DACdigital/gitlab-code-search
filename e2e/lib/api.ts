// Direct calls to the product API and MCP with a fixture user's own PAT as bearer token
// (docs/openapi.yaml: search routes accept `Authorization: Bearer <GitLab token>`; docs/mcp.md).
import { request, type APIRequestContext } from "@playwright/test";
import { env, user } from "./env";

export interface Match { line: number; url: string; snippet: string }
export interface FileResult {
  project_id: number; repo: string; path: string; branch: string; commit: string;
  language?: string; url: string; match_count: number; matches: Match[];
}
export interface SearchResponse { page: number; per_page: number; has_more: boolean; results: FileResult[]; stats: Record<string, unknown> }

const contexts = new Map<string, APIRequestContext>();
export async function asUser(name: string | null): Promise<APIRequestContext> {
  const key = name ?? "<anonymous>";
  if (!contexts.has(key)) {
    const headers: Record<string, string> = {};
    if (name) headers.Authorization = `Bearer ${user(name).token}`;
    contexts.set(key, await request.newContext({ baseURL: env.baseURL, extraHTTPHeaders: headers }));
  }
  return contexts.get(key)!;
}
export async function disposeAll() {
  for (const c of contexts.values()) await c.dispose();
  contexts.clear();
}

export type SearchParams = Record<string, string | string[] | boolean | number>;
export function toQuery(p: SearchParams): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(p)) for (const x of [v].flat()) q.append(k, String(x));
  return q.toString();
}

export async function search(name: string | null, p: SearchParams) {
  const ctx = await asUser(name);
  const r = await ctx.get(`/app/api/search?${toQuery({ per_page: 100, ...p })}`);
  return { status: r.status(), body: (r.status() === 200 ? await r.json() : await r.text()) as SearchResponse };
}

export async function getFile(name: string | null, project: string | number, path: string) {
  const ctx = await asUser(name);
  const r = await ctx.get(`/app/api/file?${toQuery({ project: String(project), path })}`);
  return { status: r.status(), body: await r.text() };
}

let rpcId = 0;
/** One MCP JSON-RPC call over streamable HTTP (stateless server, JSON responses). */
export async function mcp(token: string | null, method: string, params: object = {}) {
  const ctx = await asUser(null);
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    Accept: "application/json, text/event-stream",
    "MCP-Protocol-Version": "2025-06-18",
  };
  if (token !== null) headers.Authorization = `Bearer ${token}`;
  const r = await ctx.post("/mcp", { headers, data: { jsonrpc: "2.0", id: ++rpcId, method, params } });
  const text = await r.text();
  let json: any = null;
  try { json = JSON.parse(text); } catch { /* 401 bodies are not JSON-RPC */ }
  return { status: r.status(), headers: r.headers(), json, text };
}
