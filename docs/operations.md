# Operations

All steps are **Unverified** on real hardware until the first run on the desktop.

## Setup

By hand on bare Ubuntu: `sudo apt-get install -y git`, then Nix
([multi-user install](https://nixos.org/download/#nix-install-linux)). Everything else is pinned:

| Layer | Source | Pin |
|---|---|---|
| CLIs: kind, kubectl, helm, jq, gh, git, curl, go, elan, shellcheck, kagent 1.0.1, claude | `flake.nix` | `flake.lock` (nixpkgs `nixos-26.11` + kagent release sha256) |
| Docker Engine, containerd | Docker apt repo | `DOCKER_VERSION`, `CONTAINERD_VERSION` in `lib.sh`, held by `apt-mark` |
| kind node image | Docker Hub | `KIND_NODE_IMAGE` digest in `lib.sh` |
| inotify limits | `/etc/sysctl.d/99-kind.conf` | `00` |
| NVIDIA driver, Ollama | Ubuntu, `09` | Not pinned yet |

One command each (**Unverified**):

```bash
cp .env.example .env && $EDITOR .env   # API keys, Grafana password
./scripts/up.sh                # first run: 00-04, 09, 08, 10 in order; later: start the stopped node and services
./scripts/up.sh --setup        # rerun the numbered scripts (after git pull or a .env change)
./scripts/up.sh --no-llm       # skip 09 (also skipped without a working nvidia-smi); --smoke adds 05 (tokens)
./scripts/down.sh              # stop intake, harness timer, MCP forward, Ollama, GPU exporter, kind node; nothing lost
./scripts/down.sh --delete     # also kind delete cluster; Session history stays, up.sh rebuilds the rest
```

`up.sh` stops after `00` adds the docker group: log in again, then rerun it. `10` runs only with
`SLACK_APP_TOKEN` set. Only enabled units start, so the harness timer stays off until you enable it.

Step by step, in this order:

```bash
./scripts/00-prereqs.sh                # Docker, inotify limits, CLIs into ~/.local/state/agent-platform/tools
./scripts/01-cluster.sh                # kind cluster (k8s 1.37)
./scripts/02-observability.sh          # Tempo, Loki, kube-prometheus-stack, OTel Collector
./scripts/03-kagent.sh                 # kagent 1.0.1 + Agent Substrate, wired to OTel
./scripts/04-agents.sh                 # Secrets, ModelConfigs, Harness, agents, conductor, router
                                       # (empty XAI_API_KEY skips grok-bot; empty META_MODEL_API_KEY puts conductor/router on claude)
./scripts/09-local-llm.sh              # Ollama on the host GPU for scribe (optional, sudo, after 02 and 03)
./scripts/05-smoke-test.sh             # one round trip per agent
./scripts/doctor.sh                    # roadmap checks from 05's traces and metrics; report to paste back
./scripts/06-open.sh                   # open Grafana
./scripts/07-remote-access.sh          # Tailscale serve for other devices (optional)
./scripts/08-terminal-access.sh        # MCP port-forward service, kagent-chat, factory, Claude Code MCP (optional)
./scripts/10-intake.sh                 # Slack commands to the orchestrator (optional, after 08; see remote-command.md)
```

After `08`, `./scripts/doctor.sh --active` also runs roadmap checks 10–12: it invokes agents
(spends tokens), edits then restores `gemini.md` in ConfigMap `agent-prompts` and needs Go or `bin/orchestrator`.
Reports go to `~/.local/state/agent-platform/doctor-*.md`.

Scripts are idempotent. After a reboot: `./scripts/up.sh`.

Scripts and systemd units put `~/.local/state/agent-platform/tools/bin` first on `PATH` (`lib.sh`), so they
never run whatever else is installed. For an interactive shell with the same tools: `nix develop`
(add `experimental-features = nix-command flakes` to `~/.config/nix/nix.conf` first).
Bump tools with `nix flake update`, commit `flake.lock`, then rerun `00`; scripts warn until you do.

Gotchas:

- Pin the kagent CLI to 1.0.1; other releases lack session commands.
- `kagent install` defaults to OpenAI; `03` passes `--provider Anthropic`.
- A Session freezes its config at creation. After changing a ModelConfig, telemetry or AgentTemplate,
  start a new Session (`kagent-chat <agent> --new`).

## First build run (roadmap check 17)

1. Create a fine-grained PAT at https://github.com/settings/personal-access-tokens/new: owner `dak2`,
   only `agent-platform`, Repository permissions **Contents: Read and write** only, 30-day expiry.
   Put it in `.env` as `GITHUB_PUSH_TOKEN`, then rerun `./scripts/04-agents.sh`.
2. `kubectl -n kagent get agent claude -o jsonpath='{.status.conditions[?(@.type=="EgressPoliciesApplied")]}'` shows `Applied`.
3. `factory build "<task>"` (see [Give the factory a task](#give-the-factory-a-task)).

Exit 0 with `PR:` = done: review and merge the PR by hand. Exit 2 = escalated: `reason` and the saved JSON's `trace` say where.
Rotate: new PAT in `.env`, rerun `04`; the gateway picks it up within 5 minutes. Revoke: empty it and rerun `04`.

## Session history

History lives in `~/.local/share/agent-platform/volumes` and survives `kind delete cluster`.
Back it up with the cluster stopped (`./scripts/down.sh`), or the copy may be torn.

```bash
kagent agent session delete <id>            # purge one Session (history and snapshot); --force if a turn is running
rm -rf ~/.local/share/agent-platform/volumes # purge everything; only with the cluster deleted
```

A cluster made before this volume existed loses history on delete; `01` warns. Recreate it to fix.

## Change a prompt

Edit `prompts/<agent>.md`, merge to `main`, then roll it out:

```bash
git pull && ./scripts/sync-prompts.sh   # ConfigMap agent-prompts, then waits for new ready revisions
```

The hourly harness loop runs the same sync from `main`, so a merge reaches the cluster within an hour
without this. Only Sessions created after the sync use the new prompt.

## Change the merge rules

Edit `.github/CODEOWNERS` or `.github/rulesets/main.json` (both human-merge), merge, then:

```bash
scripts/apply-ruleset.sh           # diff against GitHub
scripts/apply-ruleset.sh --apply   # needs an admin token
```

Admins merge their own PRs with "bypass rules": GitHub never lets an author approve their own PR.

## Update claude's runtime image

A PR that changes `images/muse-runtime/`, `go.mod` or `go.sum` runs workflow `muse-image`: build,
offline `go vet`/`go test` inside the image, push to GHCR. Copy the digest from the job summary into
Harness `kagent-go` in `agents/harness.yaml` in the same PR. After merge:

```bash
kubectl apply -f agents/harness.yaml
kubectl -n kagent get agent claude -o jsonpath='{.status.workloadImage}'   # new digest
```

Existing Sessions keep their old image; start a new one. New modules need a rebuild: the sandbox has
no internet.

## Update shared skills

Bump `PSTACK_COMMIT` in `skills/pstack.env`, or add our own skill as
`skills/<package>/skills/<name>/SKILL.md` with a `<package>` bundle in `skills/kagent.yaml`.
Check locally (needs git and Go):

```bash
scripts/build-skills.sh /tmp/skills   # fetch, repackage, then go test against skills/kagent.yaml
```

The PR runs workflow `skills-image`: same build, then push to GHCR. It fails until every `oci:` in
`skills/kagent.yaml` carries the digest from its job summary; pin it in the same PR. After merge:

```bash
git pull && ./scripts/apply-skills.sh   # patch every AgentTemplate, wait for new ready revisions
```

The harness loop runs it too. Only Sessions created afterwards see the new skills.

## Give the factory a task

`08` links `~/.local/bin/factory` to `bin/factory` (Ubuntu puts `~/.local/bin` on `PATH` at login).

```bash
factory build                         # opens $EDITOR (nano if unset): write the request in any language, save, close
factory build "AGENTS.md を直して"     # one line
factory build < task.txt              # from a file
factory research "..."                # other kinds: design, review, research, critique, write
factory last                          # summary of the last run
```

It loads the pinned tools and `.env`, builds the orchestrator (cached), starts the MCP port-forward if it is
stopped, takes `GITHUB_TOKEN` from `gh auth token` for `build`, and warns when `agents/`, `prompts/`, `skills/` or
`.env` changed since `04` last ran (rerun `04`). Each run keeps its request and result JSON in
`~/.local/state/agent-platform/runs/`; the summary prints outcome, PR URL, reason or the answer.
Exit codes are the orchestrator's: 0 done, 2 escalated or needs a human, 1 error.

## Talk to agents

```bash
kagent-chat                    # router, resumes the last session
kagent-chat conductor          # another agent
kagent-chat router --new       # new session
echo "question" | kagent-chat router   # one shot, for scripts and other agents
```

From Claude Code (after `08`): ask it to use the `kagent` MCP server.
From Rex or Orca: SSH or Tailscale into the desktop, run the same commands in a pane.

## Dashboards

| Page | URL |
|---|---|
| Grafana | http://localhost:3000/d/agents-overview (`admin` / `GRAFANA_ADMIN_PASSWORD`) |
| Prometheus | http://localhost:9090 |
| kagent UI | `kagent dashboard` |
| Remote | `https://<desktop>.<tailnet>.ts.net/d/agents-overview`, `:9090` for Prometheus |

Alternatives to Tailscale: LAN-only (`listenAddress: 0.0.0.0` + ufw, unencrypted) or
Cloudflare Tunnel + Access (auth required).

## Grafana Explore

- Tempo: `{ resource.service.name = "conductor" }`. Each agent is its own service.
  Span names: `invoke_agent <agent>` (hyphen → `_`), `generate_content <model>`, `execute_tool <tool>`.
- Loki: `{service_name="ateapi"} | ate_actor_name="session-<id>"` for Actor state,
  `{service_name="agentgateway"}` for router access logs.
- Prometheus:
  - `kagent_*` controller
  - `gen_ai_invoke_agent_duration_seconds_*` agent latency, e.g.
    `histogram_quantile(0.95, sum by (le, gen_ai_agent_name) (rate(gen_ai_invoke_agent_duration_seconds_bucket[5m])))`
  - `agents_model_call_duration_seconds_*`, `agents_tool_call_duration_seconds_*` (added by this repo)
  - `ate_*` Substrate (pushed every 60s)

Empty panels: check `gen_ai_invoke_agent_duration_seconds_count` exists and the Session was created
after telemetry was enabled.

## Local LLM (scribe)

- Host CLI: every `ollama` command needs `OLLAMA_HOST=http://<kind gateway IP>:11434` (09 prints it).
- Not reachable from the cluster:
  `kubectl -n llm run t --rm -i --restart=Never --image=curlimages/curl -- -sS http://ollama.llm.svc.cluster.local:11434/api/version`,
  then `journalctl -u ollama -n 50` and `sudo ufw status`.
- Egress denials: `kubectl logs -n ate-system deploy/atenet-egress -c agentgateway --tail=100 | grep ollama`.
  If 403, add an EgressPolicy with origin `http://ollama.llm.svc.cluster.local:11434` to `agent/scribe` `spec.egressPolicyRefs`.
- Bad or missing tool calls: `ollama show <model>` must list `tools`; check CONTEXT in `ollama ps`.
- Slow: `ollama ps` PROCESSOR should be `100% GPU`; lower `LOCAL_LLM_NUM_CTX`. qwen3.5 thinks by default.

## Troubleshooting orchestration

- `kubectl -n kagent describe agent/conductor` for MCP connection or tool name errors.
- `kubectl -n kagent get remotemcpserver kagent-agents -o yaml` for discovered tools.
- Egress denials (403):
  `kubectl logs -n ate-system deploy/atenet-egress -c agentgateway --tail=100 | grep kagent-controller`
- Tool-call errors from the Meta API (400 on `tools` / `tool_choice` / history): conductor and router run on
  muse. Point their `modelConfig` back to `claude` in `agents/orchestration.yaml` until muse is fixed.
- Still failing: use router only, or add an MCP server that calls the A2A gateway.
