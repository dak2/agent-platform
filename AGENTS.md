# AGENTS.md

Instructions for AI agents and developers working on this repo. Read this first.

## What this is

Infra config for a multi-agent platform on one Ubuntu desktop: kind + kagent 1.0.1, four cloud agents
(claude designs; claude-reviewer, gemini and grok-bot review), one local-LLM agent (scribe), plus conductor and router
on muse (coordinate only), monitored with OTel + Grafana.
codex implements on the host with the ChatGPT plan, so this repo stays private.
A Go orchestrator (`cmd/orchestrator`) owns loop, routing and merge decisions.
Phase 0 passed on the desktop on 2026-12-12; see docs/roadmap.md for checks still open.

## Read next

| Need | File |
|---|---|
| Why it is built this way | [docs/philosophy.md](docs/philosophy.md) |
| Components, agents, data flow | [docs/architecture.md](docs/architecture.md) |
| Setup, usage, troubleshooting | [docs/operations.md](docs/operations.md) |
| Past decisions | [docs/decisions.md](docs/decisions.md) |
| Open checks, next phases | [docs/roadmap.md](docs/roadmap.md) |
| Inner/outer loops, merge policy | [docs/self-improvement.md](docs/self-improvement.md) |
| Control plane: Go orchestrator, Lean spec | [docs/formal-spec.md](docs/formal-spec.md) |
| Go orchestrator code, CLI, reply protocol | [docs/orchestrator.md](docs/orchestrator.md) |
| Harness loop: signals, auto-merge gate, revert | [docs/harness-loop.md](docs/harness-loop.md) |
| Commands from Slack, phone, voice (intake) | [docs/remote-command.md](docs/remote-command.md) |

## Rules

- kagent is **1.0.1**, API `api.kagent.dev/v1alpha3`, Helm keys `config.telemetry.*`.
  Ignore 0.x material (`kagent.dev/v1alpha2`, `otel.tracing.*`).
- Check field names against the official docs: https://kagent.dev/docs/kagent/latest/
- Formats: manifests/values in YAML, setup in numbered idempotent Bash scripts, stateful CLIs in Go.
- `scripts/check.sh` must pass (gofmt, vet, `go test`, `bash -n`, YAML/JSON parse); CI runs it. Keep `internal/factory` pure (no I/O); it mirrors the Lean spec in `spec/`. After changing a rule, run `scripts/spec.sh` (needs elan) and commit `spec/vectors`.
- Prompt text goes in `prompts/<agent>.md`, never inline `systemPrompt` in `agents/*.yaml`
  (`go test ./agents` checks it).
- Shared skills: edit `skills/` and pin the image digest CI prints (`docs/operations.md`); never list skills in `agents/*.yaml`.
- Host CLIs come from `flake.nix` (pinned by `flake.lock`); add a tool there, never a `curl | sh` in a script.
- Never make this repo public: codex's ChatGPT-plan automation is for private repos only.
- Never commit secrets. Keys live in `.env` (gitignored) and become Kubernetes Secrets.
- Keep `:8083/mcp` on `127.0.0.1`; it has no auth.
- Label claims in docs as Decided / Planned / Proposed / Unverified. Do not call anything
  "working" until it ran on the desktop.
- Record decisions as a new row in `docs/decisions.md`; move finished checks out of `docs/roadmap.md`.

## Writing

- English, short. One topic per file.
- Code comments only say why not: `# Not X: reason`.
- Commits: one meaningful commit per PR; message states why and links official docs.
- PRs: brief Why and What. No step numbers like "1/5" in titles or branches.
