#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kagent; need helm; need kubectl
: "${ANTHROPIC_API_KEY:?set ANTHROPIC_API_KEY in .env}"

log "Host-backed volumes for PostgreSQL and RustFS ($VOLUMES_DIR)"
kubectl apply -f "$ROOT/kagent/persistent-volumes.yaml"
# Not left Released after a reinstall: a Retain PV keeps the old claim UID and never binds the new PVC.
for pv in agent-platform-postgres agent-platform-rustfs; do
  if [[ "$(kubectl get pv "$pv" -o jsonpath='{.status.phase}')" == Released ]]; then
    kubectl patch pv "$pv" --type json -p '[{"op":"remove","path":"/spec/claimRef/uid"},{"op":"remove","path":"/spec/claimRef/resourceVersion"}]'
  fi
done

if helm status kagent -n kagent >/dev/null 2>&1; then
  log "kagent already installed"
else
  log "Installing kagent ${KAGENT_VERSION} + Agent Substrate"
  # Not the default provider (OpenAI): it needs OPENAI_API_KEY. Anthropic makes default-model-config use ANTHROPIC_API_KEY.
  kagent install --namespace kagent --provider Anthropic
fi

log "kagent → OTel Collector, Sessions never expire"
helm upgrade kagent oci://ghcr.io/kagent-dev/kagent/helm/kagent \
  --version "${KAGENT_VERSION#v}" -n kagent --reuse-values \
  -f "$ROOT/kagent/telemetry-values.yaml" \
  -f "$ROOT/kagent/sessions-values.yaml"

log "Agent Substrate → OTel Collector (traces, logs, metrics)"
for rel in substrate-atelet substrate; do
  helm upgrade "$rel" "oci://ghcr.io/kagent-dev/substrate/helm/$rel" \
    --version 1.0.0 -n ate-system --reuse-values \
    --set otel.endpoint="$OTEL_ENDPOINT" \
    --set otel.traces.samplingRatio=1.0 \
    --wait --timeout 10m
done

kubectl get pv agent-platform-postgres agent-platform-rustfs   # Bound = history on the host
kubectl -n kagent get pods
kubectl -n ate-system get pods
kubectl get workerpools -A 2>/dev/null || true
