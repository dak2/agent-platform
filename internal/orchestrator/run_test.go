package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/kagent"
)

type call struct{ agent, session, msg string }

type fakeAgents struct {
	replies map[string][]string
	calls   []call
}

func (f *fakeAgents) Invoke(_ context.Context, agent, session, msg string) (kagent.Reply, error) {
	f.calls = append(f.calls, call{agent, session, msg})
	q := f.replies[agent]
	if len(q) == 0 {
		return kagent.Reply{}, fmt.Errorf("no scripted reply for %s", agent)
	}
	f.replies[agent] = q[1:]
	if q[0] == "ERR" {
		return kagent.Reply{}, errors.New("timeout")
	}
	if session == "" {
		session = agent + "-s1"
	}
	return kagent.Reply{SessionID: session, Text: q[0]}, nil
}

func (f *fakeAgents) agents() []string {
	var s []string
	for _, c := range f.calls {
		s = append(s, c.agent)
	}
	return s
}

const (
	pass    = `{"tests":"pass","summary":"ok"}`
	fail    = `{"tests":"fail","summary":"TestX fails"}`
	approve = `{"verdict":"approve"}`
	reject  = `{"verdict":"reject","findings":["off by one"]}`
	pr      = `{"pr":"https://github.com/dak2/x/pull/7"}`
)

func rep(s string, n int) []string { return slices.Repeat([]string{s}, n) }

func TestLoopScenarios(t *testing.T) {
	tests := []struct {
		name    string
		replies map[string][]string
		outcome string
		rounds  int
		agents  string
	}{
		{
			name:    "happy path",
			replies: map[string][]string{"claude": {"design", approve}, "muse": {pass, pr}, "grok-bot": {approve}},
			outcome: OutcomePROpened,
			agents:  "claude muse grok-bot claude muse",
		},
		{
			name:    "tests fail once",
			replies: map[string][]string{"claude": {"design", approve}, "muse": {fail, pass, pr}, "grok-bot": {approve}},
			outcome: OutcomePROpened, rounds: 1,
			agents: "claude muse muse grok-bot claude muse",
		},
		{
			name:    "review rejects once",
			replies: map[string][]string{"claude": {"design", approve, approve}, "muse": {pass, pass, pr}, "grok-bot": {reject, approve}},
			outcome: OutcomePROpened, rounds: 1,
			agents: "claude muse grok-bot claude muse grok-bot claude muse",
		},
		{
			name:    "review rejects forever",
			replies: map[string][]string{"claude": append([]string{"design"}, rep(approve, 9)...), "muse": rep(pass, 9), "grok-bot": rep(reject, 9)},
			outcome: OutcomeEscalated, rounds: 3,
			agents: "claude muse grok-bot claude muse grok-bot claude muse grok-bot claude muse grok-bot claude",
		},
		{
			name:    "tests fail forever",
			replies: map[string][]string{"claude": {"design"}, "muse": rep(fail, 9)},
			outcome: OutcomeEscalated, rounds: 3,
			agents: "claude muse muse muse muse",
		},
		{
			name:    "agent error",
			replies: map[string][]string{"claude": {"design"}, "muse": {"ERR"}},
			outcome: OutcomeEscalated,
			agents:  "claude muse",
		},
		{
			name:    "unparsable report",
			replies: map[string][]string{"claude": {"design"}, "muse": {"I think it works"}},
			outcome: OutcomeEscalated,
			agents:  "claude muse",
		},
		{
			name:    "grok-bot fails, claude not asked",
			replies: map[string][]string{"claude": {"design"}, "muse": {pass}, "grok-bot": {"ERR"}},
			outcome: OutcomeEscalated,
			agents:  "claude muse grok-bot",
		},
		{
			name:    "empty design",
			replies: map[string][]string{"claude": {""}},
			outcome: OutcomeEscalated,
			agents:  "claude",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAgents{replies: tt.replies}
			res := (&Runner{Agents: f}).Run(context.Background(), factory.KindBuild, "add a flag")
			if res.Outcome != tt.outcome || res.Rounds != tt.rounds {
				t.Errorf("got %s/%d (%s), want %s/%d", res.Outcome, res.Rounds, res.Reason, tt.outcome, tt.rounds)
			}
			if got := strings.Join(f.agents(), " "); got != tt.agents {
				t.Errorf("calls:\n got  %s\n want %s", got, tt.agents)
			}
			if len(res.Trace) != len(f.calls) {
				t.Errorf("trace has %d records for %d calls", len(res.Trace), len(f.calls))
			}
			if res.Outcome == OutcomeEscalated && res.Reason == "" {
				t.Error("escalated without reason")
			}
		})
	}
}

func TestLoopDetails(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{
		"claude": {"the design", approve, approve}, "muse": {pass, pass, pr}, "grok-bot": {reject, approve},
	}}
	res := (&Runner{Agents: f}).Run(context.Background(), factory.KindBuild, "add a flag")
	if res.PR != "https://github.com/dak2/x/pull/7" || len(res.Findings) != 0 {
		t.Errorf("got pr %q findings %v", res.PR, res.Findings)
	}
	seen := map[string]bool{}
	for _, c := range f.calls {
		if seen[c.agent] && c.session != c.agent+"-s1" {
			t.Errorf("%s: session not reused: %q", c.agent, c.session)
		}
		seen[c.agent] = true
	}
	fix := f.calls[4]
	if fix.agent != "muse" || !strings.Contains(fix.msg, "grok-bot: off by one") {
		t.Errorf("fix prompt lacks findings: %+v", fix)
	}
	if !strings.Contains(f.calls[1].msg, "the design") {
		t.Error("implement prompt lacks design")
	}
}

func TestOneShotAndHuman(t *testing.T) {
	for _, k := range []factory.Kind{factory.KindDesign, factory.KindReview, factory.KindResearch, factory.KindCritique, factory.KindWrite} {
		want := string(factory.Route(k).Agent)
		f := &fakeAgents{replies: map[string][]string{want: {"answer"}}}
		res := (&Runner{Agents: f}).Run(context.Background(), k, "q")
		if res.Outcome != OutcomeAnswered || res.Agent != want || res.Text != "answer" || len(f.calls) != 1 {
			t.Errorf("%s: %+v calls=%d", k, res, len(f.calls))
		}
	}

	f := &fakeAgents{replies: map[string][]string{"gemini": {"ERR"}}}
	if res := (&Runner{Agents: f}).Run(context.Background(), factory.KindResearch, "q"); res.Outcome != OutcomeEscalated {
		t.Errorf("error: got %s", res.Outcome)
	}

	f = &fakeAgents{replies: map[string][]string{"scribe": {"Not for scribe: too long. Suggest: gemini"}}}
	if res := (&Runner{Agents: f}).Run(context.Background(), factory.KindWrite, "q"); res.Outcome != OutcomeEscalated {
		t.Errorf("scribe decline: got %s", res.Outcome)
	}

	f = &fakeAgents{replies: map[string][]string{}}
	if res := (&Runner{Agents: f}).Run(context.Background(), "deploy", "q"); res.Outcome != OutcomeHuman || len(f.calls) != 0 {
		t.Errorf("unknown kind: got %s, %d calls", res.Outcome, len(f.calls))
	}
}
