#!/usr/bin/env bash
# Not another kagent CLI version: only 1.0.1 has Session commands.
# Not a reused Session: it freezes config at creation, so traces would miss telemetry changes.
source "$(dirname "$0")/lib.sh"
need kagent; need jq

for a in claude gemini grok-bot muse; do
  log "$a"
  sid="$(kagent agent session create --agent "$a" -o json | jq -r '.session.id')"
  kagent agent invoke --session "$sid" --task "Reply with one short sentence: which model are you?" \
    || echo "!! $a failed — check kubectl -n kagent describe agent/$a and its ModelConfig"
done

log "conductor (calls the other agents and merges)"
sid="$(kagent agent session create --agent conductor -o json | jq -r '.session.id')"
kagent agent invoke --session "$sid" --timeout 10m --task \
  "Ask gemini and grok-bot separately: 'In one sentence, what is the biggest risk of running AI agents on Kubernetes?'. Then combine their answers and say who said what." \
  || echo "!! conductor failed — see Troubleshooting orchestration in docs/operations.md"

log "router (hands the conversation to a specialist)"
sid="$(kagent agent session create --agent router -o json | jq -r '.session.id')"
kagent agent invoke --session "$sid" --task "Brainstorm three names for a home-lab AI agent platform." \
  || echo "!! router failed — kubectl -n kagent describe agent/router"

cat <<'EOF'

Next, in Grafana (kubectl -n telemetry port-forward svc/kube-prometheus-stack-grafana 3000:80):
  Explore → Tempo  : { resource.service.name = "conductor" }   ← 1.0 uses one service name per agent
                     (claude / gemini / grok-bot / muse / router / kagent-controller / agentgateway / ateapi …)
  Explore → Loki   : {service_name="ateapi"}          ← Actor state (resuming / running / suspended)
                     {service_name="agentgateway"}    ← router access log
  Explore → Prom   : gen_ai_invoke_agent_duration_seconds_count
                     agents_model_call_duration_seconds_count
                     ate_workerpool_ready_workers
                     sum by (method) (rate(kagent_grpc_server_requests_total[5m]))
EOF
