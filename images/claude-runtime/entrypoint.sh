#!/bin/sh
# Not ANTHROPIC_API_KEY: kagent 1.0.1 always sets it from the ModelConfig, and Claude Code prefers it over
#   CLAUDE_CODE_OAUTH_TOKEN, so the Claude plan would never be used. The gateway injects the plan token.
#   https://code.claude.com/docs/en/authentication#authentication-precedence
set -eu
unset ANTHROPIC_API_KEY
: "${CLAUDE_CODE_OAUTH_TOKEN:?set by Harness claude-code}"
exec /usr/local/bin/kagent-claude "$@"
