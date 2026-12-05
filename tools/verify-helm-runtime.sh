#!/usr/bin/env bash
# Runtime smoke test of the Helm chart's proxy routing without a cluster (GIT-17).
#   make images && tools/verify-helm.sh && tools/verify-helm-runtime.sh
# Runs the built images on a Docker network under the chart's Service names (release "gcs"), the
# indexer and zoekt-webserver sharing one network namespace and the index volume like the chart's
# search pod, and the proxy with the Caddyfile rendered by `helm template` (.cache/helm/default.Caddyfile).
# Then it checks every ADR-4 route through the proxy. Dummy credentials only; cleans up after itself.
set -euo pipefail
cd "$(dirname "$0")/.."
REG="${IMAGE_REGISTRY:-gitlab-code-search}"; TAG="${IMAGE_TAG:-dev}"
CURL=curlimages/curl:8.11.1@sha256:c1fe1679c34d9784c1b0d1e5f62ac0a79fca01fb6377cdd33e90473c6f9f9a69
P=gcs-gitlab-code-search; N=gcs-helm-smoke; R=$PWD/.cache/helm
[ -f "$R/default.Caddyfile" ] || { echo "run tools/verify-helm.sh first (renders $R/default.Caddyfile)"; exit 1; }
cleanup() { docker rm -f $(docker ps -aq --filter "name=^$N-") >/dev/null 2>&1 || true
  docker volume rm $N-index >/dev/null 2>&1 || true; docker network rm $N >/dev/null 2>&1 || true; }
cleanup; trap cleanup EXIT
docker network create $N >/dev/null
docker volume create $N-index >/dev/null
H=(--read-only --cap-drop ALL --security-opt no-new-privileges:true --tmpfs /tmp:size=64m --network $N -u 10001:10001)
CFG=(-e LOG_LEVEL=info -e PUBLIC_URL=https://search.example.com -e GITLAB_URL=http://gitlab.invalid -e GITLAB_INTERNAL_URL=
     -e ZOEKT_URL=http://$P-zoekt:6070 -e PERMISSION_CACHE_TTL=60s -e SEARCH_TIMEOUT=10s -e SEARCH_MAX_MATCHES=500)
docker run -d --name $N-landing "${H[@]}" --network-alias $P-landing "$REG/landing:$TAG" >/dev/null
docker run -d --name $N-web "${H[@]}" --network-alias $P-web "$REG/web:$TAG" >/dev/null
docker run --rm "${H[@]}" -v $N-index:/data/index --entrypoint /bin/sh "$REG/indexer:$TAG" -c "mkdir -p /data/index/shards"
docker run -d --name $N-indexer "${H[@]}" --network-alias $P-indexer --network-alias $P-zoekt -v $N-index:/data/index "${CFG[@]}" \
  -e LISTEN_ADDR=:8081 -e INDEX_DIR=/data/index -e INDEXER_RESYNC_INTERVAL=1h -e INDEXER_CONCURRENCY=2 \
  -e INDEXER_MAX_FILE_SIZE=2097152 -e GITLAB_HOOK_SECRET=dummy-hook-value "$REG/indexer:$TAG" >/dev/null
docker run -d --name $N-zoekt --read-only --cap-drop ALL --tmpfs /tmp -u 10001:10001 --network container:$N-indexer \
  -v $N-index:/data/index:ro "$REG/zoekt-webserver:$TAG" >/dev/null
docker run -d --name $N-api "${H[@]}" --network-alias $P-api "${CFG[@]}" -e LISTEN_ADDR=:8080 \
  -e SESSION_STORE_PATH=/tmp/sessions/sessions.db -e "OAUTH_SCOPES=openid profile read_api" -e SESSION_TTL=8h \
  -e COOKIE_SECURE=true -e OAUTH_CLIENT_ID=dummy -e OAUTH_CLIENT_SECRET=dummy -e "SESSION_SECRET=$(head -c32 /dev/urandom | base64)" \
  "$REG/api:$TAG" >/dev/null
docker run -d --name $N-mcp "${H[@]}" --network-alias $P-mcp "${CFG[@]}" -e LISTEN_ADDR=:8082 -e MCP_TRANSPORT=http "$REG/mcp:$TAG" >/dev/null
docker run -d --name $N-proxy "${H[@]}" -v "$R/default.Caddyfile:/etc/caddy/Caddyfile:ro" "$REG/proxy:$TAG" >/dev/null

code() { docker run --rm --network $N "$CURL" -s -o /dev/null -w "%{http_code}" "$@"; }
for _ in $(seq 30); do [ "$(code http://$N-proxy:8080/app/api/healthz)" = 200 ] && break; sleep 1; done
fail=0
for spec in "GET / 200 landing" "GET /app 308 web" "GET /app/ 200 web" "GET /app/api/healthz 200 api" \
            "GET /app/api/me 401 api" "POST /mcp 401 mcp" "POST /hooks/gitlab 401 indexer"; do
  read -r m path want who <<<"$spec"
  got="$(code -X "$m" "http://$N-proxy:8080$path")"
  if [ "$got" = "$want" ]; then echo "ok   $m $path -> $got ($who)"; else echo "FAIL $m $path -> $got, want $want ($who)"; fail=1; fi
done
hdr="$(docker run --rm --network $N "$CURL" -sI "http://$N-proxy:8080/")"
for h in "X-Frame-Options: DENY" "X-Content-Type-Options: nosniff" "Referrer-Policy: same-origin"; do
  grep -qi "^$h" <<<"$hdr" && echo "ok   header $h" || { echo "FAIL header $h missing"; fail=1; }
done
z="$(code "http://$P-zoekt:6070/healthz")"
[ "$z" = 200 ] && echo "ok   zoekt-webserver reachable as $P-zoekt:6070 (search pod)" || { echo "FAIL zoekt -> $z"; fail=1; }
if [ $fail -ne 0 ]; then docker ps -a --filter "name=^$N-" --format '{{.Names}} {{.Status}}'; echo "verify-helm-runtime: FAILED"; exit 1; fi
echo "verify-helm-runtime: OK"
