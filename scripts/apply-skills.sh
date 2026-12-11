#!/usr/bin/env bash
# Patches skills/kagent.yaml into every AgentTemplate and waits until each Agent has a new ready revision.
# Running Sessions keep their old revision; only new Sessions get the new skills.
source "$(dirname "$0")/lib.sh"
need kubectl; need jq

PATCH="${1:-$ROOT/skills/kagent.yaml}"
TIMEOUT="${SKILLS_SYNC_TIMEOUT:-300}"
NS=kagent

templates="$(kubectl -n "$NS" get agenttemplates -o json)"
agents="$(kubectl -n "$NS" get agents -o json)"
apply_skills "$PATCH"
(( ${#SKILLS_CHANGED[@]} )) || { log "skills unchanged"; exit 0; }
changed="$(printf '%s\n' "${SKILLS_CHANGED[@]}" | jq -R . | jq -s .)"

# Not every Agent: one whose templates were already patched gets no new revision, and waiting on it would time out.
mapfile -t affected < <(jq -rn --argjson t "$templates" --argjson a "$agents" --argjson c "$changed" '
  ($t.items | map({key: .metadata.name, value: .}) | from_entries) as $by
  | $a.items[]
  | .spec.template.ref.name as $root
  | select([$root, ($by[$root].spec.tools[]?.subAgent.templateRef.name // empty)] | any(. as $x | $c | index($x)))
  | "\(.metadata.name) \(.status.desiredRevision // "")"')

deadline=$((SECONDS + TIMEOUT))
for entry in "${affected[@]}"; do
  read -r name rev <<<"$entry"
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
