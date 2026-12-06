#!/usr/bin/env bash
# 監視画面をブラウザで開く
source "$(dirname "$0")/lib.sh"

GRAFANA="http://localhost:3000/d/agents-overview/agents-overview"
PROM="http://localhost:9090"

if ! curl -fsS -o /dev/null http://localhost:3000/api/health; then
  echo "Grafana に繋がらない。kind を作り直した直後なら数十秒待つか、"
  echo "  kubectl -n telemetry get pods   で起動状態を確認して。" >&2
  exit 1
fi

cat <<EOF
Grafana     : $GRAFANA   (admin / .env の GRAFANA_ADMIN_PASSWORD)
Prometheus  : $PROM
kagent UI   : 別ターミナルで \`kagent dashboard\`
EOF

xdg-open "$GRAFANA" >/dev/null 2>&1 &
