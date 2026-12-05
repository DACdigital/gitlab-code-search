#!/usr/bin/env bash
# GIT-10 end-to-end check of hook-driven incremental sync against the local GitLab. A throwaway
# indexer + zoekt-webserver run on their own Docker network and volume (the dev stack is not
# touched). The indexer's port is published on the Tailscale IP so the GitLab container can call
# it. The full resync interval is 24h, so after the startup resync only hooks change the index.
#   1. the system hook is registered with the CLI (`service register-hook`), as in the README;
#   2. a bad X-Gitlab-Token is rejected (401);
#   3. lifecycle, each change searchable/gone within LIMIT seconds (default 60) of the git push
#      or API call: push to the default branch, push to another branch (ignored), visibility
#      change, rename, transfer to another namespace, new project + push, delete;
#   4. hook counters in /status and /metrics.
# Mints two root PATs (read-only for the indexer; api for system hooks and scratch projects),
# expiring in 1 day, kept in a 0600 temp dir and revoked on exit; removes the system hook,
# scratch projects, group, containers and volume on exit. Needs: docker group, git, python3.
# Usage: tools/verify-hooks.sh            (run from the repo root; ~2-3 min)
set -euo pipefail
cd "$(dirname "$0")/.."
GITLAB_URL="${GITLAB_URL:-http://gitlab.example.com}"
GITLAB_INTERNAL_URL="${GITLAB_INTERNAL_URL:-http://192.0.2.10}"
HOOK_BIND="${HOOK_BIND:-192.0.2.10}"   # an address the GitLab container can reach
LIMIT="${LIMIT:-60}"
RUN="gcs-hooks-$$"
SECRETS="$(umask 077; mktemp -d)"
NS=root
SCRATCH="git10-verify-$$"
GROUP="git10-verify-grp-$$"

say() { printf '\n== %s\n' "$*"; }
mint() { # mint <name> <scopes ruby array> > file
  docker exec gitlab gitlab-rails runner "
    t = User.find_by_username('root').personal_access_tokens.create!(
      name: '$1', scopes: $2, expires_at: 1.day.from_now.to_date)
    print t.token" 2>/dev/null
}
api() { # api <method> <path> [curl args...]
  local m="$1" p="$2"; shift 2
  curl -sf -X "$m" -H "PRIVATE-TOKEN: $(cat "$SECRETS/admin")" "$GITLAB_INTERNAL_URL/api/v4$p" "$@"
}
jget() { python3 -I -c "import json,sys; print(json.load(sys.stdin)$1)"; }
register() { # register [extra args] — the CLI from the indexer image, admin token on stdin
  docker run --rm -i -e GITLAB_HOOK_SECRET="$(cat "$SECRETS/hook")" gcs-indexer:verify register-hook \
    -gitlab "$GITLAB_INTERNAL_URL" -url "$HOOK_URL" "$@" < "$SECRETS/admin"
}
cleanup() {
  set +e
  [ -n "${HOOK_URL:-}" ] && register -delete
  if [ -s "$SECRETS/admin" ]; then
    # GitLab CE deletes with a delay: mark (DELETE), then remove permanently by the current path.
    for id in $(cat "$SECRETS/ids" 2>/dev/null); do
      api DELETE "/projects/$id" >/dev/null 2>&1
      path="$(api GET "/projects/$id" 2>/dev/null | python3 -I -c 'import json,sys,urllib.parse as u; print(u.quote(json.load(sys.stdin)["path_with_namespace"], safe=""))' 2>/dev/null)"
      [ -n "$path" ] && api DELETE "/projects/$id?permanently_remove=true&full_path=$path" >/dev/null 2>&1
    done
    gid="$(cat "$SECRETS/group" 2>/dev/null)"
    if [ -n "$gid" ]; then
      api DELETE "/groups/$gid" >/dev/null 2>&1
      gpath="$(api GET "/groups/$gid" 2>/dev/null | python3 -I -c 'import json,sys,urllib.parse as u; print(u.quote(json.load(sys.stdin)["full_path"], safe=""))' 2>/dev/null)"
      [ -n "$gpath" ] && api DELETE "/groups/$gid?permanently_remove=true&full_path=$gpath" >/dev/null 2>&1
    fi
  fi
  docker rm -f "$RUN-indexer" "$RUN-zoekt" >/dev/null 2>&1
  docker network rm "$RUN" >/dev/null 2>&1
  docker volume rm "$RUN" >/dev/null 2>&1
  docker exec gitlab gitlab-rails runner "
    PersonalAccessToken.where(name: ['$RUN-indexer', '$RUN-admin']).each(&:revoke!)" >/dev/null 2>&1
  rm -rf -- "$SECRETS"
}
trap cleanup EXIT

say "build images"
docker build -q -f deploy/docker/go-service.Dockerfile --build-arg SERVICE=indexer -t gcs-indexer:verify . >/dev/null
docker build -q -f deploy/docker/zoekt.Dockerfile -t gcs-zoekt:verify . >/dev/null

