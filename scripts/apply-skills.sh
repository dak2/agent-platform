#!/usr/bin/env bash
# Patches skills/kagent.yaml into every AgentTemplate and waits until each Agent has a new ready revision.
# Running Sessions keep their old revision; only new Sessions get the new skills.
source "$(dirname "$0")/lib.sh"
need kubectl; need jq

PATCH="${1:-$ROOT/skills/kagent.yaml}"
TIMEOUT="${SKILLS_SYNC_TIMEOUT:-300}"
NS=kagent

before="$(kubectl -n "$NS" get agents -o json | jq -c '[.items[] | {name: .metadata.name, rev: (.status.desiredRevision // "")}]')"
apply_skills "$PATCH"
(( SKILLS_CHANGED )) || { log "skills unchanged"; exit 0; }

deadline=$((SECONDS + TIMEOUT))
jq -r '.[] | "\(.name) \(.rev)"' <<<"$before" | while read -r name rev; do
  until s="$(kubectl -n "$NS" get agent "$name" -o json | jq -c '.status')" \
      && jq -e --arg b "$rev" '.desiredRevision != null and .desiredRevision != $b
                               and .latestSuccessfulRevision == .desiredRevision' <<<"$s" >/dev/null; do
    if (( SECONDS >= deadline )); then
      echo "!! agent/$name has no new ready revision after ${TIMEOUT}s: $s" >&2
      echo "   Debug: kubectl -n $NS get agent $name -o jsonpath='{.status.conditions}'" >&2
      exit 1
    fi
    sleep "${SKILLS_SYNC_POLL:-5}"
  done
  log "agent/$name ready on $(jq -r .desiredRevision <<<"$s")"
done
