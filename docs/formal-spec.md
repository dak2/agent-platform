# Control plane: Go orchestrator and Lean spec

Status: Go orchestrator **Decided** (P1, P2, P4, P6 and the call side of P5; see [orchestrator.md](orchestrator.md));
Lean spec **Proposed** (later).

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
| Lean spec (`spec/`) | Proves P1–P6 on a model of the same state machine | Proposed |
| Differential tests | Same inputs to Go and the Lean model; outputs must match | Proposed, once the spec exists |
| golemma | Go calls Lean (planned Go Lean client, LSP-based like rblean). Can run the Lean model as the test oracle | Separate project |
| Lean → Go code generator | Generates Go from Lean definitions | Future, separate library; not part of golemma or this repo |

There is no official Lean-to-Go compiler; Lean compiles to C. Linking that C via cgo is possible
but adds a C toolchain and the Lean runtime, so it is not planned.

## Config generation

Generate GitHub and kagent config from the Lean definitions, so the proven rules and the real
settings cannot drift:

- `CODEOWNERS`, ruleset JSON (protected paths, required checks)
- `EgressPolicy` and `egressPolicyRefs` (who can push)
- CI check: regenerate and fail on diff.

## Layout (planned)

```
spec/                  Lean 4 + Lake project
  Factory/Loop.lean    inner-loop state machine, P1
  Factory/Merge.lean   paths, merge modes, P2–P4
  Factory/Perms.lean   agents, permissions, hand-off, P5
  Factory/Route.lean   routing, P6
  Factory/Gen.lean     emits CODEOWNERS, rulesets, egress YAML
cmd/orchestrator/      Go orchestrator CLI (built)
internal/factory/      pure rules, one file per Factory/*.lean module (built)
```

`spec/` is human-merge only.

## Workflow

Now: change the Go orchestrator and its property tests.

Once the spec exists:

1. Change the rule in `spec/` and its proof. `lake build` must pass.
2. Regenerate config; update Go by hand.
3. CI: `lake build`, config diff check, Go tests including differential tests against the spec.

Docs:
- https://lean-lang.org/doc/reference/4.32.2/Run-Time-Code/Foreign-Function-Interface/
- https://pkg.go.dev/cmd/cgo
- https://github.com/dak2/rblean
