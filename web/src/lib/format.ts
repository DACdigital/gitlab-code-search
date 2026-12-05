// Number formatting and plurals (GIT-7 spec §12: Intl.NumberFormat("en"), correct plurals).
const nf = new Intl.NumberFormat("en");

export function num(n: number): string {
  return nf.format(n);
}

/** "1 match", "2 matches", "1,000 files". */
export function plural(n: number, one: string, many: string): string {
  return `${num(n)} ${n === 1 ? one : many}`;
}

export function matches(n: number, capped = false): string {
  return capped ? `${num(n)}+ matches` : plural(n, "match", "matches");
}

export function seconds(ms: number): string {
  return `${(ms / 1000).toFixed(2)} s`;
}

/** Middle truncation of a file path: "internal/…/parse.go" (§6.2). */
export function middleTruncate(path: string, max = 60): string {
  if (path.length <= max) return path;
  const parts = path.split("/");
  const file = parts.pop() ?? "";
  if (file.length + 4 >= max) return `…${path.slice(-(max - 1))}`;
  let head = "";
  for (const p of parts) {
    if ((head + p + "/").length + file.length + 2 > max) break;
    head += p + "/";
  }
  return `${head}…/${file}`;
}

export function isMac(): boolean {
  return typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
}

/** Display name of the Alt key (⌥ on macOS, display only, §8). */
export function altKey(): string {
  return isMac() ? "⌥" : "Alt+";
}
