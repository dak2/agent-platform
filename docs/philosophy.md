# Design philosophy

The platform is one piece of a personal software factory: several AI agents that research, design,
implement and critique, running on one Ubuntu desktop. These principles decide trade-offs.

## Principles

1. **One machine, real Kubernetes.** kind on a single desktop, but the same APIs as a real cluster.
   Moving to a bigger cluster should change values files, not the design.
2. **Official paths first.** Use kagent's documented features (subAgent, ModelConfig, EgressPolicy).
   Anything outside the docs is marked and has a fallback (see conductor in [architecture.md](architecture.md)).
3. **Different models, different jobs.** Each agent uses a different vendor so they miss different things.
   Roles follow the development flow: research → design → implement → attack → fix.
4. **Observable by default.** Every agent call leaves a trace, a metric and a log in Grafana.
   If you cannot see it, you cannot trust it.
5. **Least privilege through the network, not the prompt.** Prompts are advice; egress policies and
   credentials are enforcement. Secrets never enter the sandbox or the repo.
6. **Humans merge.** Agents may push branches and open PRs (planned). Merging to `main` stays human.
7. **Plain, boring formats.** Manifests and values are YAML, setup is numbered Bash scripts,
   tools that need state or streaming are Go. Each file does one thing and is safe to re-run.
8. **Developer- and AI-friendly.** Short English docs, one topic per file, status labels on every claim,
   official doc links next to non-obvious choices. An agent should be able to work on this repo from
   [AGENTS.md](../AGENTS.md) alone.
9. **Honest status.** Nothing is called "working" until it has run on the real desktop.
   Every claim is `Decided`, `Planned`, `Proposed` or `Unverified` (see [roadmap.md](roadmap.md)).

## Non-goals

- Multi-user or multi-tenant use. One person, one desktop.
- Public exposure. Dashboards stay on `127.0.0.1` or the tailnet.
- Production HA. The kagent CLI install (dev PostgreSQL) is for evaluation.
