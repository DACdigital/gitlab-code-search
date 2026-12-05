// GitLab Code Search web app (GIT-14), per the UX spec on GIT-7.
// State lives in the URL (§2); sign-in is GitLab SSO only through the API (docs/auth.md).
import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { Alert } from "./components/Alert";
import { AppHeader } from "./components/AppHeader";
import { FilterBar, type Filters } from "./components/FilterBar";
import { HelpDrawer } from "./components/HelpDrawer";
import { LoadMore, RepoGroup, ResultSummary, summaryText, type LoadMoreStatus } from "./components/Results";
import { SearchForm, type FieldError } from "./components/SearchForm";
import { SessionDialog } from "./components/SessionDialog";
import { SignInPanel } from "./components/SignInPanel";
import { EmptyState, ErrorCard, NoResults, PermissionNote, SkeletonResults, SlowNote, type Example } from "./components/States";
import { Spinner } from "./components/icons";
import { ApiError, getMe, logout, search, type FileResult, type SearchStats, type User } from "./lib/api";
import { plural } from "./lib/format";
import { groupByRepo } from "./lib/results";
import { applyTheme, getTheme, nextTheme, type ThemeMode } from "./lib/theme";
import { emptyState, parseState, toAppUrl, type SearchState } from "./lib/urlState";

export const LOADING_DELAY_MS = 150; // §6.6 Loading: request in flight > 150 ms
export const SLOW_AFTER_MS = 5000; // §6.6 Slow: > 5 s
const EXPANDED_GROUPS = 5; // §6.2: first 5 groups expanded when there are more

type Auth =
  | { status: "loading" }
  | { status: "signedOut"; justSignedOut?: boolean }
  | { status: "signedIn"; user: User }
  | { status: "unavailable" };

interface View {
  status: "idle" | "loading" | "done" | "error" | "cancelled";
  forState: SearchState | null;
  files: FileResult[];
  stats: SearchStats | null;
  hasMore: boolean;
  page: number;
  error: ApiError | null;
}

const idleView: View = { status: "idle", forState: null, files: [], stats: null, hasMore: false, page: 0, error: null };

function currentAppUrl(): string {
  return `/app/${window.location.search}`;
}

function isTyping(el: Element | null): boolean {
  if (!el) return false;
  const tag = el.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || (el as HTMLElement).isContentEditable || el.getAttribute("role") === "combobox";
}

function readLoginError(): string | undefined {
  const p = new URLSearchParams(window.location.search);
  const code = p.get("login_error") ?? p.get("auth_error") ?? undefined;
  if (code) {
    p.delete("login_error");
    p.delete("auth_error");
    const qs = p.toString();
    history.replaceState(history.state, "", `/app/${qs ? `?${qs}` : ""}`);
  }
  return code;
}

