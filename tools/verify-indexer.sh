#!/usr/bin/env bash
# GIT-9 end-to-end check of the indexer against the local GitLab, on a throwaway Docker network
# and volume (the dev stack is not touched):
#   1. full resync of the fixture repos (GIT-5); every marker searchable via zoekt-webserver
#      directly, _BINARY and _BRANCH not; shard metadata, lang: filter and link templates;
#   2. lifecycle on scratch projects: new repo, empty repo, new commit (reindex by SHA),
#      rename, archive, delete; triggered with `service resync` (the CLI) inside the container;
#   3. /healthz, /status, /metrics.
# Mints two root PATs (read-only for the indexer; api for creating scratch projects), expiring
# in 1 day, kept in a 0600 temp dir and revoked on exit. Needs: docker group, python3.
# Usage: tools/verify-indexer.sh            (run from the repo root; ~1-2 min)
set -euo pipefail
cd "$(dirname "$0")/.."
GITLAB_URL="${GITLAB_URL:-http://gitlab.example.com}"
GITLAB_INTERNAL_URL="${GITLAB_INTERNAL_URL:-http://192.0.2.10}"
RUN="gcs-verify-$$"
SECRETS="$(umask 077; mktemp -d)"
NS=root
SCRATCH="git9-verify-$$"

say() { printf '\n== %s\n' "$*"; }
mint() { # mint <name> <scopes ruby array> > file
  docker exec gitlab gitlab-rails runner "
    t = User.find_by_username('root').personal_access_tokens.create!(
      name: '$1', scopes: $2, expires_at: 1.day.from_now.to_date)
    print t.token" 2>/dev/null
}
revoke() {
  docker exec gitlab gitlab-rails runner "
    PersonalAccessToken.where(name: ['$RUN-indexer', '$RUN-admin']).each(&:revoke!)" >/dev/null 2>&1 || true
}
api() { # api <method> <path> [curl args...]
  local m="$1" p="$2"; shift 2
  curl -sf -X "$m" -H "PRIVATE-TOKEN: $(cat "$SECRETS/admin")" "$GITLAB_INTERNAL_URL/api/v4$p" "$@"
}
cleanup() {
  set +e
  # GitLab CE deletes with a delay: mark (DELETE), then remove permanently by the current path.
  if [ -s "$SECRETS/admin" ]; then
    for id in $(cat "$SECRETS/ids" 2>/dev/null); do
      api DELETE "/projects/$id" >/dev/null 2>&1
      path="$(api GET "/projects/$id" 2>/dev/null | python3 -I -c 'import json,sys,urllib.parse as u; print(u.quote(json.load(sys.stdin)["path_with_namespace"], safe=""))' 2>/dev/null)"
      [ -n "$path" ] && api DELETE "/projects/$id?permanently_remove=true&full_path=$path" >/dev/null 2>&1
    done
  fi
  docker rm -f "$RUN-indexer" "$RUN-zoekt" >/dev/null 2>&1
  docker network rm "$RUN" >/dev/null 2>&1
  docker volume rm "$RUN" >/dev/null 2>&1
  revoke
  rm -rf -- "$SECRETS"
}
trap cleanup EXIT

say "build images"
docker build -q -f deploy/docker/go-service.Dockerfile --build-arg SERVICE=indexer -t gcs-indexer:verify . >/dev/null
docker build -q -f deploy/docker/zoekt.Dockerfile -t gcs-zoekt:verify . >/dev/null

say "mint short-lived tokens (revoked on exit)"
mint "$RUN-indexer" '[:read_api, :read_repository]' > "$SECRETS/indexer"
mint "$RUN-admin" '[:api]' > "$SECRETS/admin"
[ -s "$SECRETS/indexer" ] && [ -s "$SECRETS/admin" ] || { echo "token mint failed"; exit 1; }

say "scratch projects in $NS/: $SCRATCH (one commit) and $SCRATCH-empty (no commits)"
newid() { python3 -I -c 'import json,sys; print(json.load(sys.stdin)["id"])' >> "$SECRETS/ids"; }
api POST /projects --data-urlencode "name=$SCRATCH" --data-urlencode "path=$SCRATCH" \
  --data "visibility=private&initialize_with_readme=true&default_branch=main" | newid
api POST /projects --data-urlencode "name=$SCRATCH-empty" --data-urlencode "path=$SCRATCH-empty" \
  --data "visibility=private" | newid
commit() { # commit <project path> <action> <file> <content>
  api POST "/projects/$NS%2F$1/repository/commits" -H 'Content-Type: application/json' \
    --data "{\"branch\":\"main\",\"commit_message\":\"verify\",\"actions\":[{\"action\":\"$2\",\"file_path\":\"$3\",\"content\":\"$4\"}]}" >/dev/null
}
commit "$SCRATCH" create src/v.go "package v // MARKER_GIT9_V1"

say "start indexer + zoekt-webserver on network $RUN"
docker network create "$RUN" >/dev/null
docker volume create "$RUN" >/dev/null
docker run -d --name "$RUN-indexer" --network "$RUN" -v "$RUN":/data/index \
  -e GITLAB_URL="$GITLAB_URL" -e GITLAB_INTERNAL_URL="$GITLAB_INTERNAL_URL" \
  -e GITLAB_INDEXER_TOKEN="$(cat "$SECRETS/indexer")" -e INDEXER_RESYNC_INTERVAL=1h \
  -e LISTEN_ADDR=:8081 gcs-indexer:verify >/dev/null
docker run -d --name "$RUN-zoekt" --network "$RUN" -v "$RUN":/data/index:ro gcs-zoekt:verify >/dev/null

