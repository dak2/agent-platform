import Factory
import Lean.Data.Json

open Lean Factory

def jsonl (xs : List Json) : String :=
  String.join (xs.map fun j => j.compress ++ "\n")

def loopVectors : List Json := Id.run do
  let mut out := []
  for s in Step.all do
    for r in [0, 1, 2, 3, 4] do
      for e in Event.all do
        let l := next { step := s, rounds := r } e
        out := out ++ [Json.mkObj [
          ("in_step", toJson s.name), ("in_rounds", toJson r), ("event", toJson e.name),
          ("step", toJson l.step.name), ("rounds", toJson l.rounds), ("reason", toJson l.reason)]]
  return out

def nan : Float := 0.0 / 0.0
def inf : Float := 1.0 / 0.0

def evalCases : List (Bool × String × Float × String × Float) :=
  [(false, "0", 0.0, "0", 0.0),
   (true, "0.5", 0.5, "0.5", 0.5),
   (true, "0.5", 0.5, "0.6", 0.6),
   (true, "0.6", 0.6, "0.5", 0.5),
   (true, "NaN", nan, "0.5", 0.5),
   (true, "0.5", 0.5, "+Inf", inf),
   (true, "-Inf", -inf, "0.5", 0.5)]

def pathCorpus : List String :=
  [".github/workflows/ci.yml", "CODEOWNERS", "spec/Factory/Loop.lean", "eval/tasks.yaml",
   "agents/claude.yaml", "internal/factory/loop.go", "docs/self-improvement.md",
   "docs/formal-spec.md", "skills/go/SKILL.md", "prompts/claude.md", "prompts/.md",
   "prompts/sub/x.md", "prompts/claude.txt", "AGENTS.md", "observability/dashboards/a.json",
   "docs/roadmap.md", "README.md", "skillsx/a.md", "", "/etc/passwd", "../x", "..", ".",
   "./AGENTS.md", "skills/../agents/x.yaml", "skills//a.md", "skills/", "skills"]

def pathCases : List (List String) :=
  [[]] ++ pathCorpus.map ([·]) ++
  [["prompts/claude.md", "spec/Factory/Loop.lean"],
   ["prompts/claude.md", "skills/go/SKILL.md"],
   ["prompts/claude.md", "README.md"],
   ["agents/claude.yaml", "prompts/claude.md"]]

def mergeVectors : List Json := Id.run do
  let mut out := []
  for ps in pathCases do
    for (ran, bStr, b, aStr, a) in evalCases do
      let m := classify ps ⟨ran, b, a⟩
      out := out ++ [Json.mkObj [
        ("paths", Json.arr (ps.map Json.str).toArray), ("ran", toJson ran),
        ("before", toJson bStr), ("after", toJson aStr), ("mode", toJson m.mode.name), ("reason", toJson m.reason)]]
  return out

def kindVectors : List Json :=
  Kind.all.map fun k => Json.mkObj [("kind", toJson k.name), ("loops", toJson k.loops)]

def intakeVectors : List Json := Id.run do
  let mut out := []
  for src in ["slack", "web", "voice", "sms"] do
    for owners in [[], ["U1"], ["U1", "U2"]] do
      for user in ["", "U1", "U2"] do
        for k in Kind.all do
          let act := decideAction (Source.ofName src) user owners k
          out := out ++ [Json.mkObj [
            ("source", toJson src), ("user", toJson user),
            ("owners", Json.arr (owners.map Json.str).toArray), ("kind", toJson k.name),
            ("action", toJson act.name)]]
  return out

def main (args : List String) : IO Unit := do
  let dir : System.FilePath := args.headD "vectors"
  IO.FS.createDirAll dir
  IO.FS.writeFile (dir / "loop.jsonl") (jsonl loopVectors)
  IO.FS.writeFile (dir / "merge.jsonl") (jsonl mergeVectors)
  IO.FS.writeFile (dir / "kinds.jsonl") (jsonl kindVectors)
  IO.FS.writeFile (dir / "intake.jsonl") (jsonl intakeVectors)
