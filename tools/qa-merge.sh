#!/usr/bin/env bash
# QA merge gate (GIT-10 recurrence of knowledge/pitfalls/merge-before-close.md).
# Run BEFORE recording an approval: merges the MR at the reviewed SHA, waits for the develop
# pipeline, and runs `make check` on develop. Approve (PATCH done) only if this prints "qa-merge: OK".
# Usage: GITLAB_TOKEN_FILE=~/.secrets/<file> tools/qa-merge.sh <mr iid> <reviewed sha>
set -euo pipefail
cd "$(dirname "$0")/.."
MR="${1:?usage: tools/qa-merge.sh <mr iid> <reviewed sha>}"; SHA="${2:?reviewed sha required}"
T="$(cat "${GITLAB_TOKEN_FILE:?set GITLAB_TOKEN_FILE}")"
P="${GITLAB_API:-http://gitlab.example.com/api/v4}/projects/factory%2Fgitlab-code-search"
api() { curl -sf -H "PRIVATE-TOKEN: $T" "$@"; }
mr="$(api "$P/merge_requests/$MR?with_merge_status_recheck=true")"
# GitLab computes mergeability asynchronously: unchecked/checking/preparing are transient, not a verdict (GIT-17).
for _ in $(seq 12); do
  case "$(jq -r .detailed_merge_status <<<"$mr")" in unchecked|checking|preparing|approvals_syncing) sleep 5
    mr="$(api "$P/merge_requests/$MR")" ;; *) break ;; esac
done
state="$(jq -r .state <<<"$mr")"
if [ "$state" = opened ]; then
  [ "$(jq -r .sha <<<"$mr")" = "$SHA" ] || { echo "FAIL MR head moved since review"; exit 1; }
  st="$(jq -r .detailed_merge_status <<<"$mr")"
  [ "$st" = mergeable ] || { echo "FAIL MR !$MR is '$st': request changes (rebase), do NOT approve"; exit 1; }
  api -X PUT "$P/merge_requests/$MR/merge?sha=$SHA" >/dev/null
  mr="$(api "$P/merge_requests/$MR")"
fi
[ "$(jq -r .state <<<"$mr")" = merged ] || { echo "FAIL MR !$MR is not merged"; exit 1; }
mc="$(jq -r .merge_commit_sha <<<"$mr")"; echo "ok   MR !$MR merged as ${mc:0:7}"
for _ in $(seq 60); do
  s="$(api "$P/pipelines?ref=develop&sha=$mc&per_page=1" | jq -r '.[0].status // "none"')"
  case "$s" in success) break ;; failed|canceled) echo "FAIL develop pipeline $s"; exit 1 ;; *) sleep 10 ;; esac
done
[ "$s" = success ] || { echo "FAIL develop pipeline still '$s'"; exit 1; }
echo "ok   develop pipeline success"
git fetch -q origin; prev="$(git rev-parse --abbrev-ref HEAD)"; git checkout -q --detach "$mc"
trap 'git checkout -q "$prev"' EXIT
make check | tail -1
# Tokens of this issue still active (knowledge/decisions/credentials.md): the author revokes them
# before the issue closes. Listed, not revoked: the author may still need one for a follow-up.
n="$(jq -r .source_branch <<<"$mr" | grep -oE 'GIT-[0-9]+' | head -1 || true)"
if [ -n "$n" ]; then
  left="$(api "${GITLAB_API:-http://gitlab.example.com/api/v4}/personal_access_tokens?state=active&search=$n-&per_page=100" | jq -r --arg n "$n-" '[.[].name | select(startswith($n))] | join(" ")')"
  [ -z "$left" ] || echo "WARN active tokens for $n: $left: the author must revoke them before the issue closes"
fi
echo "qa-merge: OK"
