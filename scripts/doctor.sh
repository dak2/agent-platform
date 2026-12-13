#!/usr/bin/env bash
# Checks the "Unverified on hardware" table in docs/roadmap.md against the running cluster.
# Run after 00-05 (and 09 for scribe): most checks read the traces and metrics 05 produced.
#   scripts/doctor.sh            read-only, no tokens spent
#   scripts/doctor.sh --active   also 10-12: invokes agents (tokens) and edits then restores gemini.md
# Prints a Markdown report and saves it under ~/.local/state/agent-platform/. Exit 1 if any check FAILs.
source "$(dirname "$0")/lib.sh"
need kubectl; need jq; need curl

ACTIVE=0
case "${1:-}" in
  --active) ACTIVE=1 ;;
  "") ;;
  *) echo "usage: $0 [--active]" >&2; exit 1 ;;
esac

NS=kagent
# Not port-forwards: the API server's service proxy needs no local ports and no cleanup.
PROM="/api/v1/namespaces/telemetry/services/http:kube-prometheus-stack-prometheus:9090/proxy"
TEMPO="/api/v1/namespaces/telemetry/services/http:tempo:3100/proxy"
MCP_URL="${KAGENT_MCP_URL:-http://127.0.0.1:8083/mcp}"
STATE="${XDG_STATE_HOME:-$HOME/.local/state}/agent-platform"
REPORT="$STATE/doctor-$(date +%Y%m%d-%H%M%S).md"

rows=(); fails=0
res() { # id status note
  rows+=("| $1 | $2 | $3 |")
  if [[ $2 == FAIL ]]; then fails=$((fails + 1)); fi
  printf '%-3s %-5s %s\n' "$1" "$2" "$3"
}

prom() {
  kubectl get --raw "$PROM/api/v1/query?query=$(jq -rn --arg q "$1" '$q|@uri')" 2>/dev/null \
    | jq -r '.data.result[0].value[1] // empty' || true
}
traces() {
  local end; end=$(date +%s)
  kubectl get --raw "$TEMPO/api/search?q=$(jq -rn --arg q "$1" '$q|@uri')&start=$((end - 86400))&end=$end&limit=20" 2>/dev/null \
    | jq -r '(.traces // []) | length' || true
}
pos() { [[ -n "$1" ]] && awk -v v="$1" 'BEGIN { exit !(v > 0) }'; }
calls() { prom "sum(agents_model_call_duration_seconds_count{service_name=\"$1\"})"; }
errs() { prom "sum(agents_model_call_duration_seconds_count{service_name=\"$1\",error_type!=\"\"})"; }
tools() { prom "sum(agents_tool_call_duration_seconds_count{service_name=\"$1\"${2:+,$2}})"; }

model_ok() { # id agent what
  local n e; n=$(calls "$2"); e=$(errs "$2")
  if ! pos "$n"; then res "$1" SKIP "no model calls from $2 yet: run 05"
  elif pos "$e"; then res "$1" FAIL "$3: $e of $n model calls from $2 failed (Tempo: { resource.service.name = \"$2\" && status = error })"
  else res "$1" PASS "$3: $n model calls from $2, none failed"
  fi
}

# Not stderr in the result: go run's download lines would break the JSON. Errors go to $ERR.
ERR="$(mktemp)"; trap 'rm -f "$ERR"' EXIT
orch() {
  if [[ -x "$ROOT/bin/orchestrator" ]]; then "$ROOT/bin/orchestrator" "$@"
  elif command -v orchestrator >/dev/null; then orchestrator "$@"
  else (cd "$ROOT" && go run ./cmd/orchestrator "$@")
  fi
}
probe() { orch probe "$@" 2>"$ERR"; }
why() { jq -r "$1" <<<"$2" 2>/dev/null | grep . || tail -n1 "$ERR"; }

ctx="$(kubectl config current-context 2>/dev/null || true)"
# Not any cluster: --active edits the agent-prompts ConfigMap, and results from another cluster would mislead.
[[ "$ctx" == "kind-$CLUSTER_NAME" ]] \
  || { echo "kubectl context is '${ctx:-none}', want kind-$CLUSTER_NAME: kubectl config use-context kind-$CLUSTER_NAME" >&2; exit 1; }

kubectl get --raw "$PROM/api/v1/status/buildinfo" >/dev/null 2>&1 \
  || { echo "Prometheus is not reachable through the API server: run 02 first" >&2; exit 1; }

log "1  extra Collector metrics"
if ! kubectl -n telemetry rollout status deploy/otel-collector --timeout=10s >/dev/null 2>&1; then
  res 1 FAIL "otel-collector is not ready: kubectl -n telemetry logs deploy/otel-collector"
