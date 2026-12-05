// SearchForm (GIT-7 spec §5.1–5.2): input, clear, regex/case toggles, submit, inline error slot.
import type { Ref } from "preact";
import { MAX_QUERY_LENGTH } from "../lib/urlState";
import { altKey } from "../lib/format";
import { CloseIcon, SearchIcon } from "./icons";

export interface FieldError {
  message: string;
  regex: boolean;
}

interface Props {
  inputRef: Ref<HTMLInputElement>;
  value: string;
  regex: boolean;
  caseSensitive: boolean;
  error: FieldError | null;
  disabled?: boolean;
  onInput: (v: string) => void;
  onSubmit: () => void;
  onClear: () => void;
  onToggleRegex: () => void;
  onToggleCase: () => void;
  onSearchAsLiteral: () => void;
}

export function SearchForm(p: Props) {
  const tooLong = p.value.length > MAX_QUERY_LENGTH;
  const describedBy = [p.error ? "search-error" : "", tooLong ? "search-too-long" : ""].filter(Boolean).join(" ") || undefined;
  return (
    <form
      role="search"
      class="search-form"
      aria-label="Code search"
      onSubmit={(e) => {
        e.preventDefault();
        if (!tooLong) p.onSubmit();
      }}
    >
      <div class="search-form__row">
        <div class={`search-box${p.error ? " search-box--invalid" : ""}`}>
          <label for="search-input" class="sr-only">
            Search code
          </label>
          <span class="search-box__icon">
            <SearchIcon />
          </span>
          {p.regex && (
            <span class="search-box__badge" aria-hidden="true">
              regex
            </span>
          )}
          <input
            ref={p.inputRef}
            id="search-input"
            type="search"
            class="search-box__input"
            placeholder="Search code…"
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            value={p.value}
            aria-invalid={p.error ? "true" : undefined}
            aria-describedby={describedBy}
            onInput={(e) => p.onInput((e.target as HTMLInputElement).value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                if (p.value) p.onClear();
                else (e.target as HTMLInputElement).blur();
              }
            }}
          />
          {p.value && (
            <button type="button" class="search-box__clear" aria-label="Clear search" onClick={p.onClear}>
              <CloseIcon />
            </button>
          )}
        </div>
        <div class="search-form__toggles">
          <button
            type="button"
            class="toggle"
            aria-pressed={p.regex}
            aria-label="Regular expression"
            title={`Use regular expression (${altKey()}R)`}
            onClick={p.onToggleRegex}
          >
            <span aria-hidden="true">.*</span>
          </button>
          <button
            type="button"
            class="toggle"
            aria-pressed={p.caseSensitive}
            aria-label="Match case"
            title={`Match case (${altKey()}C)`}
            onClick={p.onToggleCase}
          >
            <span aria-hidden="true">Aa</span>
          </button>
          <button type="submit" class="btn btn--primary search-form__submit" aria-label="Search" disabled={p.disabled}>
            <span class="search-form__submit-icon">
              <SearchIcon />
            </span>
            <span class="search-form__submit-label">Search</span>
          </button>
        </div>
      </div>
      {tooLong && (
        <p id="search-too-long" class="field-error">
          Queries are limited to 1000 characters.
        </p>
      )}
      {p.error && (
        <div id="search-error" class="field-error" role="alert">
          <p>{p.error.regex ? `Invalid regular expression: ${p.error.message}` : p.error.message}</p>
          {p.error.regex && (
            <button type="button" class="link-btn" onClick={p.onSearchAsLiteral}>
              Search as literal text instead
            </button>
          )}
        </div>
      )}
    </form>
  );
}
