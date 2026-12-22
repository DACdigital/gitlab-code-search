// Types for shared/csp.mjs (imported by web/vite.config.ts).
export function caddyfilePath(site: "web" | "landing"): string;
export function siteHeaders(site: "web" | "landing"): Record<string, string>;
export function inlineScriptHashes(html: string): string[];
export function checkHtml(site: "web" | "landing", html: string, file?: string): string[];
