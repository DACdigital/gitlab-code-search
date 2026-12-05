// GIT-18: fail if any secret value (fixture passwords and PATs, the admin PAT, the hook secret)
// appears in the report directory, including inside zip archives (trace files). Values are never printed.
// Usage: node scan-report.mjs <report dir>
import { inflateRawSync } from "node:zlib";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

const dir = process.argv[2];
const needles = [];
try {
  for (const u of Object.values(JSON.parse(readFileSync(process.env.E2E_USERS_FILE, "utf8")))) needles.push(u.password, u.token);
} catch { /* no users file: nothing to look for */ }
try { needles.push(readFileSync(process.env.E2E_ADMIN_TOKEN_FILE, "utf8").trim()); } catch { /* optional */ }
if (process.env.E2E_HOOK_SECRET) needles.push(process.env.E2E_HOOK_SECRET);
const bufs = needles.filter((n) => n && n.length >= 8).map((n) => Buffer.from(n));

/** Contents of every entry of a zip file, located through the central directory (local headers
 *  of streamed zips, like Playwright's, carry no sizes). Methods 0 (stored) and 8 (deflate). */
function* zipEntries(buf) {
  for (let i = 0; i + 46 <= buf.length; i++) {
    if (buf.readUInt32LE(i) !== 0x02014b50) continue;
    const method = buf.readUInt16LE(i + 10), size = buf.readUInt32LE(i + 20), off = buf.readUInt32LE(i + 42);
    if (off + 30 > buf.length || buf.readUInt32LE(off) !== 0x04034b50) continue;
    const start = off + 30 + buf.readUInt16LE(off + 26) + buf.readUInt16LE(off + 28);
    const data = buf.subarray(start, start + size);
    try { yield method === 8 ? inflateRawSync(data) : data; } catch { yield data; }
  }
}

const leaks = [];
function scan(p) {
  if (statSync(p).isDirectory()) return readdirSync(p).forEach((f) => scan(join(p, f)));
  const buf = readFileSync(p);
  const parts = p.endsWith(".zip") ? [buf, ...zipEntries(buf)] : [buf];
  if (parts.some((b) => bufs.some((n) => b.includes(n)))) leaks.push(p);
}
scan(dir);
if (leaks.length) {
  console.log(`scan-report: FAILED, secret values found in:\n  ${leaks.join("\n  ")}`);
  process.exit(1);
}
console.log(`scan-report: ok (${bufs.length} secret values, none in ${dir})`);
