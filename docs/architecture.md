# Architecture

Status labels: **Decided** (in the repo), **Planned** (agreed, not built), **Proposed** (not agreed),
**Unverified** (written from docs, not run on hardware). Nothing has run on the real desktop yet.

## Topology

```
Ubuntu desktop (Docker, RTX 5070 Ti 12GB)
├─ kind cluster "agents" (kindest/node:v1.37.0, 1 node)
│  ├─ ate-system : Agent Substrate (gVisor sandboxes, RustFS, atelet, egress gateway)
│  ├─ kagent     : controller, UI, dev PostgreSQL (data on the host, see Session history)
│  │   ├─ ModelConfig  claude / gemini / grok / muse / local
│  │   ├─ Harness      kagent-native (release runtime), kagent-go (+ Go, for claude/router)
│  │   ├─ Agent        claude / claude-reviewer / gemini / grok-bot / scribe
│  │   └─ Agent        conductor (call and merge) / router (hand-off), both on muse
│  ├─ telemetry  : OTel Collector → Tempo (traces) / Loki (logs) / Prometheus (metrics) → Grafana
│  └─ llm        : Service ollama → EndpointSlice → host Ollama
└─ host
   ├─ kubectl port-forward of controller MCP → 127.0.0.1:8083 (systemd user service)
   ├─ kagent-chat CLI
   ├─ Ollama on the GPU, bound to the kind gateway IP :11434 (Unverified)
   └─ nvidia_gpu_exporter :9835, scraped by Prometheus (Unverified)
```

kagent 1.0 needs Kubernetes 1.37+ and kind v0.32+. API group is `api.kagent.dev/v1alpha3`;
0.x docs and blog posts do not apply.

## Agents (Decided)

| Agent | Model | Provider in kagent | Role |
|---|---|---|---|
| claude | `claude-opus-5-5` | `Anthropic` | Design: requirements, trade-offs, the plan codex implements |
| codex (host, not kagent) | Codex CLI default model | ChatGPT plan login (`internal/codex`) | Implementation: code, tests, fixes, PR text; only its runner pushes |
| claude-reviewer | `claude-opus-5-5` (same ModelConfig) | `Anthropic` | Review in its own agent and session; settles disagreements; never writes or pushes |
| gemini | `gemini-3.8-flash` | `Gemini` | Research and review: long docs, logs, diffs, comparisons |
| grok-bot | `grok-4.7` | `OpenAI` + `baseUrl: https://api.x.ai/v1` | Critic and reviewer: bugs, edge cases, security, alternatives |
| muse (conductor, router) | `muse-spark-1.3` (gemini without `META_MODEL_API_KEY`) | `OpenAI` + `baseUrl: https://api.meta.ai/v1` | Chat front ends: coordinate only; ask a member for every decision |
| scribe (Unverified) | `qwen3.5:9b` on host Ollama | `Ollama` | Cheap text work: docs, commit/PR text, conversion, translation |

xAI and Meta are not kagent providers, so they use the OpenAI-compatible client.
All agents use the `kagent-native` Harness except claude and router, which use `kagent-go` (see below).
With `CLAUDE_CODE_OAUTH_TOKEN` in `.env`, claude and claude-reviewer use `claude-code` instead: kagent's
Claude Code runtime on the Claude plan, image `images/claude-runtime/` (claude-harness 1.0.1 plus Go). Grok's web/X search is a server-side xAI tool and
is not available through this path.

Built-in tools: kagent-harness agents already have `bash`, `read_file`, `write_file`, `edit_file`,
`list_files`, `grep_file` in `/data/workspace`. The prompts say so. Without egress or credentials
the tools only reach the sandbox. The release runtime image has bash and git but no language toolchains.

Go runtime (**Unverified** on hardware): Harness `kagent-go` sets `spec.workload.image` to
`ghcr.io/dak2/agent-platform/muse-runtime@sha256:…`, built from `images/muse-runtime/Dockerfile`:
kagent's own 1.0.1 runtime image (`golang-adk`) plus Go, so claude can run `scripts/check.sh` (or
`go test`) before reporting. Agents have no internet, so the image carries a module cache for
this repo's `go.mod` and sets `GOPROXY=off`. router uses it too because subAgents run in the root's
Actor. CI stays the authoritative test gate; claude's run is fast feedback.

