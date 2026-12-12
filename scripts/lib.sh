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
DOCKER_VERSION="${DOCKER_VERSION:-29.10.2}"
# Not left floating: containerd.io is a separate package, and its restart takes the kind node down with it.
CONTAINERD_VERSION="${CONTAINERD_VERSION:-2.4.3-1}"
# Not the tag alone: kind release notes require the digest, a tag can be re-pushed. Default of kind 0.33.0.
# https://github.com/kubernetes-sigs/kind/releases
KIND_NODE_IMAGE="${KIND_NODE_IMAGE:-kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5}"
CLUSTER_NAME="${CLUSTER_NAME:-agents}"
# Not under the repo: a fresh clone or `git clean` must not touch Session history.
VOLUMES_DIR="${VOLUMES_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/agent-platform/volumes}"
OTEL_ENDPOINT="http://otel-collector.telemetry.svc.cluster.local:4317"

STATE="${XDG_STATE_HOME:-$HOME/.local/state}/agent-platform"
# Host CLIs pinned by flake.lock, linked by 00-prereqs.sh.
# Not left to the caller's PATH: systemd units and fresh shells must run the same versions as `nix develop`.
TOOLS="$STATE/tools"
if [[ -d "$TOOLS/bin" ]]; then
  PATH="$TOOLS/bin:$PATH"
  cmp -s "$ROOT/flake.lock" "$TOOLS.flake.lock" || echo "warning: flake.lock changed; rerun scripts/00-prereqs.sh" >&2
fi
# Not cgo: Nix's go defaults CGO_ENABLED=1 and the host has no gcc; nothing here needs C.
# https://pkg.go.dev/cmd/cgo
export CGO_ENABLED="${CGO_ENABLED:-0}"

# Not required keys: an empty one skips its agent, and rerunning 04 after filling it in adds the agent.
declare -A AGENT_KEY=([grok-bot]=XAI_API_KEY)
has_key() { [[ -n "${!1:-}" ]]; }
missing_agents() { local a; for a in "${!AGENT_KEY[@]}"; do has_key "${AGENT_KEY[$a]}" || echo "$a"; done; }
# Not muse without its key: conductor/router would fail every call. claude is the documented fallback.
# Not claude: conductor and router are ADK agents, which cannot use the Claude plan, so claude there bills the API key.
orchestrator_model() { if has_key META_MODEL_API_KEY; then echo muse; else echo gemini; fi; }

# Not a git commit: .env and uncommitted edits also change what 04 deploys.
# Not the whole .env: host-only keys (codex's push token, harness loop, Slack) never reach the cluster.
agent_config_hash() {
  (cd "$ROOT" && cat agents/*.yaml prompts/* skills/kagent.yaml 2>/dev/null
    grep -Ev '^(GITHUB_PUSH_TOKEN|FACTORY_|SLACK_)' .env 2>/dev/null) | sha256sum | cut -d' ' -f1
}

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
