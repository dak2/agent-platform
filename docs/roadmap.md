# Roadmap and open checks

## Unverified on hardware

Checked against kagent 1.0.1 docs on 2026-12-06; these need a real run.
`scripts/doctor.sh` checks rows 1–9, 13's PV binding and 14 from what `05` left behind; `--active` adds 10–12.
13's restore test stays by hand.

| # | Check | If it fails |
|---|---|---|
| 1 | The two extra Collector metrics (`IsMatch(span.name, ...)` in `signal_to_metrics`) load | Remove them; official metrics still work |
| 2 | conductor reaches `kagent-controller:8083` from its Actor, and nested sessions via `invoke_agent` work | Use router only, or an MCP server over the A2A gateway |
| 3 | `generate_content` / `execute_tool` spans carry `gen_ai.request.model`, `gen_ai.tool.name`, `gen_ai.usage.*` | Fix dashboard queries to real attribute names |
| 4 | Meta Model API accepts kagent's `tools`, `tool_choice` and history (muse runs conductor's MCP tools and router's subAgent calls) | Point conductor/router back to the `claude` ModelConfig |
| 5 | kagent runtime handles Gemini 3.8 thought signatures | Pin another Gemini model |
| 6 | `grok-4.7` works over Chat Completions (xAI lists Responses API) | Pin another Grok model |
| 7 | The egress gateway reaches the host Ollama through `ollama.llm.svc` (host IP behind an EndpointSlice) | Add an EgressPolicy for that origin; else run Ollama in kind |
| 8 | `qwen3.5:9b` calls tools correctly through kagent's `Ollama` provider (`05` checks it) | Try another tools model, or `provider: OpenAI` with `baseUrl: http://ollama.llm.svc.cluster.local:11434/v1` |
| 9 | `nvidia_smi_memory_total_bytes` exists in the GPU exporter | Fix the VRAM panel query |
| 10 | Go orchestrator reaches `127.0.0.1:8083/mcp` (initialize handshake, `invoke_agent` reply has `structuredContent.session_id`) and members end replies with the JSON line ([orchestrator.md](orchestrator.md)) | Adjust `kagent.ParseReply` or step prompts |
| 11 | `sync-prompts.sh` gets a new ready revision per affected Agent from a ConfigMap `agent-prompts` edit alone (kagent 1.0.1 names a revision by the hash of its compiled config, which embeds the prompt text; template annotations never count: [revision.go](https://github.com/kagent-dev/kagent/blob/v1.0.1/go/core/internal/translator/revision.go)) | Check the controller watches ConfigMaps in `kagent` (`watchNamespaces`); else inline the prompt as `spec.systemPrompt` in `sync-prompts.sh` |
| 12 | claude's Actor starts on `kagent-go` (extended runtime image) and runs `scripts/check.sh` offline (gVisor, `/tmp` exec, writable `$HOME`) | Set `GOTMPDIR`/`GOCACHE` under `/data/workspace`; else move claude back to `kagent-native` and rely on CI |
| 13 | `kagent-postgresql` and `rustfs-data` bind to `agent-platform-*` PVs, and after `kind delete cluster` + `01`–`04` old Sessions are listed and resume | Fix the PV `storageClassName` / `claimRef`. If Sessions list but do not resume, history is still readable in PostgreSQL |
| 14 | Workers pull `ghcr.io/dak2/agent-platform/skills` (new GHCR packages may start private) and every Agent starts with the 24 principle skills (`doctor.sh` 14); `kubectl patch` on templates gives new revisions | Make the package public or add an image pull secret; if an agent fails, check its logs for `failed to load skills` |
| 15 | `00` on bare Ubuntu: Docker `29.10.2` + containerd `2.4.3-1` install from the apt repo, the flake builds (claude-code is unfree, so it downloads instead of coming from the binary cache), and `01`–`05` work with helm 4.3 (`02` forces client-side apply) and kind 0.33 (its default node image digest is `KIND_NODE_IMAGE`); `doctor.sh` 15 checks the pins are in use | helm: drop `--server-side=false` in `02` only after a chart bump is tested; kind: pin 0.32 by release sha256 in `flake.nix` |
| 16 | `down.sh` then `up.sh` (and a reboot then `up.sh`) bring every pod and Agent back Ready with old Sessions listed; `up.sh` on a fresh clone runs the setup without manual steps | Run the failing numbered script by hand and fix its order or wait in `up.sh` |
| 18 | The Collector loads the two `agents.model.*_tokens` sums and Prometheus has `agents_model_input_tokens_total` / `agents_model_output_tokens_total` with `gen_ai_request_model`; `scripts/spend.sh` exits 0 after one `05` run and its total is at or above each provider console's usage for that day (grok: xAI may leave reasoning tokens out of `completion_tokens`, which kagent reports as output) | Fix the metric names in `spend.sh`. If tokens are low (e.g. reasoning tokens missing), raise prices in `prices.json` until it overestimates |
| 19 | With `CLAUDE_CODE_OAUTH_TOKEN` set, claude's Actor starts on Harness `claude-code` (image entrypoint drops `ANTHROPIC_API_KEY`), the gateway swaps Claude Code's placeholder `Authorization: Bearer` for `claude-plan` on `https://api.anthropic.com`, a `build` run gets claude's design and claude-reviewer's review, and the Console shows no API usage for it. Claude Code needs no origin besides api.anthropic.com, and refuses WebSearch | Check the Actor's env and egress denials; else empty the token (back to the API key) |
| 20 | codex on the host: `codex login --device-auth` in `FACTORY_CODEX_HOME` gives a ChatGPT login; nixpkgs codex (0.171) applies profile `factory` (doctor 20: `auth.json` and network denied, workspace writable; passed in the VM on 0.171 and 0.177); a `build` run clones, runs `scripts/check.sh` offline from the pre-downloaded modules, pushes `feat/codex-*`, and resumes its thread on fix rounds; plan usage stays within limits on the 12h loop | Read `codex-check`; a failed workspace write is Ubuntu's userns restriction (operations.md); else run builds by hand only, or move codex to the API key on kagent's `codex` Harness |
| 21 | After `08`, a new terminal finds `factory`; `factory build` opens the editor, and a Japanese request reaches claude and codex intact and ends in a PR; after editing `prompts/` it warns until `04` reruns | Run `~/.local/bin/factory` by full path; check `~/.profile` adds `~/.local/bin`; read the saved `runs/*.json` |

## Phases

| Phase | Work | Done when | Status |
|---|---|---|---|
| 0 | Run `00`–`05` on the desktop; clear the checks above | All agents + conductor + router answer once; Grafana shows traces | Next |
| 1 | `kagent-chat` in Go (sessions, streaming) | Same commands as the Bash version, streaming output | Planned |
| 2 | `scribe` on host Ollama (in repo, `09-local-llm.sh`) | scribe answers via conductor; GPU panel shows load; checks 7–9 pass | Unverified |
| 3 | Home Repo: AGENTS.md in prompts, read-only GitHub egress | gemini clones this repo and summarizes it | Proposed |
| 4 | Implementer pushes; the orchestrator opens the PR; `main` ruleset requiring check `test` | design → push → CI → review → fix → PR, human merges | Done with claude (PR #32, 2026-12-12); codex implementer is check 20 |
| 5 | Self-improvement: inner loop with tests and send-back, outer loop automated as the Harness Optimization Loop ([harness-loop.md](harness-loop.md)) | A harness PR improves eval score and auto-merges within policy | In progress: loop, gate, watch, script and `eval/run` built; needs an eval set that runs without grok-bot and a non-admin bot account to merge |
| 6 | Go orchestrator owns loop, merge and routing ([orchestrator.md](orchestrator.md)) | P1–P6 hold in Go property tests; one `build` run on the desktop opens a PR | Done 2026-12-12: the first desktop `build` opened [#32](https://github.com/dak2/agent-platform/pull/32) (Lean proofs of P5, P6 stay in Phase 7) |
| 7 | Lean spec of P5, P6 (P1, P2, P4, P7 done); generate CODEOWNERS, rulesets, egress from it | `lake build` proves them; Go replays vectors; config diff check green | Proposed |
| 8 | Go public: tested versions in README (gitleaks scan clean and MIT LICENSE added 2026-12-06) | Works on hardware | Planned |
| 9 | Remote command: Slack intake, then web, then plush-toy voice ([remote-command.md](remote-command.md)) | A Slack DM `build ...` ends with a PR link in the thread | In progress: Slack intake built and tested against a fake Slack; needs Phase 0 |
| — | Move kagent to Helm + external PostgreSQL | Long-term memory works | Later |

## Related

- golemma (separate project): Go calls Lean. May serve as the Lean test oracle. Not started.
- Lean → Go code generator (separate future library): generates Go from Lean. Not started.