Prompts: each AgentTemplate loads its text with `systemPromptFrom` from ConfigMap `agent-prompts`,
key `<agent>.md`, built from `prompts/` by `apply_prompts` in `scripts/lib.sh`. Prompt text is
auto-merge; the YAML around it (model, tools, routing) is human-merge
([self-improvement.md](self-improvement.md)).
https://kagent.dev/docs/kagent/latest/agents/system-prompts/

Shared skills (**Unverified** on hardware): every AgentTemplate gets the same skills from one OCI
image, `ghcr.io/dak2/agent-platform/skills@sha256:…`. It holds the 24 `principle-*` skills of
[pstack-claude](https://github.com/michael-denyer/pstack-claude) (MIT; port of Lauren Tan's pstack)
at the commit in `skills/pstack.env`, unchanged, plus our own packages under `skills/<package>/skills/`.
`scripts/build-skills.sh` assembles the tree; kagent mounts the image read-only and copies the
selected skills to `/skills` in the Actor.
https://github.com/kagent-dev/kagent/blob/v1.0.1/docs/architecture/configuration-and-compilation.md#oci-skill-delivery

| Constraint (kagent 1.0.1 / Go ADK) | How we meet it |
|---|---|
| Go ADK rejects Claude-format plugins (`.claude-plugin/plugin.json`) | Repackage as Agent Plugins: `plugin.json` at the package root |
| ≤50 skills per plugin bundle; a bundle enables only listed skills | Package `pstack-principles` (24), every skill listed in `skills/kagent.yaml` |
| Go ADK decodes SKILL.md strictly; one unknown key stops the agent | Claude Code keys (`user-invocable`) move under `metadata` at build time |
| `source.oci` must be digest-pinned; git/bucket sources fetch inside the Actor | OCI only; CI rebuilds reproducibly and fails if the pin differs |

`skills/kagent.yaml` is a merge patch, applied to every AgentTemplate by `apply_skills` in
`scripts/lib.sh`, so skills stay out of the human-merge `agents/*.yaml`. `go test ./agents` guards
it: our GHCR image only, one digest, ≤50 per bundle, and (with `SKILLS_TREE`) a tree that matches it.

Not pstack's 45 workflow skills: orchestration ones (`poteto-mode`, `swarm`, `arena`) clash with the
Go orchestrator and conductor, and ones that run `gh`, `bun` or `node` fail in the sandbox (no egress,
no toolchain). The principles are text only; their descriptions (~4.4k characters) cost context on
every turn, most for scribe. Eval decides removals.

## Local LLM: scribe (Unverified)

scribe runs on the host GPU (RTX 5070 Ti, 12GB), not in kind. It is free and offline but slower and
weaker than the cloud agents, so it refuses design, non-trivial code, debugging and security work
with `Not for scribe: <reason>. Suggest: <member>`.

```
Actor → egress gateway → ollama.llm.svc.cluster.local:11434 → EndpointSlice → kind gateway IP (e.g. 172.18.0.1):11434 → Ollama
```

| Choice | Picked | Not picked |
|---|---|---|
| Server | Ollama on the host (systemd) | vLLM: needs more KV-cache headroom than 12GB. llama.cpp server: manual GGUF handling. Ollama in kind: needs GPU passthrough into kind |
| Model | `qwen3.5:9b` (~6.6GB, tools + thinking, multilingual incl. Japanese) | 27B-class: does not fit 12GB with a useful context |
| Context | `num_ctx` 32768 (65536 if VRAM ≥ 15GB), KV cache q8_0, flash attention | Ollama default 4096: tool definitions and history overflow it |
| Address | Selector-less Service + EndpointSlice | Host IP in an EgressPolicy: origins reject IP addresses |
| Bind | kind gateway IP only | `0.0.0.0`: Ollama has no auth |

kagent adds the ModelConfig endpoint to the agent's egress allowlist, so no EgressPolicy is needed.
`scripts/09-local-llm.sh` sets it up; `.env` holds `LOCAL_LLM_MODEL`, `LOCAL_LLM_NUM_CTX`, `LOCAL_LLM_GPU_EXPORTER`.

Docs: https://kagent.dev/docs/kagent/latest/setup/model-providers/ollama/ ,
https://kagent.dev/docs/kagent/latest/agents/egress-policies/ , https://docs.ollama.com/faq

## Orchestration (Decided)

```
       conductor (muse)                      router (muse)
  calls members, relays their decisions  hands the conversation to one member
   │ invoke_agent via controller MCP       │ subAgent (official)
 claude claude-reviewer gemini          claude claude-reviewer gemini
 grok-bot scribe                        grok-bot scribe
```

| | conductor | router |
|---|---|---|
| Mechanism | Controller MCP `:8083/mcp`, tools `list_agents` / `invoke_agent` / `get_session` | `AgentTemplate.spec.tools[].subAgent` |
| Result | Returns to conductor, which merges | Member keeps the conversation; router gets nothing back |
| Depth | conductor → members only | One level (kagent limit) |
| Official | MCP is documented for external clients; in-cluster use is **Unverified** | Documented pattern |

conductor default flows:

- Build: (gemini if long input) → claude design → the user runs `orchestrator run -kind build` (codex is not in kagent)
- Review: grok-bot, gemini and claude-reviewer in parallel → conductor dedupes
- Incident: gemini triages logs → claude proposes the fix
- Compare options: gemini compares → claude recommends → grok-bot argues back
- Docs for a change: scribe drafts → claude checks facts if it matters
- Simple text work: scribe alone (preferred over cloud members because it is free)

muse coordinates only: it never decides. Which pipeline is asked of claude; who is right in a disagreement
is asked of claude-reviewer, which never writes the work (gemini if claude-reviewer is a side).
muse answers itself only when no judgment is involved (greetings, the member list).
Max 8 calls per turn. RemoteMCPServer `timeout: 300s` because calls run one after another.
The controller MCP has no auth (OSS default); conductor is limited by its tool list and prompt only.
conductor does not loop yet (no test runs, no send-back); see [self-improvement.md](self-improvement.md).
The Go orchestrator ([orchestrator.md](orchestrator.md)) runs the inner loop with send-back, routing and the
merge classifier, calling members via the same `invoke_agent`; a Lean spec to prove its rules comes later
([formal-spec.md](formal-spec.md)).
If in-cluster MCP fails, fall back to router only, or a small MCP server that calls the A2A gateway.

Docs: https://kagent.dev/docs/kagent/latest/

## Observability (Decided, panels Unverified)

- kagent `config.telemetry.*` and Substrate `otel.endpoint` send OTLP to the Collector.
- Collector `signal_to_metrics` builds `gen_ai_invoke_agent_duration_seconds` (official config).
  Two extra metrics, `agents_model_call_duration_seconds` and `agents_tool_call_duration_seconds`,
  are added on top (**Unverified**: they use `IsMatch(span.name, ...)`; drop them if the Collector rejects them).
- Grafana dashboard "Agents Overview" is provisioned from a ConfigMap. Its "Local LLM (GPU)" row reads
  `nvidia_smi_*` from the host exporter via a Prometheus `ScrapeConfig` (**Unverified**).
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
| Slack, phone, voice (Planned) | `intake` → `orchestrator run`; see [remote-command.md](remote-command.md) |

`:8083/mcp` has no auth. Keep it on `127.0.0.1`; never put it on Tailscale serve.
Remote terminals reach it by logging in to the desktop first.

`kagent-chat` stores the session id from `structuredContent.session_id` in
`~/.local/state/kagent-chat/` so router hand-offs continue in the same session.
It sends `X-User-Id: admin@kagent.dev` by default (same as kagent CLI and UI).

## Session history (Decided, Unverified)

Kept forever; purged only on request. Same as most agent frameworks: raw history in a database,
deleted explicitly.

| What | Where | Lifetime |
|---|---|---|
| Messages and task events (kagent + Substrate rows) | bundled PostgreSQL → `$VOLUMES_DIR/postgres` on the host | Forever: `config.sessions.idleTtl: 0s` |
| Sandbox snapshots (`/data/workspace`, runtime state) | RustFS bucket `ate-snapshots` → `$VOLUMES_DIR/rustfs` | Same as its Session |

`$VOLUMES_DIR` defaults to `~/.local/share/agent-platform/volumes`, bind-mounted into the kind node and
pre-bound to the installer's PVCs (`kagent/persistent-volumes.yaml`), so `kind delete cluster` keeps it.
Each Session belongs to one agent; agents never share one. Long-term memory (pgvector) stays off.

## Security

- Secrets: `.env` (gitignored) → Kubernetes Secrets by `04-agents.sh`. Never in the repo.
- Sandboxes: gVisor; egress denied by default. Model and MCP endpoints are allowed automatically.
- claude's and claude-reviewer's `EgressPolicy` `claude-plan` (`agents/claude-plan.yaml`, plan only): the Claude plan token as `Authorization` on api.anthropic.com.
  No kagent agent gets GitHub write: only codex's host runner pushes (P5 in [formal-spec.md](formal-spec.md)). The orchestrator opens PRs;
  `main` protected by a ruleset; humans merge. Planned (Home Repo): read-only GitHub egress for other agents.
- codex runs on the host, not in gVisor: Codex's own sandbox (`internal/codex`) allows writes only in its clone and `/tmp`,
  denies its `CODEX_HOME` (the ChatGPT tokens) and has no network. `orchestrator codex-check` verifies both.

## Repository layout

```
.env.example                  API keys, Grafana password, pinned versions
flake.nix, flake.lock         host CLIs pinned by Nix (built by 00, found by lib.sh)
kind-config.yaml              kind cluster, ports 3000/9090 on 127.0.0.1
scripts/00..08                prereqs → cluster → observability → kagent → agents → smoke test → open → remote → terminal
scripts/09-local-llm.sh       host Ollama + GPU exporter for scribe (optional)
scripts/10-intake.sh          Slack intake user service (optional)
slack/manifest.yaml           Slack app manifest for intake
scripts/lib.sh                shared helpers, loads .env
scripts/sync-prompts.sh       roll prompts/ out to running agents (also run by the harness loop)
observability/                Tempo, Loki, kube-prometheus-stack, OTel Collector values, dashboards
kagent/telemetry-values.yaml  kagent → OTel
agents/modelconfigs.yaml      4 cloud ModelConfigs
agents/local-llm.yaml         scribe: Service llm/ollama, ModelConfig local, agent
agents/harness.yaml           Harnesses: kagent-native, kagent-go (Go runtime image), claude-code (Claude plan)
agents/claude-plan.yaml       EgressPolicy: Claude plan token on api.anthropic.com (04 applies it with the token)
images/muse-runtime/          Go runtime image for claude/router (built and pushed by .github/workflows/runtime-images.yml)
images/claude-runtime/        Claude Code runtime image + Go for claude on the Claude plan (same workflow)
images/skills/                shared skills image (built and pushed by .github/workflows/skills-image.yml)
skills/                       pstack pin, own skill packages, kagent.yaml patch for every AgentTemplate
scripts/build-skills.sh       assemble and check the skills image tree
scripts/apply-skills.sh       patch skills into every AgentTemplate and wait (also run by the harness loop)
agents/agents.yaml            4 member agents (claude, claude-reviewer, gemini, grok-bot)
agents/orchestration.yaml     conductor, router
agents/prompts_test.go        guard: every AgentTemplate loads a prompts/ file, no inline prompts
prompts/<agent>.md            system prompt text, one file per agent (ConfigMap agent-prompts)
bin/kagent-chat               terminal chat CLI (Bash, to be replaced by Go)
bin/factory                   `factory <kind>`: one request to the orchestrator (token, build, checks, results)
cmd/orchestrator/             Go orchestrator CLI
cmd/intake/                   Slack Socket Mode front end for the orchestrator
internal/                     Go: factory (pure rules), orchestrator (loop driver), kagent (MCP client)
systemd/                      MCP port-forward, harness timer, intake services
docs/                         this documentation
```
