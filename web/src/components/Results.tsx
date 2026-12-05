// Results (GIT-7 spec §6.1–6.5): summary, repo groups, file cards, snippets, load more.
import { useState } from "preact/hooks";
import type { FileResult as FileResultT, LineMatch, SearchStats } from "../lib/api";
import { matches as fmtMatches, middleTruncate, num, plural, seconds } from "../lib/format";
import { MAX_LINE_CHARS, segments, type RepoGroup as RepoGroupT } from "../lib/results";
import { ChevronIcon, ExternalIcon, Spinner } from "./icons";

const NEW_TAB = { target: "_blank", rel: "noopener noreferrer" } as const;
const NewTabSr = () => <span class="sr-only"> (opens GitLab in a new tab)</span>;
export const DEFAULT_REGIONS = 3; // §6.2: up to 3 match regions per file by default

export function summaryText(stats: SearchStats, repos: number | null): string {
  const parts = `${fmtMatches(stats.matches, stats.truncated)} in ${plural(stats.files, "file", "files")}`;
  return repos === null ? parts : `${parts} across ${plural(repos, "repository", "repositories")}`;
}

export function ResultSummary({ stats, repos }: { stats: SearchStats; repos: number | null }) {
  return (
    <div class="summary">
      <h2 class="summary__text">
        {summaryText(stats, repos)}
        <span class="summary__time"> · {seconds(stats.duration_ms)}</span>
      </h2>
    </div>
  );
}

function truncateLine(m: LineMatch): { snippet: string; ranges: LineMatch["ranges"]; cut: boolean } {
  if (m.snippet.length <= MAX_LINE_CHARS) return { snippet: m.snippet, ranges: m.ranges, cut: !!m.snippet_truncated };
  return { snippet: m.snippet.slice(0, MAX_LINE_CHARS), ranges: m.ranges, cut: true };
}

export function Snippet({ file, lines }: { file: FileResultT; lines: LineMatch[] }) {
  const sorted = [...lines].sort((a, b) => a.line - b.line);
  return (
    <div class="snippet" tabIndex={0} role="group" aria-label={`Matches in ${file.path}`}>
      <pre class="snippet__pre">
        <code>
          {sorted.map((m, i) => {
            const gap = i > 0 && m.line > sorted[i - 1].line + 1;
            const t = truncateLine(m);
            return (
              <>
                {gap && (
                  <span class="snippet__row snippet__gap">
                    <span class="snippet__gutter" aria-hidden="true">
                      ┄
                    </span>
                    <span class="snippet__code" aria-hidden="true">
                      ┄┄┄
                    </span>
                    <span class="sr-only">lines omitted</span>
                  </span>
                )}
                <span class="snippet__row snippet__row--match" key={m.line} data-line={m.line}>
                  <a class="snippet__gutter snippet__lineno" href={m.url} {...NEW_TAB} aria-label={`Line ${m.line} in GitLab (opens GitLab in a new tab)`}>
                    {m.line}
                  </a>
                  <span class="snippet__code">
                    <span class="sr-only">line {m.line}: </span>
                    {segments(t.snippet, t.ranges).map((s) => (s.mark ? <mark>{s.text}</mark> : s.text))}
                    {t.cut && <span class="snippet__cut" title="Line shortened">…</span>}
                  </span>
                </span>
              </>
            );
          })}
        </code>
      </pre>
    </div>
  );
}

