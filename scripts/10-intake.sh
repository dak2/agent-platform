#!/usr/bin/env bash
# Not a Slack HTTP endpoint or open port: intake dials Slack over Socket Mode.
# https://docs.slack.dev/apis/events-api/using-socket-mode/
source "$(dirname "$0")/lib.sh"
need go; need gh

: "${SLACK_APP_TOKEN:?create the app from slack/manifest.yaml, then set SLACK_APP_TOKEN (xapp-) in .env}"
: "${SLACK_BOT_TOKEN:?install the app, then set SLACK_BOT_TOKEN (xoxb-) in .env}"
: "${FACTORY_SLACK_OWNERS:?set your Slack member ID in .env}"

log "Building orchestrator and intake"
(cd "$ROOT" && go build -o bin/orchestrator ./cmd/orchestrator && go build -o bin/intake ./cmd/intake)

# Not without linger: the user service would stop at logout (08 enables it).
log "Installing user service intake"
mkdir -p ~/.config/systemd/user
sed -e "s#%h/Dev/Sources/agent-platform#$ROOT#g" -e "s#%h/.local/state/agent-platform/tools#$TOOLS#g" "$ROOT/systemd/intake.service" > ~/.config/systemd/user/intake.service
systemctl --user daemon-reload
systemctl --user enable --now intake.service
systemctl --user restart intake.service

cat <<'MSG'

In Slack, DM the Factory app or mention it in a channel it was invited to:
  research what changed in kagent 1.0.1
  build add a --json flag to kagent-chat
Logs: journalctl --user -u intake -f
MSG
