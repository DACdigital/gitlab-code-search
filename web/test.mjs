// `make test-web`: installs the locked dependencies if needed, then runs the component tests.
import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const run = (...args) => execFileSync("npm", args, { cwd: here, stdio: "inherit" });
if (!existsSync(join(here, "node_modules", ".package-lock.json"))) run("ci", "--no-audit", "--no-fund");
run("test");
