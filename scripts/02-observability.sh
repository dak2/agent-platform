#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need helm; need kubectl
O="$ROOT/observability"

helm repo add grafana https://grafana.github.io/helm-charts >/dev/null
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts >/dev/null
helm repo add open-telemetry https://open-telemetry.github.io/opentelemetry-helm-charts >/dev/null
helm repo update >/dev/null

# Not Helm 4's server-side apply: these chart versions predate Helm 4, and SSA rejects duplicate list keys that
# client-side apply tolerates. Later `helm upgrade` (09) keeps the method by default (--server-side=auto).
# https://helm.sh/docs/overview

log "Tempo"
helm upgrade --install tempo grafana/tempo --version 1.16.0 --server-side=false \
  -n telemetry --create-namespace -f "$O/tempo-values.yaml"

log "Loki"
helm upgrade --install loki grafana/loki --version 6.24.0 --server-side=false \
  -n telemetry -f "$O/loki-values.yaml"

log "kube-prometheus-stack (Prometheus + Grafana)"
helm upgrade --install kube-prometheus-stack prometheus-community/kube-prometheus-stack --version 75.6.1 --server-side=false \
  -n telemetry -f "$O/kube-prometheus-stack-values.yaml" \
  --set grafana.adminPassword="${GRAFANA_ADMIN_PASSWORD:-admin}" \
  --wait --timeout 10m

log "OpenTelemetry Collector"
helm upgrade --install otel-collector open-telemetry/opentelemetry-collector --version 0.172.0 --server-side=false \
  -n telemetry -f "$O/otel-collector-values.yaml"
kubectl apply -f "$O/otel-collector-servicemonitor.yaml"

log "Grafana dashboard 'Agents Overview'"
kubectl apply -f "$O/dashboards/agents-overview-configmap.yaml"

kubectl -n telemetry rollout status deploy/otel-collector --timeout=5m
kubectl -n telemetry get pods
