#!/usr/bin/env bash
# One command to bring the platform up.
#   scripts/up.sh             first run: numbered scripts in order; later (e.g. after reboot or down.sh): start only
#   scripts/up.sh --setup     rerun the numbered scripts (after git pull or a .env change)
#   scripts/up.sh --no-llm    skip 09 (scribe on the host GPU)
#   scripts/up.sh --smoke     also run 05 (spends tokens)
# Not a copy of the numbered scripts: they stay the one place each step lives; this only orders them.
source "$(dirname "$0")/lib.sh"
S="$ROOT/scripts"
STATE="${XDG_STATE_HOME:-$HOME/.local/state}/agent-platform"
# Not a bare flag file: it holds the node's container ID, so a recreated cluster reruns setup by itself.
MARK="$STATE/up.done"
NODE="$CLUSTER_NAME-control-plane"

SETUP=0 LLM=1 SMOKE=0
for arg in "$@"; do
  case "$arg" in
    --setup) SETUP=1 ;;
    --no-llm) LLM=0 ;;
    --smoke) SMOKE=1 ;;
    *) echo "usage: $0 [--setup] [--no-llm] [--smoke]" >&2; exit 1 ;;
  esac
done

node_id() { docker inspect -f '{{.Id}}' "$NODE" 2>/dev/null || true; }
start_unit() { # [--user] unit
  local scope=() s=sudo
  [[ $1 == --user ]] && { scope=(--user); s=; shift; }
  # Not every installed unit: one left disabled (e.g. the harness timer before a spend cap) stays off.
  systemctl "${scope[@]}" is-enabled --quiet "$1" 2>/dev/null || return 0
  systemctl "${scope[@]}" is-active --quiet "$1" && return 0
  log "Starting $1"
  $s systemctl "${scope[@]}" start "$1"
}
wait_ready() { # namespace...
  local ns
  # Not rollout status: it rejects OnDelete StatefulSets. Not every pod: finished Job pods and evicted pods never turn Ready.
  for ns in "$@"; do
    kubectl -n "$ns" wait pod --all --field-selector=status.phase!=Succeeded,status.phase!=Failed --for=condition=Ready --timeout=5m >/dev/null \
      || { kubectl -n "$ns" get pods >&2; return 1; }
  done
}

# Not left to a rerun by hand: 00 exits after adding the docker group, and nothing after it can work.
if [[ $SETUP == 1 || ! -x "$TOOLS/bin/kind" ]] || ! command -v docker >/dev/null || ! id -nG | grep -qw docker; then
  "$S/00-prereqs.sh"
  id -nG | grep -qw docker || { echo "Then run $0 again." >&2; exit 1; }
  PATH="$TOOLS/bin:$PATH"
fi

if [[ -n "$(node_id)" && "$(docker inspect -f '{{.State.Running}}' "$NODE")" != true ]]; then
  log "Starting kind node $NODE"
  docker start "$NODE" >/dev/null
fi
if [[ -n "$(node_id)" ]]; then
  kubectl config use-context "kind-$CLUSTER_NAME" >/dev/null
  log "Waiting for the API server"
  for _ in $(seq 1 60); do kubectl get --raw /readyz >/dev/null 2>&1 && break; sleep 2; done
  kubectl get --raw /readyz >/dev/null
fi

if [[ $SETUP == 1 || -z "$(node_id)" || "$(cat "$MARK" 2>/dev/null)" != "$(node_id)" ]]; then
  # Not 09 before 02 and 03: it needs the Prometheus operator CRDs and kagent's ModelConfig.
  "$S/01-cluster.sh"
  "$S/02-observability.sh"
  "$S/03-kagent.sh"
  "$S/04-agents.sh"
  if [[ $LLM == 1 ]] && command -v nvidia-smi >/dev/null && nvidia-smi >/dev/null 2>&1; then
    "$S/09-local-llm.sh"
  else
    log "Skipping 09 (--no-llm or no working nvidia-smi): scribe stays unreachable"
  fi
  "$S/08-terminal-access.sh"
  if [[ -n "${SLACK_APP_TOKEN:-}" ]]; then "$S/10-intake.sh"; else log "Skipping 10: SLACK_APP_TOKEN is empty"; fi
  mkdir -p "$STATE"
  node_id > "$MARK"
else
  log "Cluster already set up: starting only (rerun the numbered scripts with --setup)"
  # Not stopped by reboot: these are enabled. down.sh stops them.
  start_unit ollama.service
  start_unit nvidia_gpu_exporter.service
  start_unit --user kagent-mcp-forward.service
  start_unit --user intake.service
  start_unit --user harness-loop.timer
fi

log "Waiting for workloads"
wait_ready telemetry ate-system kagent
kubectl -n kagent wait agent --all --for=condition=Ready --timeout=5m >/dev/null \
  || kubectl -n kagent get agents
[[ $SMOKE == 1 ]] && "$S/05-smoke-test.sh"

cat <<EOF

Up.
  Grafana : http://localhost:3000/d/agents-overview   (admin / GRAFANA_ADMIN_PASSWORD)
  Agents  : kubectl -n kagent get agents   |   kagent-chat
  Check   : scripts/doctor.sh
  Stop    : scripts/down.sh
EOF
