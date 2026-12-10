# Control plane: Go orchestrator and Lean spec

Status: Go orchestrator **Decided** (P1, P2, P4, P6 and the call side of P5; see [orchestrator.md](orchestrator.md)).
Lean spec **Decided** for P1, P2, P4, P7 (proven in `spec/`, checked by CI job `spec`); P5, P6 and config generation **Proposed**.

The factory is built in hand-written Go first. The deterministic rules below are then specified
and proven in Lean 4, and the Go code is tested against that spec.

## Scope

Provable: the rules that decide **what runs next and who may do what**.
Not provable: what an LLM writes. Agent output stays checked by tests, review and eval
([self-improvement.md](self-improvement.md)).

Proofs are about the model. They hold for the real system only if kagent and GitHub enforce the
generated config as written; that is the trusted base.

## Properties

| # | Property | Statement |
|---|---|---|
| P1 | Inner loop terminates | Every task ends in `PROpened` or `Escalated` within 3 fix rounds |
| P2 | Protected changes need a human | A PR touching permissions, the eval set, the merge policy or `spec/` is never auto-merged, by any path |
| P3 | No self-relaxation | Follows from P2: the loop cannot change its own pass criteria or rules |
| P4 | Auto-merge never lowers score | Auto-merge only if `scoreAfter ≥ scoreBefore` |
| P5 | Push is claude only | Only claude, invoked as a root agent, holds GitHub write; a subAgent hand-off never widens permissions (subAgents share the parent's Actor and egress, so claude reached through the router has none) |
| P6 | Routing is total | Every request goes to exactly one agent or back to a human |
| P7 | Remote commands are owner-only | Intake (`internal/intake`, remote commands from Slack, web, voice) denies anyone not on the owner list (an empty list denies all); a voice command that starts a loop (`build`) needs a confirm; merge and release are never commands |

Lean functions are total by default, which gives P6 almost for free.

## Required change: deterministic orchestrator

Today conductor is an LLM following a prompt, so none of the above is enforced.
Move control into a Go orchestrator:

```
Go orchestrator (state machine from the spec)
  ├─ decides: next step, retry count, escalation, merge mode
  └─ calls LLM agents as components via controller MCP (invoke_agent)
```

conductor and router become optional front ends (natural-language intake), not the control loop.

## Lean and Go

Go is written by hand now. Lean does not generate it.

| Piece | Role | Status |
|---|---|---|
| Go orchestrator | Implements P1–P6 directly; property tests check them | Decided (P3 follows from P2; P5 push rights stay with egress) |
| Lean spec (`spec/`) | Proves P1, P2, P4, P7 on a model of the same functions | Decided (P5, P6 Proposed) |
| Test vectors (`spec/vectors/*.jsonl`) | The Lean model's outputs for every step × rounds × event, and for path/eval and intake grids. Go tests replay them | Decided |
| golemma | Go calls Lean (planned Go Lean client, LSP-based like rblean). Can run the Lean model as the test oracle | Separate project |
| Lean → Go code generator | Generates Go from Lean definitions | Future, separate library; not part of golemma or this repo |

There is no official Lean-to-Go compiler; Lean compiles to C. Linking that C via cgo is possible
but adds a C toolchain and the Lean runtime, so it is not planned.

## How Lean and Go stay in sync

```
spec/Factory/*.lean ──lake build──> proofs checked
        │
        └──lake exe vectors──> spec/vectors/*.jsonl ──go test──> internal/factory agrees
```

- The proofs are about the Lean model. The vectors tie that model to the Go code:
  CI job `spec` regenerates them and fails if they differ from the committed files;
  `go test` (job `test`) fails if Go disagrees with them.
- Changing a rule: edit Lean and Go, run `scripts/spec.sh` to regenerate vectors, commit both.
- `internal/factory/spec_test.go` replays loop, merge and kinds; `internal/intake/spec_test.go` replays intake.
- Not covered: Go-only code around the rules (glob matching beyond `*`, `path.Clean`, I/O).
  The vectors sample it; they do not prove it.

| Lean | Go | Theorems |
|---|---|---|
| `Factory/Loop.lean` `next` | `loop.go` `Next` | `p1_terminates` (any 14 outcomes end in `pr-opened`/`escalated`), `p1_rounds` (rounds ≤ 3) |
| `Factory/Merge.lean` `classify` | `merge.go` `Classify` | `p2_protected_needs_human`, `p2_classify`, `p4_score_not_lower` |
| `Factory/Intake.lean` `decideAction` | `intake.go` `Decide` | `p7_owner_only`, `p7_no_owners_deny`, `p7_voice_loop_confirms`, `p7_no_merge_release` |

P2 is proven for any protected-path predicate, so the proof does not depend on glob code.

## Config generation

Generate GitHub and kagent config from the Lean definitions, so the proven rules and the real
settings cannot drift:

- `CODEOWNERS`, ruleset JSON (protected paths, required checks)
- `EgressPolicy` and `egressPolicyRefs` (who can push)
- CI check: regenerate and fail on diff.

## Layout

```
spec/                  Lean 4 + Lake project, no Mathlib (built)
  Factory/Loop.lean    inner-loop state machine, P1
  Factory/Merge.lean   paths, merge modes, P2, P4 (P3 follows)
  Factory/Intake.lean  remote command decisions, P7
  Vectors.lean         `lake exe vectors`: writes vectors/*.jsonl
  Factory/Perms.lean   agents, permissions, hand-off, P5 (planned)
  Factory/Route.lean   routing, P6 (planned)
  Factory/Gen.lean     emits CODEOWNERS, rulesets, egress YAML (planned)
cmd/orchestrator/      Go orchestrator CLI (built)
internal/factory/      pure rules, one file per Factory/*.lean module (built)
```

`spec/` is human-merge only.

## Workflow

1. Change the rule in `spec/` and its proof, and the Go code by hand.
2. `scripts/spec.sh` (needs [elan](https://github.com/leanprover/elan)): builds proofs, regenerates vectors.
3. `scripts/check.sh`: Go replays the vectors.
4. CI runs both (`test`, `spec`).

Docs:
- https://lean-lang.org/doc/reference/latest/
- https://lean-lang.org/doc/reference/latest/Build-Tools-and-Distribution/Lake/
- https://lean-lang.org/doc/reference/4.32.2/Run-Time-Code/Foreign-Function-Interface/
- https://pkg.go.dev/cmd/cgo
- https://github.com/dak2/rblean
