#!/usr/bin/env bash
# GIT-6: route smoke test of the running stack (ADR-4). First step of `make e2e` (e2e/run.sh).
# Usage: e2e/smoke.sh <proxy base URL>
set -uo pipefail
BASE_URL="${1:?usage: e2e/smoke.sh <base URL>}"

fail=0; n=0
BODY="$(mktemp)"; trap 'rm -f -- "$BODY"' EXIT
# expect <description> <method> <path> <allowed statuses (regex)> <body must contain or ""> <body must not contain or "">
expect() {
  local desc="$1" method="$2" path="$3" codes="$4" has="$5" hasnt="$6" code
  n=$((n+1))
  code="$(curl -s -o "$BODY" -w '%{http_code}' -X "$method" "$BASE_URL$path")"
  if ! [[ "$code" =~ ^($codes)$ ]]; then
    echo "FAIL $desc: $method $path -> $code, want $codes"; fail=1; return
  fi
  if [ -n "$has" ] && ! grep -qF -- "$has" "$BODY"; then
    echo "FAIL $desc: $method $path body lacks \"$has\""; fail=1; return
  fi
  if [ -n "$hasnt" ] && grep -qF -- "$hasnt" "$BODY"; then
    echo "FAIL $desc: $method $path body contains \"$hasnt\""; fail=1; return
  fi
  echo "ok   $desc: $method $path -> $code"
}

echo "e2e smoke against $BASE_URL"
expect "landing at /"                  GET  /                 200      "GitLab Code Search" "app-placeholder"
expect "landing assets served"         GET  /assets/styles.css 200     "--color" ""
expect "landing screenshot served"     GET  /assets/screens/s1-results-light.webp 200 "" ""
expect "/app redirects to /app/"       GET  /app              308      "" ""
expect "web app at /app/"              GET  /app/             200      "<html" ""
expect "SPA deep link falls back"      GET  "/app/search?q=x" 200      "<html" ""
expect "api routed (prefix kept)"      GET  /app/api/healthz  200      '"service":"api"' ""
expect "unknown api path stays in api" GET  /app/api/nope     "401|404|501" '"error"' "<html"
expect "mcp routed"                    POST /mcp              "400|401|406|501" "" "<html"
expect "hook needs X-Gitlab-Token"     POST /hooks/gitlab     "401|503" "" "<html"
expect "service /healthz not exposed"  GET  /healthz          200      "<html" '"status"'

if [ $fail -ne 0 ]; then echo "e2e: FAILED ($n checks)"; exit 1; fi
echo "e2e: OK ($n checks)"
