#!/usr/bin/env bash
# One entry point for every harness check (GIT-24). `make check` runs this.
#   scripts/check.sh           all checks + the fixture self-test (pre-push, CI, QA review)
#   scripts/check.sh --fast    only the fast checks, no self-test (pre-commit)
# Exits non-zero if any check fails. A SKIP means the checked files do not exist yet.
set -uo pipefail
cd "$(dirname "$0")/.."
FAST=0; [ "${1:-}" = "--fast" ] && FAST=1

fail=0; summary=()
run_check() { # name, command...
  local name="$1"; shift
  local out rc
  out="$("$@" 2>&1)"; rc=$?
  echo "$out"
  if [ $rc -ne 0 ]; then summary+=("FAIL  $name"); fail=1
  elif grep -q '^SKIP' <<<"$out"; then summary+=("SKIP  $name")
  else summary+=("PASS  $name"); fi
}

while read -r name speed _; do
  case "$name" in ''|\#*) continue ;; esac
  [ $FAST -eq 1 ] && [ "$speed" != fast ] && continue
  echo "── $name"
  if [ -f "scripts/checks/$name.py" ]; then run_check "$name" python3 "scripts/checks/$name.py"
  elif [ -f "scripts/checks/$name.sh" ]; then run_check "$name" bash "scripts/checks/$name.sh"
  else summary+=("FAIL  $name (no scripts/checks/$name.py or .sh)"); fail=1; fi
done < scripts/checks/CHECKS

if [ $FAST -eq 0 ]; then
  echo "── self-test (every bad fixture must fail its check)"
  run_check "self-test" bash scripts/test-checks.sh
fi

echo "════ summary"
printf '%s\n' "${summary[@]}"
if [ $fail -ne 0 ]; then echo "make check: FAILED"; exit 1; fi
echo "make check: OK"