export function App() {
  const [loginError] = useState(readLoginError);
  const [auth, setAuth] = useState<Auth>({ status: "loading" });
  const [state, setState] = useState<SearchState>(() => parseState(window.location.search));
  const [draft, setDraft] = useState(state.q);
  const [view, setView] = useState<View>(idleView);
  const [showLoading, setShowLoading] = useState(false);
  const [slow, setSlow] = useState(false);
  const [fieldError, setFieldError] = useState<FieldError | null>(null);
  const [rateLimited, setRateLimited] = useState(false);
  const [session, setSession] = useState<null | "expired" | "blocked">(null);
  const [loadMore, setLoadMore] = useState<LoadMoreStatus>("idle");
  const [help, setHelp] = useState(false);
  const [theme, setTheme] = useState<ThemeMode>(getTheme);
  const [announce, setAnnounce] = useState("");
  const [expandedOverride, setExpandedOverride] = useState<Record<string, boolean>>({});
  const [online, setOnline] = useState(typeof navigator === "undefined" ? true : navigator.onLine);
  const inputRef = useRef<HTMLInputElement>(null);
  const abortRef = useRef<AbortController | null>(null);
  const timers = useRef<number[]>([]);
  const viewRef = useRef(view);
  viewRef.current = view;

  // ---- auth ----
  const loadMe = useCallback(async () => {
    setAuth({ status: "loading" });
    try {
      const user = await getMe();
      setAuth({ status: "signedIn", user });
    } catch (e) {
      const err = e as ApiError;
      if (err.kind === "unauthenticated") setAuth({ status: "signedOut" });
      else if (err.kind === "forbidden") setAuth({ status: "signedOut" });
      else setAuth({ status: "unavailable" });
    }
  }, []);

  useEffect(() => {
    void loadMe();
  }, []);

  useEffect(() => {
    const up = () => setOnline(true);
    const down = () => setOnline(false);
    window.addEventListener("online", up);
    window.addEventListener("offline", down);
    return () => {
      window.removeEventListener("online", up);
      window.removeEventListener("offline", down);
    };
  }, []);

  // ---- search ----
  const clearTimers = () => {
    timers.current.forEach((t) => clearTimeout(t));
    timers.current = [];
  };

  const handleError = useCallback((err: ApiError, target: SearchState, keep: View) => {
    switch (err.kind) {
      case "aborted":
        return;
      case "unauthenticated":
        setSession("expired");
        setView({ ...keep, status: keep.files.length ? "done" : "idle" });
        return;
      case "forbidden":
        setSession("blocked");
        setView({ ...keep, status: keep.files.length ? "done" : "idle" });
        return;
      case "invalid_regex":
      case "invalid": {
        const message = err.message.replace(/^invalid regex in q:\s*/i, "") || "The search request is invalid.";
        setFieldError({ message, regex: err.kind === "invalid_regex" });
        setView({ ...keep, status: keep.files.length ? "done" : "idle" });
        inputRef.current?.focus();
        return;
      }
      case "rate_limited":
        setRateLimited(true);
        setTimeout(() => setRateLimited(false), (err.retryAfterSeconds ?? 5) * 1000);
        setView({ ...keep, status: keep.files.length ? "done" : "idle" });
        return;
      default:
        setView({ ...idleView, status: "error", forState: target, error: err });
    }
  }, []);

  const runSearch = useCallback(
    async (target: SearchState, pages: number) => {
      abortRef.current?.abort();
      clearTimers();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      const previous = viewRef.current;
      setFieldError(null);
      setSlow(false);
      setShowLoading(false);
      setLoadMore("idle");
      setView({ ...previous, status: "loading", error: null });
      timers.current.push(window.setTimeout(() => setShowLoading(true), LOADING_DELAY_MS));
      timers.current.push(window.setTimeout(() => setSlow(true), SLOW_AFTER_MS));
      let files: FileResult[] = [];
      let last = null as Awaited<ReturnType<typeof search>> | null;
      try {
        for (let p = 1; p <= pages; p++) {
          try {
            last = await search(target, p, ctrl.signal);
          } catch (e) {
            if (p === 1) throw e;
            break; // restoring page=N: keep the pages we have
          }
          files = files.concat(last.results);
          if (!last.has_more) break;
        }
        if (ctrl.signal.aborted || !last) return;
        clearTimers();
        setExpandedOverride({});
        setView({ status: "done", forState: target, files, stats: last.stats, hasMore: last.has_more, page: last.page, error: null });
        const repos = last.has_more ? null : new Set(files.map((f) => f.repo)).size;
        setAnnounce(last.stats.matches === 0 ? `No results for ${target.q}` : summaryText(last.stats, repos));
        if (pages > 1) document.getElementById("results")?.scrollIntoView({ block: "start" });
      } catch (e) {
        if (ctrl.signal.aborted) return;
        clearTimers();
        handleError(e as ApiError, target, previous);
      } finally {
        if (abortRef.current === ctrl) {
          setShowLoading(false);
          setSlow(false);
        }
      }
    },
    [handleError],
  );

  const cancelSearch = () => {
    abortRef.current?.abort();
    clearTimers();
    setShowLoading(false);
    setSlow(false);
    const v = viewRef.current;
    setView(v.files.length ? { ...v, status: "done" } : { ...idleView, status: "cancelled", forState: v.forState });
    setAnnounce("Search cancelled");
  };

  const commit = useCallback(
    (next: SearchState, mode: "push" | "replace", run = true) => {
      const url = toAppUrl(next);
      if (mode === "push") history.pushState(null, "", url);
      else history.replaceState(null, "", url);
      setState(next);
      setFieldError(null);
      if (!next.q) {
        abortRef.current?.abort();
        clearTimers();
        setShowLoading(false);
        setSlow(false);
        setView(idleView);
        return;
      }
      if (run) void runSearch(next, next.page);
    },
    [runSearch],
  );

  // Initial search once signed in, and back/forward (§2: restore the state and re-run).
  useEffect(() => {
    if (auth.status !== "signedIn") return;
    if (state.q && !viewRef.current.forState) void runSearch(state, state.page);
  }, [auth.status]);

  useEffect(() => {
    const onPop = () => {
      const next = parseState(window.location.search);
      setState(next);
      setDraft(next.q);
      setFieldError(null);
      if (next.q) void runSearch(next, next.page);
      else {
        abortRef.current?.abort();
        setView(idleView);
      }
    };
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, [runSearch]);

  const submit = () => {
    const q = draft.trim();
    if (!q || rateLimited) return;
    setDraft(q);
    commit({ ...state, q, page: 1 }, "push");
  };

  const update = (patch: Partial<SearchState>) => {
    const next = { ...state, ...patch, page: 1 };
    // A toggle/filter re-runs the current search right away if there is one (§5.1), using the
    // query that produced it; without a search it only updates the URL.
    commit(next, "replace", !!next.q);
  };

  const toggleRegex = () => update({ regex: !state.regex });
  const toggleCase = () => update({ caseSensitive: !state.caseSensitive });
  const setFilters = (f: Filters) => update({ repos: f.repos, langs: f.langs, path: f.path });

  const clear = () => {
    setDraft("");
    commit({ ...state, q: "", page: 1 }, "push");
    inputRef.current?.focus();
  };

  const doLoadMore = async () => {
    const v = viewRef.current;
    if (!v.forState || !v.hasMore || loadMore === "loading") return;
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setLoadMore("loading");
    try {
      const res = await search(v.forState, v.page + 1, ctrl.signal);
      if (ctrl.signal.aborted) return;
      const files = v.files.concat(res.results);
      setView({ ...v, files, stats: res.stats, hasMore: res.has_more, page: res.page });
      setLoadMore("idle");
      history.replaceState(null, "", toAppUrl({ ...v.forState, page: res.page }));
      setState((s) => ({ ...s, page: res.page }));
      const added = res.results.reduce((n, f) => n + f.match_count, 0);
      setAnnounce(`Loaded ${plural(added, "more match", "more matches")}`);
      const first = res.results[0];
      if (first) {
        // Groups merge across pages, so the new file is found by key, not by position (§6.4).
        const key = `${first.repo}:${first.path}`;
        requestAnimationFrame(() => {
          const h = [...document.querySelectorAll<HTMLElement>("[data-file-heading]")].find((el) => el.dataset.fileKey === key);
          h?.focus();
        });
      }
    } catch (e) {
      const err = e as ApiError;
      if (err.kind === "aborted") return;
      if (err.kind === "unauthenticated") setSession("expired");
      else if (err.kind === "forbidden") setSession("blocked");
      setLoadMore("error");
    }
  };

  const signOut = async () => {
    try {
      await logout();
    } catch {
      /* the session is gone either way for this tab; the API clears the cookie */
    }
    abortRef.current?.abort();
    history.replaceState(null, "", "/app/");
    setState(emptyState);
    setDraft("");
    setView(idleView);
    setAuth({ status: "signedOut", justSignedOut: true });
  };

  const toggleTheme = () => {
    const t = nextTheme(theme);
    applyTheme(t);
    setTheme(t);
  };

  const runExample = (e: Example) => {
    const next = { ...emptyState, ...e.state, page: 1 };
    setDraft(next.q);
    commit(next, "push");
  };

  // ---- keyboard shortcuts (§8) ----
  const groups = useMemo(() => groupByRepo(view.files), [view.files]);
  const isExpanded = (repo: string, i: number) => expandedOverride[repo] ?? !(groups.length > EXPANDED_GROUPS && i >= EXPANDED_GROUPS);
  const toggleGroup = (repo: string, i: number) => setExpandedOverride((c) => ({ ...c, [repo]: !isExpanded(repo, i) }));

  const shortcutsRef = useRef<(e: KeyboardEvent) => void>(() => {});
  shortcutsRef.current = (e: KeyboardEvent) => {
    if (auth.status !== "signedIn" || session) return;
    if (document.querySelector("[data-dialog-open]") || document.querySelector("[data-menu-open]")) return;
    if (e.altKey && !e.ctrlKey && !e.metaKey && (e.code === "KeyR" || e.code === "KeyC")) {
      e.preventDefault();
      if (e.code === "KeyR") toggleRegex();
      else toggleCase();
      return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      inputRef.current?.focus();
      inputRef.current?.select();
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey || isTyping(document.activeElement)) return;
    const headings = [...document.querySelectorAll<HTMLElement>("[data-file-heading]")].filter((h) => h.offsetParent !== null || !h.closest("[hidden]"));
    const active = document.activeElement as HTMLElement | null;
    const scroll = (el: HTMLElement | undefined) => {
      if (!el) return;
      el.focus();
      const smooth = !window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
      el.scrollIntoView?.({ block: "nearest", behavior: smooth ? "smooth" : "auto" });
    };
    switch (e.key) {
      case "/":
        e.preventDefault();
        inputRef.current?.focus();
        inputRef.current?.select();
        return;
      case "?":
        e.preventDefault();
        setHelp(true);
        return;
      case "t":
        toggleTheme();
        return;
      case "m":
        void doLoadMore();
        return;
      case "j":
      case "k": {
        e.preventDefault();
        const cur = headings.findIndex((h) => h === active || h.contains(active));
        const next = e.key === "j" ? cur + 1 : cur < 0 ? headings.length - 1 : cur - 1;
        scroll(headings[Math.max(0, Math.min(next, headings.length - 1))]);
        return;
      }
      case "J":
      case "K": {
        e.preventDefault();
        const toggles = [...document.querySelectorAll<HTMLElement>("[data-group-toggle]")];
        const cur = toggles.findIndex((t) => t.closest("section")?.contains(active));
        const next = e.key === "J" ? cur + 1 : cur < 0 ? toggles.length - 1 : cur - 1;
        scroll(toggles[Math.max(0, Math.min(next, toggles.length - 1))]);
        return;
      }
      case "o":
      case "Enter": {
        const h = active?.matches("[data-file-heading]") ? active : null;
        if (h?.dataset.url) {
          e.preventDefault();
          window.open(h.dataset.url, "_blank", "noopener,noreferrer");
        }
        return;
      }
      case "e": {
        const section = active?.closest<HTMLElement>("[data-repo]");
        const repo = section?.dataset.repo;
        if (repo) {
          const i = groups.findIndex((g) => g.repo === repo);
          toggleGroup(repo, i);
          section.querySelector<HTMLElement>("[data-group-toggle]")?.focus();
        }
        return;
      }
    }
  };

  useEffect(() => {
    const h = (e: KeyboardEvent) => shortcutsRef.current(e);
    document.addEventListener("keydown", h);
    return () => document.removeEventListener("keydown", h);
  }, []);

  // ---- render ----
  const header = (
    <AppHeader
      user={auth.status === "signedIn" ? auth.user : null}
      theme={theme}
      onToggleTheme={toggleTheme}
      onHelp={auth.status === "signedIn" ? () => setHelp(true) : undefined}
      onSignOut={signOut}
      onHome={auth.status === "signedIn" ? () => { setDraft(""); commit({ ...emptyState }, "push"); inputRef.current?.focus(); } : undefined}
    />
  );

  if (auth.status !== "signedIn") {
    return (
      <>
        {header}
        <main id="app-main" class="page page--narrow">
          {auth.status === "loading" && (
            <p class="center muted" role="status">
              <Spinner /> Loading…
            </p>
          )}
          {auth.status === "unavailable" && (
            <ErrorCard title="Search is unavailable right now" onRetry={loadMe}>
              <p>We couldn't reach GitLab Code Search or GitLab. Try again in a moment.</p>
            </ErrorCard>
          )}
          {auth.status === "signedOut" && (
            <SignInPanel returnTo={toAppUrl(state)} query={state.q || undefined} errorCode={loginError} signedOut={auth.justSignedOut} />
          )}
        </main>
      </>
    );
  }

  const loadedMatches = view.files.reduce((n, f) => n + f.match_count, 0);
  const shown = view.forState;
  const hasResults = view.files.length > 0 && !!view.stats;
  const loading = view.status === "loading";

  let body;
  if (!state.q) {
    body = <EmptyState onExample={runExample} onHelp={() => setHelp(true)} />;
  } else if (loading && !hasResults) {
    body = showLoading ? <SkeletonResults slow={slow} onCancel={cancelSearch} /> : null;
  } else if (view.status === "error" && view.error) {
    const err = view.error;
    const retry = () => void runSearch(state, 1);
    if (err.kind === "timeout") {
      body = (
        <ErrorCard title="The search timed out" onRetry={retry}>
          <p>The search timed out, so results may be incomplete. Try a more specific query or add filters.</p>
        </ErrorCard>
      );
    } else if (err.kind === "offline" || !online) {
      body = (
        <ErrorCard title="Search is unavailable right now" onRetry={retry} retryDisabled={!online}>
          <p>You appear to be offline. Check your connection.</p>
        </ErrorCard>
      );
    } else {
      body = (
        <ErrorCard title="Search is unavailable right now" onRetry={retry}>
          <p>
            Something went wrong on our side{err.ref ? <> (error <code>{err.ref}</code>)</> : null}. Try again in a moment.
          </p>
        </ErrorCard>
      );
    }
  } else if (view.status === "cancelled") {
    body = (
      <div class="card">
        <p>
          Search cancelled.{" "}
          <button type="button" class="link-btn" onClick={() => void runSearch(state, 1)}>
            Search again
          </button>
        </p>
      </div>
    );
  } else if (hasResults && shown) {
    body = (
      <div class={loading && showLoading ? "results results--dimmed" : "results"} aria-busy={loading}>
        <ResultSummary stats={view.stats!} repos={view.hasMore ? null : groups.length} />
        {loading && slow && <SlowNote onCancel={cancelSearch} />}
        {view.stats!.truncated && (
          <Alert variant="warning">Showing the first {view.stats!.matches.toLocaleString("en")} matches. Narrow your search with filters to see more.</Alert>
        )}
        {groups.map((g, i) => (
          <RepoGroup key={g.repo} group={g} expanded={isExpanded(g.repo, i)} onToggle={() => toggleGroup(g.repo, i)} />
        ))}
        <LoadMore status={loadMore} hasMore={view.hasMore} stats={view.stats!} loadedMatches={loadedMatches} loadedFiles={view.files.length} onLoadMore={doLoadMore} />
      </div>
    );
  } else if (view.status === "done" && shown) {
    body = (
      <NoResults
        state={shown}
        onLiteral={() => update({ regex: false })}
        onCaseOff={() => update({ caseSensitive: false })}
        onClearFilters={() => update({ repos: [], langs: [], path: "" })}
      />
    );
  } else {
    body = null;
  }

  const filters: Filters = { repos: state.repos, langs: state.langs, path: state.path };
  const knownRepos = [...new Set([...groups.map((g) => g.repo), ...state.repos])];
  const returnTo = currentAppUrl();

  return (
    <>
      <a class="skip-link" href="#results">
        Skip to results
      </a>
      {header}
      <main id="app-main" class="page">
        <h1 class="sr-only">Code search</h1>
        <div class="toolbar">
          <SearchForm
            inputRef={inputRef}
            value={draft}
            regex={state.regex}
            caseSensitive={state.caseSensitive}
            error={fieldError}
            disabled={rateLimited}
            onInput={(v) => {
              setDraft(v);
              if (fieldError) setFieldError(null);
            }}
            onSubmit={submit}
            onClear={clear}
            onToggleRegex={toggleRegex}
            onToggleCase={toggleCase}
            onSearchAsLiteral={() => {
              setDraft(draft.trim());
              commit({ ...state, q: draft.trim() || state.q, regex: false, page: 1 }, "replace");
            }}
          />
          <FilterBar filters={filters} knownRepos={knownRepos} onChange={setFilters} />
          {rateLimited && <Alert variant="warning">You're searching very fast. Please wait a few seconds and try again.</Alert>}
        </div>
        <section id="results" class="results-area" aria-label="Search results" tabIndex={-1}>
          {body}
        </section>
        <p class="sr-only" aria-live="polite" aria-atomic="true">
          {announce}
        </p>
      </main>
      <footer id="app-footer" class="app-footer">
        <PermissionNote />
        <a href="/">About GitLab Code Search</a>
      </footer>
      {help && <HelpDrawer onClose={() => setHelp(false)} />}
      {session && <SessionDialog kind={session} returnTo={returnTo} />}
    </>
  );
}
