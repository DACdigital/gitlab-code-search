// GIT-18: Markdown summary of a Playwright JSON report (e2e/report/summary.md), for issue comments.
// Usage: node summary.mjs report/results.json <smoke exit code>
import { readFileSync } from "node:fs";

const [file, smoke] = process.argv.slice(2);
const report = JSON.parse(readFileSync(file, "utf8"));
const rows = [];
const walk = (suite, prefix) => {
  for (const s of suite.suites ?? []) walk(s, s.file ? s.file : [prefix, s.title].filter(Boolean).join(" › "));
  for (const spec of suite.specs ?? []) {
    for (const t of spec.tests) {
      const r = t.results.at(-1) ?? {};
      const notes = (t.annotations ?? []).map((a) => `${a.type}: ${a.description}`).join("; ");
      rows.push({ name: [prefix, spec.title].filter(Boolean).join(" › "), status: r.status ?? t.status, ms: r.duration ?? 0, notes });
    }
  }
};
walk(report, "");
const passed = rows.filter((r) => r.status === "passed").length;
const icon = (s) => (s === "passed" ? "ok" : s === "skipped" ? "skip" : "FAIL");
console.log(`## E2E report\n`);
console.log(`- Route smoke test: ${smoke === "0" ? "ok" : "FAIL"}`);
console.log(`- Playwright: ${passed}/${rows.length} passed in ${(report.stats.duration / 1000).toFixed(0)} s (started ${report.stats.startTime})\n`);
console.log("| Result | Test | Time | Notes |\n|---|---|---|---|");
// Markdown table cell: escape backslashes first, then pipes.
const cell = (s) => s.replace(/\\/g, "\\\\").replace(/\|/g, "\\|");
for (const r of rows) console.log(`| ${icon(r.status)} | ${cell(r.name)} | ${(r.ms / 1000).toFixed(1)} s | ${cell(r.notes)} |`);
