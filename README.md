# agent-platform

A multi-agent platform on one Ubuntu desktop: kind + [kagent](https://kagent.dev) 1.0.1 run AI
agents on models from four vendors, coordinated by a conductor and a router, observed with
OpenTelemetry and Grafana.

> Status: written against kagent 1.0.1 docs, **not yet run on real hardware**. Private until it is.

## Agents

| Agent | Model | Role |
|---|---|---|
| claude | Anthropic `claude-opus-5-5` | Design, implementation |
| claude-reviewer | Anthropic `claude-opus-5-5` | Review (separate agent; never writes) |
| gemini | Google `gemini-3.8-flash` | Research, review |
| grok-bot | xAI `grok-4.7` | Critic, review |
| scribe | `qwen3.5:9b` on host Ollama (GPU) | Cheap text work: docs, commit/PR text, conversion |
| conductor | Meta `muse-spark-1.3` | Calls members and relays their decisions; never judges itself |
| router | Meta `muse-spark-1.3` | Hands the conversation to the right member |

## Quick start

Requires Ubuntu with `git` and [Nix](https://nixos.org/download/#nix-install-linux). API keys for Anthropic, Google, xAI and Meta.

```bash
cp .env.example .env && $EDITOR .env
./scripts/00-prereqs.sh       # Docker (pinned apt), inotify, CLIs from flake.lock
./scripts/01-cluster.sh
./scripts/02-observability.sh
./scripts/03-kagent.sh
./scripts/04-agents.sh
./scripts/09-local-llm.sh     # optional: Ollama on the host GPU for scribe (uses sudo)
./scripts/05-smoke-test.sh
./scripts/doctor.sh           # checks the open items in docs/roadmap.md
./scripts/06-open.sh          # Grafana: http://localhost:3000/d/agents-overview
```

Give the factory a task, or talk to an agent, after `./scripts/08-terminal-access.sh`:

```bash
factory build                 # write the request in $EDITOR; a PR comes back
kagent-chat                   # router
echo "question" | kagent-chat conductor
```

## Docs

- [AGENTS.md](AGENTS.md): rules for agents and contributors
- [docs/philosophy.md](docs/philosophy.md): design principles
- [docs/architecture.md](docs/architecture.md): components and data flow
- [docs/operations.md](docs/operations.md): setup, usage, troubleshooting
- [docs/decisions.md](docs/decisions.md): decision log
- [docs/roadmap.md](docs/roadmap.md): unverified checks and next phases
- [docs/self-improvement.md](docs/self-improvement.md): inner/outer loops and merge policy
- [docs/formal-spec.md](docs/formal-spec.md): Go orchestrator rules, later proven in Lean
- [docs/remote-command.md](docs/remote-command.md): command the factory from Slack, phone, voice

## License

MIT. See [LICENSE](LICENSE).