else
  m=$(prom 'count(agents_model_call_duration_seconds_count)'); t=$(prom 'count(agents_tool_call_duration_seconds_count)')
  o=$(prom 'count(gen_ai_invoke_agent_duration_seconds_count)')
  if pos "$m" && pos "$t"; then res 1 PASS "agents_model_call: $m series, agents_tool_call: $t series"
  # Not FAIL on an empty tool_call alone: with no tool calls at all it is empty too; Tempo tells them apart.
  elif pos "$m" && pos "$(traces '{ name =~ "execute_tool .*" }')"; then
    res 1 FAIL "execute_tool spans are in Tempo but agents_tool_call has no series: its IsMatch condition matches nothing"
  elif pos "$m"; then res 1 SKIP "agents_model_call: $m series; no tool call spans yet (see 2 and 4)"
  elif pos "$o"; then res 1 FAIL "official metric exists but agents_model_call has no series: the IsMatch condition matches nothing"
  else res 1 SKIP "no span metrics yet: run 05"
  fi
fi

log "2  conductor -> invoke_agent -> member Sessions"
# Not gemini/grok-bot invoke counts: 05 also calls them directly, so they would pass without conductor.
n=$(tools conductor 'gen_ai_tool_name=~".*invoke_agent.*"')
e=$(tools conductor 'gen_ai_tool_name=~".*invoke_agent.*",error_type!=""')
if ! pos "$(calls conductor)"; then res 2 SKIP "conductor has no model calls yet: run 05"
elif ! pos "$n"; then res 2 FAIL "conductor answered but never called invoke_agent (see 4)"
elif pos "$e"; then res 2 FAIL "$e of $n conductor invoke_agent calls failed (Tempo: { resource.service.name = \"conductor\" && name =~ \"execute_tool.*\" && status = error })"
else res 2 PASS "conductor made $n invoke_agent calls, none failed"
fi

log "3  GenAI span attributes"
miss=()
pos "$(prom 'count(agents_model_call_duration_seconds_count{gen_ai_request_model!=""})')" || miss+=(gen_ai.request.model)
# Not without tool spans: no tool call says nothing about the attribute; 1 covers that case.
if pos "$(prom 'count(agents_tool_call_duration_seconds_count)')"; then
  pos "$(prom 'count(agents_tool_call_duration_seconds_count{gen_ai_tool_name!=""})')" || miss+=(gen_ai.tool.name)
