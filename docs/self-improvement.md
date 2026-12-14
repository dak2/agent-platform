# Self-improvement loops

Status: **Proposed**. Nothing here is built. Depends on Home Repo (agents with git access, see
[roadmap.md](roadmap.md)).

Two loops:

- **Inner loop**: finish one task correctly.
- **Outer loop**: make the system better at tasks over time.

## Inner loop (per task)

```
claude design → codex implement → CI tests ─fail→ codex fix ─┐
                                        │ pass               │ (max 3)
                                        ▼                              │
             grok-bot critique + gemini and claude-reviewer review ─reject┘
                                      │ approve
                                      ▼
                                   open PR
```

- codex works in its own clone on the host on a `feat/codex-<id>` branch and runs the tests itself; CI decides.
- grok-bot, gemini or claude-reviewer can send work back with concrete findings. Neither codex nor claude reviews.
- Pass criteria: tests green, no blocking finding from any reviewer.
- Cap: 3 fix rounds. On the cap, stop and hand the branch and the open findings to a human.
- The orchestrator keeps one codex session per task so fixes reuse the clone and the Codex thread.

Gap today: conductor calls each member once and merges the answers. There is no test run and
no send-back. claude's sandbox runs Go tests on the `kagent-go` Harness image (**Unverified** on
hardware; see [architecture.md](architecture.md)).

## Outer loop (system improvement)

```
collect ─→ analyze ─→ propose PR ─→ eval ─→ merge (auto or human) ─→ watch score ─→ (revert)
```

| Step | What |
|---|---|
| Collect (every 12 hours) | Inner-loop outcomes (rounds used, cap hits), review findings on agent PRs, error spans in Tempo, error rates in Prometheus |
| Analyze | claude groups recurring failures and names the cause: prompt, missing skill, missing fact, threshold |
| Propose | claude opens a PR against Home Repo or this repo, citing the evidence and earlier rejected attempts (diff, reason, failed dev replies) |
| Eval | Run the dev and held-out task sets on the desktop cluster; post the result as a required status check `eval` |
| Merge | By the policy below |
| Watch | Re-run eval after merge; auto-revert if the score drops |

The eval task set is a fixed list of tasks with machine-checkable pass criteria (tests, expected
output), split into a dev set the proposer may read and a held-out set it never sees. Auto-merge
needs both sets to hold and cost and time per call not to rise beyond a tolerance. Runs on the desktop (the platform itself, not a self-hosted runner: the repo goes public), because
GitHub-hosted CI cannot reach the cluster. Code tests run in GitHub Actions ([orchestrator.md](orchestrator.md#ci-step)).

Automated as the Harness Optimization Loop: [harness-loop.md](harness-loop.md).

## Merge policy

Split by blast radius and whether eval can judge the change.

| Auto-merge (no dev or held-out task drops; cost and time within tolerance) | Human merge |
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

- Ruleset on `main` ([.github/rulesets/main.json](../.github/rulesets/main.json), applied by
  `scripts/apply-ruleset.sh`): PR required, checks `test` and `spec` required, code owner review
  required, no force push or deletion. `eval` and `scope` join once they exist.
- [.github/CODEOWNERS](../.github/CODEOWNERS) owns everything (`* @dak2`) except the auto-merge
  paths, which have no owner and so need no human approval. Same default-deny as `factory.Classify`;
  `internal/factory/codeowners_test.go` fails if they drift.
- Bypass (merge PRs only, never push): repo admins, because an author cannot approve their own PR;
  and the existing GitHub App integration 1236702. So the harness loop must merge with a non-admin
  token (`FACTORY_BOT`'s), or GitHub enforces nothing beyond the Go gate.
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
- Job host: Kubernetes CronJob calling conductor via MCP, or a host systemd timer.

Docs:
- https://kagent.dev/docs/kagent/latest/
- https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/about-rulesets
- https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners
- https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/incorporating-changes-from-a-pull-request/automatically-merging-a-pull-request