export function FileResult({ file }: { file: FileResultT }) {
  const [expanded, setExpanded] = useState(false);
  const shown = expanded ? file.matches : file.matches.slice(0, DEFAULT_REGIONS);
  const hiddenInResponse = file.matches.length - shown.length;
  const firstUrl = file.matches[0]?.url ?? file.url;
  const display = middleTruncate(file.path);
  const dSlash = display.lastIndexOf("/");
  const dir = dSlash >= 0 ? display.slice(0, dSlash + 1) : "";
  const name = dSlash >= 0 ? display.slice(dSlash + 1) : display;
  return (
    <article class="file" data-file>
      <header class="file__header">
        <h4 class="file__title" tabIndex={-1} data-file-heading data-file-key={`${file.repo}:${file.path}`} data-url={firstUrl}>
          <a class="file__path" href={firstUrl} {...NEW_TAB} title={file.path} aria-label={`${file.path} (opens GitLab in a new tab)`}>
            <span class="file__dir">{dir}</span>
            <span class="file__name">{name}</span>
          </a>
        </h4>
        <span class="file__meta">
          {file.language && <span class="badge">{file.language}</span>}
          <span class="file__count">{plural(file.match_count, "match", "matches")}</span>
          <a class="file__open" href={file.url} {...NEW_TAB}>
            Open in GitLab <ExternalIcon />
            <NewTabSr />
          </a>
        </span>
      </header>
      <Snippet file={file} lines={shown} />
      {hiddenInResponse > 0 ? (
        <button type="button" class="link-btn file__more" onClick={() => setExpanded(true)}>
          Show {plural(hiddenInResponse, "more match", "more matches")} in this file
        </button>
      ) : (
        file.match_count > file.matches.length && (
          <a class="file__more" href={file.url} {...NEW_TAB}>
            Open file in GitLab to see all {num(file.match_count)} matches <ExternalIcon />
            <NewTabSr />
          </a>
        )
      )}
    </article>
  );
}

export function RepoGroup({ group, expanded, onToggle }: { group: RepoGroupT; expanded: boolean; onToggle: () => void }) {
  const id = `group-${group.repo.replace(/[^A-Za-z0-9_-]/g, "-")}`;
  return (
    <section class="repo" aria-labelledby={`${id}-h`} data-repo={group.repo}>
      <div class="repo__header">
        <h3 id={`${id}-h`} class="repo__title">
          <button type="button" class="repo__toggle" aria-expanded={expanded} aria-controls={id} onClick={onToggle} data-group-toggle>
            <span class={`repo__chevron${expanded ? " repo__chevron--open" : ""}`}>
              <ChevronIcon />
            </span>
            <span class="repo__name">{group.repo}</span>
          </button>
        </h3>
        <span class="badge badge--ref" title={`Indexed at commit ${group.commit.slice(0, 7)}`}>
          {group.branch}
        </span>
        <span class="repo__count">
          {plural(group.matchCount, "match", "matches")} in {plural(group.files.length, "file", "files")}
        </span>
        <a class="repo__open" href={group.repoUrl} {...NEW_TAB} aria-label={`Open repository ${group.repo} in GitLab (opens GitLab in a new tab)`}>
          <span class="repo__open-label">GitLab</span> <ExternalIcon />
        </a>
      </div>
      <div id={id} class="repo__files" hidden={!expanded}>
        {group.files.map((f) => (
          <FileResult key={`${f.repo}:${f.path}`} file={f} />
        ))}
      </div>
    </section>
  );
}

export type LoadMoreStatus = "idle" | "loading" | "error";

interface LoadMoreProps {
  status: LoadMoreStatus;
  hasMore: boolean;
  stats: SearchStats;
  loadedMatches: number;
  loadedFiles: number;
  onLoadMore: () => void;
}

export function LoadMore({ status, hasMore, stats, loadedMatches, loadedFiles, onLoadMore }: LoadMoreProps) {
  if (!hasMore) {
    return (
      <div class="load-more">
        <p class="muted">
          {stats.truncated
            ? `Showing the first ${num(stats.matches)} matches. Narrow your search to see more.`
            : `All ${fmtMatches(loadedMatches)} shown`}
        </p>
      </div>
    );
  }
  return (
    <div class="load-more">
      <button
        type="button"
        class="btn btn--secondary load-more__btn"
        aria-disabled={status === "loading"}
        aria-busy={status === "loading"}
        onClick={() => status !== "loading" && onLoadMore()}
      >
        {status === "loading" ? (
          <>
            <Spinner /> Loading…
          </>
        ) : (
          "Load more results"
        )}
      </button>
      <p class="muted">
        Showing {num(loadedMatches)} of {fmtMatches(stats.matches, stats.truncated)} · {plural(loadedFiles, "file", "files")}
      </p>
      {status === "error" && (
        <p class="field-error" role="alert">
          Couldn't load more results.{" "}
          <button type="button" class="link-btn" onClick={onLoadMore}>
            Retry
          </button>
        </p>
      )}
    </div>
  );
}
