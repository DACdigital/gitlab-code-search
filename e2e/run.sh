#!/usr/bin/env bash
# `make e2e` entry point (GIT-18). Runs against the RUNNING stack (`make up`) and the GIT-5 fixtures:
#   1. route smoke test (GIT-6, curl)    2. Playwright suite in e2e/tests (browser, API, MCP, sync)
# Report: e2e/report/html/index.html, e2e/report/junit.xml, e2e/report/results.json, e2e/report/summary.md
# Needs: node, docker group (only to mint the admin token when missing), seeded fixtures
# (test/fixtures/README.md: ~/.secrets/gcs-fixture-users.json). Secrets are read, never printed.
# Usage: make e2e ENV_FILE=<stack env file> [E2E_ARGS="--grep=sso"] [E2E_REPEAT=3]   (BASE_URL overrides PUBLIC_URL)
# QA gate before approving: make e2e-stable (every test 3 times in a row). E2E_ARGS is word-split:
# no spaces inside one argument.
set -uo pipefail
cd "$(dirname "$0")/.."
ENV_FILE="${ENV_FILE:-.env.example}"
envval() { grep -E "^$1=" "$ENV_FILE" 2>/dev/null | tail -1 | cut -d= -f2-; }
BIND="$(envval HTTP_BIND)"; PORT="$(envval HTTP_PORT)"
SMOKE_URL="${BASE_URL:-http://${BIND:-127.0.0.1}:${PORT:-8080}}"
SECRETS_DIR="${GCS_SECRETS_DIR:-$HOME/.secrets}"
mkdir -p e2e/report

echo "== 1. route smoke test"
bash e2e/smoke.sh "$SMOKE_URL"; smoke=$?
[ "${E2E_SMOKE_ONLY:-0}" = 1 ] && exit $smoke

echo; echo "== 2. Playwright suite"
export E2E_BASE_URL="${BASE_URL:-$(envval PUBLIC_URL)}"
export E2E_GITLAB_URL="$(envval GITLAB_URL)"
export E2E_GITLAB_API_URL="$(envval GITLAB_INTERNAL_URL)"
export E2E_USERS_FILE="${E2E_USERS_FILE:-$SECRETS_DIR/gcs-fixture-users.json}"
export E2E_ADMIN_TOKEN_FILE="${E2E_ADMIN_TOKEN_FILE:-$SECRETS_DIR/gitlab-GIT-5.token}"
E2E_HOOK_SECRET="$(envval GITLAB_HOOK_SECRET)"; export E2E_HOOK_SECRET
missing=""
for v in E2E_BASE_URL E2E_GITLAB_URL E2E_HOOK_SECRET; do [ -n "${!v}" ] || missing="$missing $v"; done
[ -r "$E2E_USERS_FILE" ] || missing="$missing fixture-users-file($E2E_USERS_FILE: run test/fixtures/seed.py)"
if [ -n "$missing" ]; then echo "e2e: FAILED, not configured:$missing (ENV_FILE=$ENV_FILE)"; exit 1; fi
# Admin PAT for the sync spec: reuse the GIT-5 seed token, mint a fresh one (6 days) if absent or rejected.
if ! [ -s "$E2E_ADMIN_TOKEN_FILE" ] || [ "$(curl -s -o /dev/null -w '%{http_code}' -H "PRIVATE-TOKEN: $(cat "$E2E_ADMIN_TOKEN_FILE")" \
     "${E2E_GITLAB_API_URL:-$E2E_GITLAB_URL}/api/v4/user")" != 200 ]; then
  if [ "$E2E_ADMIN_TOKEN_FILE" = "$SECRETS_DIR/gitlab-GIT-5.token" ]; then test/fixtures/mint-admin-token.sh mint
  else echo "e2e: FAILED, admin token in $E2E_ADMIN_TOKEN_FILE is missing or rejected"; exit 1; fi
fi

cd e2e
[ -x node_modules/.bin/playwright ] || npm ci --no-audit --no-fund >/dev/null || { echo "e2e: npm ci failed"; exit 1; }
npx playwright install chromium >/dev/null || { echo "e2e: playwright install failed"; exit 1; }
# E2E_REPEAT=N (make e2e-stable: 3) runs every test N times: one green run is no evidence for a UI test.
REPEAT="${E2E_REPEAT:-1}"
case "$REPEAT" in ''|*[!0-9]*) echo "e2e: FAILED, E2E_REPEAT must be a number"; exit 1 ;; esac
# shellcheck disable=SC2086
npx playwright test --repeat-each="$REPEAT" ${E2E_ARGS:-}; suite=$?
node summary.mjs report/results.json "$smoke" > report/summary.md && cat report/summary.md
# The report is meant to be attached to issues: it must not contain any secret value.
node scan-report.mjs report || suite=1
# Retries off and no flaky tests (GIT-18 review: a test failed every second run).
node flaky-check.mjs report/results.json || suite=1
echo
echo "report: e2e/report/html/index.html (npx playwright show-report e2e/report/html), e2e/report/junit.xml"
if [ $smoke -ne 0 ] || [ $suite -ne 0 ]; then echo "e2e: FAILED"; exit 1; fi
echo "e2e: OK"
