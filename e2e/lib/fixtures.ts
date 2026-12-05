// GIT-5 fixtures. The access matrix is NOT redefined here: it is parsed from its single source of
// truth, the "Access matrix" table in test/fixtures/README.md (owner GIT-5).
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), "..", "..");

export const MARKERS: Record<string, string> = {
  "acme/public-gamma": "MARKER_PUBLIC_GAMMA",
  "acme/internal-beta": "MARKER_INTERNAL_BETA",
  "acme/private-alpha": "MARKER_PRIVATE_ALPHA",
  "admin-user/private-delta": "MARKER_PRIVATE_DELTA",
};
export const PRIVATE_REPOS = ["acme/private-alpha", "admin-user/private-delta"];
/** Results outside the fixture namespaces are ignored: this repo itself contains the marker strings. */
export const isFixtureRepo = (repo: string) => repo.startsWith("acme/") || repo.startsWith("admin-user/");

/** user -> repo -> may read code, from test/fixtures/README.md. */
export function accessMatrix(): Record<string, Record<string, boolean>> {
  const md = readFileSync(join(REPO_ROOT, "test", "fixtures", "README.md"), "utf8");
  const section = md.split(/^## Access matrix/m)[1];
  if (!section) throw new Error("test/fixtures/README.md has no '## Access matrix' section");
  const rows = section
    .split("\n")
    .filter((l) => l.startsWith("|"))
    .map((l) => l.split("|").slice(1, -1).map((c) => c.replace(/\*/g, "").trim()));
  const [header, , ...body] = rows;
  const repos = header.slice(1);
  const out: Record<string, Record<string, boolean>> = {};
  for (const r of body) {
    out[r[0]] = Object.fromEntries(repos.map((repo, i) => [repo, /^yes/.test(r[i + 1])]));
  }
  for (const repo of Object.keys(MARKERS)) {
    if (!repos.includes(repo)) throw new Error(`access matrix lacks column ${repo}`);
  }
  return out;
}
