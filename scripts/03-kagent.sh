#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kagent; need helm; need kubectl
: "${ANTHROPIC_API_KEY:?.env に ANTHROPIC_API_KEY を設定}"

if helm status kagent -n kagent >/dev/null 2>&1; then
  log "kagent はインストール済み"
else
  log "kagent ${KAGENT_VERSION} + Agent Substrate をインストール（CLI / 評価用経路）"
  # 既定 provider は OpenAI（OPENAI_API_KEY が要る）。--provider で Anthropic にし、
  # 作られる default-model-config も Anthropic にする（キーは ANTHROPIC_API_KEY から読まれる）
  kagent install --namespace kagent --provider Anthropic
fi

log "kagent → OTel Collector"
helm upgrade kagent oci://ghcr.io/kagent-dev/kagent/helm/kagent \
  --version "${KAGENT_VERSION#v}" -n kagent --reuse-values \
  -f "$ROOT/kagent/telemetry-values.yaml"

log "Agent Substrate → OTel Collector（traces / logs / metrics を一括で有効化）"
for rel in substrate-atelet substrate; do
  helm upgrade "$rel" "oci://ghcr.io/kagent-dev/substrate/helm/$rel" \
    --version 1.0.0 -n ate-system --reuse-values \
    --set otel.endpoint="$OTEL_ENDPOINT" \
    --set otel.traces.samplingRatio=1.0 \
    --wait --timeout 10m
done

kubectl -n kagent get pods
kubectl -n ate-system get pods
kubectl get workerpools -A 2>/dev/null || true
