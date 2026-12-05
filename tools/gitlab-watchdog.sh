#!/usr/bin/env bash
# GitLab boot-race watchdog (no root needed). Owner: GIT-22.
# See knowledge/environment/gitlab.md.
#
# Cron (user factory):
#   @reboot     ~/.local/bin/gitlab-watchdog.sh
#   */5 * * * * ~/.local/bin/gitlab-watchdog.sh
#
# - container missing / not running      -> docker compose up -d
# - running but unhealthy twice in a row -> docker compose restart
# - starting / healthy                   -> nothing
# Pause on purpose: touch ~/.local/state/gitlab-watchdog/pause
set -euo pipefail

export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
COMPOSE_FILE=${GITLAB_COMPOSE_FILE:-/data/gitlab/docker-compose.yml}
CONTAINER=${GITLAB_CONTAINER:-gitlab}
STATE_DIR=${GITLAB_WATCHDOG_STATE:-$HOME/.local/state/gitlab-watchdog}
LOG="$STATE_DIR/watchdog.log"
STRIKES_FILE="$STATE_DIR/unhealthy-strikes"

mkdir -p "$STATE_DIR"
exec 9>"$STATE_DIR/lock"
flock -n 9 || exit 0   # another run is still busy

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >>"$LOG"; }

# keep the log small
if [ -f "$LOG" ] && [ "$(wc -l <"$LOG")" -gt 2000 ]; then
  tail -n 1000 "$LOG" >"$LOG.tmp" && mv "$LOG.tmp" "$LOG"
fi

if [ -e "$STATE_DIR/pause" ]; then
  exit 0
fi

# Docker itself may not be up yet right after boot; cron retries in 5 min.
if ! docker info >/dev/null 2>&1; then
  log "docker daemon not reachable; retry next run"
  exit 0
fi

running=$(docker inspect -f '{{.State.Running}}' "$CONTAINER" 2>/dev/null || echo missing)
health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$CONTAINER" 2>/dev/null || echo missing)

if [ "$running" != "true" ]; then
  log "container state running=$running health=$health -> compose up -d"
  echo 0 >"$STRIKES_FILE"
  if out=$(docker compose -f "$COMPOSE_FILE" up -d 2>&1); then
    log "compose up -d ok"
  else
    log "compose up -d FAILED (retry next run): $(echo "$out" | tail -n 3 | tr '\n' ' ')"
  fi
  exit 0
fi

case "$health" in
  unhealthy)
    strikes=$(( $(cat "$STRIKES_FILE" 2>/dev/null || echo 0) + 1 ))
    echo "$strikes" >"$STRIKES_FILE"
    if [ "$strikes" -ge 2 ]; then
      log "unhealthy $strikes runs in a row -> compose restart"
      echo 0 >"$STRIKES_FILE"
      docker compose -f "$COMPOSE_FILE" restart >>"$LOG" 2>&1 || log "compose restart FAILED"
    else
      log "unhealthy (strike $strikes); waiting one more run"
    fi
    ;;
  *)
    echo 0 >"$STRIKES_FILE"
    ;;
esac