# Every query runs from a helper container on the same network (ports are not published).
helper() { docker run --rm -i --network "$RUN" alpine:3.24 sh -s; }
resync() { docker exec "$RUN-indexer" service resync; }   # the admin CLI
zq() {  # zq <endpoint search|list> <query> -> JSON
  printf 'wget -q -O - --header "Content-Type: application/json" --post-data %q http://%s:6070/api/%s\n' \
    "{\"Q\":\"$2\",\"Opts\":{\"NumContextLines\":0}}" "$RUN-zoekt" "$1" | helper
}

say "wait for the startup resync"
for _ in $(seq 60); do
  st="$(echo "wget -q -O - http://$RUN-indexer:8081/status" | helper || true)"
  case "$st" in *'"last":'*'"running":false'*|*'"running":false'*'"last":'*) break ;; esac
  sleep 2
done
echo "$st" | python3 -I -c 'import json,sys; l=json.load(sys.stdin)["last"]; print({k:l[k] for k in ("trigger","projects","indexed","unchanged","empty","excluded","removed_repos","failed")})'
sleep 3 # zoekt-webserver picks up new shards via a directory watch

fail=0
check() { # check <description> <python expression over r (Result) / repos (List)> <endpoint> <query>
  local out; out="$(zq "$3" "$4")"
  if printf '%s' "$out" | python3 -I -c "
import json,sys
d=json.load(sys.stdin)
r=d.get('Result') or {}
files=sorted({(f['Repository'],f['FileName']) for f in (r.get('Files') or [])})
repos={x['Repository']['Name']:x['Repository'] for x in ((d.get('List') or {}).get('Repos') or [])}
sys.exit(0 if ($2) else 1)"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi
}

say "1. fixture markers via Zoekt directly"
for m in MARKER_PUBLIC_GAMMA MARKER_INTERNAL_BETA MARKER_PRIVATE_ALPHA MARKER_PRIVATE_DELTA; do
  for s in "" _GO _PY _TS _JAVA _DOCS _UTIL _LARGE; do
    check "$m$s searchable" "len(files)>0" search "$m$s -r:factory/"
  done
  check "${m}_BINARY not matched (binary skipped)" "len(files)==0" search "${m}_BINARY -r:factory/"
  check "${m}_BRANCH not matched (default branch only)" "len(files)==0" search "${m}_BRANCH -r:factory/"
done
check "metadata of acme/private-alpha" "(lambda x: x['ID']>0 and x['Branches'][0]['Name']=='master' and x['Branches'][0]['Version'].startswith('50539cab') and x['RawConfig']['visibility']=='private' and x['RawConfig']['project_id']==str(x['ID']) and x['RawConfig']['web_url'].endswith('/acme/private-alpha') and x['RawConfig']['archived']=='0')(repos['acme/private-alpha'])" list "r:^acme/private-alpha$"
check "lang:python filter" "files and all(f.endswith('.py') for _,f in files)" search "lang:python MARKER_PRIVATE_ALPHA -r:factory/"
check "file link template" "'\"-\" \"blob\" .Version .Path' in r['RepoURLs']['acme/public-gamma'] and r['LineFragments']['acme/public-gamma']=='#L{{.LineNumber}}'" search "MARKER_PUBLIC_GAMMA_GO"

say "2. lifecycle"
check "new repo indexed" "files==[('$NS/$SCRATCH','src/v.go')]" search "MARKER_GIT9_V1"
check "empty repo not indexed" "'$NS/$SCRATCH-empty' not in repos" list "r:$SCRATCH-empty"

commit "$SCRATCH" update src/v.go "package v // MARKER_GIT9_V2"
resync >/dev/null
check "new commit reindexed: new content" "files==[('$NS/$SCRATCH','src/v.go')]" search "MARKER_GIT9_V2"
check "new commit reindexed: old content gone" "len(files)==0" search "MARKER_GIT9_V1"

api PUT "/projects/$NS%2F$SCRATCH" --data-urlencode "path=$SCRATCH-renamed" --data-urlencode "name=$SCRATCH-renamed" >/dev/null
resync >/dev/null
check "rename: found under the new path" "files==[('$NS/$SCRATCH-renamed','src/v.go')]" search "MARKER_GIT9_V2"
check "rename: old name gone" "'$NS/$SCRATCH' not in repos" list "r:^$NS/$SCRATCH\$"

api POST "/projects/$NS%2F$SCRATCH-renamed/archive" >/dev/null
resync >/dev/null
check "archive: removed from the index" "len(files)==0" search "MARKER_GIT9_V2"

api POST "/projects/$NS%2F$SCRATCH-renamed/unarchive" >/dev/null
resync >/dev/null
check "unarchive: back in the index" "len(files)==1" search "MARKER_GIT9_V2"
api DELETE "/projects/$NS%2F$SCRATCH-renamed" >/dev/null
sleep 5 # project deletion is an async job
resync >/dev/null
check "delete: removed from the index" "len(files)==0" search "MARKER_GIT9_V2"

say "3. health, status, metrics"
echo "wget -q -O - http://$RUN-indexer:8081/healthz" | helper; echo
echo "wget -q -O - http://$RUN-indexer:8081/metrics" | helper | grep -E '^gcs_indexer_(shards|resync_runs_total|repos_|repo_failures|token_is_admin|last_resync_projects)'
echo "wget -q -O - http://$RUN-indexer:8081/metrics" | helper | grep -q '^gcs_indexer_repo_failures_total 0' \
  && echo "ok   no repo failures" || { echo "FAIL repo failures > 0"; fail=1; }

if [ "$fail" -ne 0 ]; then echo; echo "verify-indexer: FAILED"; exit 1; fi
echo; echo "verify-indexer: OK"
