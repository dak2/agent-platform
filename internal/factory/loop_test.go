package factory

import "testing"

var allEvents = []Event{EvDone, EvTestsPassed, EvTestsFailed, EvApproved, EvRejected, EvFailed}

func TestNextTable(t *testing.T) {
	tests := []struct {
		name string
		in   Loop
		ev   Event
		want Step
		rnd  int
	}{
		{"design done", Loop{Step: StepDesign}, EvDone, StepImplement, 0},
		{"implement pushed", Loop{Step: StepImplement}, EvDone, StepCI, 0},
		{"implement self-reports pass", Loop{Step: StepImplement}, EvTestsPassed, StepEscalated, 0},
		{"fix pushed", Loop{Step: StepFix, Rounds: 1}, EvDone, StepCI, 1},
		{"ci pass", Loop{Step: StepCI}, EvTestsPassed, StepReview, 0},
		{"ci fail", Loop{Step: StepCI}, EvTestsFailed, StepFix, 1},
		{"ci fail in round", Loop{Step: StepCI, Rounds: 1}, EvTestsFailed, StepFix, 2},
		{"ci fail at cap", Loop{Step: StepCI, Rounds: 3}, EvTestsFailed, StepEscalated, 3},
		{"ci missing escalates", Loop{Step: StepCI, Rounds: 1}, EvFailed, StepEscalated, 1},
		{"review approve", Loop{Step: StepReview, Rounds: 2}, EvApproved, StepOpenPR, 2},
		{"review reject", Loop{Step: StepReview, Rounds: 2}, EvRejected, StepFix, 3},
		{"review reject at cap", Loop{Step: StepReview, Rounds: 3}, EvRejected, StepEscalated, 3},
		{"pr opened", Loop{Step: StepOpenPR}, EvDone, StepPROpened, 0},
		{"failed escalates", Loop{Step: StepReview}, EvFailed, StepEscalated, 0},
		{"unexpected escalates", Loop{Step: StepDesign}, EvApproved, StepEscalated, 0},
		{"pr opened is final", Loop{Step: StepPROpened}, EvFailed, StepPROpened, 0},
		{"escalated is final", Loop{Step: StepEscalated}, EvDone, StepEscalated, 0},
		{"out of range step", Loop{Step: Step(99)}, EvDone, StepEscalated, 0},
	}
	for _, tt := range tests {
		got := Next(tt.in, tt.ev)
		if got.Step != tt.want || got.Rounds != tt.rnd {
			t.Errorf("%s: got %v/%d, want %v/%d", tt.name, got.Step, got.Rounds, tt.want, tt.rnd)
		}
		if got.Step == StepEscalated && tt.in.Step != StepEscalated && got.Reason == "" {
			t.Errorf("%s: escalation without reason", tt.name)
		}
	}
}

func TestP1Terminates(t *testing.T) {
	type key struct {
		s Step
		r int
	}
	const maxPath = 4 + 3*MaxFixRounds + 1
	onPath := map[key]bool{}
	depth := map[key]int{}
	var longest func(l Loop) int
	longest = func(l Loop) int {
		k := key{l.Step, l.Rounds}
		if l.Rounds < 0 || l.Rounds > MaxFixRounds {
			t.Fatalf("rounds out of range: %+v", l)
		}
		if l.Step.Terminal() {
			return 0
		}
		if onPath[k] {
			t.Fatalf("cycle through %v/%d", l.Step, l.Rounds)
		}
		if d, ok := depth[k]; ok {
			return d
		}
		onPath[k] = true
		d := 0
		for _, e := range allEvents {
			d = max(d, 1+longest(Next(l, e)))
		}
		onPath[k] = false
		depth[k] = d
		return d
	}
	if d := longest(Start()); d > maxPath {
		t.Fatalf("longest path %d > %d", d, maxPath)
	}
}

func TestPROpenedNeedsApproval(t *testing.T) {
	for s := StepDesign; s <= StepEscalated; s++ {
		for r := 0; r <= MaxFixRounds; r++ {
			for _, e := range allEvents {
				in := Loop{Step: s, Rounds: r}
				out := Next(in, e)
				if out.Step == StepOpenPR && in.Step != StepOpenPR && !(s == StepReview && e == EvApproved) {
					t.Errorf("%v --%v--> open-pr", s, e)
				}
				if out.Step == StepPROpened && s != StepPROpened && s != StepOpenPR {
					t.Errorf("%v --%v--> pr-opened", s, e)
				}
			}
		}
	}
}

func TestNames(t *testing.T) {
	if Step(-1).String() != "unknown" || Event(42).String() != "unknown" {
		t.Fatal("out-of-range names")
	}
}
