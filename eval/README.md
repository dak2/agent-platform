# eval

Human-owned eval set for the harness loop ([docs/harness-loop.md](../docs/harness-loop.md)).
Protected: changes need a human merge.

`eval/run <checkout>` syncs the checkout's `prompts/` to the cluster, runs every task through
`orchestrator eval`, restores `main`'s prompts and prints `{"tasks":{"<id>":true|false}}`.

- It fails before touching the cluster if a changed `prompts/<agent>.md` has no task for that
  agent: its score could not drop, so the PR needs a human merge. Today only reviewers are covered.
- Each task runs up to `EVAL_REPEAT` (default 3, odd) times in new Sessions and passes on a
  majority, so one off reply does not read as a regression and revert a merge.
- It holds `~/.local/state/agent-platform/prompts.lock` exclusively; `orchestrator run` and
  `propose` hold it shared, so no inner loop runs on unmerged prompts.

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
