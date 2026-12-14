#!/usr/bin/env bash
# Not a GitHub Actions workflow: eval needs the desktop cluster, which hosted runners cannot reach.
# Not merging without eval/run: no eval means every PR waits for a human (fail closed).
source "$(dirname "$0")/lib.sh"
need git; need gh; need jq; need go; need kubectl

: "${FACTORY_BOT:?claude GitHub login}" "${FACTORY_HUMANS:?comma-separated human logins}"
REPO="${GITHUB_REPOSITORY:-dak2/agent-platform}"
WORK="$STATE/harness"
ORCH="$ROOT/bin/orchestrator"
mkdir -p "$WORK"
export GITHUB_TOKEN="${GITHUB_TOKEN:-$(gh auth token)}"

exec 9>"$WORK/lock"
# Not wait: a second pass would eval and merge the same PRs twice.
flock -n 9 || { echo "harness loop already running"; exit 0; }

# Not run past the daily cap: every pass spends on propose and eval, and the timer would repeat it.
# Not on unknown spend either: spend.sh exits 1 then, and so does the pass (fail closed).
over_budget() {
  local rc=0
  "$ROOT/scripts/spend.sh" >"$WORK/spend.json" || rc=$?
  case $rc in
    0) return 1 ;;
    2) log "daily spend cap reached: $(jq -r '"$\(.spend_usd) of $\(.cap_usd)"' "$WORK/spend.json"); skipping model calls"; return 0 ;;
    *) echo "!! spend unknown; stopping the pass" >&2; exit 1 ;;
  esac
}
over_budget && exit 0

checkout() { # ref dir
  rm -rf "$2"; git -C "$ROOT" worktree prune
  git -C "$ROOT" worktree add -q --detach "$2" "$1"
}

git -C "$ROOT" fetch -q origin main
checkout origin/main "$WORK/main"
# Not the local checkout: Gate lives in protected internal/factory, so judge with main's copy, like eval/run.
(cd "$WORK/main" && go build -o "$ORCH" ./cmd/orchestrator)

sync_main() {
  # Not only after auto-merges: human merges and reverts change prompts too, and a no-op costs one kubectl get.
  "$ROOT/scripts/sync-prompts.sh" "$WORK/main/prompts"
  "$ROOT/scripts/apply-skills.sh" "$WORK/main/skills/kagent.yaml"
}
log "sync prompts and skills from main"
sync_main

log "harvest human interventions"
"$ORCH" harvest -repo "$REPO"

over_budget && exit 0
log "propose fixes for recurring failures"
"$ORCH" propose || echo "!! propose failed; continuing with open PRs"

run_eval() { # dir out sha
  local c="$WORK/cache/$JUDGE_ID-$3.json"
  # Not re-run a seen SHA: passes repeat on a timer, and each eval costs model calls.
  if [[ ! -s "$c" ]]; then
    # Not the PR's eval/run: a PR could rewrite its own judge. Always run the copy taken from main.
    # Not inherit stdin: it is the PR list, and a judge reading stdin would swallow the remaining PRs.
    # Not stderr to the log only: its last orchestrator line becomes the PR status, e.g. an uncovered prompt.
    if ! EVAL_LOG="$c.dev.jsonl" "$WORK/judge/run" "$1" >"$c.tmp" </dev/null 2>"$WORK/eval.err"; then
      cat "$WORK/eval.err" >&2; return 1
    fi
    cat "$WORK/eval.err" >&2
    mv "$c.tmp" "$c"
  fi
  cp "$c" "$2"
}

cached() { [[ -s "$WORK/cache/$JUDGE_ID-$1.json" ]]; }

status() { # sha state description
  gh api -X POST "repos/$REPO/statuses/$1" -f state="$2" -f context=eval -f description="$3" >/dev/null
}

rm -rf "$WORK/judge"
if [[ ! -x "$WORK/main/eval/run" ]]; then
  echo "no eval/run on main: auto-merge disabled, PRs wait for a human"; exit 0
fi
cp -r "$WORK/main/eval" "$WORK/judge"
# Not in the repo: codex clones it, so held-out tasks there would be visible to the proposer.
HOLDOUT="${FACTORY_HOLDOUT:-${XDG_CONFIG_HOME:-$HOME/.config}/agent-platform/eval-holdout}"
export EVAL_MAIN="$WORK/main" EVAL_ORCHESTRATOR="$ORCH" EVAL_HOLDOUT="$HOLDOUT"
[[ -d "$HOLDOUT" ]] || echo "no held-out tasks in $HOLDOUT: every PR waits for a human"
# Not the SHA alone: a new eval set on main, or new held-out tasks, must re-judge every PR.
holdout_id="$( (cd "$HOLDOUT" 2>/dev/null && find . -name '*.json' -type f | LC_ALL=C sort | xargs -r sha256sum) | sha256sum | cut -c1-12)"
JUDGE_ID="$(git -C "$WORK/main" rev-parse HEAD:eval)-$holdout_id"
mkdir -p "$WORK/cache"
over_budget && exit 0
run_eval "$WORK/main" "$WORK/main.json" "$(git -C "$WORK/main" rev-parse HEAD)"

# Not the head alone: claude can push to its branch after review; the orchestrator's last Reviewed-SHA trailer names what was reviewed.
prs="$(gh api "repos/$REPO/pulls?state=open&per_page=100" \
  --jq ".[] | select(.user.login == \"$FACTORY_BOT\")
    | \"\(.number) \(.head.sha) \((.body // \"\") | [scan(\"(?m)^Reviewed-SHA: ([0-9a-f]{40})$\")] | last // [\"-\"] | .[0]) \(.html_url)\"")"
