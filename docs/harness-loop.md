# Harness Optimization Loop

Status: **Planned**. Code is in the repo and unit-tested in a VM; the script ran end to end
against a local git remote and a fake `gh`, and `eval/run` against a fake kagent MCP server.
**Unverified** on the desktop: needs a GitHub token with merge rights.

The outer loop of [self-improvement.md](self-improvement.md), automated. It turns what went wrong
in every inner loop, and every time a human had to step in, into PRs that change the harness:
prompts, skills, AGENTS.md facts, thresholds. Within the merge policy those PRs merge themselves.

## Flow

```
inner loops ─┐                                       ┌─ auto (Gate) ─→ merge ─→ watch ─┬─ ok
             ├→ ledger ─→ cluster ─→ propose (build) ┤                                  └─ revert
GitHub ──────┘   (JSONL)   (repeats    loop: claude, └─ human ─→ CODEOWNERS review
 humans' reviews,          only)       reviewers
 fixes, closes, reverts
```

`scripts/harness-loop.sh` runs one pass; `systemd/harness-loop.timer` runs it every 12 hours.
Eval results are cached per (eval set, SHA), so a pass with no new commits runs no eval.

| Stage | Command | What |
|---|---|---|
| Budget | `scripts/spend.sh` | Before propose, main's eval and each PR: estimated 24h spend from Prometheus token counters × `observability/prices.json`. At `FACTORY_DAILY_USD_CAP` the pass stops; unknown spend (no Prometheus or Collector, unpriced model, a model's calls without token counts) fails the pass. One step can overshoot the cap |
| Capture (loop) | `orchestrator run` | Appends test failures, review findings and escalations to the ledger |
| Capture (human) | `orchestrator harvest` | From PRs by `FACTORY_BOT`: reviews, comments and commits by `FACTORY_HUMANS`, closed-unmerged PRs; merged `Revert "..."` PRs by anyone |
| Cluster | `orchestrator propose -dry-run` | Groups similar signals by word overlap; keeps clusters seen in ≥2 tasks/PRs with weight ≥3 |
| Propose | `orchestrator propose` | Runs one `build` inner loop per cluster (no cap) with the evidence and the cluster's rejected PRs (closed unmerged or reverted: diff, gate reason, failed dev-task replies, human comments); codex writes a `harness:` PR, the orchestrator opens it |
| Eval | `eval/run <dir>` | Human-owned ([eval/README.md](../eval/README.md)). Fails if a changed prompt has no task; else, under the prompts lock, syncs the checkout's prompts, runs `orchestrator eval` on the dev and held-out sets, restores `main`'s prompts; prints pass/fail per task plus calls, seconds and USD |
| Gate | `orchestrator gate` | Merge mode: `Classify` plus the rules below |
| Merge | script | Squash-merge pinned to the evaluated SHA, only if every check run passed (`skills-image` is path-filtered, so not required); posts status `eval` |
| Sync | `scripts/sync-prompts.sh`, `scripts/apply-skills.sh` | Rolls `main`'s `prompts/` and `skills/kagent.yaml` out to the cluster at pass start, after each merge or revert, and at pass end; waits for a new ready revision per affected Agent |
| Watch | `orchestrator watch` | Re-runs eval on `main` after merge; any regression opens and merges a revert |

Setup on the desktop (after Phase 0 and 4):

```bash
# .env: FACTORY_BOT=<claude GitHub login>, FACTORY_HUMANS=dak2; gh logged in as FACTORY_BOT
# .env: FACTORY_DAILY_USD_CAP=<USD per 24h>; check `scripts/spend.sh` exits 0 first.
# Held-out tasks (eval/README.md), never committed: copy the approved set, then check they load.
mkdir -p ~/.config/agent-platform/eval-holdout
bin/orchestrator eval -check -tasks eval/tasks -holdout ~/.config/agent-platform/eval-holdout prompts prompts
# Also set provider limits, the only hard stop: Anthropic Console > Settings > Limits, and a Google Cloud budget alert.
# Not an admin login: admins bypass the ruleset, so protected PRs would merge on the Go gate alone.
cp systemd/harness-loop.{service,timer} ~/.config/systemd/user/
systemctl --user enable --now harness-loop.timer
scripts/harness-loop.sh            # one pass now
```

A cluster is proposed again only when its last `harness:` PR is closed (merged or not) and it
recurred after that proposal in ≥2 new tasks/PRs. No fixed cooldown. A cluster keeps the id of
the earlier proposal whose terms it matches, so its id survives old signals leaving the window.
`harvest` looks back 30 days (ledger dedupes), so missed passes lose nothing.

