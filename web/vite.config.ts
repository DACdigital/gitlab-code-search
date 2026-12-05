// Vite build for the web app (GIT-14, ADR in docs/architecture.md): base /app/, output dist/.
// Everything is bundled locally; there are no runtime requests to other origins.
import { defineConfig } from "vitest/config";
import preact from "@preact/preset-vite";
import { fileURLToPath } from "node:url";

const shared = fileURLToPath(new URL("../shared", import.meta.url));

export default defineConfig({
  base: "/app/",
  plugins: [preact()],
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
