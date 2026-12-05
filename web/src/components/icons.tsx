// Inline SVG icons (no icon fonts, no external assets). All decorative: aria-hidden.
import type { JSX } from "preact";

type P = { size?: number };
const base = (size: number, children: JSX.Element | JSX.Element[]) => (
  <svg
    viewBox="0 0 24 24"
    width={size}
    height={size}
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    focusable="false"
  >
    {children}
  </svg>
);

/** shared/logo.svg (GIT-7 §10.7), inlined. */
export const Logo = ({ size = 24 }: P) =>
  base(size, [
    <circle cx="10" cy="10" r="7" />,
    <path d="M15.2 15.2 21 21" />,
    <path d="M8 7.5 5.5 10 8 12.5" />,
    <path d="M12 7.5 14.5 10 12 12.5" />,
  ]);
export const SearchIcon = ({ size = 18 }: P) => base(size, [<circle cx="11" cy="11" r="7" />, <path d="m20 20-3.5-3.5" />]);
export const CloseIcon = ({ size = 16 }: P) => base(size, [<path d="M18 6 6 18" />, <path d="m6 6 12 12" />]);
export const ExternalIcon = ({ size = 14 }: P) =>
  base(size, [<path d="M14 4h6v6" />, <path d="M20 4 10 14" />, <path d="M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" />]);
export const LockIcon = ({ size = 14 }: P) =>
  base(size, [<rect x="5" y="11" width="14" height="10" rx="2" />, <path d="M8 11V7a4 4 0 0 1 8 0v4" />]);
export const ChevronIcon = ({ size = 16 }: P) => base(size, <path d="m9 6 6 6-6 6" />);
export const HelpIcon = ({ size = 18 }: P) =>
  base(size, [<circle cx="12" cy="12" r="9" />, <path d="M9.5 9a2.5 2.5 0 1 1 3.5 2.3c-.6.3-1 .9-1 1.6V14" />, <path d="M12 17.5h.01" />]);
export const SunIcon = ({ size = 18 }: P) =>
  base(size, [<circle cx="12" cy="12" r="4" />, <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />]);
export const MoonIcon = ({ size = 18 }: P) => base(size, <path d="M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5Z" />);
export const SystemIcon = ({ size = 18 }: P) => base(size, [<circle cx="12" cy="12" r="9" />, <path d="M12 3a9 9 0 0 1 0 18Z" fill="currentColor" />]);
export const FilterIcon = ({ size = 18 }: P) => base(size, <path d="M3 5h18l-7 8v6l-4-2v-4Z" />);
export const AlertIcon = ({ size = 18 }: P) =>
  base(size, [<path d="M12 3 2 20h20Z" />, <path d="M12 10v4" />, <path d="M12 17.5h.01" />]);
export const InfoIcon = ({ size = 18 }: P) => base(size, [<circle cx="12" cy="12" r="9" />, <path d="M12 11v6" />, <path d="M12 7.5h.01" />]);
/** GitLab mark, monochrome currentColor, only inside "Sign in with GitLab" (§10.7). */
export const GitLabIcon = ({ size = 18 }: P) => (
  <svg viewBox="0 0 24 24" width={size} height={size} aria-hidden="true" focusable="false">
    <path fill="currentColor" d="m12 21.4 3.7-11.3H8.3L12 21.4Zm0 0L8.3 10.1H3.1L12 21.4Zm-8.9-11.3-1.1 3.5c-.1.3 0 .7.3.9l9.7 7-8.9-11.4Zm0 0h5.2L6.1 3.3c-.1-.4-.6-.4-.7 0l-2.3 6.8Zm8.9 11.3 3.7-11.3h5.2L12 21.4Zm8.9-11.3 1.1 3.5c.1.3 0 .7-.3.9l-9.7 7 8.9-11.4Zm0 0h-5.2l2.2-6.8c.1-.4.6-.4.7 0l2.3 6.8Z" />
  </svg>
);
export const Spinner = () => <span class="spinner" aria-hidden="true" />;
