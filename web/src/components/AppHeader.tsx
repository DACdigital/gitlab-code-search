// AppHeader (GIT-7 spec §3.5, §10.7, §11): logo + wordmark, help, theme toggle, user menu.
import { useEffect, useRef, useState } from "preact/hooks";
import type { User } from "../lib/api";
import type { ThemeMode } from "../lib/theme";
import { ExternalIcon, HelpIcon, Logo, MoonIcon, SunIcon, SystemIcon } from "./icons";

interface Props {
  user: User | null;
  theme: ThemeMode;
  onToggleTheme: () => void;
  onHelp?: () => void;
  onSignOut?: () => void;
  onHome?: () => void;
}

export function ThemeToggle({ theme, onToggle }: { theme: ThemeMode; onToggle: () => void }) {
  const Icon = theme === "light" ? SunIcon : theme === "dark" ? MoonIcon : SystemIcon;
  return (
    <button type="button" class="icon-btn" aria-label={`Theme: ${theme}`} title={`Theme: ${theme} (t)`} onClick={onToggle}>
      <Icon />
    </button>
  );
}

function initials(user: User): string {
  const src = (user.name || user.username || "?").trim();
  const parts = src.split(/\s+/).filter(Boolean);
  return ((parts[0]?.[0] ?? "") + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase() || "?";
}

export function Avatar({ user }: { user: User }) {
  const [broken, setBroken] = useState(false);
  if (user.avatar_url && !broken && isSameOrigin(user.avatar_url)) {
    return <img class="avatar" src={user.avatar_url} alt="" width={32} height={32} onError={() => setBroken(true)} />;
  }
  return (
    <span class="avatar avatar--initials" aria-hidden="true">
      {initials(user)}
    </span>
  );
}

// GIT-7 §13: no requests to any host but the app origin (GitLab only on link click). GitLab
// avatar URLs point at GitLab or Gravatar, so only a same-origin avatar is loaded; otherwise
// the initials fallback is shown.
function isSameOrigin(url: string): boolean {
  try {
    return new URL(url, location.href).origin === location.origin;
  } catch {
    return false;
  }
}

function UserMenu({ user, onSignOut }: { user: User; onSignOut?: () => void }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    menu.current?.querySelector<HTMLElement>("[role=menuitem]")?.focus();
    const onDoc = (e: MouseEvent) => {
      if (!menu.current?.contains(e.target as Node) && !btn.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, [open]);

  function close(focusButton = true) {
    setOpen(false);
    if (focusButton) btn.current?.focus();
  }

  function onKeyDown(e: KeyboardEvent) {
    const items = [...(menu.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? [])];
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      items[(i + 1) % items.length]?.focus();
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      items[(i - 1 + items.length) % items.length]?.focus();
    } else if (e.key === "Home") {
      e.preventDefault();
      items[0]?.focus();
    } else if (e.key === "End") {
      e.preventDefault();
      items[items.length - 1]?.focus();
    } else if (e.key === "Tab") {
      close(false);
    }
  }

  return (
    <div class="user-menu" data-menu-open={open ? "" : undefined}>
      <button
        ref={btn}
        type="button"
        class="user-menu__button"
        aria-expanded={open}
        aria-controls="user-menu-list"
        onClick={() => setOpen(!open)}
      >
        <Avatar user={user} />
        <span class="user-menu__name">{user.name || user.username}</span>
        <span class="sr-only">, account menu</span>
        <span class="user-menu__caret" aria-hidden="true">▾</span>
      </button>
      {open && (
        <div ref={menu} id="user-menu-list" class="menu" role="menu" aria-label="Account" onKeyDown={onKeyDown}>
          <div class="menu__who">
            <strong>{user.name}</strong>
            <span>@{user.username}</span>
          </div>
          {user.web_url && (
            <a role="menuitem" class="menu__item" href={new URL(user.web_url).origin} target="_blank" rel="noopener noreferrer">
              Open GitLab <ExternalIcon />
              <span class="sr-only"> (opens GitLab in a new tab)</span>
            </a>
          )}
          <button
            role="menuitem"
            type="button"
            class="menu__item"
            onClick={() => {
              setOpen(false);
              onSignOut?.();
            }}
          >
            Sign out
          </button>
        </div>
      )}
    </div>
  );
}

export function AppHeader({ user, theme, onToggleTheme, onHelp, onSignOut, onHome }: Props) {
  return (
    <header id="app-header" class="app-header">
      <div class="app-header__inner">
        <a
          class="brand"
          href="/app/"
          onClick={(e) => {
            if (onHome && !e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) {
              e.preventDefault();
              onHome();
            }
          }}
        >
          <span class="brand__mark">
            <Logo />
          </span>
          <span class="brand__word">GitLab Code Search</span>
        </a>
        <div class="app-header__actions">
          {onHelp && (
            <button type="button" class="icon-btn" aria-label="Search help" title="Search help (?)" onClick={onHelp} data-help-trigger>
              <HelpIcon />
            </button>
          )}
          <ThemeToggle theme={theme} onToggle={onToggleTheme} />
          {user && <UserMenu user={user} onSignOut={onSignOut} />}
        </div>
      </div>
    </header>
  );
}
