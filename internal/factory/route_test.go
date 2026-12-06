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
		KindReview:   {Agent: Claude},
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
	want := map[Step]Agent{StepDesign: Claude, StepImplement: Muse, StepFix: Muse, StepOpenPR: Muse}
	for s := StepDesign; s <= StepEscalated; s++ {
		a, ok := StepAgent(s)
		if w, has := want[s]; ok != has || a != w {
			t.Errorf("%v: got %q,%v", s, a, ok)
		}
	}
	if slices.Contains(Reviewers, Muse) {
		t.Error("muse must not review its own work")
	}
}
