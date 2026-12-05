// Grouping and snippet helpers (GIT-7 spec §6.2–6.3).
import type { FileResult, Range } from "./api";

export interface RepoGroup {
  repo: string;
  branch: string;
  commit: string;
  /** GitLab project URL, taken from the API's file URL (never built from parts, §6.5). */
  repoUrl: string;
  files: FileResult[];
  matchCount: number;
}

/** Group files by repository in the API's order; files of later pages merge into existing groups. */
export function groupByRepo(files: FileResult[]): RepoGroup[] {
  const groups = new Map<string, RepoGroup>();
  for (const f of files) {
    let g = groups.get(f.repo);
    if (!g) {
      const i = f.url.indexOf("/-/blob/");
      g = { repo: f.repo, branch: f.branch, commit: f.commit, repoUrl: i > 0 ? f.url.slice(0, i) : f.url, files: [], matchCount: 0 };
      groups.set(f.repo, g);
    }
    g.files.push(f);
    g.matchCount += f.match_count;
  }
  return [...groups.values()];
}

export interface Segment {
  text: string;
  mark: boolean;
}

/** Split a snippet into plain and highlighted parts. Ranges are UTF-16 offsets from the API. */
export function segments(snippet: string, ranges: Range[]): Segment[] {
  const rs = ranges
    .map((r) => ({ start: Math.max(0, Math.min(r.start, snippet.length)), end: Math.max(0, Math.min(r.end, snippet.length)) }))
    .filter((r) => r.end > r.start)
    .sort((a, b) => a.start - b.start);
  const merged: Range[] = [];
  for (const r of rs) {
    const last = merged[merged.length - 1];
    if (last && r.start <= last.end) last.end = Math.max(last.end, r.end);
    else merged.push({ ...r });
  }
  const out: Segment[] = [];
  let pos = 0;
  for (const r of merged) {
    if (r.start > pos) out.push({ text: snippet.slice(pos, r.start), mark: false });
    out.push({ text: snippet.slice(r.start, r.end), mark: true });
    pos = r.end;
  }
  if (pos < snippet.length || out.length === 0) out.push({ text: snippet.slice(pos), mark: false });
  return out;
}

export const MAX_LINE_CHARS = 500; // §6.3
