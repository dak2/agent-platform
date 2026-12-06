#!/usr/bin/env bash
# 4 体それぞれに Session を作って 1 往復。Grafana / Tempo にトレースが出ることも確認する。
# 注意: kagent CLI は 1.0.1 を使う（公式: 他のリリースの CLI には Session コマンドが無い）。
#       telemetry を有効にした直後は Agent の再コンパイルが終わるまで待つ（04-agents.sh の Ready 待ち）。
#       Session は作成時のリビジョンを固定するので、設定を変えたら Session を作り直す。
source "$(dirname "$0")/lib.sh"
need kagent; need jq

for a in claude gemini grok-bot muse; do
  log "$a"
  sid="$(kagent agent session create --agent "$a" -o json | jq -r '.session.id')"
  kagent agent invoke --session "$sid" --task "Reply with one short sentence: which model are you?" \
    || echo "!! $a failed — kubectl -n kagent describe agent/$a と ModelConfig を確認"
done

log "conductor（他の 4 体を呼んで統合する）"
sid="$(kagent agent session create --agent conductor -o json | jq -r '.session.id')"
kagent agent invoke --session "$sid" --timeout 10m --task \
  "Ask gemini and grok-bot separately: 'In one sentence, what is the biggest risk of running AI agents on Kubernetes?'. Then combine their answers and say who said what." \
  || echo "!! conductor failed — README の「連携がうまく動かないとき」を参照"

log "router（専門家に会話を引き渡す）"
sid="$(kagent agent session create --agent router -o json | jq -r '.session.id')"
kagent agent invoke --session "$sid" --task "Brainstorm three names for a home-lab AI agent platform." \
  || echo "!! router failed — kubectl -n kagent describe agent/router"

cat <<'EOF'

次に Grafana (kubectl -n telemetry port-forward svc/kube-prometheus-stack-grafana 3000:80) で:
  Explore → Tempo  : { resource.service.name = "conductor" }   ← 1.0 は Agent ごとに service 名が分かれる
                     （claude / gemini / grok-bot / muse / router / kagent-controller / agentgateway / ateapi …）
  Explore → Loki   : {service_name="ateapi"}          ← Actor の状態遷移（resuming / running / suspended）
                     {service_name="agentgateway"}    ← router access log
  Explore → Prom   : gen_ai_invoke_agent_duration_seconds_count
                     agents_model_call_duration_seconds_count
                     ate_workerpool_ready_workers
                     sum by (method) (rate(kagent_grpc_server_requests_total[5m]))
EOF
