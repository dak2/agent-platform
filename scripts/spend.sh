#!/usr/bin/env bash
# Estimated model spend over the last 24h from Prometheus token counters, priced by observability/prices.json.
# Exit 0 under FACTORY_DAILY_USD_CAP, 2 at or over it, 1 when spend is unknown (fail closed).
# --since <unix-ts>: spend from then to now, no cap check (eval/run).
# Not the providers' billing APIs: Anthropic's needs an admin key, Gemini has none; Console limits are the backstop.
source "$(dirname "$0")/lib.sh"
need kubectl; need jq

CAP="${FACTORY_DAILY_USD_CAP:-}"
WINDOW=24h
SINCE=false
if [[ "${1:-}" == --since ]]; then
  [[ "${2:-}" =~ ^[0-9]+$ ]] || { echo "--since needs a unix timestamp" >&2; exit 1; }
  # Not two raw counter readings: delta_to_cumulative drops a stream idle 5m, so its counter restarts mid-eval and a raw diff undercounts; increase() handles resets.
  #   https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/deltatocumulativeprocessor
  SINCE=true; CAP=0; WINDOW="$(( $(date +%s) - $2 > 0 ? $(date +%s) - $2 : 1 ))s"
fi
[[ $CAP =~ ^[0-9]+([.][0-9]+)?$ ]] || { echo "FACTORY_DAILY_USD_CAP must be a number in .env" >&2; exit 1; }
PRICES="${FACTORY_PRICES:-$ROOT/observability/prices.json}"
# Not port-forwards: same API server service proxy as doctor.sh.
PROM="/api/v1/namespaces/telemetry/services/http:kube-prometheus-stack-prometheus:9090/proxy"

query() { # promql -> result array; exits 1 if Prometheus does not answer
  local out
  out=$(kubectl get --raw "$PROM/api/v1/query?query=$(jq -rn --arg q "$1" '$q|@uri')") \
    || { echo "Prometheus unreachable: spend unknown" >&2; exit 1; }
  jq -e '.status == "success"' <<<"$out" >/dev/null || { echo "Prometheus query failed: $1" >&2; exit 1; }
  jq -c '.data.result' <<<"$out"
}

# Not zero spend when the Collector is down: no spans means no counters, which would read as $0.
up=$(query 'sum(up{namespace="telemetry",service="otel-collector"})')
jq -e '.[0].value[1] // "0" | tonumber >= 1' <<<"$up" >/dev/null \
  || { echo "otel-collector is not scraped by Prometheus: spend unknown" >&2; exit 1; }

# Not every call: a failed call reports no usage and is not billed.
calls=$(query "sum by (gen_ai_request_model) (increase(agents_model_call_duration_seconds_count{error_type=\"\"}[$WINDOW]))")
in=$(query "sum by (gen_ai_request_model) (increase(agents_model_input_tokens_total[$WINDOW]))")
out=$(query "sum by (gen_ai_request_model) (increase(agents_model_output_tokens_total[$WINDOW]))")

r="$(mktemp)"; trap 'rm -f "$r"' EXIT
jq -n --argjson calls "$calls" --argjson in "$in" --argjson out "$out" \
  --slurpfile p "$PRICES" --arg cap "$CAP" --arg window "$WINDOW" '
  def by_model($r): reduce $r[] as $x ({}; .[$x.metric.gen_ai_request_model // ""] += ($x.value[1] | tonumber));
  (by_model($in)) as $i | (by_model($out)) as $o
  | ([$i, $o | keys[]] | unique) as $models
  | ($p[0].models) as $price
  | {
      window: $window,
      cap_usd: ($cap | tonumber),
      model_calls: (by_model($calls) | add // 0),
      # Not only "no tokens at all": one model without usage (e.g. a new provider adapter) would read as $0.
      usage_missing: [by_model($calls) | to_entries[] | select(.value > 0) | .key | select(IN($models[]) | not)],
      unpriced: [$models[] | select($price[.] == null)],
      by_model: (reduce $models[] as $m ({}; .[$m] = {
        input_tokens: ($i[$m] // 0), output_tokens: ($o[$m] // 0),
        usd: ((($i[$m] // 0) * ($price[$m].input // 0) + ($o[$m] // 0) * ($price[$m].output // 0)) / 1e6)
      }))
    }
  | .spend_usd = ([.by_model[].usd] | add // 0)' >"$r"
cat "$r"

if jq -e '.usage_missing | length > 0' "$r" >/dev/null; then
  echo "model calls without token counts for: $(jq -r '.usage_missing | join(", ")' "$r"); check the Collector (02) and roadmap check 18" >&2; exit 1
fi
if jq -e '.unpriced | length > 0' "$r" >/dev/null; then
  echo "no price for: $(jq -r '.unpriced | join(", ")' "$r"); add it to $PRICES" >&2; exit 1
fi
$SINCE && exit 0
if jq -e '.spend_usd >= .cap_usd' "$r" >/dev/null; then
  echo "spend \$$(jq -r '.spend_usd' "$r") in $WINDOW reached cap \$$CAP" >&2; exit 2
fi
