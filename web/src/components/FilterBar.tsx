// FilterBar (GIT-7 spec §5.3): Repo and Language comboboxes (ARIA 1.2, multi-select), Path field,
// removable chips and "Clear all". Mobile: the same controls in a bottom sheet (FilterSheet).
//
// The API has no repo typeahead or facets yet (docs/openapi.yaml), so repo suggestions are the
// repositories seen in the current results (all readable by definition), and any typed
// `group/project` can be added. Languages come from a static list of Zoekt language names.
import { useRef, useState } from "preact/hooks";
import { LANGUAGES } from "../lib/languages";
import { MAX_FILTER_VALUES } from "../lib/urlState";
import { CloseIcon, FilterIcon } from "./icons";
import { Modal } from "./Modal";

export interface Filters {
  repos: string[];
  langs: string[];
  path: string;
}

interface ComboProps {
  id: string;
  label: string;
  placeholder: string;
  options: string[];
  selected: string[];
  allowCustom: boolean;
  emptyText: (q: string) => string;
  onAdd: (v: string) => void;
}

export function Combobox({ id, label, placeholder, options, selected, allowCustom, emptyText, onAdd }: ComboProps) {
  const [text, setText] = useState("");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const inputRef = useRef<HTMLInputElement>(null);
  const needle = text.trim().toLowerCase();
  const filtered = options.filter((o) => !selected.includes(o) && o.toLowerCase().includes(needle)).slice(0, 50);
  const custom = allowCustom && needle && !options.some((o) => o.toLowerCase() === needle) && !selected.includes(text.trim()) ? text.trim() : null;
  const items = custom ? [...filtered, custom] : filtered;
  const full = selected.length >= MAX_FILTER_VALUES;
  const listId = `${id}-listbox`;

  function choose(v: string) {
    onAdd(v);
    setText("");
    setActive(-1);
    setOpen(false);
    inputRef.current?.focus();
  }

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setOpen(true);
      setActive((a) => Math.min(a + 1, items.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((a) => Math.max(a - 1, 0));
    } else if (e.key === "Enter") {
      if (!open && !text) return;
      e.preventDefault();
      const v = active >= 0 ? items[active] : items.length === 1 ? items[0] : custom;
      if (v) choose(v);
    } else if (e.key === "Escape") {
      if (open) {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        setActive(-1);
      }
    }
  }

  return (
    <div class="combo">
      <label for={id} class="combo__label">
        {label}
      </label>
      <div class="combo__field">
        <input
          ref={inputRef}
          id={id}
          type="text"
          role="combobox"
          class="input"
          aria-autocomplete="list"
          aria-expanded={open}
          aria-controls={listId}
          aria-activedescendant={open && active >= 0 ? `${id}-opt-${active}` : undefined}
          placeholder={full ? `Up to ${MAX_FILTER_VALUES} values` : placeholder}
          disabled={full}
          value={text}
          autocomplete="off"
          spellcheck={false}
          onInput={(e) => {
            setText((e.target as HTMLInputElement).value);
            setOpen(true);
            setActive(-1);
          }}
          onFocus={() => setOpen(true)}
          onBlur={() => setTimeout(() => setOpen(false), 120)}
          onKeyDown={onKeyDown}
        />
        {open && (
          <ul id={listId} role="listbox" class="listbox" aria-label={label} aria-multiselectable="true">
            {items.length === 0 && (
              <li class="listbox__empty" role="option" aria-disabled="true" aria-selected="false">
                {needle ? emptyText(text.trim()) : "Type to filter"}
              </li>
            )}
            {items.map((o, i) => (
              <li
                key={o}
                id={`${id}-opt-${i}`}
                role="option"
                aria-selected="false"
                class={`listbox__option${i === active ? " listbox__option--active" : ""}`}
                onMouseDown={(e) => {
                  e.preventDefault();
                  choose(o);
                }}
              >
                {o === custom ? `Add “${o}”` : o}
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

export function PathField({ value, onApply, id = "filter-path" }: { value: string; onApply: (v: string) => void; id?: string }) {
  const [text, setText] = useState(value);
  return (
    <div class="combo">
      <label for={id} class="combo__label">
        Path
      </label>
      <input
        id={id}
        type="text"
        class="input"
        placeholder="e.g. src/ (Enter)"
        value={text}
        spellcheck={false}
        autocomplete="off"
        onInput={(e) => setText((e.target as HTMLInputElement).value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            onApply(text.trim());
            setText("");
          }
        }}
        onBlur={() => {
          if (text.trim() && text.trim() !== value) {
            onApply(text.trim());
            setText("");
          }
        }}
      />
    </div>
  );
}

interface ControlsProps {
  filters: Filters;
  knownRepos: string[];
  onChange: (f: Filters) => void;
  idPrefix?: string;
}

export function FilterControls({ filters, knownRepos, onChange, idPrefix = "filter" }: ControlsProps) {
  return (
    <div class="filter-controls">
      <Combobox
        id={`${idPrefix}-repo`}
        label="Repository"
        placeholder="group/project"
        options={knownRepos}
        selected={filters.repos}
        allowCustom
        emptyText={(q) => `No repositories you can read match “${q}”.`}
        onAdd={(v) => onChange({ ...filters, repos: [...filters.repos, v] })}
      />
      <Combobox
        id={`${idPrefix}-lang`}
        label="Language"
        placeholder="e.g. Go"
        options={LANGUAGES}
        selected={filters.langs}
        allowCustom
        emptyText={(q) => `No language matches “${q}”.`}
        onAdd={(v) => onChange({ ...filters, langs: [...filters.langs, v] })}
      />
      <PathField id={`${idPrefix}-path`} value={filters.path} onApply={(v) => onChange({ ...filters, path: v })} />
    </div>
  );
}

export function FilterChips({ filters, onChange }: { filters: Filters; onChange: (f: Filters) => void }) {
  const chips: { key: string; label: string; remove: () => Filters }[] = [
    ...filters.repos.map((r) => ({ key: `repo:${r}`, label: `repo:${r}`, remove: () => ({ ...filters, repos: filters.repos.filter((x) => x !== r) }) })),
    ...filters.langs.map((l) => ({ key: `lang:${l}`, label: `lang:${l}`, remove: () => ({ ...filters, langs: filters.langs.filter((x) => x !== l) }) })),
    ...(filters.path ? [{ key: "path", label: `path:${filters.path}`, remove: () => ({ ...filters, path: "" }) }] : []),
  ];
  if (chips.length === 0) return null;
  return (
    <div class="chips">
      <ul class="chips__list" aria-label="Active filters">
        {chips.map((c) => {
          const [kind, ...rest] = c.label.split(":");
          return (
            <li key={c.key} class="chip">
              <span class="chip__label">{c.label}</span>
              <button type="button" class="chip__remove" aria-label={`Remove filter ${kind} ${rest.join(":")}`} onClick={() => onChange(c.remove())}>
                <CloseIcon size={14} />
              </button>
            </li>
          );
        })}
      </ul>
      <button type="button" class="link-btn" onClick={() => onChange({ repos: [], langs: [], path: "" })}>
        Clear all
      </button>
    </div>
  );
}

export function FilterSheet({ filters, knownRepos, onApply, onClose }: { filters: Filters; knownRepos: string[]; onApply: (f: Filters) => void; onClose: () => void }) {
  const [draft, setDraft] = useState<Filters>(filters);
  return (
    <Modal labelledBy="filter-sheet-title" onClose={onClose} variant="sheet">
      <h2 id="filter-sheet-title" class="dialog__title">
        Filters
      </h2>
      <FilterControls filters={draft} knownRepos={knownRepos} onChange={setDraft} idPrefix="sheet" />
      <FilterChips filters={draft} onChange={setDraft} />
      <div class="dialog__actions">
        <button type="button" class="btn btn--secondary" onClick={() => setDraft({ repos: [], langs: [], path: "" })}>
          Clear
        </button>
        <button
          type="button"
          class="btn btn--primary"
          onClick={() => {
            onApply(draft);
            onClose();
          }}
        >
          Apply
        </button>
      </div>
    </Modal>
  );
}

export function FilterBar({ filters, knownRepos, onChange }: { filters: Filters; knownRepos: string[]; onChange: (f: Filters) => void }) {
  const [sheet, setSheet] = useState(false);
  const n = filters.repos.length + filters.langs.length + (filters.path ? 1 : 0);
  return (
    <div class="filter-bar">
      <div class="filter-bar__inline">
        <FilterControls filters={filters} knownRepos={knownRepos} onChange={onChange} />
      </div>
      <button type="button" class="btn btn--secondary filter-bar__sheet-btn" onClick={() => setSheet(true)}>
        <FilterIcon /> Filters{n ? ` (${n})` : ""}
      </button>
      <FilterChips filters={filters} onChange={onChange} />
      {sheet && <FilterSheet filters={filters} knownRepos={knownRepos} onApply={onChange} onClose={() => setSheet(false)} />}
    </div>
  );
}
