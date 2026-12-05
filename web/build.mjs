// Placeholder build from GIT-6: copies src/ to dist/. The owner issue replaces it
// (web: GIT-14, Vite; landing: GIT-15). The output directory must stay dist/.
import { cpSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
rmSync(join(here, "dist"), { recursive: true, force: true });
cpSync(join(here, "src"), join(here, "dist"), { recursive: true });
console.log(`built ${join(here, "dist")}`);
