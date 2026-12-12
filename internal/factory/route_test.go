package factory

import (
	"slices"
	"testing"
)

func TestP6RouteTotal(t *testing.T) {
	kinds := append(slices.Clone(Kinds), "", "deploy", "BUILD", "conductor")
	for _, k := range kinds {
		got := Route(k)
		if got.Human == (got.Agent != "") {
			t.Errorf("%q: want exactly one of agent or human, got %+v", k, got)
		}
		if got.Agent != "" && !slices.Contains(Members, got.Agent) {
			t.Errorf("%q: routed to non-member %q", k, got.Agent)
		}
		if got.Human && got.Loop {
			t.Errorf("%q: human target with loop", k)
		}
	}
	for _, k := range Kinds {
		if Route(k).Human {
			t.Errorf("known kind %q routed to human", k)
		}
	}
}

func TestRouteTable(t *testing.T) {
	want := map[Kind]Target{
		KindBuild:    {Agent: Claude, Loop: true},
		KindDesign:   {Agent: Claude},
		KindReview:   {Agent: ClaudeReviewer},
		KindResearch: {Agent: Gemini},
		KindCritique: {Agent: GrokBot},
		KindWrite:    {Agent: Scribe},
		"unknown":    {Human: true},
	}
	for k, w := range want {
		if got := Route(k); got != w {
			t.Errorf("%q: got %+v, want %+v", k, got, w)
		}
	}
}

func TestStepAgent(t *testing.T) {
	want := map[Step]Agent{StepDesign: Claude, StepImplement: Claude, StepFix: Claude, StepOpenPR: Claude}
	for s := StepDesign; s <= StepEscalated; s++ {
		a, ok := StepAgent(s)
		if w, has := want[s]; ok != has || a != w {
			t.Errorf("%v: got %q,%v", s, a, ok)
		}
	}
	for s := StepDesign; s <= StepEscalated; s++ {
		if a, ok := StepAgent(s); ok && slices.Contains(Reviewers, a) {
			t.Errorf("%v: author %q must not review its own work", s, a)
		}
	}
	if len(Reviewers) == 0 {
		t.Error("no reviewers")
	}
}

func TestActiveReviewers(t *testing.T) {
	cases := []struct {
		deployed []Agent
		want     []Agent
		ok       bool
	}{
		{[]Agent{Claude, ClaudeReviewer, Gemini, GrokBot}, Reviewers, true},
		// No XAI key: 04 skips grok-bot.
		{[]Agent{Claude, ClaudeReviewer, Gemini}, []Agent{Gemini, ClaudeReviewer}, true},
		{[]Agent{Claude, ClaudeReviewer}, []Agent{ClaudeReviewer}, false},
		{nil, nil, false},
	}
	for _, c := range cases {
		got, ok := ActiveReviewers(c.deployed)
		if !slices.Equal(got, c.want) || ok != c.ok {
			t.Errorf("%v: got %v,%v want %v,%v", c.deployed, got, ok, c.want, c.ok)
		}
		if slices.Contains(got, Claude) {
			t.Errorf("%v: author reviews", c.deployed)
		}
	}
}
