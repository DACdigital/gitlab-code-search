// Content-Security-Policy helpers shared by the web and landing builds and their browser checks.
// The response headers of the static images live in deploy/docker/caddy/<site>.Caddyfile (the only
// copy of the policy). The builds call checkHtml() so an inline script whose sha256 is not in the
// policy, or an inline style the policy would block, fails the build instead of the browser.
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const repo = join(dirname(fileURLToPath(import.meta.url)), "..");

/** Path of the Caddyfile baked into the static image of `site` ("web" or "landing"). */
export function caddyfilePath(site) {
  return join(repo, "deploy", "docker", "caddy", `${site}.Caddyfile`);
}

/** Response headers set by the first `header {` block of the site's Caddyfile: { name: value }. */
export function siteHeaders(site) {
  const text = readFileSync(caddyfilePath(site), "utf8");
  const block = text.match(/^\s*header\s*\{\n([\s\S]*?)^\s*\}/m);
  if (!block) throw new Error(`${caddyfilePath(site)}: no header { } block`);
  const headers = {};
  for (const raw of block[1].split("\n")) {
    const line = raw.trim();
    if (!line || line.startsWith("#") || line.startsWith("-")) continue;
    const m = line.match(/^([A-Za-z-]+)\s+(?:"([^"]*)"|(\S+))$/);
    if (!m) throw new Error(`${caddyfilePath(site)}: cannot parse header line: ${line}`);
    headers[m[1]] = m[2] ?? m[3];
  }
  if (!headers["Content-Security-Policy"]) throw new Error(`${caddyfilePath(site)}: no Content-Security-Policy`);
  return headers;
}

/** 'sha256-...' source of every inline <script> (no src attribute) in an HTML document. */
export function inlineScriptHashes(html) {
  return [...html.matchAll(/<script\b(?![^>]*\bsrc=)[^>]*>([\s\S]*?)<\/script>/gi)]
    .map((m) => `'sha256-${createHash("sha256").update(m[1], "utf8").digest("base64")}'`);
}

/** Problems that would make the site's policy block part of this HTML document. */
export function checkHtml(site, html, file = "index.html") {
  const csp = siteHeaders(site)["Content-Security-Policy"];
  const scriptSrc = (csp.match(/(?:^|;)\s*script-src\s+([^;]*)/) || [])[1]?.split(/\s+/) ?? [];
  const errors = [];
  for (const h of inlineScriptHashes(html)) {
    if (!scriptSrc.includes(h)) {
      errors.push(`${file}: inline script ${h} is not in script-src of ${caddyfilePath(site)}; add it (and drop stale hashes)`);
    }
  }
  if (/<style\b/i.test(html)) errors.push(`${file}: inline <style> is blocked by the CSP (style-src 'self'); use a stylesheet`);
  if (/<[^>]+\sstyle\s*=/i.test(html)) errors.push(`${file}: style="" attribute is blocked by the CSP (style-src 'self'); use a class`);
  if (/<[^>]+\son[a-z]+\s*=/i.test(html)) errors.push(`${file}: inline event handler is blocked by the CSP; use addEventListener`);
  return errors;
}
