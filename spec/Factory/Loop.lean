
namespace Factory

inductive Step where
  | design | implement | ci | review | fix | openPR | prOpened | escalated
  deriving DecidableEq, Repr

def Step.all : List Step :=
  [.design, .implement, .ci, .review, .fix, .openPR, .prOpened, .escalated]

def Step.name : Step → String
  | .design => "design"
  | .implement => "implement"
  | .ci => "ci"
  | .review => "review"
  | .fix => "fix"
  | .openPR => "open-pr"
  | .prOpened => "pr-opened"
  | .escalated => "escalated"

def Step.terminal : Step → Bool
  | .prOpened | .escalated => true
  | _ => false

def maxFixRounds : Nat := 3

inductive Event where
  | done | testsPassed | testsFailed | approved | rejected | failed
  deriving DecidableEq, Repr

def Event.all : List Event :=
  [.done, .testsPassed, .testsFailed, .approved, .rejected, .failed]

def Event.name : Event → String
  | .done => "done"
  | .testsPassed => "tests-passed"
  | .testsFailed => "tests-failed"
  | .approved => "approved"
  | .rejected => "rejected"
  | .failed => "failed"

structure Loop where
  step : Step
  rounds : Nat
  reason : String := ""

def start : Loop := { step := .design, rounds := 0 }

def escalate (l : Loop) (why : String) : Loop :=
  { step := .escalated, rounds := l.rounds, reason := why }

def sendBack (l : Loop) (why : String) : Loop :=
  if maxFixRounds ≤ l.rounds then escalate l (why ++ " after max fix rounds")
  else { step := .fix, rounds := l.rounds + 1 }

def transition (l : Loop) : Event → Loop
  | e =>
    match l.step, e with
    | .design, .done => { step := .implement, rounds := l.rounds }
    | .implement, .done => { step := .ci, rounds := l.rounds }
    | .fix, .done => { step := .ci, rounds := l.rounds }
    | .ci, .testsPassed => { step := .review, rounds := l.rounds }
    | .ci, .testsFailed => sendBack l "CI still fails"
    | .review, .approved => { step := .openPR, rounds := l.rounds }
    | .review, .rejected => sendBack l "review still rejects"
    | .openPR, .done => { step := .prOpened, rounds := l.rounds }
    | s, e => escalate l ("unexpected " ++ e.name ++ " at " ++ s.name)

def next (l : Loop) (e : Event) : Loop :=
  if l.step.terminal then l
  else if e = .failed then escalate l ("agent call failed at " ++ l.step.name)
  else transition l e

def run (l : Loop) : List Event → Loop
  | [] => l
  | e :: es => run (next l e) es


def Step.rank : Step → Nat
  | .design => 5
  | .implement => 4
  | .fix => 4
  | .ci => 3
  | .review => 2
  | .openPR => 1
  | .prOpened => 0
  | .escalated => 0

def measure (l : Loop) : Nat :=
  if l.step.terminal then 0 else l.step.rank + 3 * (maxFixRounds - l.rounds)

theorem measure_start : measure start = 14 := by decide

theorem measure_pos (l : Loop) (h : l.step.terminal = false) : 0 < measure l := by
  obtain ⟨s, r, w⟩ := l
  cases s <;> simp_all [measure, Step.terminal, Step.rank] <;> omega

theorem sendBack_lt (l : Loop) (why : String) (hr : 2 ≤ l.step.rank)
    (ht : l.step.terminal = false) : measure (sendBack l why) < measure l := by
  obtain ⟨s, r, w⟩ := l
  unfold sendBack
  split
  · simp_all [measure, escalate, Step.terminal]
    omega
  · simp_all [measure, Step.terminal, Step.rank, maxFixRounds]
    omega

theorem next_lt (l : Loop) (e : Event) (ht : l.step.terminal = false) :
    measure (next l e) < measure l := by
  have hp := measure_pos l ht
  obtain ⟨s, r, w⟩ := l
  by_cases hf : e = .failed
  · subst hf
    simp_all [next, measure, escalate, Step.terminal]
  · cases s <;> cases e <;> simp_all [Step.terminal]
    all_goals first
      | (apply sendBack_lt <;> simp [Step.rank, Step.terminal])
      | (simp_all [next, transition, measure, escalate, Step.terminal, Step.rank]; try omega)

theorem next_terminal (l : Loop) (e : Event) (h : l.step.terminal = true) : next l e = l := by
  simp [next, h]

theorem run_terminal (l : Loop) (es : List Event) (h : l.step.terminal = true) :
    run l es = l := by
  induction es with
  | nil => rfl
  | cons e es ih => simp [run, next_terminal l e h, ih]

theorem run_terminates (l : Loop) (es : List Event) (h : measure l ≤ es.length) :
    (run l es).step.terminal = true := by
  induction es generalizing l with
  | nil =>
    cases ht : l.step.terminal
    · have := measure_pos l ht
      simp at h
      omega
    · simpa [run] using ht
  | cons e es ih =>
    cases ht : l.step.terminal
    · have := next_lt l e ht
      simp only [run]
      apply ih
      simp at h
      omega
    · rw [run_terminal l _ ht]
      exact ht

theorem p1_terminates (es : List Event) (h : 14 ≤ es.length) :
    (run start es).step.terminal = true :=
  run_terminates start es (by rw [measure_start]; exact h)

theorem next_rounds_le (l : Loop) (e : Event) (h : l.rounds ≤ maxFixRounds) :
    (next l e).rounds ≤ maxFixRounds := by
  obtain ⟨s, r, w⟩ := l
  unfold next
  split
  · exact h
  split
  · exact h
  cases s <;> cases e <;> simp_all [transition, escalate, sendBack] <;> split <;> simp_all <;> omega

theorem p1_rounds (es : List Event) : (run start es).rounds ≤ maxFixRounds := by
  suffices ∀ l, l.rounds ≤ maxFixRounds → (run l es).rounds ≤ maxFixRounds from
    this start (by decide)
  induction es with
  | nil => intro l h; exact h
  | cons e es ih => intro l h; exact ih _ (next_rounds_le l e h)

end Factory
