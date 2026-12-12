# Go orchestrator

Status: **Decided** (in the repo, unit-tested in a VM). **Unverified** against a real kagent cluster.
Rules and properties: [formal-spec.md](formal-spec.md). Loops and merge policy: [self-improvement.md](self-improvement.md).

## Layout

| Package | Role | I/O |
|---|---|---|
| `internal/factory` | Decision rules as pure functions. One file per planned Lean module | None |
| `internal/orchestrator` | Drives `factory` with agent calls; prompts and reply parsing | Via `Invoker` interface |
| `internal/harness` | Harness loop: GitHub harvest, clustering, proposal task, eval files. See [harness-loop.md](harness-loop.md) | HTTP, files |
| `internal/ledger` | JSONL signal ledger | File |
| `internal/ci` | GitHub REST client for the CI step: branch head, compare, check runs, job log | HTTP |
| `internal/kagent` | Controller MCP client: `invoke_agent`, `X-User-Id` header. Reused by the Go `kagent-chat` later | HTTP |
| `cmd/orchestrator` | CLI | stdin/stdout |
| `internal/intake`, `cmd/intake` | Outside commands: owner and source policy, queue, Slack. See [remote-command.md](remote-command.md) | Exec, Slack |

| `factory` file | Function | Property | Lean module |
|---|---|---|---|
| `loop.go` | `Next(Loop, Event) Loop` | P1 | `Factory/Loop.lean` |
| `merge.go` | `Classify(paths, Eval) Merge` | P2, P4 | `Factory/Merge.lean` |
| `route.go` | `Route(Kind) Target`, `StepAgent(Step)` | P6, P5 (call side) | `Factory/Route.lean`, `Factory/Perms.lean` |
| `harness.go` | `Gate(GateInput) Merge`, `Regressed` | P2, P4 (per task) | `Factory/Merge.lean` |
| `ci.go` | `CIVerdict(checks, changed) CIResult` | P1 input (no self-report) | `Factory/Loop.lean` |

