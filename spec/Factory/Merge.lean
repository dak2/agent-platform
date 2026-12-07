namespace Factory

inductive Mode where
  | auto | human
  deriving DecidableEq, Repr

def Mode.name : Mode → String
  | .auto => "auto"
  | .human => "human"

structure Merge where
  mode : Mode
  reason : String

structure Eval where
  ran : Bool
  before : Float
  after : Float

def finite (x : Float) : Bool := !x.isNaN && !x.isInf

-- Not concrete patterns here: P2 must hold for any protected list, so the proof never reads glob code.
structure Policy where
  clean : String → Bool
  guarded : String → Bool
  allowed : String → Bool

def firstBad (pol : Policy) : List String → Option String
  | [] => none
  | p :: ps =>
    if !pol.clean p then some ("unclean path: " ++ p)
    else if pol.guarded p then some ("protected path: " ++ p)
    else if !pol.allowed p then some ("not on auto-merge allowlist: " ++ p)
    else firstBad pol ps

def classifyWith (pol : Policy) (paths : List String) (ev : Eval) : Merge :=
  if paths.isEmpty then ⟨.human, "no changed paths"⟩
  else match firstBad pol paths with
    | some why => ⟨.human, why⟩
    | none =>
      if !ev.ran then ⟨.human, "no eval result"⟩
      else if !(finite ev.before && finite ev.after) then ⟨.human, "eval score not finite"⟩
      else if ev.after < ev.before then ⟨.human, "eval score dropped"⟩
      else ⟨.auto, "allowlisted paths, eval did not drop"⟩

theorem firstBad_none {pol : Policy} :
    ∀ {ps : List String}, firstBad pol ps = none →
      ∀ p ∈ ps, pol.clean p = true ∧ pol.guarded p = false ∧ pol.allowed p = true
  | [], _, p, hp => by simp at hp
  | q :: qs, h, p, hp => by
    cases hc : pol.clean q <;> cases hg : pol.guarded q <;> cases ha : pol.allowed q <;>
      simp [firstBad, hc, hg, ha] at h
    simp at hp
    rcases hp with rfl | hp
    · exact ⟨hc, hg, ha⟩
    · exact firstBad_none h p hp

theorem classify_auto {pol : Policy} {paths : List String} {ev : Eval}
    (h : (classifyWith pol paths ev).mode = .auto) :
    paths ≠ [] ∧
    (∀ p ∈ paths, pol.clean p = true ∧ pol.guarded p = false ∧ pol.allowed p = true) ∧
    ev.ran = true ∧ finite ev.before = true ∧ finite ev.after = true ∧
    ¬ ev.after < ev.before := by
  unfold classifyWith at h
  cases he : paths.isEmpty
  · cases hfb : firstBad pol paths with
    | some why => simp [he, hfb] at h
    | none =>
      cases hr : ev.ran <;> cases hb : finite ev.before <;> cases ha : finite ev.after <;>
        simp [he, hfb, hr, hb, ha] at h
      by_cases hl : ev.after < ev.before
      · simp [hl] at h
      · refine ⟨?_, firstBad_none hfb, rfl, rfl, rfl, hl⟩
        intro hn
        simp [hn] at he
  · simp [he] at h

-- P2: a protected path in the change means a human merges, whatever else the change holds.
theorem p2_protected_needs_human {pol : Policy} {paths : List String} {ev : Eval} {p : String}
    (hp : p ∈ paths) (hg : pol.guarded p = true) :
    (classifyWith pol paths ev).mode = .human := by
  cases hm : (classifyWith pol paths ev).mode
  · have := (classify_auto hm).2.1 p hp
    simp [hg] at this
  · rfl

-- P4: auto-merge never lowers the eval score.
theorem p4_score_not_lower {pol : Policy} {paths : List String} {ev : Eval}
    (h : (classifyWith pol paths ev).mode = .auto) : ¬ ev.after < ev.before :=
  (classify_auto h).2.2.2.2.2

def starTails : List Char → List (List Char)
  | [] => [[]]
  | c :: s => (c :: s) :: (if c = '/' then [] else starTails s)

-- Not full path.Match: the patterns use only `*`, which never crosses `/`.
def glob : List Char → List Char → Bool
  | [], s => s.isEmpty
  | p :: ps, s =>
    if p = '*' then (starTails s).any (glob ps)
    else match s with
      | c :: s' => p == c && glob ps s'
      | [] => false

def matchPattern (pat p : String) : Bool :=
  let cs := pat.toList
  if cs.reverse.take 3 = ['*', '*', '/'] then (cs.take (cs.length - 2)).isPrefixOf p.toList
  else glob cs p.toList

def matchAny (pats : List String) (p : String) : Bool := pats.any (matchPattern · p)

def autoMergePaths : List String :=
  ["skills/**", "prompts/*.md", "AGENTS.md", "observability/dashboards/**"]

def protectedPaths : List String :=
  [".github/**", "CODEOWNERS", "spec/**", "eval/**", "agents/**", "internal/factory/**",
   "docs/self-improvement.md", "docs/formal-spec.md"]

-- Not path.Clean: equal to `path.Clean(p) == p` once "", "/x", "." and ".." are ruled out.
def cleanPath (p : String) : Bool :=
  (p.splitOn "/").all fun s => s != "" && s != "." && s != ".."

def policy : Policy where
  clean := cleanPath
  guarded := matchAny protectedPaths
  allowed := matchAny autoMergePaths

def classify : List String → Eval → Merge := classifyWith policy

theorem p2_classify {paths : List String} {ev : Eval} {p : String}
    (hp : p ∈ paths) (hg : matchAny protectedPaths p = true) :
    (classify paths ev).mode = .human :=
  p2_protected_needs_human (pol := policy) hp hg

example : (classify ["spec/Factory/Loop.lean", "prompts/claude.md"] ⟨true, 0.5, 0.9⟩).mode = .human :=
  p2_classify (p := "spec/Factory/Loop.lean") (by simp) (by decide)

end Factory