while read -r num sha reviewed url; do
  [[ -n "${num:-}" ]] || continue
  # Not mid-PR: a merge's watch and revert below must finish once started.
  over_budget && break
  log "PR #$num"
  [[ "$reviewed" == "$sha" ]] || { log "PR #$num: head $sha is not the reviewed $reviewed; human merge"; continue; }
  git -C "$ROOT" fetch -q origin "pull/$num/head"
  checkout "$sha" "$WORK/pr"
  base="$(git -C "$ROOT" merge-base origin/main "$sha")"
  # Not rename detection: a rename lists only its new path and would hide a deleted protected file.
  git -C "$ROOT" diff --no-renames --name-only "$base" "$sha" >"$WORK/paths"
  lines="$(git -C "$ROOT" diff --no-renames --numstat "$base" "$sha" | awk '{a+=$1+$2} END {print a+0}')"

  seen=false; cached "$sha" && seen=true
  if ! run_eval "$WORK/pr" "$WORK/pr.json" "$sha"; then
    status "$sha" error "$( (grep -hE '^(orchestrator|eval/run):' "$WORK/eval.err" || echo 'eval failed to run') | tail -n1 | cut -c1-140)"; continue
  fi
  devlog="$WORK/cache/$JUDGE_ID-$sha.json.dev.jsonl"
  # Not only on close: the next proposal for this cluster reads why this SHA was held (dev replies only).
  reject() { $seen || "$ORCH" record -kind eval-reject -ref "$url" -sha "$sha" -text "$1" -log "$devlog" <"$WORK/paths"; }
  # Not re-post on a cache hit: one status per SHA, not one per pass.
  if "$ORCH" watch -before "$WORK/main.json" -after "$WORK/pr.json" >"$WORK/verdict.json"; then
    $seen || status "$sha" success "$(jq -r '"score \(.before) -> \(.after)"' "$WORK/verdict.json")"
  else
    why="$(jq -r '"regressed: \(.regressions | join(","))"' "$WORK/verdict.json")"
    $seen || status "$sha" failure "$(cut -c1-140 <<<"$why")"
    reject "$why"
    continue
  fi

  if ! "$ORCH" gate -before "$WORK/main.json" -after "$WORK/pr.json" -lines "$lines" <"$WORK/paths" >"$WORK/gate.json"; then
    why="$(jq -r '.reason // empty' "$WORK/gate.json" 2>/dev/null || true)"
    log "PR #$num: human merge: ${why:-gate failed}"
    [[ -z "$why" ]] || reject "$why"
    continue # Not merged here: Gate said human, so CODEOWNERS review decides.
  fi
  # Not only the required checks: path-filtered ones (skills-image pin) cannot be required, yet must pass.
  bad="$(gh api "repos/$REPO/commits/$sha/check-runs?per_page=100" \
    --jq '[.check_runs[] | select(.conclusion | IN("success", "skipped", "neutral") | not) | .name] | join(",")')"
  [[ -z "$bad" ]] || { log "PR #$num: checks not green: $bad"; continue; }
  # Not merge without sha: a push after eval would merge code nobody evaluated.
  gh api -X PUT "repos/$REPO/pulls/$num/merge" -f merge_method=squash -f sha="$sha" >/dev/null || continue
  "$ORCH" record -kind auto-merge -ref "$url" <"$WORK/paths"

  log "watch PR #$num on main"
  git -C "$ROOT" fetch -q origin main
  checkout origin/main "$WORK/main"
  # Not eval before sync: the post-merge eval must run on the prompts that were just merged.
  sync_main
  run_eval "$WORK/main" "$WORK/after.json" "$(git -C "$WORK/main" rev-parse HEAD)" || { echo "!! post-merge eval failed; check by hand"; exit 1; }
  if "$ORCH" watch -before "$WORK/main.json" -after "$WORK/after.json"; then
    cp "$WORK/after.json" "$WORK/main.json"; continue
  fi

  log "revert PR #$num"
  merged="$(gh api "repos/$REPO/pulls/$num" --jq .merge_commit_sha)"
  br="harness/revert-$num"
  checkout origin/main "$WORK/revert"
  git -C "$WORK/revert" switch -q -c "$br"
  git -C "$WORK/revert" revert --no-edit "$merged"
  git -C "$WORK/revert" push -q origin "$br"
  rurl="$(gh api -X POST "repos/$REPO/pulls" -f title="Revert PR #$num: eval regressed after merge" \
    -f head="$br" -f base=main -f body="Post-merge eval regressed. Reverting $url." --jq .html_url)"
  rnum="${rurl##*/}"
  rsha="$(git -C "$WORK/revert" rev-parse HEAD)"
  status "$rsha" success "revert of regressed auto-merge"
  "$ORCH" record -kind watch-revert -ref "$url" <"$WORK/paths"
  if ! gh api -X PUT "repos/$REPO/pulls/$rnum/merge" -f merge_method=squash -f sha="$rsha" >/dev/null; then
    # Not continue: later PRs would merge onto a main that still has the regression.
    echo "!! revert PR needs a human: $rurl"; exit 1
  fi
  git -C "$ROOT" fetch -q origin main
  checkout origin/main "$WORK/main"
  sync_main
done <<<"$prs"

# Not trusting eval/run to restore the live ConfigMap: put main's prompts back if it touched them.
sync_main

git -C "$ROOT" worktree prune
