// Test helpers: a fetch mock that routes /app/api/* calls, and fixture builders.
import { vi } from "vitest";
import type { FileResult, SearchResponse, User } from "../lib/api";

export const alice: User = { id: 2, username: "dev-alice", name: "Alice Dev", avatar_url: "", web_url: "http://gitlab.test/dev-alice" };

export function file(repo: string, path: string, lines: { line: number; snippet: string; ranges: [number, number][] }[], extra: Partial<FileResult> = {}): FileResult {
  const url = `http://gitlab.test/${repo}/-/blob/abc1234def/${path}`;
  return {
    project_id: 1,
    repo,
    path,
    branch: "main",
    commit: "abc1234def",
    language: "Go",
    url,
    match_count: lines.length,
    matches: lines.map((l) => ({ line: l.line, url: `${url}#L${l.line}`, snippet: l.snippet, ranges: l.ranges.map(([start, end]) => ({ start, end })) })),
    ...extra,
  };
}

export function page(results: FileResult[], opts: Partial<SearchResponse> & { matches?: number; files?: number; truncated?: boolean } = {}): SearchResponse {
  const matches = opts.matches ?? results.reduce((n, f) => n + f.match_count, 0);
  return {
    page: opts.page ?? 1,
    per_page: 20,
    has_more: opts.has_more ?? false,
    stats: { files: opts.files ?? results.length, matches, duration_ms: 210, truncated: opts.truncated ?? false },
    results,
  };
}

type Handler = (url: URL, init: RequestInit | undefined) => Response | Promise<Response>;

export function json(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

/** Install a fetch mock. `routes` maps a pathname to a handler; unmatched paths return 404. */
export function mockFetch(routes: Record<string, Handler | Response | unknown>) {
  const calls: { url: URL; init?: RequestInit }[] = [];
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://localhost");
    calls.push({ url, init });
    const r = routes[url.pathname];
    if (r === undefined) return json({ error: "not found" }, 404);
    if (typeof r === "function") return (r as Handler)(url, init);
    if (r instanceof Response) return r.clone();
    return json(r);
  });
  vi.stubGlobal("fetch", fn);
  return { fn, calls, searches: () => calls.filter((c) => c.url.pathname === "/app/api/search").map((c) => c.url.searchParams) };
}

export function setUrl(url: string) {
  window.history.replaceState(null, "", url);
}
