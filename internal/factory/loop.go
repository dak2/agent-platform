package factory

type Step int

const (
	StepDesign Step = iota
	StepImplement
	StepCI
	StepReview
	StepFix
	StepOpenPR
	StepPROpened
	StepEscalated
)

var stepNames = [...]string{"design", "implement", "ci", "review", "fix", "open-pr", "pr-opened", "escalated"}

func (s Step) String() string {
	if s < 0 || int(s) >= len(stepNames) {
		return "unknown"
	}
	return stepNames[s]
}

func (s Step) Terminal() bool { return s == StepPROpened || s == StepEscalated }

const MaxFixRounds = 3

type Event int

const (
	EvDone Event = iota
	EvTestsPassed
	EvTestsFailed
	EvApproved
	EvRejected
	EvFailed
)

var eventNames = [...]string{"done", "tests-passed", "tests-failed", "approved", "rejected", "failed"}

func (e Event) String() string {
	if e < 0 || int(e) >= len(eventNames) {
		return "unknown"
	}
	return eventNames[e]
}

type Loop struct {
	Step   Step
	Rounds int
	Reason string
}

func Start() Loop { return Loop{Step: StepDesign} }

func Next(l Loop, e Event) Loop {
	if l.Step.Terminal() {
		return l
	}
	if e == EvFailed {
		return escalate(l, "agent call failed at "+l.Step.String())
	}
	switch l.Step {
	case StepDesign:
		if e == EvDone {
			return Loop{Step: StepImplement, Rounds: l.Rounds}
		}
	case StepImplement, StepFix:
		if e == EvDone {
			return Loop{Step: StepCI, Rounds: l.Rounds}
		}
	case StepCI:
		// Not muse's own test report: its sandbox has no toolchain, so only CI on the pushed commit counts.
		switch e {
		case EvTestsPassed:
			return Loop{Step: StepReview, Rounds: l.Rounds}
		case EvTestsFailed:
			return sendBack(l, "CI still fails")
		}
	case StepReview:
		switch e {
		case EvApproved:
			return Loop{Step: StepOpenPR, Rounds: l.Rounds}
		case EvRejected:
			return sendBack(l, "review still rejects")
		}
	case StepOpenPR:
		if e == EvDone {
			return Loop{Step: StepPROpened, Rounds: l.Rounds}
		}
	}
	// Not ignore it: an unexpected outcome means the loop lost track, so a human decides.
	return escalate(l, "unexpected "+e.String()+" at "+l.Step.String())
}

func sendBack(l Loop, why string) Loop {
	if l.Rounds >= MaxFixRounds {
		return escalate(l, why+" after max fix rounds")
	}
	return Loop{Step: StepFix, Rounds: l.Rounds + 1}
}

func escalate(l Loop, why string) Loop {
	return Loop{Step: StepEscalated, Rounds: l.Rounds, Reason: why}
}
