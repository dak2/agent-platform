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
| `internal/kagent` | Controller MCP client: `invoke_agent`, `X-User-Id` header. Reused by the Go `kagent-chat` later | HTTP |
| `cmd/orchestrator` | CLI | stdin/stdout |

| `factory` file | Function | Property | Lean module (planned) |
|---|---|---|---|
| `loop.go` | `Next(Loop, Event) Loop` | P1 | `Factory/Loop.lean` |
| `merge.go` | `Classify(paths, Eval) Merge` | P2, P4 | `Factory/Merge.lean` |
| `route.go` | `Route(Kind) Target`, `StepAgent(Step)` | P6, P5 (call side) | `Factory/Route.lean`, `Factory/Perms.lean` |
| `harness.go` | `Gate(GateInput) Merge`, `Regressed` | P2, P4 (per task) | `Factory/Merge.lean` |

Keep `factory` free of I/O and time, so it can be differential-tested against the Lean model.

## Inner loop

```
design(claude) → implement(muse) ─fail→ fix(muse) ─┐  max 3 fix rounds, then escalate
                      │ pass                       │
                      ▼                            │
            review(grok-bot, then claude) ─reject──┘
                      │ both approve
                      ▼
               open-pr(muse) → pr-opened
```

- A failed test run or a rejected review uses one fix round.
- Any agent error, timeout, unparsable reply or unexpected event escalates. No retries.
- One kagent session per agent per task, so muse keeps its clone and reviewers keep context.

## Reply protocol

Control reads only the last JSON line of a reply, never free text.

| Step | Agent ends its reply with |
|---|---|
| implement, fix | `{"tests":"pass"\|"fail","summary":"..."}` |
| review | `{"verdict":"approve"\|"reject","findings":["..."]}` (reject needs findings) |
| open-pr | `{"pr":"<url>"}` |

Test results are self-reported by muse (**Unverified** trust). A CI check on the PR is the real gate.

## Routing

| `-kind` | Target |
|---|---|
| `build` | Inner loop, starting at claude |
| `design`, `review` | claude, one call |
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
go build -o bin/orchestrator ./cmd/orchestrator   # needs Go 1.25+
bin/orchestrator run -kind build "add a --json flag to kagent-chat"
git diff --name-only origin/main... | bin/orchestrator merge-mode -before 0.82 -after 0.85
go test ./...
bin/orchestrator propose -dry-run                  # harness loop; see harness-loop.md
```

Output is JSON on stdout. Exit: 0 answered / pr-opened / auto, 2 escalated / human, 1 error.
Env: `KAGENT_MCP_URL` (default `http://127.0.0.1:8083/mcp`), `KAGENT_USER`, `KAGENT_NAMESPACE`.

Docs:
- https://kagent.dev/docs/kagent/latest/
- https://github.com/modelcontextprotocol/go-sdk
- https://modelcontextprotocol.io/specification/2025-06-18/basic/transports
