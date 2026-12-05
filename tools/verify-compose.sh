#!/usr/bin/env bash
# GIT-16 end-to-end check of the production compose stack against the local GitLab.
# Runs against the RUNNING stack (`make up ENV_FILE=...`), through the reverse proxy only:
#   1. no secrets in any image (config, history, files)        3. browser: GitLab sign-in + search
#   2. route smoke test (make e2e)                              4. MCP over /mcp (and stdio) per user
#   5. GitLab hook endpoint accepts the configured secret       6. index volume survives down/up
# Needs: docker group, python3, node + web/node_modules (cd web && npm ci), seeded fixtures with
# ~/.secrets/gcs-fixture-users.json (test/fixtures/README.md). The env file holds the secrets; it is
# read here but values are never printed. Usage: tools/verify-compose.sh <env file>
set -euo pipefail
cd "$(dirname "$0")/.."
ENV_FILE="${1:?usage: tools/verify-compose.sh <env file>}"
USERS_FILE="${GCS_SECRETS_DIR:-$HOME/.secrets}/gcs-fixture-users.json"
COMPOSE=(docker compose --env-file "$ENV_FILE" -f deploy/compose/docker-compose.yml)
envval() { grep -E "^$1=" "$ENV_FILE" | tail -1 | cut -d= -f2-; }
PUBLIC_URL="$(envval PUBLIC_URL)"
say() { printf '\n== %s\n' "$*"; }

say "1. images: non-root, no secret in config, history or filesystem"
fail=0
TMPD="$(umask 077; mktemp -d)"; trap 'chmod -R u+w "$TMPD"; find "$TMPD" -delete' EXIT
# Secret values from the env file (never printed), one fixed-string pattern per line.
grep -E '^[A-Z_]*(SECRET|TOKEN|PASSWORD)[A-Z_]*=.' "$ENV_FILE" | cut -d= -f2- > "$TMPD/needles" || true
[ -s "$TMPD/needles" ] || { echo "FAIL no secret values in $ENV_FILE to scan for"; exit 1; }
for img in $("${COMPOSE[@]}" config --images | sort -u); do
  user="$(docker image inspect -f '{{.Config.User}}' "$img")"
  case "$user" in ""|root|0|0:*) echo "FAIL $img runs as root"; fail=1 ;; esac
  if docker image inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$img" | grep -E '^[A-Z_]*(SECRET|TOKEN|PASSWORD)[A-Z_]*=.' ; then
    echo "FAIL $img has a secret-named variable with a value"; fail=1
  fi
  if docker history --no-trunc --format '{{.CreatedBy}}' "$img" | grep -E -q 'glpat-|gloas-|(SECRET|TOKEN|PASSWORD)=[^ $]'; then
    echo "FAIL $img build history contains a secret"; fail=1
  fi
  # Scan the image filesystem on the host: no secret files, and no secret VALUE from the env file.
  root="$TMPD/fs"; mkdir -p "$root"
  cid="$(docker create "$img")"; docker export "$cid" | tar -x -C "$root" 2>/dev/null; docker rm "$cid" >/dev/null
  files="$(cd "$root" && find . \( -name .env -o -name '*.token' -o -name '*.pem' -o -name '*.key' \
    -o -name gcs-fixture-users.json -o -name .git \) ! -path './etc/ssl*' ! -path './usr/share/ca-certificates/*')"
  if [ -n "$files" ]; then echo "FAIL $img contains: $files"; fail=1; fi
  if grep -r -l -F -f "$TMPD/needles" "$root" 2>/dev/null | head -1 | grep -q .; then
    echo "FAIL $img contains the value of a secret from $ENV_FILE"; fail=1
  fi
  chmod -R u+w "$root"; find "$root" -mindepth 1 -delete
  echo "ok   $img (user $user, $(docker image inspect -f '{{.Size}}' "$img" | awk '{printf "%.0f MB", $1/1e6}'))"
done
[ $fail -eq 0 ] || exit 1

say "2. route smoke test"
E2E_SMOKE_ONLY=1 ENV_FILE="$ENV_FILE" bash e2e/run.sh

say "3. browser: sign in through GitLab OAuth, search, permissions"
node tools/verify_compose_ui.mjs "$PUBLIC_URL" "$USERS_FILE"

say "4. MCP through the proxy (/mcp) and over stdio"
NET="$("${COMPOSE[@]}" ps -q mcp | xargs docker inspect -f '{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}')"
python3 -I tools/verify_mcp.py "$PUBLIC_URL/mcp" "$USERS_FILE" \
  docker run -i --rm --read-only --cap-drop ALL --network "$NET" -e MCP_TRANSPORT=stdio -e GITLAB_TOKEN \
  -e GITLAB_URL="$(envval GITLAB_URL)" -e GITLAB_INTERNAL_URL="$(envval GITLAB_INTERNAL_URL)" \
  -e ZOEKT_URL=http://zoekt-webserver:6070 "$("${COMPOSE[@]}" config --images | grep /mcp:)"

say "5. GitLab hook endpoint (/hooks/gitlab) through the proxy"
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "$PUBLIC_URL/hooks/gitlab" -H 'X-Gitlab-Event: System Hook' -H 'X-Gitlab-Token: wrong' -d '{}')"
[ "$code" = 401 ] && echo "ok   wrong token -> 401" || { echo "FAIL wrong token -> $code, want 401"; exit 1; }
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "$PUBLIC_URL/hooks/gitlab" -H 'X-Gitlab-Event: System Hook' \
  -H "X-Gitlab-Token: $(envval GITLAB_HOOK_SECRET)" -H 'Content-Type: application/json' -d '{"event_name":"gcs_verify_noop"}')"
[[ "$code" =~ ^2 ]] && echo "ok   configured secret -> $code" || { echo "FAIL configured secret -> $code, want 2xx"; exit 1; }

say "6. index volume survives docker compose down/up"
before="$("${COMPOSE[@]}" exec -T indexer sh -c 'ls /data/index/shards | wc -l')"
"${COMPOSE[@]}" down >/dev/null 2>&1
"${COMPOSE[@]}" up -d --wait >/dev/null 2>&1
after="$("${COMPOSE[@]}" exec -T indexer sh -c 'ls /data/index/shards | wc -l')"
[ "$before" -gt 0 ] && [ "$before" = "$after" ] && echo "ok   $after shard files kept across down/up" \
  || { echo "FAIL shards before=$before after=$after"; exit 1; }
"${COMPOSE[@]}" ps --format '{{.Service}}: {{.Status}}'

echo; echo "verify-compose: OK"
