#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kubectl
need jq
for k in ANTHROPIC_API_KEY GEMINI_API_KEY; do
  has_key "$k" || { echo "$k missing in .env" >&2; exit 1; }
done
mapfile -t SKIP < <(missing_agents)
for a in "${SKIP[@]}"; do
  echo "!! ${AGENT_KEY[$a]} is empty in .env: skipping $a. Fill it in and rerun 04 to add it." >&2
done
ORCH_MODEL="$(orchestrator_model)"
[[ $ORCH_MODEL == muse ]] \
  || echo "!! META_MODEL_API_KEY is empty in .env: conductor and router run on claude instead of muse. Fill it in and rerun 04 to switch." >&2
skip_json="$(printf '%s\n' "${SKIP[@]}" | jq -R 'select(. != "")' | jq -sc .)"

# Not sed on YAML: kubectl parses the manifests, jq drops skipped agents and sets the orchestrator model.
render() { # file
  kubectl create --dry-run=client -o json -f "$1" | jq --argjson skip "$skip_json" --arg m "$ORCH_MODEL" '
    (if .kind == "List" then .items else [.] end)
    | map(select((.metadata.name | IN($skip[])) | not)
      | if .kind == "AgentTemplate" and (.metadata.name | IN("conductor", "router")) then
          .spec.modelConfig.name = $m
          | .spec.tools |= map(select((.subAgent.name // "" | IN($skip[])) | not))
        else . end)
    | {apiVersion: "v1", kind: "List", items: .}'
}

# Not a manifest file: keeps key values off disk.
log "Storing API keys in Secret 'llm-keys'"
kubectl -n kagent create secret generic llm-keys \
  --from-literal=ANTHROPIC_API_KEY="$ANTHROPIC_API_KEY" \
  --from-literal=GEMINI_API_KEY="$GEMINI_API_KEY" \
  --from-literal=XAI_API_KEY="${XAI_API_KEY:-}" \
  --from-literal=META_MODEL_API_KEY="${META_MODEL_API_KEY:-}" \
  --dry-run=client -o yaml | kubectl apply -f -

# Not the raw token: git sends Basic auth, so the gateway needs base64("x-access-token:<token>").
#   https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#using-a-personal-access-token-on-the-command-line
if has_key GITHUB_PUSH_TOKEN; then
  log "Storing claude's push token in Secret 'github-push'"
  # Not --from-literal: argv is readable in /proc by any local process while kubectl runs.
  printf 'x-access-token:%s' "$GITHUB_PUSH_TOKEN" | base64 -w0 \
    | kubectl -n kagent create secret generic github-push --from-file=basic=/dev/stdin --dry-run=client -o yaml \
    | kubectl apply -f -
else
  echo "!! GITHUB_PUSH_TOKEN is empty in .env: claude cannot reach GitHub, so build runs escalate. Fill it in and rerun 04." >&2
  # Not left in place: a removed token must stop pushes.
  kubectl -n kagent delete secret github-push --ignore-not-found
fi
kubectl apply -f "$ROOT/agents/github-push.yaml"

# Not after the agents: AgentTemplates read their systemPromptFrom key from it.
apply_prompts

log "Applying ModelConfig / Harness / Agent"
kubectl apply -f "$ROOT/agents/modelconfigs.yaml"
kubectl apply -f "$ROOT/agents/harness.yaml"
render "$ROOT/agents/agents.yaml" | kubectl apply -f -
for a in "${SKIP[@]}"; do
  # Not left running: an agent deployed before its key was removed would fail every call.
  kubectl -n kagent delete agent,agenttemplate "$a" --ignore-not-found
done

log "Applying scribe (local LLM; 09-local-llm.sh sets up Ollama and the route to the host)"
# Not left to 09-local-llm.sh alone: router references the scribe template as a subAgent.
kubectl apply -f "$ROOT/agents/local-llm.yaml"

log "Applying orchestration agents (conductor / router)"
render "$ROOT/agents/orchestration.yaml" | kubectl apply -f -

# Not before the templates exist: the patch targets every AgentTemplate in the namespace.
apply_skills

log "Waiting for Ready"
for a in claude claude-reviewer gemini grok-bot scribe conductor router; do
  [[ " ${SKIP[*]} " == *" $a "* ]] && continue
  kubectl -n kagent wait "agent/$a" --for=condition=Ready --timeout=3m \
    || kubectl -n kagent get "agent/$a" -o jsonpath='{.status.conditions}'; echo
done
kagent agent list 2>/dev/null || kubectl -n kagent get agents

# Not checked here: `factory` compares it before each run and warns that the agents run an old config.
mkdir -p "$STATE"
agent_config_hash > "$STATE/04.applied"