say "mint short-lived tokens and a hook secret (revoked/deleted on exit)"
mint "$RUN-indexer" '[:read_api, :read_repository]' > "$SECRETS/indexer"
mint "$RUN-admin" '[:api]' > "$SECRETS/admin"
python3 -I -c 'import secrets; print(secrets.token_urlsafe(32))' > "$SECRETS/hook"
[ -s "$SECRETS/indexer" ] && [ -s "$SECRETS/admin" ] || { echo "token mint failed"; exit 1; }

say "scratch project $NS/$SCRATCH and group $GROUP"
api POST /projects --data-urlencode "name=$SCRATCH" --data-urlencode "path=$SCRATCH" \
  --data "visibility=private&initialize_with_readme=true&default_branch=main" | jget '["id"]' >> "$SECRETS/ids"
api POST /groups --data-urlencode "name=$GROUP" --data-urlencode "path=$GROUP" --data "visibility=private" \
  | jget '["id"]' > "$SECRETS/group"

# Real git pushes over HTTP; the token travels in a header (never in the URL or on disk).
WORK="$(mktemp -d)"; trap 'rm -rf -- "$WORK"; cleanup' EXIT
gitc() { git -c credential.helper= -c "http.extraHeader=Authorization: Basic $(printf 'oauth2:%s' "$(cat "$SECRETS/admin")" | base64 -w0)" "$@"; }
gitc clone -q "$GITLAB_INTERNAL_URL/$NS/$SCRATCH.git" "$WORK/repo"
git -C "$WORK/repo" config user.email verify@example.invalid
git -C "$WORK/repo" config user.name "GIT-10 verify"
push_file() { # push_file <branch> <file> <content>
  git -C "$WORK/repo" checkout -q -B "$1" "origin/main" 2>/dev/null || git -C "$WORK/repo" checkout -q "$1"
  mkdir -p "$(dirname "$WORK/repo/$2")"; printf '%s\n' "$3" > "$WORK/repo/$2"
  git -C "$WORK/repo" add -A && git -C "$WORK/repo" commit -q -m "verify $3"
  gitc -C "$WORK/repo" push -q origin "$1"
}
push_file main src/v.go "package v // MARKER_GIT10_V1"

say "start indexer (resync every 24h) + zoekt-webserver on network $RUN"
docker network create "$RUN" >/dev/null
docker volume create "$RUN" >/dev/null
docker run -d --name "$RUN-indexer" --network "$RUN" -v "$RUN":/data/index -p "$HOOK_BIND::8081" \
  -e GITLAB_URL="$GITLAB_URL" -e GITLAB_INTERNAL_URL="$GITLAB_INTERNAL_URL" \
  -e GITLAB_INDEXER_TOKEN="$(cat "$SECRETS/indexer")" -e GITLAB_HOOK_SECRET="$(cat "$SECRETS/hook")" \
  -e INDEXER_RESYNC_INTERVAL=24h -e LISTEN_ADDR=:8081 gcs-indexer:verify >/dev/null
docker run -d --name "$RUN-zoekt" --network "$RUN" -v "$RUN":/data/index:ro gcs-zoekt:verify >/dev/null
PORT="$(docker port "$RUN-indexer" 8081/tcp | head -1 | sed 's/.*://')"
HOOK_URL="http://$HOOK_BIND:$PORT/hooks/gitlab"

helper() { docker run --rm -i --network "$RUN" alpine:3.24 sh -s; }
status() { echo "wget -q -O - http://$RUN-indexer:8081/status" | helper; }
zq() {  # zq <endpoint search|list> <query> -> JSON
  printf 'wget -q -O - --header "Content-Type: application/json" --post-data %q http://%s:6070/api/%s\n' \
    "{\"Q\":\"$2\",\"Opts\":{\"NumContextLines\":0}}" "$RUN-zoekt" "$1" | helper
}
for _ in $(seq 60); do
  st="$(status || true)"
  case "$st" in *'"last":'*'"running":false'*|*'"running":false'*'"last":'*) break ;; esac
  sleep 2
done
echo "$st" | python3 -I -c 'import json,sys; l=json.load(sys.stdin)["last"]; print({k:l[k] for k in ("trigger","projects","indexed","failed")})'

say "1. register the system hook with the CLI"
register
register # idempotent: updates the same hook
n="$(api GET /hooks | python3 -I -c "import json,sys; print(sum(h['url']=='$HOOK_URL' for h in json.load(sys.stdin)))")"
fail=0
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; fail=1; }
[ "$n" = 1 ] && ok "exactly one system hook with $HOOK_URL" || bad "system hooks with $HOOK_URL: $n"

say "2. token validation"
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'X-Gitlab-Token: wrong' -d '{"event_name":"project_create","project_id":1}' "$HOOK_URL")"
[ "$code" = 401 ] && ok "wrong X-Gitlab-Token -> 401" || bad "wrong token -> $code"
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST -d '{}' "$HOOK_URL")"
[ "$code" = 401 ] && ok "missing X-Gitlab-Token -> 401" || bad "missing token -> $code"

