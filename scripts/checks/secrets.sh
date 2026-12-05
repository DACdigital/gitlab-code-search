#!/usr/bin/env bash
# Secret scan (knowledge seed #4) with gitleaks.
#   secrets.sh [--root DIR] [--mode all|staged]
#   all    (default, make check): working tree incl. untracked files + full git history
#   staged (pre-commit):          only the staged changes
# Uses a local `gitleaks` binary if present (CI), otherwise the pinned Docker image.
# Never passes silently: no gitleaks and no Docker is a failure.
set -euo pipefail

IMAGE="zricethezav/gitleaks:v8.30.1"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
MODE=all
while [ $# -gt 0 ]; do
  case "$1" in
    --root) ROOT="$(cd "$2" && pwd)"; shift 2 ;;
    --mode) MODE="$2"; shift 2 ;;
    *) echo "usage: $0 [--root DIR] [--mode all|staged]" >&2; exit 2 ;;
  esac
done

if command -v gitleaks >/dev/null 2>&1; then
  gl() { local d="$1"; shift; gitleaks "$@" "$ROOT${d}"; }
elif command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  gl() {
    local d="$1"; shift
    docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \
      -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0='*' \
      -v "$ROOT:/scan:ro" "$IMAGE" "$@" "/scan${d}"
  }
else
  echo "FAIL secrets: neither gitleaks nor a working Docker is available; cannot scan"
  exit 1
fi

COMMON=(--no-banner --no-color --redact --verbose --exit-code 1 --log-level warn)
rc=0
run() {
  local label="$1"; shift
  local out
  if out="$("$@" 2>&1)"; then
    echo "  $label: no leaks"
  else
    echo "$out" | sed 's/^/  /'
    echo "FAIL secrets: $label found a secret (values redacted above). Remove it, rotate it, and never commit it."
    rc=1
  fi
}

case "$MODE" in
  staged)
    run "staged changes" gl "" git --staged "${COMMON[@]}" ;;
  all)
    # Working tree: tracked and untracked files (not .git, not ignored build output).
    run "working tree" gl "" dir "${COMMON[@]}" --max-target-megabytes 5
    if [ -d "$ROOT/.git" ]; then
      run "git history" gl "" git "${COMMON[@]}"
    fi ;;
  *) echo "unknown mode $MODE" >&2; exit 2 ;;
esac

if [ $rc -eq 0 ]; then echo "OK: secrets: no leaks ($MODE)"; fi
exit $rc
