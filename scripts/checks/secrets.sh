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

# gl DIR gitleaks-args...: scan DIR (absolute path).
if command -v gitleaks >/dev/null 2>&1; then
  gl() { local d="$1"; shift; gitleaks "$@" "$d"; }
elif command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  gl() {
    local d="$1"; shift
    docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \
      -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0='*' \
      -v "$d:/scan:ro" "$IMAGE" "$@" "/scan"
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

# Working tree = tracked + untracked files that are not gitignored. `gitleaks dir` does not read
# .gitignore, so in a git repo we copy exactly those files to a temp dir and scan that; otherwise
# ignored caches (.cache/go/mod holds third-party test fixtures) fail the check (GIT-11).
tree_dir() {
  if git -C "$ROOT" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    TREE="$(mktemp -d)"  # no trap here: this runs in $(...), the caller removes it
    # Plain cp, not tar: the CI image has BusyBox tar, which ignores GNU flags and copied nothing
    # ("tar: short read"), so the scan silently passed (GIT-11). Count the copies and fail loudly.
    local f n=0 want=0
    while IFS= read -r -d '' f; do
      [ -f "$ROOT/$f" ] || continue   # tracked but deleted in the working tree
      want=$((want + 1))
      mkdir -p "$TREE/$(dirname "$f")" && cp -p "$ROOT/$f" "$TREE/$f" && n=$((n + 1))
    done < <(git -C "$ROOT" -c core.quotePath=off ls-files -z -co --exclude-standard)
    if [ "$n" -ne "$want" ]; then
      echo "secrets.sh: copied $n of $want working-tree files; refusing to scan a partial tree" >&2
      rm -rf "$TREE"; return 1
    fi
    echo "$TREE"
  else
    echo "$ROOT"
  fi
}

case "$MODE" in
  staged)
    run "staged changes" gl "$ROOT" git --staged "${COMMON[@]}" ;;
  all)
    TREE_DIR="$(tree_dir)" || { echo "FAIL secrets: could not copy the working tree to scan it"; exit 1; }
    [ "$TREE_DIR" != "$ROOT" ] && trap 'rm -rf "$TREE_DIR"' EXIT
    run "working tree" gl "$TREE_DIR" dir "${COMMON[@]}" --max-target-megabytes 5
    if [ -d "$ROOT/.git" ]; then
      run "git history" gl "$ROOT" git "${COMMON[@]}"
    fi ;;
  *) echo "unknown mode $MODE" >&2; exit 2 ;;
esac

if [ $rc -eq 0 ]; then echo "OK: secrets: no leaks ($MODE)"; fi
exit $rc
