#!/usr/bin/env bash
# Rolls prompts/ out to running agents and waits until each affected Agent has a new ready revision.
# Not a rollout restart: kagent has no Deployment per agent; it builds a revision per prompt change.
#   https://kagent.dev/docs/kagent/latest/agents/system-prompts/
#   https://kagent.dev/docs/kagent/latest/agents/agent-harness/
# Running Sessions keep their old revision; only new Sessions get the new prompt.
source "$(dirname "$0")/lib.sh"
need kubectl; need jq; need sha256sum

DIR="${1:-$ROOT/prompts}"
TIMEOUT="${PROMPT_SYNC_TIMEOUT:-300}"
NS=kagent

old="$(kubectl -n "$NS" get configmap agent-prompts -o json 2>/dev/null || echo '{}')"
new="$(kubectl -n "$NS" create configmap agent-prompts --from-file="$DIR" --dry-run=client -o json)"
mapfile -t changed < <(jq -rn --argjson a "$old" --argjson b "$new" \
  '($a.data // {}) as $o | ($b.data // {}) as $n | ($o + $n | keys[]) | select($o[.] != $n[.])')
if (( ${#changed[@]} == 0 )); then log "prompts unchanged"; exit 0; fi
log "changed prompts: ${changed[*]}"

templates="$(kubectl -n "$NS" get agenttemplates -o json)"
agents="$(kubectl -n "$NS" get agents -o json)"
keys="$(printf '%s\n' "${changed[@]}" | jq -R . | jq -s .)"

# An Agent is affected if its template, or a subAgent template under it, loads a changed key.
mapfile -t affected < <(jq -rn --argjson t "$templates" --argjson a "$agents" --argjson k "$keys" '
  ($t.items | map({key: .metadata.name, value: .}) | from_entries) as $by
  | def key(n): $by[n].spec.systemPromptFrom | select(.name == "agent-prompts") | .key;
  $a.items[]
  | .spec.template.ref.name as $root
  | ([$root] + [$by[$root].spec.tools[]?.subAgent.templateRef.name // empty]) as $names
  | select([$names[] | key(.)] | any(. as $x | $k | index($x)))
  | "\(.metadata.name) \(.status.desiredRevision // "")"')

apply_prompts "$DIR"

# Not trusting a ConfigMap watch: the docs do not say the controller watches systemPromptFrom
# ConfigMaps. A changed annotation on the template triggers a reconcile either way.
for k in "${changed[@]}"; do
  sum="$(jq -rn --argjson b "$new" --arg k "$k" '$b.data[$k] // ""' | sha256sum | cut -c1-16)"
  jq -rn --argjson t "$templates" --arg k "$k" \
    '$t.items[] | select(.spec.systemPromptFrom.name == "agent-prompts" and .spec.systemPromptFrom.key == $k) | .metadata.name' \
    | while read -r tpl; do
        kubectl -n "$NS" annotate agenttemplate "$tpl" --overwrite "agent-platform/prompt-sha256=$sum" >/dev/null
      done
done

(( ${#affected[@]} )) || { log "no Agent uses the changed prompts"; exit 0; }
deadline=$((SECONDS + TIMEOUT))
for entry in "${affected[@]}"; do
  read -r name before <<<"$entry"
  until s="$(kubectl -n "$NS" get agent "$name" -o json | jq -c '.status')" \
      && jq -e --arg b "$before" '.desiredRevision != null and .desiredRevision != $b
                                  and .latestSuccessfulRevision == .desiredRevision' <<<"$s" >/dev/null; do
    if (( SECONDS >= deadline )); then
      echo "!! agent/$name has no new ready revision after ${TIMEOUT}s: $s" >&2
      echo "   Debug: kubectl -n $NS get agent $name -o jsonpath='{.status.conditions}'" >&2
      exit 1
    fi
    sleep "${PROMPT_SYNC_POLL:-5}"
  done
  log "agent/$name ready on $(jq -r .desiredRevision <<<"$s")"
done
