// Build of the web app (GIT-14): `make build-web` runs `node web/build.mjs`.
// Installs the locked dependencies if needed (npm ci), typechecks and runs `vite build` -> web/dist.
import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const npm = process.platform === "win32" ? "npm.cmd" : "npm";
const run = (...args) => execFileSync(npm, args, { cwd: here, stdio: "inherit" });

if (!existsSync(join(here, "node_modules", ".package-lock.json"))) run("ci", "--no-audit", "--no-fund");
run("run", "build");
console.log(`built ${join(here, "dist")}`);
