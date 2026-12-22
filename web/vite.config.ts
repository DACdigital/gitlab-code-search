// Vite build for the web app (GIT-14, ADR in docs/architecture.md): base /app/, output dist/.
// Everything is bundled locally; there are no runtime requests to other origins.
import { defineConfig } from "vitest/config";
import preact from "@preact/preset-vite";
import { fileURLToPath } from "node:url";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { Plugin } from "vite";
import { checkHtml } from "../shared/csp.mjs";

const shared = fileURLToPath(new URL("../shared", import.meta.url));

// The built index.html must pass the CSP of deploy/docker/caddy/web.Caddyfile: the sha256 of every
// inline script is in script-src, and there are no inline styles or event handlers (shared/csp.mjs).
function cspCheck(): Plugin {
  let outDir = "dist";
  return {
    name: "gcs-csp-check",
    apply: "build",
    configResolved(c) { outDir = join(c.root, c.build.outDir); },
    closeBundle() {
      const errors = checkHtml("web", readFileSync(join(outDir, "index.html"), "utf8"));
      if (errors.length) throw new Error(`CSP check failed:\n${errors.join("\n")}`);
    },
  };
}

export default defineConfig({
  base: "/app/",
  plugins: [preact(), cspCheck()],
  resolve: { alias: { "@shared": shared } },
  server: {
    fs: { allow: [".", shared] },
    // `npm run dev` against a running stack (`make up`): the API serves /app/api/*.
    proxy: { "/app/api": process.env.GCS_API_ORIGIN ?? "http://127.0.0.1:8080" },
  },
  build: { outDir: "dist", emptyOutDir: true, assetsInlineLimit: 0, sourcemap: false },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test-setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
