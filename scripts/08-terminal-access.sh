#!/usr/bin/env bash
# Rex / Orca などのターミナルから router を呼べるようにする
#   1. kagent の MCP を 127.0.0.1:8083 に常時フォワード（systemd ユーザーサービス）
#   2. kagent-chat を ~/.local/bin に入れる
#   3. Claude Code があれば kagent の MCP を登録
source "$(dirname "$0")/lib.sh"
need kubectl; need jq; need curl

log "kagent MCP を 127.0.0.1:8083 にフォワード（ログアウト中も動くよう linger を有効化）"
mkdir -p ~/.config/systemd/user
sed "s#/usr/local/bin/kubectl#$(command -v kubectl)#" \
  "$ROOT/systemd/kagent-mcp-forward.service" > ~/.config/systemd/user/kagent-mcp-forward.service
sudo loginctl enable-linger "$USER"
systemctl --user daemon-reload
systemctl --user enable --now kagent-mcp-forward.service
sleep 2

log "kagent-chat を ~/.local/bin に"
install -Dm755 "$ROOT/bin/kagent-chat" ~/.local/bin/kagent-chat
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc ;; esac

log "疎通確認（router に 1 問）"
echo "Say hello in one short sentence." | ~/.local/bin/kagent-chat router --new \
  || echo "!! 失敗。systemctl --user status kagent-mcp-forward を確認"

if command -v claude >/dev/null; then
  log "Claude Code に kagent の MCP を登録（ユーザー全体）"
  claude mcp add --scope user --transport http kagent http://127.0.0.1:8083/mcp || true
fi

cat <<'EOF'

使い方:
  kagent-chat              # router と会話
  kagent-chat conductor    # conductor と会話
Rex / Orca での設定は README の「ターミナル（Rex / Orca）から呼ぶ」を参照。
EOF
