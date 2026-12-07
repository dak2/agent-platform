# Decision log

Newest last. Add a row when a decision is made; do not rewrite old rows, supersede them.
Status: **Decided**, **Planned** (decided, not built), **Proposed** (open), **Superseded**.

| # | Date | Decision | Why | Status |
|---|---|---|---|---|
| 1 | 2026-12-05 | kind, 1 node, `kindest/node:v1.37.0` | kagent 1.0 needs k8s 1.37+; one desktop | Decided |
| 2 | 2026-12-05 | kagent 1.0.1 via CLI install | Fastest path to evaluate. Move to Helm + external PostgreSQL 15+ for daily use (dev DB lacks pgvector, no long-term memory) | Decided |
| 3 | 2026-12-05 | One shared Harness `kagent-native` | Standard Go runtime in gVisor; own Harness kept for later memory/compaction settings | Decided |
| 4 | 2026-12-05 | 4 agents on 4 vendors; xAI and Meta via OpenAI-compatible `baseUrl` | Different models catch different mistakes; xAI/Meta are not kagent providers | Decided |
| 5 | 2026-12-05 | OTel Collector → Tempo / Loki / Prometheus → Grafana, official chart versions | Matches kagent's official OTel stack guide | Decided |
| 6 | 2026-12-05 | Grafana/Prometheus on `127.0.0.1` via kind port mappings | No port-forward, survives reboot, not on LAN | Decided |
| 7 | 2026-12-05 | Remote viewing via `tailscale serve` | HTTPS, tailnet only, no router ports | Decided |
| 8 | 2026-12-05 | Two orchestrators: conductor (call and merge) and router (hand-off) | router is official; conductor merges results but in-cluster MCP use is undocumented | Decided |
| 9 | 2026-12-05 | Terminal access through controller MCP on `127.0.0.1:8083` | Rex and Orca just run CLIs in panes; MCP has no auth, so localhost only | Decided |
| 10 | 2026-12-06 | Config checked against kagent 1.0.1 docs; fixed Collector, dashboards, `invoke_agent` args, Harness image | See [roadmap.md](roadmap.md) for what remains unverified | Decided |
| 11 | 2026-12-06 | Roles: claude=design/review, gemini=research, muse=implementation, grok-bot=critic | Follows the dev flow. muse 1.3 is coding-tuned; grok's live search is unavailable through OpenAI-compatible mode | Decided |
| 12 | 2026-12-06 | Manifests and values stay YAML; setup stays Bash | Native formats for k8s/Helm; numbered scripts are easy to read and re-run | Decided |
| 13 | 2026-12-06 | Rewrite `kagent-chat` in Go | Needs session management and streaming; Bash + curl cannot stream cleanly | Planned |
| 14 | 2026-12-06 | Custom MCP servers, if needed, in Go or Python | Official SDKs exist for both | Planned |
| 15 | 2026-12-06 | 5th agent `scribe` on host Ollama (`qwen3.5:9b`, 32K context for 12GB VRAM) | Simple text work for free and offline. Draft branch `claude/project-thread-yd07uf`; resumed after docs | Planned |
| 16 | 2026-12-06 | Home Repo pattern: separate repo for AGENTS.md/skills, GitHub as hand-off bus, per-agent egress | Actors take no volumes; least privilege via egress and credentials | Proposed |
| 17 | 2026-12-06 | Repo stays private until it runs on the desktop, then public | Avoid publishing unverified setup | Decided |
| 18 | 2026-12-06 | Docs in English under `docs/`, `AGENTS.md` as the entry for agents; `CONTEXT.md` and `REVIEW.md` removed | Developer- and AI-friendly; one topic per file | Decided |
| 19 | 2026-12-06 | Inner/outer self-improvement loops; auto-merge only low-risk, eval-judged changes, human merge for roles, permissions, eval set, models, infra and the policy itself | Self-improve without letting the loop widen its own power or game its metric. See [self-improvement.md](self-improvement.md) | Proposed |
| 20 | 2026-12-06 | Control moves from the conductor prompt to a hand-written Go orchestrator | Prompts cannot enforce rules; code can. See [formal-spec.md](formal-spec.md) | Planned |
| 21 | 2026-12-06 | Prove the orchestrator's rules in Lean later; test Go against the Lean model | Proofs cover the deterministic part. Lean-to-Go generation is a separate future library, not golemma (Go calls Lean) | Proposed |
| 22 | 2026-12-06 | scribe (#15) built: Ollama on the host bound to the kind gateway IP, reached through a selector-less Service + EndpointSlice; GPU metrics via nvidia_gpu_exporter + ScrapeConfig | EgressPolicy origins reject IPs; Ollama has no auth; GPU passthrough into kind is more moving parts. See [architecture.md](architecture.md#local-llm-scribe-unverified) | Decided |
| 23 | 2026-12-06 | Go orchestrator built: pure rules in `internal/factory`, official MCP Go SDK client, agents report via a last-line JSON protocol; errors and unparsable replies escalate | Rules stay table-testable and map 1:1 to the Lean spec; control never parses free text. See [orchestrator.md](orchestrator.md) | Decided |
| 24 | 2026-12-06 | Harness Optimization Loop: loop and human signals in a JSONL ledger, word-overlap clustering, one `build` loop per repeated cluster, auto-merge via `factory.Gate` (no per-task regression, canaries, size and area budgets), post-merge eval with auto-revert; hourly host timer | Development improves itself without a human in the loop for low-risk changes, while human-merge categories stay gated and the loop cannot game its own eval. See [harness-loop.md](harness-loop.md) | Planned |
| 25 | 2026-12-06 | Prompt text moves to `prompts/<agent>.md`, loaded via `systemPromptFrom` from one ConfigMap `agent-prompts`; prompts state the real sandbox tools | Path-based merge policy: prompt-only PRs auto-merge, YAML stays human. "You have no tools" was false. https://kagent.dev/docs/kagent/latest/agents/system-prompts/ | Decided |
| 26 | 2026-12-06 | `sync-prompts.sh` rolls prompts out from `main`: ConfigMap update, template annotation, wait until every affected Agent (subAgent parents included) has a new ready revision; the harness loop runs it each pass and after each merge or revert | Merged prompts never reached the cluster. Syncing `main` every pass also covers human merges; failing on a missing revision keeps eval off stale prompts. https://kagent.dev/docs/kagent/latest/agents/agent-harness/ | Decided |
| 27 | 2026-12-06 | Inner-loop tests run in GitHub Actions: muse pushes, the orchestrator waits for check `test` on the reported SHA (must be the branch head, no `.github/` change) and feeds the log tail back; missing, cancelled or late CI escalates. GitHub-hosted runners only | muse's sandbox has no toolchain, so its "tests pass" was unverifiable. Self-hosted runners would run fork PRs on the desktop once public. https://docs.github.com/en/rest/checks/runs |
| 28 | 2026-12-06 | muse (and router, whose subAgents share its Actor) run on Harness `kagent-go`: kagent 1.0.1 runtime image + Go and an offline module cache; built by GitHub Actions, pushed to GHCR, pinned by digest | Tests in the sandbox give muse fast feedback before CI, which stays the gate. Per-Harness `workload.image` keeps other agents on the release image. https://github.com/kagent-dev/kagent/blob/v1.0.1/go/README.md | Decided |
