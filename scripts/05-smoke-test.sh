#!/usr/bin/env bash
# Not another kagent CLI version: only 1.0.1 has Session commands.
# Not a reused Session: it freezes config at creation, so traces would miss telemetry changes.
source "$(dirname "$0")/lib.sh"
need kagent; need jq
mapfile -t SKIP < <(missing_agents)

for a in claude claude-reviewer gemini grok-bot scribe; do
  log "$a"
  if [[ " ${SKIP[*]} " == *" $a "* ]]; then echo "skip: ${AGENT_KEY[$a]} is empty in .env"; continue; fi
  if [[ $a == scribe ]] && ! kubectl -n llm get endpointslice ollama-host >/dev/null 2>&1; then
    echo "skip: run scripts/09-local-llm.sh first"; continue
  fi
  sid="$(kagent agent session create --agent "$a" -o json | jq -r '.session.id')"
  kagent agent invoke --session "$sid" --task "Reply with one short sentence: which model are you?" \
    || echo "!! $a failed — check kubectl -n kagent describe agent/$a and its ModelConfig"
done

if kubectl -n llm get endpointslice ollama-host >/dev/null 2>&1; then
  log "scribe: local model tool calling"
  sid="$(kagent agent session create --agent scribe -o json | jq -r '.session.id')"
  kagent agent invoke --session "$sid" --timeout 10m --task \
    "Use your write_file tool to create notes.md containing a 3-item Markdown checklist for setting up Ollama, then use read_file to read it back and reply with its content." \
    || echo "!! scribe tool call failed: model lacks tools support or num_ctx is too small (see docs/operations.md)"
fi

# Not grok-bot alone as the second voice: without XAI_API_KEY it is not deployed.
second=grok-bot; [[ " ${SKIP[*]} " == *" grok-bot "* ]] && second=claude-reviewer
log "conductor on $(orchestrator_model) (calls the other agents and merges)"
sid="$(kagent agent session create --agent conductor -o json | jq -r '.session.id')"
kagent agent invoke --session "$sid" --timeout 10m --task \
  "Ask gemini and $second separately: 'In one sentence, what is the biggest risk of running AI agents on Kubernetes?'. Then combine their answers and say who said what." \
  || echo "!! conductor failed — on muse it may reject tool calls (roadmap check 4); see Troubleshooting orchestration in docs/operations.md"

log "router (hands the conversation to a specialist)"
sid="$(kagent agent session create --agent router -o json | jq -r '.session.id')"
kagent agent invoke --session "$sid" --task "Brainstorm three names for a home-lab AI agent platform." \
  || echo "!! router failed — kubectl -n kagent describe agent/router"

cat <<'EOF'

Next, in Grafana (kubectl -n telemetry port-forward svc/kube-prometheus-stack-grafana 3000:80):
  Explore → Tempo  : { resource.service.name = "conductor" }   ← 1.0 uses one service name per agent
                     (claude / gemini / grok-bot / scribe / router / kagent-controller / agentgateway / ateapi …)
  Explore → Loki   : {service_name="ateapi"}          ← Actor state (resuming / running / suspended)
                     {service_name="agentgateway"}    ← router access log
  Explore → Prom   : gen_ai_invoke_agent_duration_seconds_count
                     agents_model_call_duration_seconds_count
                     ate_workerpool_ready_workers
                     sum by (method) (rate(kagent_grpc_server_requests_total[5m]))
EOF
