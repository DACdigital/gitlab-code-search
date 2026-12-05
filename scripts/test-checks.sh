#!/usr/bin/env bash
# Self-test for the harness checks: runs every check against its fixtures.
#   scripts/checks/fixtures/<check>/bad-*/   must make the check FAIL, with EXPECT text in the output
#   scripts/checks/fixtures/<check>/good*/   must make the check PASS (not skip)
# A case is either a directory tree (checked with --root <case>) or a setup.sh that builds the
# tree in a temp dir (used for secrets, so no secret-looking string is ever committed).
# Optional ARGS file: extra arguments for the check. Every check in CHECKS needs >= 1 bad case.
set -uo pipefail
cd "$(dirname "$0")/.."
FX=scripts/checks/fixtures
fail=0; n=0
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT

while read -r name speed _; do
  case "$name" in ''|\#*) continue ;; esac
  if [ -f "scripts/checks/$name.py" ]; then cmd=(python3 "scripts/checks/$name.py"); else cmd=(bash "scripts/checks/$name.sh"); fi
  bad=0
  for case_dir in "$FX/$name"/*/; do
    [ -d "$case_dir" ] || continue
    case_name="$(basename "$case_dir")"
    case "$case_name" in bad*) expect=fail; bad=$((bad+1)) ;; good*) expect=pass ;; *) continue ;; esac
    root="$case_dir"
    if [ -f "$case_dir/setup.sh" ]; then
      root="$TMP/$name-$case_name"
      if ! bash "$case_dir/setup.sh" "$root" >/dev/null 2>&1; then
        echo "FAIL $name/$case_name: setup.sh failed"; fail=1; continue
      fi
    fi
    args=(); [ -f "$case_dir/ARGS" ] && read -r -a args < "$case_dir/ARGS"
    out="$("${cmd[@]}" --root "$root" "${args[@]}" 2>&1)"; rc=$?
    n=$((n+1))
    if [ $expect = fail ]; then
      want="$(cat "$case_dir/EXPECT" 2>/dev/null)"
      if [ $rc -eq 0 ]; then
        echo "FAIL $name/$case_name: check passed, but this fixture is known-bad"; fail=1
      elif [ -z "$want" ]; then
        echo "FAIL $name/$case_name: missing EXPECT file (the text the failure must contain)"; fail=1
      elif ! grep -qF -- "$want" <<<"$out"; then
        echo "FAIL $name/$case_name: failed for the wrong reason; expected \"$want\" in:"; echo "$out" | sed 's/^/    /'; fail=1
      else
        echo "ok   $name/$case_name fails as expected: $(grep -F -m1 -- "$want" <<<"$out")"
      fi
    else
      if [ $rc -ne 0 ] || grep -q '^SKIP' <<<"$out"; then
        echo "FAIL $name/$case_name: known-good fixture did not pass:"; echo "$out" | sed 's/^/    /'; fail=1
      else
        echo "ok   $name/$case_name passes"
      fi
    fi
  done
  if [ $bad -eq 0 ]; then echo "FAIL $name: no bad-* fixture in $FX/$name/ (a check must be proven to fail)"; fail=1; fi
done < scripts/checks/CHECKS

if [ $fail -ne 0 ]; then echo "self-test: FAILED"; exit 1; fi
echo "OK: self-test: $n fixture cases behaved as expected"
