// GIT-18: flakiness gate for `make e2e`. A UI test that passes once can still fail every second run
// (GIT-18 review), so retries must stay off (a retry turns a failure into a silent "flaky") and any
// test Playwright reports as flaky fails the run. `make e2e-stable` repeats every test (E2E_REPEAT).
// Usage: node flaky-check.mjs report/results.json
import { readFileSync } from "node:fs";

const report = JSON.parse(readFileSync(process.argv[2], "utf8"));
const problems = [];
for (const p of report.config?.projects ?? []) {
  if (p.retries > 0) problems.push(`project "${p.name}" has retries: ${p.retries} (must be 0; retries hide flaky tests)`);
}
const flaky = [];
const walk = (suite, prefix) => {
  for (const s of suite.suites ?? []) walk(s, s.file ? s.file : [prefix, s.title].filter(Boolean).join(" › "));
  for (const spec of suite.specs ?? []) for (const t of spec.tests) if (t.status === "flaky") flaky.push(`${prefix} › ${spec.title}`);
};
walk(report, "");
if ((report.stats?.flaky ?? 0) > 0 || flaky.length) problems.push(`flaky tests: ${flaky.join("; ") || report.stats.flaky}`);
if (problems.length) {
  for (const p of problems) console.error(`flaky-check: FAILED, ${p}`);
  process.exit(1);
}
console.log("flaky-check: ok (retries 0, no flaky tests)");