Keep `factory` free of I/O and time. `spec_test.go` replays vectors from the Lean model ([formal-spec.md](formal-spec.md#how-lean-and-go-stay-in-sync)).

## Inner loop

```
design(claude) → implement(claude) → ci(GitHub Actions) ─fail→ fix(claude) → ci ─┐  max 3 fix rounds,
                                         │ pass                                 │  then escalate
                                         ▼                                      │
               review(grok-bot, gemini, claude-reviewer) ─reject───────────────┘
                                         │ all approve
                                         ▼
                     open-pr(claude writes, orchestrator opens) → pr-opened
```

- A failed CI run or a rejected review uses one fix round.
- Any agent error, timeout, unparsable reply or unexpected event escalates. No retries.
- One kagent session per agent per task, so claude keeps its design and clone, and reviewers keep context.
- The author never reviews: claude writes; grok-bot, gemini and claude-reviewer review (`factory.Reviewers`, tested).
  claude-reviewer runs the same model as a separate agent, so it has its own session and never sees claude's reasoning.
- Only deployed reviewers run (`list_agents`; grok-bot is absent without `XAI_API_KEY`). Fewer than `factory.MinReviewers` (2) stops `run`/`propose` before any call.

## Reply protocol

Control reads only the last JSON line of a reply, never free text.

| Step | Agent ends its reply with |
|---|---|
| implement, fix | `{"branch":"feat/...","sha":"<40-hex pushed commit>"}` |
| review | `{"verdict":"approve"\|"reject","findings":["..."]}` (reject needs findings) |
| open-pr | `{"title":"...","body":"..."}`; the orchestrator opens the PR if the branch head is still the reviewed SHA |

## CI step

claude runs the checks in its sandbox (Harness `kagent-go`) for fast feedback, but its report is never trusted for them.
claude commits and pushes; the orchestrator reads GitHub Actions for that commit
(`.github/workflows/ci.yml`, job `test`, which runs `scripts/check.sh`).

1. The branch head on GitHub must equal the reported SHA, and the branch must not be the base (`main`).
2. `compare main...sha` must not touch `.github/` (CI runs the workflow from the pushed commit).
3. Poll check runs named `test` on the SHA every 20s, up to `-ci-wait` (30m).

| CI result | Loop |
|---|---|
| all `success` | review |
| any `failure` / `timed_out` | fix round; claude gets the last 80 log lines (max 6 KB, fenced) |
| `cancelled`, `skipped`, other; `.github/` changed; SHA mismatch; no result in time; API error | escalate |

Checked on GitHub 2026-12-06 (PR #12): job `test` shows as check run `test` (one per push and pull_request event), and its check-run id fetches the job log.
Needs a host token that reads checks, Actions logs and contents and opens PRs (`GITHUB_TOKEN`, `GITHUB_REPOSITORY`; `gh auth token` works).

## GitHub access

| Who | Token | Can |
|---|---|---|
| claude (sandbox) | `GITHUB_PUSH_TOKEN`: fine-grained PAT, this repo, Contents read/write | clone, fetch, push any branch but `main` (the prompt limits it to `feat/*`). Injected by the egress gateway (`agents/github-push.yaml`); never in the sandbox |
| orchestrator (host) | `GITHUB_TOKEN` | read CI, open the PR |
| human | own login | merge |

claude's token has no Pull requests or Workflows permission, so it cannot open or merge PRs or push `.github/workflows/`.
The ruleset blocks pushes to `main` (bypass is PR-only).
Anything that invokes Agent `claude` directly (orchestrator, conductor's `invoke_agent`, kagent-chat) can make it push; claude as router's subAgent cannot.

The PAT acts as dak2, so GitHub cannot tell claude's pushes from yours. A misled claude can push to or delete other branches,
including an open PR's, and can push to its own PR after review. So:

- The orchestrator ends each PR body with `Reviewed-SHA: <sha>`, and closes a PR whose head moved while it was opened.
- `scripts/harness-loop.sh` merges only when that trailer equals the PR head.
- Before a manual merge, check the head matches `Reviewed-SHA` and no one else's branch changed.

A bot account or GitHub App plus a branch ruleset would enforce `feat/*`; not done yet (decision #40).
GitHub-hosted runners only: the repo goes public, and a self-hosted runner would run fork PRs on the desktop.

## Routing

| `-kind` | Target |
|---|---|
| `build` | Inner loop, starting at claude |
| `design` | claude, one call |
| `review` | claude-reviewer, one call |
| `research` | gemini, one call |
| `critique` | grok-bot, one call |
| `write` | scribe, one call. A `Not for scribe:` reply escalates |
| anything else | human (exit 2, no agent called) |

## Merge classifier

Default-deny. Auto only if every path matches `AutoMergePaths`, none matches `ProtectedPaths`,
paths are clean repo-relative, and both `-before` and `-after` are given, finite, with `after >= before`.
Edit the lists in `internal/factory/merge.go`; that file is itself human-merge.

## Usage

```bash
CGO_ENABLED=0 go build -o bin/orchestrator ./cmd/orchestrator   # needs Go 1.25+; no gcc needed
bin/orchestrator run -kind build "add a --json flag to kagent-chat"   # needs GITHUB_TOKEN for the CI step
git diff --name-only origin/main... | bin/orchestrator merge-mode -before 0.82 -after 0.85
scripts/check.sh                                   # what CI runs
bin/orchestrator propose -dry-run                  # harness loop; see harness-loop.md
bin/orchestrator probe                             # each reviewer/implementer answers in the reply protocol
bin/orchestrator probe -sandbox claude             # claude runs Go in its sandbox (roadmap check 12)
```

Output is JSON on stdout. Exit: 0 answered / pr-opened / auto, 2 escalated / human, 1 error.
Env: `KAGENT_MCP_URL` (default `http://127.0.0.1:8083/mcp`), `KAGENT_USER`, `KAGENT_NAMESPACE`,
`GITHUB_TOKEN`, `GITHUB_REPOSITORY` (default `dak2/agent-platform`).

Docs:
- https://kagent.dev/docs/kagent/latest/
- https://github.com/modelcontextprotocol/go-sdk
- https://modelcontextprotocol.io/specification/2025-06-18/basic/transports
- https://docs.github.com/en/rest/checks/runs#list-check-runs-for-a-git-reference
- https://docs.github.com/en/rest/actions/workflow-jobs#download-job-logs-for-a-workflow-job
- https://docs.github.com/en/actions/security-for-github-actions/security-guides/security-hardening-for-github-actions
