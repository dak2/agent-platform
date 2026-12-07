namespace Factory

inductive Kind where
  | build | design | review | research | critique | write
  deriving DecidableEq, Repr

def Kind.all : List Kind := [.build, .design, .review, .research, .critique, .write]

def Kind.name : Kind → String
  | .build => "build"
  | .design => "design"
  | .review => "review"
  | .research => "research"
  | .critique => "critique"
  | .write => "write"

-- Not the whole Route: only `Loop` matters to intake, and agent choice is P6.
def Kind.loops : Kind → Bool
  | .build => true
  | _ => false

def Kind.ofName? (s : String) : Option Kind := Kind.all.find? (·.name == s)

inductive Source where
  | slack | web | voice | other
  deriving DecidableEq, Repr

def Source.ofName : String → Source
  | "slack" => .slack
  | "web" => .web
  | "voice" => .voice
  | _ => .other

inductive Action where
  | run | confirm | deny
  deriving DecidableEq, Repr

def Action.name : Action → String
  | .run => "run"
  | .confirm => "confirm"
  | .deny => "deny"

def decideAction (src : Source) (user : String) (owners : List String) (k : Kind) : Action :=
  if user = "" ∨ user ∉ owners then .deny
  else match src with
    | .slack | .web => .run
    | .voice => if k.loops then .confirm else .run
    | .other => .deny

-- P7a: only a listed owner gets anything but deny.
theorem p7_owner_only {src user owners k} (h : decideAction src user owners k ≠ .deny) :
    user ≠ "" ∧ user ∈ owners := by
  unfold decideAction at h
  by_cases hu : user = "" ∨ user ∉ owners
  · simp [hu] at h
  · simp only [not_or, Decidable.not_not] at hu
    exact hu

theorem p7_no_owners_deny (src user k) : decideAction src user [] k = .deny := by
  simp [decideAction]

-- P7b: a voice command that starts a loop is never run without a confirm.
theorem p7_voice_loop_confirms {user owners k} (hk : k.loops = true) :
    decideAction .voice user owners k ≠ .run := by
  unfold decideAction
  split <;> simp

-- P7c: merge and release are not kinds, so no source can command them.
theorem p7_no_merge_release (k : Kind) : k.name ≠ "merge" ∧ k.name ≠ "release" := by
  cases k <;> decide

theorem p7_parse_rejects : Kind.ofName? "merge" = none ∧ Kind.ofName? "release" = none := by
  decide

end Factory
