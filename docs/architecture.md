# Architecture

Status labels: **Decided** (in the repo), **Planned** (agreed, not built), **Proposed** (not agreed),
**Unverified** (written from docs, not run on hardware). Nothing has run on the real desktop yet.

## Topology

```
Ubuntu desktop (Docker, RTX 5070 Ti 12GB)
├─ kind cluster "agents" (kindest/node:v1.37.0, 1 node)
│  ├─ ate-system : Agent Substrate (gVisor sandboxes, RustFS, atelet, egress gateway)
│  ├─ kagent     : controller, UI, dev PostgreSQL
│  │   ├─ ModelConfig  claude / gemini / grok / muse
│  │   ├─ Harness      kagent-native (shared runtime)
│  │   ├─ Agent        claude / gemini / grok-bot / muse
│  │   └─ Agent        conductor (call and merge) / router (hand-off)
│  └─ telemetry  : OTel Collector → Tempo (traces) / Loki (logs) / Prometheus (metrics) → Grafana
└─ host
   ├─ kubectl port-forward of controller MCP → 127.0.0.1:8083 (systemd user service)
   ├─ kagent-chat CLI
   └─ Ollama (Planned, for scribe)
```

kagent 1.0 needs Kubernetes 1.37+ and kind v0.32+. API group is `api.kagent.dev/v1alpha3`;
0.x docs and blog posts do not apply.

## Agents (Decided)

| Agent | Model | Provider in kagent | Role |
|---|---|---|---|
| claude | `claude-sonnet-5-5` | `Anthropic` | Design and review; final quality call |
| gemini | `gemini-3.8-flash` | `Gemini` | Research: long docs, logs, diffs, comparisons |
| muse | `muse-spark-1.3` | `OpenAI` + `baseUrl: https://api.meta.ai/v1` | Implementation: code, tests, patches |
| grok-bot | `grok-4.7` | `OpenAI` + `baseUrl: https://api.x.ai/v1` | Critic: bugs, edge cases, security, alternatives |
| scribe (Planned) | `qwen3.5:9b` on host Ollama | `Ollama` | Cheap text work: docs, commit/PR text, conversion, translation |

xAI and Meta are not kagent providers, so they use the OpenAI-compatible client.
All agents share the `kagent-native` Harness. Grok's web/X search is a server-side xAI tool and
is not available through this path.

Built-in tools: kagent-harness agents already have `bash`, `read_file`, `write_file`, `edit_file`,
`list_files`, `grep_file` in `/data/workspace`. The current systemPrompts say "You have no tools";
that is wrong and will be fixed with the Home Repo work. Without egress or credentials the tools
only reach the sandbox.

## Orchestration (Decided)

```
       conductor (claude)                    router (claude)
  calls members, merges results         hands the conversation to one member
   │ invoke_agent via controller MCP       │ subAgent (official)
 claude gemini grok-bot muse            gemini grok-bot muse
```

| | conductor | router |
|---|---|---|
| Mechanism | Controller MCP `:8083/mcp`, tools `list_agents` / `invoke_agent` / `get_session` | `AgentTemplate.spec.tools[].subAgent` |
| Result | Returns to conductor, which merges | Member keeps the conversation; router gets nothing back |
| Depth | conductor → members only | One level (kagent limit) |
| Official | MCP is documented for external clients; in-cluster use is **Unverified** | Documented pattern |

conductor default flows:

- Build: (gemini if long input) → claude design → muse implement → grok-bot attack → muse fix
- Review: claude and grok-bot in parallel → conductor dedupes
- Incident: gemini triages logs → muse fixes (claude if it is a design issue)
- Compare options: gemini compares → claude recommends → grok-bot argues back

Max 6 calls per turn. RemoteMCPServer `timeout: 300s` because calls run one after another.
The controller MCP has no auth (OSS default); conductor is limited by its tool list and prompt only.
conductor does not loop yet (no test runs, no send-back); see [self-improvement.md](self-improvement.md).
Planned: move loop, merge and routing control to a hand-written Go orchestrator; a Lean spec to prove
its rules comes later ([formal-spec.md](formal-spec.md)).
If in-cluster MCP fails, fall back to router only, or a small MCP server that calls the A2A gateway.

Docs: https://kagent.dev/docs/kagent/latest/

## Observability (Decided, panels Unverified)

- kagent `config.telemetry.*` and Substrate `otel.endpoint` send OTLP to the Collector.
- Collector `signal_to_metrics` builds `gen_ai_invoke_agent_duration_seconds` (official config).
  Two extra metrics, `agents_model_call_duration_seconds` and `agents_tool_call_duration_seconds`,
  are added on top (**Unverified**: they use `IsMatch(span.name, ...)`; drop them if the Collector rejects them).
- Grafana dashboard "Agents Overview" is provisioned from a ConfigMap.
- Substrate trace sampling is 1.0. Lower it if traffic grows.
- Prompts and replies are not in traces (`captureContent: false`), but tool arguments and results
  always are, including member replies seen by conductor.
- kagent-native does not emit token metrics; tokens come from span attributes in Tempo (**Unverified**).
- Pod stdout is not collected (OTLP receiver only).

## Access (Decided)

| From | Path |
|---|---|
| Desktop browser | kind `extraPortMappings` → Grafana `127.0.0.1:3000`, Prometheus `127.0.0.1:9090` |
| Other devices | `tailscale serve` (HTTPS, tailnet only) |
| Terminal (Rex, Orca, tmux) | `kagent-chat` or Claude Code with the kagent MCP, both via `127.0.0.1:8083/mcp` |

`:8083/mcp` has no auth. Keep it on `127.0.0.1`; never put it on Tailscale serve.
Remote terminals reach it by logging in to the desktop first.

`kagent-chat` stores the session id from `structuredContent.session_id` in
`~/.local/state/kagent-chat/` so router hand-offs continue in the same session.
It sends `X-User-Id: admin@kagent.dev` by default (same as kagent CLI and UI).

## Security

- Secrets: `.env` (gitignored) → Kubernetes Secrets by `04-agents.sh`. Never in the repo.
- Sandboxes: gVisor; egress denied by default. Model and MCP endpoints are allowed automatically.
- Planned (Home Repo): per-agent `EgressPolicy` with credentials injected by the egress gateway.
  Only muse gets GitHub write. `main` protected by a ruleset; humans merge.

## Repository layout

```
.env.example                  API keys, Grafana password, pinned versions
kind-config.yaml              kind cluster, ports 3000/9090 on 127.0.0.1
scripts/00..08                prereqs → cluster → observability → kagent → agents → smoke test → open → remote → terminal
scripts/lib.sh                shared helpers, loads .env
observability/                Tempo, Loki, kube-prometheus-stack, OTel Collector values, dashboards
kagent/telemetry-values.yaml  kagent → OTel
agents/modelconfigs.yaml      4 ModelConfigs
agents/harness.yaml           shared Harness
agents/agents.yaml            4 member agents
agents/orchestration.yaml     conductor, router
bin/kagent-chat               terminal chat CLI (Bash, to be replaced by Go)
systemd/                      MCP port-forward service
docs/                         this documentation
```
