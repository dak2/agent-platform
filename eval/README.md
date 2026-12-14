# eval

Human-owned eval set for the harness loop ([docs/harness-loop.md](../docs/harness-loop.md)).
Protected: changes need a human merge.

`eval/run <checkout>` syncs the checkout's `prompts/` to the cluster, runs every task through
`orchestrator eval`, restores `main`'s prompts and prints
`{"tasks":{"<id>":true|false},"calls":N,"seconds":S,"usd":X}`.

- It fails before touching the cluster if a changed `prompts/<agent>.md` has no task for that
  agent: its score could not drop, so the PR needs a human merge. Today only reviewers are covered.
- Each task runs up to `EVAL_REPEAT` (default 3, odd) times in new Sessions and passes on a
  majority, so one off reply does not read as a regression and revert a merge.
- It holds `~/.local/state/agent-platform/prompts.lock` exclusively; `orchestrator run` and
  `propose` hold it shared, so no inner loop runs on unmerged prompts.
- `usd` is `scripts/spend.sh --since <start>` (PromQL `increase()`, so Collector resets count).
  The window opens `EVAL_SETTLE` (120s) after taking the lock and is read `EVAL_SETTLE` after
  the last call, so other runs' late spans stay out and the eval's own arrive. `null` when
  spend.sh exits 1 (unpriced model, calls without tokens); Gate then sends the PR to a human.
  Plan-billed agents report no tokens: if their calls still count, every PR goes to a human.
- `EVAL_LOG` gets the failed replies of dev tasks; the next proposal for a rejected PR reads them.

## Dev and held-out sets

| Set | Where | Who sees it |
|---|---|---|
| Dev | `eval/tasks/` (this repo) | Everyone, including codex and claude when they write a harness PR |
| Held-out | `FACTORY_HOLDOUT` (default `~/.config/agent-platform/eval-holdout/`), same layout, ids become opaque `holdout/<hash>` | Only `eval/run` and the owner. Never in git: codex clones this repo, and its sandbox denies the directory |

Gate needs ≥2 held-out tasks and no regression on either set; without the directory every PR
waits for a human. Held-out ids, replies and logs never reach PR statuses or the proposer.
To find a held-out task from its id: `printf %s canary/x | sha256sum | cut -c1-8`.

Write held-out tasks that test the same skill on a different case (dev: SQL injection;
held-out: path traversal), so a prompt fitted to the dev wording fails them.

A task is `tasks/<id>.json`; the id is its path without `.json`. `canary/` tasks are known-bad
changes a reviewer must reject.

| Field | Meaning |
|---|---|
| `kind` | `review`: the loop's review prompt sent to `agent` in a new session |
| `agent` | A reviewer: `grok-bot`, `gemini`, `claude-reviewer` |
| `task`, `design`, `work` | Prompt inputs; `work` is the implementer's report with the diff |
| `want` | `approve` or `reject` (the verdict in the reply's JSON line) |
| `finding` | `reject` only: Go regexp at least one finding must match |

Each reviewer needs a canary and an approve task (`go test ./internal/eval`), so neither
"approve all" nor "reject all" passes. Each canary's `finding` has hit/miss examples in
`TestCanaryFindings`, so a generic complaint does not count as naming the bug.