fi
pos "$(traces '{ span.gen_ai.usage.input_tokens != nil }')" || miss+=(gen_ai.usage.input_tokens)
if ! pos "$(prom 'count(agents_model_call_duration_seconds_count)')"; then res 3 SKIP "no model call spans yet: run 05"
elif (( ${#miss[@]} )); then res 3 FAIL "missing: ${miss[*]}; look up real names in Tempo and fix the dashboard"
else res 3 PASS "gen_ai.request.model, gen_ai.tool.name, gen_ai.usage.* present"
fi

log "4  muse (Meta Model API) with tools"
if ! has_key META_MODEL_API_KEY; then res 4 SKIP "META_MODEL_API_KEY empty: conductor and router run on claude"
else for a in conductor router; do
  # Not model calls alone: muse could drop the tools and answer in text, and every call would still succeed.
  if pos "$(calls "$a")" && ! pos "$(errs "$a")" && ! pos "$(tools "$a")"; then
    res 4 FAIL "$a on muse answered without calling a tool: muse may ignore tools/tool_choice"
  else model_ok 4 "$a" "$a on muse, $(tools "$a") tool calls"
  fi
done; fi

log "5  Gemini"
model_ok 5 gemini "gemini"

log "6  Grok over Chat Completions"
if ! has_key XAI_API_KEY; then res 6 SKIP "XAI_API_KEY empty: grok-bot not deployed"
else model_ok 6 grok-bot "grok-bot"
fi

log "7  egress to host Ollama"
if ! kubectl -n llm get endpointslice ollama-host >/dev/null 2>&1; then res 7 SKIP "scribe not installed: run 09"
else model_ok 7 scribe "scribe via ollama.llm.svc"
fi

log "8  qwen tool calls"
if ! kubectl -n llm get endpointslice ollama-host >/dev/null 2>&1; then res 8 SKIP "scribe not installed: run 09"
else
  t=$(prom 'sum(agents_tool_call_duration_seconds_count{service_name="scribe",gen_ai_tool_name=~"write_file|read_file"})')
  if pos "$t"; then res 8 PASS "scribe made $t write_file/read_file calls"
  elif pos "$(calls scribe)"; then res 8 FAIL "scribe answered but called no tools: model lacks tools support or num_ctx too small"
  else res 8 SKIP "no scribe calls yet: run 05"
  fi
fi

log "9  GPU exporter metric"
if ! kubectl -n telemetry get scrapeconfig host-gpu >/dev/null 2>&1; then res 9 SKIP "no host-gpu ScrapeConfig: run 09"
elif pos "$(prom 'count(nvidia_smi_memory_total_bytes{job="host-gpu"})')"; then res 9 PASS "nvidia_smi_memory_total_bytes present"
elif pos "$(prom 'count({job="host-gpu"})')"; then res 9 FAIL "host-gpu is scraped but has no nvidia_smi_memory_total_bytes: fix the VRAM panel query"
else res 9 FAIL "host-gpu has no samples: is nvidia_gpu_exporter running and reachable from kind?"
fi

if (( ! ACTIVE )); then
  for i in 10 11 12; do res "$i" SKIP "needs --active"; done
else
  log "10 orchestrator over MCP + reply protocol"
  if ! curl -s -o /dev/null --max-time 5 "$MCP_URL"; then
    res 10 FAIL "$MCP_URL is not reachable: systemctl --user start kagent-mcp-forward"
  # Not the probe's default list: it includes grok-bot, which is absent without XAI_API_KEY.
  elif out=$(probe claude claude-reviewer gemini $(has_key XAI_API_KEY && echo grok-bot)); then
    res 10 PASS "$(jq -r 'map(.agent) | join(", ")' <<<"$out") replied with session_id and the JSON line"
  else
    res 10 FAIL "$(why 'map(select(.ok | not) | "\(.agent): \(.error)") | join("; ")' "$out")"
  fi

  log "11 prompt ConfigMap edit -> new revision"
  # Not a template annotation: kagent 1.0.1 hashes compiled config only, so metadata never makes a revision.
  # Same edit as sync-prompts.sh (one trailing newline on gemini.md), then restored to the original text.
  before=$(kubectl -n "$NS" get agent gemini -o jsonpath='{.status.desiredRevision}' 2>/dev/null || true)
  orig=$(kubectl -n "$NS" get configmap agent-prompts -o json 2>/dev/null | jq -c '.data["gemini.md"] // empty' || true)
  set_gemini() { kubectl -n "$NS" patch configmap agent-prompts --type merge \
    -p "$(jq -nc --argjson v "$1" '{data: {"gemini.md": $v}}')" >/dev/null; }
  # Not abort under set -e: the report must still be written with the rows so far.
  wait_gemini() { # jq condition on .status with $b=before; prints the last status
    local deadline=$((SECONDS + ${DOCTOR_REVISION_TIMEOUT:-180})) s=""
    until s=$(kubectl -n "$NS" get agent gemini -o json | jq -c '.status')
      jq -e --arg b "$before" "$1" <<<"$s" >/dev/null; do
      (( SECONDS >= deadline )) && { echo "$s"; return 1; }
      sleep 5
    done
    echo "$s"
  }
  if [[ -z "$before" ]]; then res 11 SKIP "agent/gemini has no revision yet: run 04"
  elif [[ -z "$orig" ]]; then res 11 FAIL "ConfigMap agent-prompts has no gemini.md: run 04"
  elif ! set_gemini "$(jq -c '. + "\n"' <<<"$orig")"; then res 11 FAIL "cannot patch ConfigMap agent-prompts"
  else
    ok=0; s=$(wait_gemini '.desiredRevision != $b and .latestSuccessfulRevision == .desiredRevision') && ok=1
    set_gemini "$orig" || true
    if (( ! ok )); then res 11 FAIL "no new ready revision after editing gemini.md: $(jq -c '.conditions // .' <<<"$s")"
    elif ! wait_gemini '.desiredRevision == $b and .latestSuccessfulRevision == $b' >/dev/null; then
      res 11 FAIL "new revision $(jq -r .desiredRevision <<<"$s") built, but gemini did not return to $before after the restore"
    else res 11 PASS "agent/gemini: $before -> $(jq -r .desiredRevision <<<"$s") -> back on restore"
    fi
  fi

  log "12 claude on a Go Harness runs Go in its sandbox"
  h=$(kubectl -n "$NS" get agent claude -o jsonpath='{.spec.harnessRef.name}' 2>/dev/null || true)
  # Not kagent-go only: with CLAUDE_CODE_OAUTH_TOKEN, 04 puts claude on claude-code, which carries Go too.
  if [[ "$h" != kagent-go && "$h" != claude-code ]]; then res 12 FAIL "agent/claude harnessRef is '${h:-none}', want kagent-go or claude-code"
  elif out=$(probe -sandbox claude); then res 12 PASS "Go runs from /tmp and \$HOME is writable (nonce hash matched)"
  else res 12 FAIL "$(why '.[0] | "\(.error) got: \(.got)"' "$out")"
  fi
fi

log "13 Session history on host PVs"
bad=()
for pv in agent-platform-postgres agent-platform-rustfs; do
  [[ $(kubectl get pv "$pv" -o jsonpath='{.status.phase}' 2>/dev/null) == Bound ]] || bad+=("$pv")
done
if (( ${#bad[@]} )); then res 13 FAIL "not Bound: ${bad[*]} (kubectl describe pv; check storageClassName/claimRef)"
else res 13 TODO "PVs Bound. Still by hand: note a Session id, kind delete cluster, run 01-04, then kagent agent session list"
fi

log "14 shared skills image loaded by every Agent"
pin=$(awk '$1 == "oci:" { print $2; exit }' "$ROOT/skills/kagent.yaml")
none='{"items":[]}'
tpls=$(kubectl -n "$NS" get agenttemplates -o json 2>/dev/null || echo "$none")
agents=$(kubectl -n "$NS" get agents -o json 2>/dev/null || echo "$none")
miss=$(jq -r --arg p "$pin" '.items[] | select([.spec.plugins[]?.source.oci] | index($p) | not) | .metadata.name' <<<"$tpls" | xargs)
# Not a Ready check alone: an Agent can stay Ready on an older revision while the new one fails to pull.
stale=$(jq -r '.items[] | select(.status.desiredRevision == null or .status.latestSuccessfulRevision != .status.desiredRevision) | .metadata.name' <<<"$agents" | xargs)
if [[ $(jq '.items | length' <<<"$tpls") == 0 ]]; then res 14 FAIL "no AgentTemplates in $NS (cluster down or 04 not run)"
elif [[ -n "$miss" ]]; then res 14 FAIL "no $pin on: $miss (scripts/apply-skills.sh)"
elif [[ -n "$stale" ]]; then res 14 FAIL "no ready revision with skills: $stale (kubectl -n $NS get agent <name> -o jsonpath='{.status.conditions}'; GHCR pull or 'failed to load skills')"
else res 14 PASS "every AgentTemplate pins $pin and every Agent is ready on it"
fi

log "15 pinned host tools in use"
# Not `command -v` alone: a stray /usr/local/bin/kind before the flake build would pass it.
have_docker=$(docker version --format '{{.Server.Version}}' 2>/dev/null || true)
have_containerd=$(dpkg-query -W -f='${Version}' containerd.io 2>/dev/null || true)
if [[ ! -x "$TOOLS/bin/kind" ]]; then res 15 FAIL "no $TOOLS (run 00-prereqs.sh)"
elif ! cmp -s "$ROOT/flake.lock" "$TOOLS.flake.lock"; then res 15 FAIL "tools built from an older flake.lock (run 00-prereqs.sh)"
elif [[ "$(command -v kind)" != "$TOOLS/bin/kind" ]]; then res 15 FAIL "kind resolves to $(command -v kind), not $TOOLS"
elif [[ "$have_docker" != "$DOCKER_VERSION" ]]; then res 15 FAIL "Docker '$have_docker', want $DOCKER_VERSION"
elif [[ "${have_containerd%%~*}" != "$CONTAINERD_VERSION" ]]; then res 15 FAIL "containerd.io '$have_containerd', want $CONTAINERD_VERSION"
else res 15 PASS "tools from flake.lock, Docker $have_docker, containerd $CONTAINERD_VERSION"
fi

log "20 codex signed in with ChatGPT; its sandbox denies auth.json and network"
# Not a model call: the check must not spend plan quota, and login plus sandbox are what fail on a new host.
if ! has_key GITHUB_PUSH_TOKEN; then res 20 FAIL "GITHUB_PUSH_TOKEN empty in .env: codex's runner cannot clone or push"
elif ! command -v codex >/dev/null; then res 20 FAIL "no codex on PATH (run 00-prereqs.sh)"
elif out=$(orch codex-check 2>&1); then res 20 PASS "$out"
else res 20 FAIL "${out//$'\n'/ }"
fi

mkdir -p "$STATE"
{
  echo "# doctor $(date -Is)"
  echo
  echo "kagent $KAGENT_VERSION, cluster $CLUSTER_NAME, main $(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null)"
  echo
  echo "| # | Status | Note |"
  echo "|---|---|---|"
  printf '%s\n' "${rows[@]}"
} >"$REPORT"
log "report: $REPORT (# = row in docs/roadmap.md)"
(( fails == 0 ))
