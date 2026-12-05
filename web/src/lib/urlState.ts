// URL <-> search state (GIT-7 spec §2 "URL query parameters"). The URL is the state.
// App URL params: q, regex=1, case=1, repo (repeat), lang (repeat), path, page.
// API params (docs/openapi.yaml, owner GIT-12): regex=true, case=true, repo, lang, path, page.

export const MAX_QUERY_LENGTH = 1000; // x-max-query-length in docs/openapi.yaml
export const MAX_FILTER_VALUES = 20; // x-max-filter-values in docs/openapi.yaml

export interface SearchState {
  q: string;
  regex: boolean;
  caseSensitive: boolean;
  repos: string[];
  langs: string[];
  path: string;
  page: number;
}

export const emptyState: SearchState = {
  q: "",
  regex: false,
  caseSensitive: false,
  repos: [],
  langs: [],
  path: "",
  page: 1,
};

function uniq(values: string[]): string[] {
  const out: string[] = [];
  for (const v of values.map((x) => x.trim()).filter(Boolean)) {
    if (!out.includes(v)) out.push(v);
  }
  return out.slice(0, MAX_FILTER_VALUES);
}

export function parseState(search: string): SearchState {
  const p = new URLSearchParams(search);
  const page = Number.parseInt(p.get("page") ?? "1", 10);
  return {
    q: (p.get("q") ?? "").trim().slice(0, MAX_QUERY_LENGTH),
    regex: p.get("regex") === "1",
    caseSensitive: p.get("case") === "1",
    repos: uniq(p.getAll("repo")),
    langs: uniq(p.getAll("lang")),
    path: (p.get("path") ?? "").trim(),
    page: Number.isFinite(page) && page >= 1 ? Math.min(page, 100) : 1,
  };
}

/** Query string for the app URL, including the leading "?" (or "" when empty). */
export function toQueryString(s: SearchState): string {
  const p = new URLSearchParams();
  if (s.q) p.set("q", s.q);
  if (s.regex) p.set("regex", "1");
  if (s.caseSensitive) p.set("case", "1");
  for (const r of s.repos) p.append("repo", r);
  for (const l of s.langs) p.append("lang", l);
  if (s.path) p.set("path", s.path);
  if (s.page > 1) p.set("page", String(s.page));
  const qs = p.toString();
  return qs ? `?${qs}` : "";
}

export function toAppUrl(s: SearchState): string {
  return `/app/${toQueryString(s)}`;
}

/** Parameters for GET /app/api/search. */
export function toApiParams(s: SearchState, page: number): URLSearchParams {
  const p = new URLSearchParams();
  p.set("q", s.q);
  if (s.regex) p.set("regex", "true");
  if (s.caseSensitive) p.set("case", "true");
  for (const r of s.repos) p.append("repo", r);
  for (const l of s.langs) p.append("lang", l);
  if (s.path) p.append("path", s.path);
  if (page > 1) p.set("page", String(page));
  return p;
}

export function activeFilterCount(s: SearchState): number {
  return s.repos.length + s.langs.length + (s.path ? 1 : 0);
}

/** Same search (everything except the page). */
export function sameSearch(a: SearchState, b: SearchState): boolean {
  return toQueryString({ ...a, page: 1 }) === toQueryString({ ...b, page: 1 });
}
