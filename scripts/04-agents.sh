#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kubectl
for k in ANTHROPIC_API_KEY GEMINI_API_KEY XAI_API_KEY META_MODEL_API_KEY; do
  [[ -n "${!k:-}" ]] || { echo ".env に $k が無い" >&2; exit 1; }
done

log "API キーを Secret 'llm-keys' に（キー値はファイルに残さない）"
kubectl -n kagent create secret generic llm-keys \
  --from-literal=ANTHROPIC_API_KEY="$ANTHROPIC_API_KEY" \
  --from-literal=GEMINI_API_KEY="$GEMINI_API_KEY" \
  --from-literal=XAI_API_KEY="$XAI_API_KEY" \
  --from-literal=META_MODEL_API_KEY="$META_MODEL_API_KEY" \
  --dry-run=client -o yaml | kubectl apply -f -

log "ModelConfig / Harness / Agent を適用"
kubectl apply -f "$ROOT/agents/modelconfigs.yaml"
kubectl apply -f "$ROOT/agents/harness.yaml"
kubectl apply -f "$ROOT/agents/agents.yaml"

log "Apply scribe (local LLM; 09-local-llm.sh sets up Ollama and the route to the host)"
# Not left to 09-local-llm.sh alone: router references the scribe template as a subAgent.
kubectl apply -f "$ROOT/agents/local-llm.yaml"

log "連携用エージェント（conductor / router）を適用"
kubectl apply -f "$ROOT/agents/orchestration.yaml"

log "Ready 待ち"
for a in claude gemini grok-bot muse scribe conductor router; do
  kubectl -n kagent wait "agent/$a" --for=condition=Ready --timeout=3m \
    || kubectl -n kagent get "agent/$a" -o jsonpath='{.status.conditions}'; echo
done
kagent agent list 2>/dev/null || kubectl -n kagent get agents
