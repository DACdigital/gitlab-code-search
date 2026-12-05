#!/usr/bin/env bash
# GIT-12 end-to-end check of the search API against the local GitLab and the GIT-5 fixtures,
# on a throwaway Docker network and volume (the dev stack is not touched):
#   indexer (full resync of every project) -> zoekt-webserver -> api, then every fixture user
#   calls /app/api/search and /app/api/file with their OWN GitLab PAT (Authorization: Bearer)
#   and the results are checked against the access matrix in test/fixtures/README.md.
# Needs: docker group, python3, seeded fixtures (python3 -I test/fixtures/seed.py) with their
# PATs in ~/.secrets/gcs-fixture-users.json. Mints one read-only root PAT for the indexer
# (1 day, revoked on exit). Usage: tools/verify-search.sh   (from the repo root; ~1-2 min)
set -euo pipefail
cd "$(dirname "$0")/.."
GITLAB_URL="${GITLAB_URL:-http://gitlab.example.com}"
GITLAB_INTERNAL_URL="${GITLAB_INTERNAL_URL:-http://192.0.2.10}"
USERS_FILE="${GCS_SECRETS_DIR:-$HOME/.secrets}/gcs-fixture-users.json"
RUN="gcs-verify-search-$$"
SECRETS="$(umask 077; mktemp -d)"

say() { printf '\n== %s\n' "$*"; }
cleanup() {
  set +e
  docker rm -f "$RUN-indexer" "$RUN-zoekt" "$RUN-api" >/dev/null 2>&1
  docker network rm "$RUN" >/dev/null 2>&1
  docker volume rm "$RUN" >/dev/null 2>&1
  docker exec gitlab gitlab-rails runner "PersonalAccessToken.where(name: '$RUN-indexer').each(&:revoke!)" >/dev/null 2>&1
  rm -rf -- "$SECRETS"
}
trap cleanup EXIT
[ -s "$USERS_FILE" ] || { echo "missing $USERS_FILE: run test/fixtures/seed.py first"; exit 1; }

say "build images"
for s in indexer api; do
  docker build -q -f deploy/docker/go-service.Dockerfile --build-arg SERVICE=$s -t gcs-$s:verify . >/dev/null
done
docker build -q -f deploy/docker/zoekt.Dockerfile -t gcs-zoekt:verify . >/dev/null

say "mint a read-only indexer token (revoked on exit)"
docker exec gitlab gitlab-rails runner "
  t = User.find_by_username('root').personal_access_tokens.create!(
    name: '$RUN-indexer', scopes: [:read_api, :read_repository], expires_at: 1.day.from_now.to_date)
  print t.token" > "$SECRETS/indexer" 2>/dev/null
[ -s "$SECRETS/indexer" ] || { echo "token mint failed"; exit 1; }
head -c 32 /dev/urandom | base64 > "$SECRETS/session"

say "start indexer, zoekt-webserver and api on network $RUN"
docker network create "$RUN" >/dev/null
docker volume create "$RUN" >/dev/null
docker run -d --name "$RUN-indexer" --network "$RUN" -v "$RUN":/data/index \
  -e GITLAB_URL="$GITLAB_URL" -e GITLAB_INTERNAL_URL="$GITLAB_INTERNAL_URL" \
  -e GITLAB_INDEXER_TOKEN="$(cat "$SECRETS/indexer")" -e LISTEN_ADDR=:8081 gcs-indexer:verify >/dev/null
docker run -d --name "$RUN-zoekt" --network "$RUN" -v "$RUN":/data/index:ro gcs-zoekt:verify >/dev/null
# The API needs OAuth settings to start; sign-in is not exercised here (bearer tokens are).
docker run -d --name "$RUN-api" --network "$RUN" -p 127.0.0.1::8080 \
  -e LISTEN_ADDR=:8080 -e GITLAB_URL="$GITLAB_URL" -e GITLAB_INTERNAL_URL="$GITLAB_INTERNAL_URL" \
  -e ZOEKT_URL="http://$RUN-zoekt:6070" -e OAUTH_CLIENT_ID=verify -e OAUTH_CLIENT_SECRET=unused \
  -e SESSION_SECRET="$(cat "$SECRETS/session")" -e SESSION_STORE_PATH=/tmp/sessions.db \
  gcs-api:verify >/dev/null
API="http://$(docker port "$RUN-api" 8080/tcp | head -1)"

say "wait for the startup resync"
for _ in $(seq 90); do
  st="$(docker run --rm --network "$RUN" alpine:3.24 wget -q -O - "http://$RUN-indexer:8081/status" 2>/dev/null || true)"
  case "$st" in *'"last":'*'"running":false'*|*'"running":false'*'"last":'*) break ;; esac
  sleep 2
done
echo "$st" | python3 -I -c 'import json,sys; l=json.load(sys.stdin)["last"]; print({k:l[k] for k in ("projects","indexed","unchanged","failed")})'
sleep 3 # zoekt-webserver picks up new shards via a directory watch

say "search and file checks per fixture user (own PAT)"
python3 -I tools/verify_search.py "$API" "$USERS_FILE" "$GITLAB_URL"
