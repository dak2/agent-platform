package factory

import "slices"

type Agent string

const (
	Claude         Agent = "claude"
	Codex          Agent = "codex"
	ClaudeReviewer Agent = "claude-reviewer"
	Gemini         Agent = "gemini"
	GrokBot        Agent = "grok-bot"
	Scribe         Agent = "scribe"
)

// Not conductor or router: calling a front end from the control plane would loop.
var Members = []Agent{Claude, Codex, ClaudeReviewer, Gemini, GrokBot, Scribe}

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
		// Not a single codex call: code reaches a PR only through tests and review.
		return Target{Agent: Codex, Loop: true}
	case KindDesign:
		return Target{Agent: Claude}
	case KindReview:
		// Not claude: it designs the factory's changes, so a review there could be of its own design.
		return Target{Agent: ClaudeReviewer}
	case KindResearch:
		return Target{Agent: Gemini}
	case KindCritique:
		return Target{Agent: GrokBot}
	case KindWrite:
		return Target{Agent: Scribe}
	}
	return Target{Human: true}
}

// Not codex or claude: codex wrote the change and claude designed it; claude-reviewer has its own session.
var Reviewers = []Agent{GrokBot, Gemini, ClaudeReviewer}

// Not one: a lone reviewer is a single opinion, and claude-reviewer alone is the designer's model.
const MinReviewers = 2

// ActiveReviewers keeps the Reviewers that are deployed, in order.
// An optional agent left out by 04 (no API key) is not deployed; a deployed one that fails still escalates.
func ActiveReviewers(deployed []Agent) ([]Agent, bool) {
	var out []Agent
	for _, a := range Reviewers {
		if slices.Contains(deployed, a) {
			out = append(out, a)
		}
	}
	return out, len(out) >= MinReviewers
}

func StepAgent(s Step) (a Agent, ok bool) {
	switch s {
	case StepDesign:
		return Claude, true
	case StepImplement, StepFix, StepOpenPR:
		// Not any other agent: only codex's runner pushes (P5), and the PR text needs its workspace.
		return Codex, true
	}
	return "", false
}
