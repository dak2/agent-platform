#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ -f "$ROOT/.env" ]]; then
  set -a
  # shellcheck disable=SC1091
  source "$ROOT/.env"
  set +a
fi

KAGENT_VERSION="${KAGENT_VERSION:-v1.0.1}"
KIND_NODE_IMAGE="${KIND_NODE_IMAGE:-kindest/node:v1.37.0}"
CLUSTER_NAME="${CLUSTER_NAME:-agents}"
# Not under the repo: a fresh clone or `git clean` must not touch Session history.
VOLUMES_DIR="${VOLUMES_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/agent-platform/volumes}"
OTEL_ENDPOINT="http://otel-collector.telemetry.svc.cluster.local:4317"

log() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "missing: $1" >&2; exit 1; }; }

# Not one ConfigMap per agent: one key per prompts/<agent>.md keeps adding an agent to a new file only.
# https://kagent.dev/docs/kagent/latest/agents/system-prompts/
apply_prompts() { # [dir]
  log "Storing ${1:-$ROOT/prompts}/*.md in ConfigMap 'agent-prompts'"
  kubectl -n kagent create configmap agent-prompts --from-file="${1:-$ROOT/prompts}" \
    --dry-run=client -o yaml | kubectl apply -f -
}

# Not listed in each template: one file keeps all agents on the same skills, and skills/ stays auto-merge.
# Not removed by a later `kubectl apply` of agents/*.yaml: apply only prunes fields it set itself.
#   https://kubernetes.io/docs/tasks/manage-kubernetes-objects/declarative-config/#how-apply-calculates-differences-and-merges-changes
apply_skills() { # [patch-file]; sets SKILLS_CHANGED to the names of the templates it changed
  local t out
  SKILLS_CHANGED=()
  log "Patching ${1:-$ROOT/skills/kagent.yaml} into every AgentTemplate"
  for t in $(kubectl -n kagent get agenttemplates -o name); do
    out="$(kubectl -n kagent patch "$t" --type merge --patch-file "${1:-$ROOT/skills/kagent.yaml}")"
    [[ "$out" == *"(no change)"* ]] || { log "$out"; SKILLS_CHANGED+=("${t##*/}"); }
  done
}
