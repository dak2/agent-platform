#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kubectl
for k in ANTHROPIC_API_KEY GEMINI_API_KEY XAI_API_KEY META_MODEL_API_KEY; do
  [[ -n "${!k:-}" ]] || { echo "$k missing in .env" >&2; exit 1; }
done

# Not a manifest file: keeps key values off disk.
log "Storing API keys in Secret 'llm-keys'"
kubectl -n kagent create secret generic llm-keys \
  --from-literal=ANTHROPIC_API_KEY="$ANTHROPIC_API_KEY" \
  --from-literal=GEMINI_API_KEY="$GEMINI_API_KEY" \
  --from-literal=XAI_API_KEY="$XAI_API_KEY" \
  --from-literal=META_MODEL_API_KEY="$META_MODEL_API_KEY" \
  --dry-run=client -o yaml | kubectl apply -f -

# Not after the agents: AgentTemplates read their systemPromptFrom key from it.
apply_prompts

log "Applying ModelConfig / Harness / Agent"
kubectl apply -f "$ROOT/agents/modelconfigs.yaml"
kubectl apply -f "$ROOT/agents/harness.yaml"
kubectl apply -f "$ROOT/agents/agents.yaml"

log "Applying scribe (local LLM; 09-local-llm.sh sets up Ollama and the route to the host)"
# Not left to 09-local-llm.sh alone: router references the scribe template as a subAgent.
kubectl apply -f "$ROOT/agents/local-llm.yaml"

log "Applying orchestration agents (conductor / router)"
kubectl apply -f "$ROOT/agents/orchestration.yaml"

# Not before the templates exist: the patch targets every AgentTemplate in the namespace.
apply_skills

log "Waiting for Ready"
for a in claude claude-reviewer gemini grok-bot scribe conductor router; do
  kubectl -n kagent wait "agent/$a" --for=condition=Ready --timeout=3m \
    || kubectl -n kagent get "agent/$a" -o jsonpath='{.status.conditions}'; echo
done
kagent agent list 2>/dev/null || kubectl -n kagent get agents
