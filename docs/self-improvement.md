# Self-improvement loops

Status: **Proposed**. Nothing here is built. Depends on Home Repo (agents with git access, see
[roadmap.md](roadmap.md)).

Two loops:

- **Inner loop**: finish one task correctly.
- **Outer loop**: make the system better at tasks over time.

## Inner loop (per task)

```
claude design → muse implement → muse run tests ─fail→ muse fix ─┐
                                      │ pass                     │ (max 3)
                                      ▼                          │
                         grok-bot critique + claude review ─reject┘
                                      │ approve
                                      ▼
                                   open PR
```

- muse works in its Session's `/data/workspace` on a `feat/<slug>` branch and runs the tests itself.
- grok-bot or claude can send work back with concrete findings.
- Pass criteria: tests green, no blocking finding from claude or grok-bot.
- Cap: 3 fix rounds. On the cap, stop and hand the branch and the open findings to a human.
- conductor keeps one muse `session_id` per task so fixes reuse the clone.

Gap today: conductor calls each member once and merges the answers. There is no test run and
no send-back. Running tests also needs a toolchain in the sandbox; the kagent runtime image has
only bash and git (**Unverified**: custom image or kagent Sandbox).

## Outer loop (system improvement)

```
collect ─→ analyze ─→ propose PR ─→ eval ─→ merge (auto or human) ─→ watch score ─→ (revert)
```

| Step | What |
|---|---|
| Collect (hourly) | Inner-loop outcomes (rounds used, cap hits), review findings on agent PRs, error spans in Tempo, error rates in Prometheus |
| Analyze | claude groups recurring failures and names the cause: prompt, missing skill, missing fact, threshold |
| Propose | muse opens a PR against Home Repo or this repo, citing the evidence |
| Eval | Run the eval task set on the desktop cluster; post the score as a required status check `eval` |
| Merge | By the policy below |
| Watch | Re-run eval after merge; auto-revert if the score drops |

The eval task set is a fixed list of tasks with machine-checkable pass criteria (tests, expected
output). Runs on the desktop (the platform itself, not a self-hosted runner: the repo goes public), because
GitHub-hosted CI cannot reach the cluster. Code tests run in GitHub Actions ([orchestrator.md](orchestrator.md#ci-step)).

Automated as the Harness Optimization Loop: [harness-loop.md](harness-loop.md).

## Merge policy

Split by blast radius and whether eval can judge the change.

| Auto-merge (eval score must not drop) | Human merge |
|---|---|
| New skills, skill procedure tweaks | Agent roles, adding or removing agents, routing rules |
| systemPrompt wording and examples that keep role and permissions | Permissions: tools, egress, credentials, who can push |
| AGENTS.md factual updates: paths, commands, links | The eval task set and pass criteria |
| Dashboard and alert threshold tuning | Model changes, anything that raises cost |
| Typo and link fixes | Infra: kagent, Kubernetes, Helm, monitoring stack |
| | The merge policy itself (CODEOWNERS, rulesets, this file) |
| | The Lean spec (`spec/`) |

Why the eval set is human-only: otherwise the loop can raise its score by changing the test.

### Enforcement

Enforced by GitHub, not by prompts.

- Ruleset on `main`: PR required, status checks `eval` and `scope` required, no force push.
- `CODEOWNERS` assigns every human-merge path to the owner, with "require review from code owners".
  Auto-merge paths have no owner, so they need no human approval.
- `scope` check fails if a PR labeled `auto` touches any human-merge path.
- Path-based ownership needs one change per file type: prompt text is in `prompts/<agent>.md` (auto),
  model, tool and routing fields stay in `agents/*.yaml` (human). AgentTemplates load prompts with
  `systemPromptFrom` from ConfigMap `agent-prompts`.
- Every auto-merge is logged (PR, eval before/after) in `docs/decisions.md` or a changelog file.
- Regression after merge: a revert PR is opened and auto-merged; repeated reverts on the same
  area pause auto-merge for it until a human looks.

The rules above are enforced by the Go orchestrator, and later proven in Lean; see [formal-spec.md](formal-spec.md).

## Open questions

- Eval task set size and cost per run.
- How to run tests in the sandbox (custom runtime image vs kagent Sandbox).
- Job host: Kubernetes CronJob calling conductor via MCP, or a host systemd timer.

Docs:
- https://kagent.dev/docs/kagent/latest/
- https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/about-rulesets
- https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners
- https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/incorporating-changes-from-a-pull-request/automatically-merging-a-pull-request
