#!/usr/bin/env bash
# 別デバイス（ノート PC・スマホ）のブラウザから監視画面を見るための公開設定。
# Tailscale の tailnet 内だけに HTTPS で出す。ルーターのポート開放は不要で、外出先からも見られる。
# Grafana / Prometheus 自体は 127.0.0.1 待ち受けのまま（kind-config.yaml）なので、tailnet 以外からは届かない。
source "$(dirname "$0")/lib.sh"

if ! command -v tailscale >/dev/null; then
  log "Tailscale を入れる"
  curl -fsSL https://tailscale.com/install.sh | sh
fi

if ! tailscale status >/dev/null 2>&1; then
  log "tailnet にログイン（表示される URL をブラウザで開いて承認）"
  sudo tailscale up
fi

log "tailnet 内に HTTPS で公開"
sudo tailscale serve --bg --https=443  http://127.0.0.1:3000   # Grafana
sudo tailscale serve --bg --https=9090 http://127.0.0.1:9090   # Prometheus

HOST="$(tailscale status --json | jq -r '.Self.DNSName' | sed 's/\.$//')"

cat <<EOF

別デバイス（同じ tailnet にログイン済み）のブラウザで:
  Grafana    : https://${HOST}/d/agents-overview
  Prometheus : https://${HOST}:9090

うまく開けないとき:
  - Tailscale 管理画面 (login.tailscale.com/admin/dns) で MagicDNS と HTTPS Certificates を有効化
  - 見る側のデバイスにも Tailscale を入れて同じアカウントでログイン
  - 公開状況の確認: tailscale serve status / 停止: sudo tailscale serve reset
EOF
