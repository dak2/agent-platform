package factory

type Agent string

const (
	Claude  Agent = "claude"
	Gemini  Agent = "gemini"
	Muse    Agent = "muse"
	GrokBot Agent = "grok-bot"
	Scribe  Agent = "scribe"
)

// Not conductor or router: calling a front end from the control plane would loop.
var Members = []Agent{Claude, Gemini, Muse, GrokBot, Scribe}

type Kind string

const (
	KindBuild    Kind = "build"
	KindDesign   Kind = "design"
	KindReview   Kind = "review"
	KindResearch Kind = "research"
	KindCritique Kind = "critique"
	KindWrite    Kind = "write"
)

var Kinds = []Kind{KindBuild, KindDesign, KindReview, KindResearch, KindCritique, KindWrite}

type Target struct {
	Agent Agent
	Loop  bool
	Human bool
}

func Route(k Kind) Target {
	switch k {
	case KindBuild:
		// Not route straight to muse: code reaches a PR only through tests and review.
		return Target{Agent: Claude, Loop: true}
	case KindDesign, KindReview:
		return Target{Agent: Claude}
	case KindResearch:
		return Target{Agent: Gemini}
	case KindCritique:
		return Target{Agent: GrokBot}
	case KindWrite:
		return Target{Agent: Scribe}
	}
	return Target{Human: true}
}

var Reviewers = []Agent{GrokBot, Claude}

func StepAgent(s Step) (a Agent, ok bool) {
	switch s {
	case StepDesign:
		return Claude, true
	case StepImplement, StepFix, StepOpenPR:
		// Not any other agent: muse is the only one with GitHub write (P5).
		return Muse, true
	}
	return "", false
}