# within <description> <python expression over files / repos> <endpoint> <query>
# Polls until the expression holds; prints the seconds since the change and fails after LIMIT.
within() {
  local start=$T0 out
  while :; do
    out="$(zq "$3" "$4" || true)"
    if printf '%s' "$out" | python3 -I -c "
import json,sys
d=json.load(sys.stdin)
r=d.get('Result') or {}
files=sorted({(f['Repository'],f['FileName']) for f in (r.get('Files') or [])})
repos={x['Repository']['Name']:x['Repository'] for x in ((d.get('List') or {}).get('Repos') or [])}
sys.exit(0 if ($2) else 1)" 2>/dev/null; then
      ok "$1 ($(( $(date +%s) - start )) s)"; return
    fi
    if [ $(( $(date +%s) - start )) -ge "$LIMIT" ]; then bad "$1 (not within $LIMIT s)"; return; fi
    sleep 1
  done
}
P="$NS/$SCRATCH"
within0() { T0=$(date +%s); within "$@"; }

say "3. lifecycle"
within0 "initial content indexed by the startup resync" "files==[('$P','src/v.go')]" search "MARKER_GIT10_V1"

T0=$(date +%s); push_file main src/v.go "package v // MARKER_GIT10_V2"
within "git push to main: new marker searchable" "files==[('$P','src/v.go')]" search "MARKER_GIT10_V2"
within "git push to main: old marker gone" "len(files)==0" search "MARKER_GIT10_V1"

T0=$(date +%s); push_file feature src/f.go "package v // MARKER_GIT10_BRANCH"
sleep 10
within "push to a non-default branch: not indexed" "len(files)==0" search "MARKER_GIT10_BRANCH"

T0=$(date +%s); api PUT "/projects/$NS%2F$SCRATCH" --data "visibility=internal" >/dev/null
within "visibility change reflected in shard metadata" "repos['$P']['RawConfig']['visibility']=='internal'" list "r:^$P\$"

T0=$(date +%s); api PUT "/projects/$NS%2F$SCRATCH" --data-urlencode "path=$SCRATCH-renamed" --data-urlencode "name=$SCRATCH-renamed" >/dev/null
P="$NS/$SCRATCH-renamed"
within "rename: found under the new path" "files==[('$P','src/v.go')]" search "MARKER_GIT10_V2"
within "rename: old name gone" "'$NS/$SCRATCH' not in repos" list "r:^$NS/$SCRATCH\$"

T0=$(date +%s); api PUT "/projects/$NS%2F$SCRATCH-renamed/transfer" --data "namespace=$(cat "$SECRETS/group")" >/dev/null
P="$GROUP/$SCRATCH-renamed"
within "transfer: found under the new namespace" "files==[('$P','src/v.go')]" search "MARKER_GIT10_V2"
within "transfer: old path gone" "'$NS/$SCRATCH-renamed' not in repos" list "r:$SCRATCH-renamed"

T0=$(date +%s)
api POST /projects --data-urlencode "name=$SCRATCH-new" --data-urlencode "path=$SCRATCH-new" \
  --data "visibility=private&initialize_with_readme=true&default_branch=main" | jget '["id"]' >> "$SECRETS/ids"
api POST "/projects/$NS%2F$SCRATCH-new/repository/commits" -H 'Content-Type: application/json' \
  --data '{"branch":"main","commit_message":"verify","actions":[{"action":"create","file_path":"n.go","content":"package n // MARKER_GIT10_NEW"}]}' >/dev/null
within "new project + commit: searchable" "files==[('$NS/$SCRATCH-new','n.go')]" search "MARKER_GIT10_NEW"

T0=$(date +%s); api DELETE "/projects/$(printf %s "$P" | python3 -I -c 'import sys,urllib.parse as u; print(u.quote(sys.stdin.read(), safe=""))')" >/dev/null
within "delete: gone from results" "len(files)==0" search "MARKER_GIT10_V2"
within "delete: repo gone from the list" "not any(n.endswith('$SCRATCH-renamed') for n in repos)" list "r:$SCRATCH-renamed"

say "4. status and metrics"
status | python3 -I -c 'import json,sys; d=json.load(sys.stdin); print("hook_events", json.dumps(d.get("hook_events"), sort_keys=True)); print("hook_queue", json.dumps(d.get("hook_queue"), sort_keys=True)); print("last resync trigger", d["last"]["trigger"])'
status | python3 -I -c 'import json,sys; d=json.load(sys.stdin); sys.exit(0 if d["last"]["trigger"]=="startup" and d["counters"].get("runs_ok")==1 else 1)' \
  && ok "only the startup resync ran: every change above came through hooks" || bad "a full resync ran besides startup"
echo "wget -q -O - http://$RUN-indexer:8081/metrics" | helper | grep -E '^gcs_indexer_hook_' || true
echo "wget -q -O - http://$RUN-indexer:8081/metrics" | helper | grep -q '^gcs_indexer_hook_syncs_total{result="gave_up"} 0' \
  && ok "no hook sync gave up" || bad "hook syncs gave up"

if [ "$fail" -ne 0 ]; then echo; echo "verify-hooks: FAILED"; exit 1; fi
echo; echo "verify-hooks: OK"
