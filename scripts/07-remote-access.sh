#!/usr/bin/env bash
# Not router port forwarding or a public tunnel: tailscale serve gives HTTPS inside the tailnet only,
# and Grafana / Prometheus still listen on 127.0.0.1 (kind-config.yaml).
source "$(dirname "$0")/lib.sh"

if ! command -v tailscale >/dev/null; then
  log "Installing Tailscale"
  curl -fsSL https://tailscale.com/install.sh | sh
fi

if ! tailscale status >/dev/null 2>&1; then
  log "Logging in to the tailnet (open the printed URL to approve)"
  sudo tailscale up
fi

log "Serving over HTTPS inside the tailnet"
sudo tailscale serve --bg --https=443  http://127.0.0.1:3000   # Grafana
sudo tailscale serve --bg --https=9090 http://127.0.0.1:9090   # Prometheus

HOST="$(tailscale status --json | jq -r '.Self.DNSName' | sed 's/\.$//')"

cat <<EOF

From a browser on another device in the same tailnet:
  Grafana    : https://${HOST}/d/agents-overview
  Prometheus : https://${HOST}:9090

If it does not open:
  - Enable MagicDNS and HTTPS Certificates at login.tailscale.com/admin/dns
  - Install Tailscale on the viewing device and log in with the same account
  - Status: tailscale serve status / stop: sudo tailscale serve reset
EOF