Ledger: `~/.local/state/agent-platform/ledger.jsonl` (`FACTORY_LEDGER`). One JSON signal per line.

Signal weights (`factory.SignalWeight`): test-fail 1, review-reject 1, escalation 2,
human-review 3, human-fix 4, closed-unmerged 4, revert 5. `eval-reject` (the gate's reason for a
PR's SHA, with failed dev-task replies) has no weight: it explains a rejection, it is not a failure.

## Gate rules

Auto-merge only if all hold. Anything else waits for a human.

| Rule | Guards against |
|---|---|
| `Classify`: every path on the allowlist, none protected | Loop widening its own power (P2) |
| Every task that passed on `main` passes on the PR, dev and held-out | Trading one task for another at equal score |
| ≥2 held-out tasks | Fitting the dev set the proposer can read |
| Same task ids before and after | Hiding a failure by dropping a task |
| Dev set has ≥5 tasks and at least one `canary/` task | Gaming a tiny or one-sided eval set |
| USD per call ≤ `main` × 1.2 + $0.001; seconds per call ≤ `main` × 1.5 + 1s; unknown cost = human | A prompt that passes every task by spending more |
| ≤200 changed lines | Large rewrites slipping through as "wording" |
| ≤3 auto-merges per area per 7 days | One file drifting fast |
| <2 reverts per area per 30 days | Repeating a change that keeps failing |

Area: one prompt file, one skill directory, or `observability/dashboards`.

## Safeguards against eval gaming

- `eval/`, `internal/factory/`, `spec/`, `.github/`, `CODEOWNERS` are protected: human merge only.
- The script runs `eval/run` copied from `main`, never the PR's copy.
- `eval/run` must not leave a PR's prompts in ConfigMap `agent-prompts`; the pass ends by syncing
  `main` back in case it did.
- Held-out tasks live outside the repo; codex's sandbox denies their directory, and reasons name
  them only as "N held-out task(s)".
- Canary tasks: known-bad changes reviewers must reject. A prompt that makes reviewers approve
  everything fails them. Pass criteria are machine-checked, not LLM-judged.
- Escalation and the 3-round cap live in `internal/factory` (protected), so a prompt change cannot
  lower the escalation rate by escalating less.
- Clustering and thresholds live in `internal/harness`: not on the allowlist, so human merge.
- Only `FACTORY_HUMANS` count as human signals. PR text is untrusted; evidence is quoted as data
  in the task.
- The `orchestrator` binary (Gate) is also built from `main`, not the local checkout.
- Changed paths are listed with `--no-renames`, so a rename cannot hide a deleted protected file.
- Merge is pinned to the evaluated SHA, so a later push cannot ride on an old eval.

## Not automated

Human-merge categories stay human-gated: roles, routing, permissions, eval set, models/cost, infra,
the merge policy, the Lean spec. The loop still proposes them; a human merges.

## Open

| Item | Status |
|---|---|
| `eval/run` and the task set, including canaries | Planned: reviewer tasks only; owner approves the drafts |
| Non-review tasks (codex implement, scribe write) | Proposed |
| Repeat flaky tasks (majority of N) before a revert | Done: `EVAL_REPEAT` (default 3) |
| Split prompts into `prompts/<agent>.md` so prompt PRs can auto-merge | Done |
| Apply merged prompts to the cluster after a merge or revert (`sync-prompts.sh`) | Done |
| Held-out tasks the proposer cannot read | Built: owner approves and installs the set |
| Cost and time per call in Gate | Built; settle time and counter accuracy unverified (roadmap check 18) |
| Lower confidence bound instead of majority-of-3 | Proposed |
| Ledger to Loki via the Collector `filelog` receiver; panel per cluster | Proposed |
| Signals from Tempo error spans (attributes unverified, roadmap check 3) | Proposed |
| Ruleset requiring checks `test`, `spec` and code owner review on `main` (`scripts/apply-ruleset.sh`) | Built, not applied |
| Ruleset requiring status `eval` on `main` | Planned |

Docs:
- https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request (diff media type for rejected PRs)
- https://docs.github.com/en/rest/pulls/pulls#merge-a-pull-request
- https://docs.github.com/en/rest/commits/statuses#create-a-commit-status
- https://docs.github.com/en/rest/pulls/reviews
- https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/receiver/filelogreceiver
