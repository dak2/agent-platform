#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

GRAFANA="http://localhost:3000/d/agents-overview/agents-overview"
PROM="http://localhost:9090"

if ! curl -fsS -o /dev/null http://localhost:3000/api/health; then
  echo "Cannot reach Grafana. After recreating kind, wait a minute or check:"
  echo "  kubectl -n telemetry get pods" >&2
  exit 1
fi

cat <<EOF
Grafana     : $GRAFANA   (admin / GRAFANA_ADMIN_PASSWORD in .env)
Prometheus  : $PROM
kagent UI   : run \`kagent dashboard\` in another terminal
EOF

xdg-open "$GRAFANA" >/dev/null 2>&1 &
