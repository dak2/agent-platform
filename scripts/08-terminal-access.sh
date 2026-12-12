#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kubectl; need jq; need curl

# Not without linger: the user service would stop at logout.
log "Forwarding kagent MCP to 127.0.0.1:8083"
mkdir -p ~/.config/systemd/user
sed "s#%h/.local/state/agent-platform/tools#$TOOLS#" \
  "$ROOT/systemd/kagent-mcp-forward.service" > ~/.config/systemd/user/kagent-mcp-forward.service
sudo loginctl enable-linger "$USER"
systemctl --user daemon-reload
systemctl --user enable --now kagent-mcp-forward.service
sleep 2

log "Installing kagent-chat and factory to ~/.local/bin"
install -Dm755 "$ROOT/bin/kagent-chat" ~/.local/bin/kagent-chat
# Not a copy: a link follows `git pull`, and factory finds the repo through it.
ln -sfn "$ROOT/bin/factory" ~/.local/bin/factory
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc ;; esac

log "Checking connectivity (one question to router)"
echo "Say hello in one short sentence." | ~/.local/bin/kagent-chat router --new \
  || echo "!! Failed. Check systemctl --user status kagent-mcp-forward"

if command -v claude >/dev/null; then
  log "Registering kagent MCP in Claude Code (user scope)"
  claude mcp add --scope user --transport http kagent http://127.0.0.1:8083/mcp || true
fi

cat <<'EOF'

Usage:
  kagent-chat              # talk to router
  kagent-chat conductor    # talk to conductor
  factory build            # give the factory a request (opens $EDITOR)
More: docs/operations.md (Talk to agents).
EOF
