#!/usr/bin/env bash
# One command to take the platform down. scripts/up.sh brings it back.
#   scripts/down.sh            stop host services and the kind node; everything stays as it is
#   scripts/down.sh --delete   also delete the cluster; Session history stays in $VOLUMES_DIR, up.sh rebuilds the rest
# Not an option to purge history: that stays a deliberate rm (docs/operations.md, Session history).
source "$(dirname "$0")/lib.sh"
NODE="$CLUSTER_NAME-control-plane"

DELETE=0
case "${1:-}" in
  --delete) DELETE=1 ;;
  "") ;;
  *) echo "usage: $0 [--delete]" >&2; exit 1 ;;
esac

stop_unit() { # [--user] unit
  local scope=() s=sudo
  [[ $1 == --user ]] && { scope=(--user); s=; shift; }
  systemctl "${scope[@]}" is-active --quiet "$1" || return 0
  log "Stopping $1"
  $s systemctl "${scope[@]}" stop "$1"
}

# Not after the node: intake and the harness timer would start runs against a cluster that is going away.
stop_unit --user harness-loop.timer
stop_unit --user harness-loop.service
stop_unit --user intake.service
stop_unit --user kagent-mcp-forward.service
# Not left loaded: the model holds GPU memory until Ollama stops.
stop_unit ollama.service
stop_unit nvidia_gpu_exporter.service

if [[ "$(docker inspect -f '{{.State.Running}}' "$NODE" 2>/dev/null)" == true ]]; then
  # Not the default 10s: the node's systemd stops PostgreSQL first, and a kill mid-write leaves it to WAL recovery.
  # https://docs.docker.com/reference/cli/docker/container/stop/
  log "Stopping kind node $NODE (Session history stays in $VOLUMES_DIR)"
  docker stop -t 120 "$NODE" >/dev/null
fi

if [[ $DELETE == 1 ]]; then
  log "Deleting kind cluster '$CLUSTER_NAME' (history kept in $VOLUMES_DIR)"
  kind delete cluster --name "$CLUSTER_NAME"
fi

log "Down. Start again: scripts/up.sh"
