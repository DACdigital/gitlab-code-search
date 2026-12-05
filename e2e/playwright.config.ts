// GIT-18: Playwright end-to-end suite. Runs against the RUNNING compose stack (`make up`) and the
// GIT-5 fixtures on the local GitLab. Start it with `make e2e` (e2e/run.sh sets the environment).
import { defineConfig } from "@playwright/test";
import { env } from "./lib/env";

export default defineConfig({
  testDir: "tests",
  outputDir: "report/artifacts",
  // One worker: every spec signs in on the same GitLab, and the sync spec pushes commits.
  workers: 1,
  fullyParallel: false,
  forbidOnly: true,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 10_000 },
  reporter: [
    ["list"],
    ["html", { outputFolder: "report/html", open: "never" }],
    ["junit", { outputFile: "report/junit.xml" }],
    ["json", { outputFile: "report/results.json" }],
  ],
  use: {
    baseURL: env.baseURL,
    viewport: { width: 1280, height: 900 },
    screenshot: "on",
    // No traces: they record request headers and typed passwords, so the report could not be
    // shared. run.sh fails if any secret value ends up in e2e/report/ (scan-report.mjs).
    trace: "off",
    actionTimeout: 15_000,
    navigationTimeout: 30_000,
  },
});
