// Search states (GIT-7 spec §4.2, §6.6): empty, no results, errors, skeletons, slow.
import type { SearchState } from "../lib/urlState";
import { activeFilterCount } from "../lib/urlState";
import { Alert } from "./Alert";
import { LockIcon } from "./icons";

export interface Example {
  label: string;
  hint?: string;
  state: Partial<SearchState>;
}

// Only syntax the API supports (docs/openapi.yaml): literal text, RE2 with the regex toggle,
// and filters as chips. No inline operators.
export const EXAMPLES: Example[] = [
  { label: "func main", state: { q: "func main" } },
  { label: "TODO\\(.*\\)", hint: "regex", state: { q: "TODO\\(.*\\)", regex: true } },
  { label: "import", hint: "lang: Python", state: { q: "import", langs: ["Python"] } },
  { label: "README", hint: "path: docs/", state: { q: "README", path: "docs/" } },
];

export function EmptyState({ onExample, onHelp }: { onExample: (e: Example) => void; onHelp: () => void }) {
  return (
    <div class="empty">
      <h2 class="empty__title">Search code across your GitLab projects</h2>
      <p class="empty__try">
        <span class="muted">Try:</span>
        {EXAMPLES.map((e) => (
          <button type="button" class="example" key={e.label} onClick={() => onExample(e)}>
            <code>{e.label}</code>
            {e.hint && <span class="muted"> ({e.hint})</span>}
          </button>
        ))}
      </p>
      <p>
        <button type="button" class="link-btn" onClick={onHelp}>
          Query syntax help (?)
        </button>
        <span class="muted"> · Press / to focus the search box.</span>
      </p>
    </div>
  );
}

interface NoResultsProps {
  state: SearchState;
  onLiteral: () => void;
  onCaseOff: () => void;
  onClearFilters: () => void;
}

export function NoResults({ state, onLiteral, onCaseOff, onClearFilters }: NoResultsProps) {
  return (
    <div class="card no-results">
      <h2 class="card__title">
        No results for “<code>{state.q}</code>”
      </h2>
      <ul class="tips">
        <li>Check the spelling.</li>
        {state.regex && (
          <li>
            Regex mode is on. Special characters like <code>(</code> <code>.</code> <code>*</code> have meaning.{" "}
            <button type="button" class="link-btn" onClick={onLiteral}>
              Switch to literal
            </button>
          </li>
        )}
        {state.caseSensitive && (
          <li>
            Match case is on.{" "}
            <button type="button" class="link-btn" onClick={onCaseOff}>
              Turn it off
            </button>
          </li>
        )}
        {activeFilterCount(state) > 0 && (
          <li>
            Filters narrow the search.{" "}
            <button type="button" class="link-btn" onClick={onClearFilters}>
              Clear all filters
            </button>
          </li>
        )}
        <li>
          You only see code you can read in GitLab. If you expect results from a project, check that you have access to it in GitLab.
        </li>
      </ul>
    </div>
  );
}

export function ErrorCard({ title, children, onRetry, retryDisabled }: { title: string; children: preact.ComponentChildren; onRetry?: () => void; retryDisabled?: boolean }) {
  return (
    <Alert
      variant="danger"
      title={title}
      actions={
        onRetry && (
          <button type="button" class="btn btn--secondary" onClick={onRetry} disabled={retryDisabled}>
            Retry
          </button>
        )
      }
    >
      {children}
    </Alert>
  );
}

export function SkeletonResults({ slow, onCancel }: { slow: boolean; onCancel: () => void }) {
  return (
    <div class="skeletons">
      <p class="sr-only" role="status">
        Searching…
      </p>
      {[0, 1, 2].map((i) => (
        <div class="skeleton" key={i} aria-hidden="true">
          <div class="skeleton__line skeleton__line--title" />
          <div class="skeleton__line" />
          <div class="skeleton__line skeleton__line--short" />
        </div>
      ))}
      {slow && <SlowNote onCancel={onCancel} />}
    </div>
  );
}

export function SlowNote({ onCancel }: { onCancel: () => void }) {
  return (
    <div class="slow" role="status">
      <span>Still searching… Large regex searches can take longer.</span>
      <button type="button" class="btn btn--secondary" onClick={onCancel}>
        Cancel
      </button>
    </div>
  );
}

export function PermissionNote() {
  return (
    <p class="perm-note">
      <LockIcon /> You only see code you can read in GitLab.
    </p>
  );
}
