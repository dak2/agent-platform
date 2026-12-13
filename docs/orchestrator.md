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
design(claude) → implement(codex) → ci(GitHub Actions) ─fail→ fix(codex) → ci ─┐  max 3 fix rounds,
                                        │ pass                                 │  then escalate
                                        ▼                                      │
               review(grok-bot, gemini, claude-reviewer) ─reject──────────────┘
                                        │ all approve
                                        ▼
                     open-pr(codex writes, orchestrator opens) → pr-opened
```

- A failed CI run or a rejected review uses one fix round.
- Any agent error, timeout, unparsable reply or unexpected event escalates. No retries.
- One session per agent per task: codex keeps its clone and Codex thread, reviewers keep context.
- The author never reviews: codex writes, claude designs; grok-bot, gemini and claude-reviewer review (`factory.Reviewers`, tested).
  claude-reviewer runs claude's model as a separate agent, so it never sees claude's reasoning.
- Only deployed reviewers run (`list_agents`; grok-bot is absent without `XAI_API_KEY`). Fewer than `factory.MinReviewers` (2) stops `run`/`propose` before any call.

## Reply protocol

Control reads only the last JSON line of a reply, never free text.

| Step | Agent ends its reply with |
|---|---|
| implement, fix | codex: `{"commit":"<message>"}`; its runner commits, pushes and turns it into `{"branch":"feat/codex-...","sha":"<40-hex>"}` |
| review | `{"verdict":"approve"\|"reject","findings":["..."]}` (reject needs findings). Input: task, design, codex's report and commit message, and the `main...sha` diff from GitHub (first 60 KB, marked if cut) |
| open-pr | `{"title":"...","body":"..."}`; the orchestrator opens the PR if the branch head is still the reviewed SHA |

## CI step

codex runs the checks in its sandbox for fast feedback, but its report is never trusted for them.
Its runner commits and pushes; the orchestrator reads GitHub Actions for that commit
(`.github/workflows/ci.yml`, job `test`, which runs `scripts/check.sh`).

1. The branch head on GitHub must equal the reported SHA, and the branch must not be the base (`main`).
2. `compare main...sha` must not touch `.github/` (CI runs the workflow from the pushed commit).
3. Poll check runs named `test` on the SHA every 20s, up to `-ci-wait` (30m).

| CI result | Loop |
|---|---|
| all `success` | review |
| any `failure` / `timed_out` | fix round; codex gets the last 80 log lines (max 6 KB, fenced) |
| `cancelled`, `skipped`, other; `.github/` changed; SHA mismatch; no result in time; API error | escalate |

Checked on GitHub 2026-12-06 (PR #12): job `test` shows as check run `test` (one per push and pull_request event), and its check-run id fetches the job log.
Needs a host token that reads checks, Actions logs and contents and opens PRs (`GITHUB_TOKEN`, `GITHUB_REPOSITORY`; `gh auth token` works).

## GitHub access

| Who | Token | Can |
|---|---|---|
| codex's runner (host) | `GITHUB_PUSH_TOKEN`: fine-grained PAT, this repo, Contents read/write | clone, push `feat/codex-*` (no force). Only host git gets it, through `GIT_CONFIG_*` env; never Codex or its sandbox |
| orchestrator (host) | `GITHUB_TOKEN` | read CI, open the PR |
| human | own login | merge |

The push token has no Pull requests or Workflows permission, so it cannot open or merge PRs or push `.github/workflows/`.
The ruleset blocks pushes to `main` (bypass is PR-only). No kagent agent holds GitHub write (P5).

The PAT acts as dak2, so GitHub cannot tell the runner's pushes from yours. The runner pushes only its own branch,
but the PAT itself could push anywhere but `main`. So:

- The orchestrator ends each PR body with `Reviewed-SHA: <sha>`, and closes a PR whose head moved while it was opened.
- `scripts/harness-loop.sh` merges only when that trailer equals the PR head.
- Before a manual merge, check the head matches `Reviewed-SHA` and no one else's branch changed.

## codex on the host

kagent 1.0.1's `codex` Harness takes only an API key, so `internal/codex` runs the unmodified Codex CLI on the host
with its own ChatGPT login (`FACTORY_CODEX_HOME`, default `~/.local/state/agent-platform/codex-home`).
OpenAI documents this for trusted private automation only: never for public repos, one `auth.json` per runner.
https://learn.chatgpt.com/docs/auth/ci-cd-auth

- One clone per session (`codex-work/<id>/repo`), branch `feat/codex-<id>` from `origin/main`; fix rounds resume the Codex thread.
- `go mod download` runs on the host first into `codex-work/<id>/cache` (beside the clone, so `scripts/check.sh` never scans it); Codex then runs offline (`GOPROXY=off`) and may write only there and in the clone.
- Profile `factory` (written each call): ChatGPT login only, `approval_policy = "never"`, `:workspace` permissions with
  `CODEX_HOME` denied and network off. Codex itself (not its commands) reaches OpenAI.
- Codex gets a minimal environment (no GitHub or API tokens) and cannot write `.git`; the runner commits as `codex (factory)`.
- The runner refuses a reply or diff that contains a token from `auth.json` or the push token, edits without a commit line,
  and a commit line outside implement and fix (the orchestrator marks those turns; open-pr must not move the reviewed SHA).
- One run at a time also bounds waiting: a run queued behind another gives up at its own timeout.
- One run at a time (`flock` on `codex-home/factory.lock`): concurrent refreshes would rotate the token away.
- `orchestrator codex-check` (doctor 20) checks the login and that the sandbox writes the clone and cache but denies `auth.json` and network, without a model call. A probe that hangs fails as "not verified", never as denied.
- Plan limits: Codex usage counts against the ChatGPT plan. A limit hit fails the step and escalates; spend.sh does not count it.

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
