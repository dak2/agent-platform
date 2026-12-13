package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dak2/agent-platform/internal/ci"
	"github.com/dak2/agent-platform/internal/codex"
	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/kagent"
)

type call struct {
	agent, session, msg string
	commit              bool
}

type fakeAgents struct {
	replies map[string][]string
	calls   []call
}

func (f *fakeAgents) Invoke(ctx context.Context, agent, session, msg string) (kagent.Reply, error) {
	f.calls = append(f.calls, call{agent, session, msg, codex.CommitAllowed(ctx)})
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

type fakeCI struct {
	verdicts []string
	head     string
	step     int
	polls    int
	opened   []string
	closed   []int
	bodies   []string
	// prSHA overrides the head GitHub reports for the new PR.
	prSHA string
}

func (f *fakeCI) verdict() string {
	if f.step == 0 || f.step > len(f.verdicts) {
		return "never"
	}
	return f.verdicts[f.step-1]
}

func (f *fakeCI) Head(_ context.Context, branch string) (string, error) {
	if branch != "feat/x" {
		return "", fmt.Errorf("unknown branch %s", branch)
	}
	if f.head != "" {
		return f.head, nil
	}
	return sha, nil
}

func (f *fakeCI) Diff(_ context.Context, base, sha string) (string, error) {
	return "diff --git a/a.go b/a.go\n+added", nil
}

// Not step in Head: openPR reads the head too, and that is not a new push.
func (f *fakeCI) Changed(context.Context, string, string) ([]string, error) {
	f.step++
	if f.verdict() == "workflow" {
		return []string{"a.go", ".github/workflows/ci.yml"}, nil
	}
	return []string{"a.go"}, nil
}

func (f *fakeCI) Checks(context.Context, string) ([]factory.Check, error) {
	f.polls++
	done := func(c string) []factory.Check {
		return []factory.Check{{ID: 9, Name: "test", Status: "completed", Conclusion: c}}
	}
	switch f.verdict() {
	case "pass", "workflow":
		if f.polls%2 == 1 {
			return []factory.Check{{Name: "test", Status: "queued"}}, nil
		}
		return done("success"), nil
	case "fail":
		return done("failure"), nil
	case "cancelled":
		return done("cancelled"), nil
	}
	return nil, nil
}

func (f *fakeCI) OpenPR(_ context.Context, head, base, title, body string) (ci.PR, error) {
	f.opened = append(f.opened, head+" "+base+" "+title)
	f.bodies = append(f.bodies, body)
	sha := f.prSHA
	if sha == "" {
		sha = strings.Repeat("a", 40)
	}
	return ci.PR{URL: "https://github.com/dak2/x/pull/7", Number: 7, SHA: sha}, nil
}

func (f *fakeCI) ClosePR(_ context.Context, n int) error {
	f.closed = append(f.closed, n)
	return nil
}

func (f *fakeCI) Log(_ context.Context, id int64) (string, error) {
	return "2026-12-06T12:00:00.0000000Z --- FAIL: TestX (0.00s)\n", nil
}

var sha = strings.Repeat("a", 40)

const (
	push    = `{"branch":"feat/x","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`
	approve = `{"verdict":"approve"}`
	reject  = `{"verdict":"reject","findings":["off by one"]}`
	pr      = `{"title":"Add a flag","body":"## Why\nneeded"}`
)

func rep(s string, n int) []string { return slices.Repeat([]string{s}, n) }

func TestLoopScenarios(t *testing.T) {
	tests := []struct {
		name    string
		replies map[string][]string
		ci      []string
		head    string
		outcome string
		rounds  int
		agents  string
		reason  string
	}{
		{
			name:    "happy path",
			replies: map[string][]string{"claude": {"design"}, "codex": {push, pr}, "grok-bot": {approve}, "gemini": {approve}, "claude-reviewer": {approve}},
			ci:      []string{"pass"},
			outcome: OutcomePROpened,
			agents:  "claude codex grok-bot gemini claude-reviewer codex",
		},
		{
			name:    "CI fails once",
			replies: map[string][]string{"claude": {"design"}, "codex": {push, push, pr}, "grok-bot": {approve}, "gemini": {approve}, "claude-reviewer": {approve}},
			ci:      []string{"fail", "pass"},
			outcome: OutcomePROpened, rounds: 1,
			agents: "claude codex codex grok-bot gemini claude-reviewer codex",
		},
		{
			name:    "review rejects once",
			replies: map[string][]string{"claude": {"design"}, "codex": {push, push, pr}, "grok-bot": {reject, approve}, "gemini": {approve, approve}, "claude-reviewer": {approve, approve}},
			ci:      []string{"pass", "pass"},
			outcome: OutcomePROpened, rounds: 1,
			agents: "claude codex grok-bot gemini claude-reviewer codex grok-bot gemini claude-reviewer codex",
		},
		{
			name:    "review rejects forever",
			replies: map[string][]string{"claude": {"design"}, "codex": rep(push, 9), "grok-bot": rep(reject, 9), "gemini": rep(approve, 9), "claude-reviewer": rep(approve, 9)},
			ci:      rep("pass", 9),
			outcome: OutcomeEscalated, rounds: 3,
			agents: "claude codex grok-bot gemini claude-reviewer codex grok-bot gemini claude-reviewer codex grok-bot gemini claude-reviewer codex grok-bot gemini claude-reviewer",
		},
		{
			name:    "CI fails forever",
			replies: map[string][]string{"claude": {"design"}, "codex": rep(push, 9)},
			ci:      rep("fail", 9),
			outcome: OutcomeEscalated, rounds: 3,
			agents: "claude codex codex codex codex",
			reason: "CI still fails",
		},
		{
			name:    "self-reported pass is not a push",
			replies: map[string][]string{"claude": {"design", `{"tests":"pass","summary":"ok"}`}},
			outcome: OutcomeEscalated,
			agents:  "claude codex",
		},
		{
			name:    "CI never reports",
			replies: map[string][]string{"claude": {"design"}, "codex": {push}},
			outcome: OutcomeEscalated,
			agents:  "claude codex",
			reason:  "no CI result",
		},
		{
			name:    "CI cancelled",
			replies: map[string][]string{"claude": {"design"}, "codex": {push}},
			ci:      []string{"cancelled"},
			outcome: OutcomeEscalated,
			agents:  "claude codex",
			reason:  "concluded cancelled",
		},
		{
			name:    "branch changes the workflow",
			replies: map[string][]string{"claude": {"design"}, "codex": {push}},
			ci:      []string{"workflow"},
			outcome: OutcomeEscalated,
			agents:  "claude codex",
			reason:  ".github/workflows/ci.yml",
		},
		{
			name:    "reported SHA is not the branch head",
			replies: map[string][]string{"claude": {"design"}, "codex": {push}},
			ci:      []string{"pass"},
			head:    strings.Repeat("b", 40),
			outcome: OutcomeEscalated,
			agents:  "claude codex",
			reason:  "codex reported",
		},
		{
			name:    "agent error",
			replies: map[string][]string{"claude": {"design"}, "codex": {"ERR"}},
			outcome: OutcomeEscalated,
			agents:  "claude codex",
			reason:  "timeout",
		},
		{
			name:    "unparsable report",
			replies: map[string][]string{"claude": {"design"}, "codex": {"I think it works"}},
			outcome: OutcomeEscalated,
			agents:  "claude codex",
		},
		{
			name:    "grok-bot fails, other reviewers not asked",
			replies: map[string][]string{"claude": {"design"}, "codex": {push}, "grok-bot": {"ERR"}},
			ci:      []string{"pass"},
			outcome: OutcomeEscalated,
			agents:  "claude codex grok-bot",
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
			c := &fakeCI{verdicts: tt.ci, head: tt.head}
			r := &Runner{Agents: f, CI: c, CIWait: 20 * time.Millisecond, CIPoll: time.Millisecond}
			res := r.Run(context.Background(), factory.KindBuild, "add a flag")
			if res.Outcome != tt.outcome || res.Rounds != tt.rounds {
				t.Errorf("got %s/%d (%s), want %s/%d", res.Outcome, res.Rounds, res.Reason, tt.outcome, tt.rounds)
			}
			if got := strings.Join(f.agents(), " "); got != tt.agents {
				t.Errorf("calls:\n got  %s\n want %s", got, tt.agents)
			}
			agentRecs := 0
			for _, rec := range res.Trace {
				if rec.Agent != ciAgent {
					agentRecs++
				}
			}
			if agentRecs != len(f.calls) {
				t.Errorf("trace has %d agent records for %d calls", agentRecs, len(f.calls))
			}
			if res.Outcome == OutcomeEscalated && !strings.Contains(res.Reason, tt.reason) {
				t.Errorf("reason %q lacks %q", res.Reason, tt.reason)
			}
			if res.Outcome == OutcomeEscalated && res.Reason == "" {
				t.Error("escalated without reason")
			}
		})
	}
}

func TestLoopDetails(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{
		"claude": {"the design"}, "codex": {push, push, push, pr}, "grok-bot": {reject, approve},
		"gemini": {approve, approve}, "claude-reviewer": {approve, approve},
	}}
	c := &fakeCI{verdicts: []string{"fail", "pass", "pass"}}
	res := (&Runner{Agents: f, CI: c, CIPoll: time.Millisecond}).Run(context.Background(), factory.KindBuild, "add a flag")
	if res.Outcome != OutcomePROpened || res.PR != "https://github.com/dak2/x/pull/7" || len(res.Findings) != 0 {
		t.Fatalf("got %+v", res)
	}
	seen := map[string]bool{}
	for _, c := range f.calls {
		if seen[c.agent] && c.session != c.agent+"-s1" {
			t.Errorf("%s: session not reused: %q", c.agent, c.session)
		}
		seen[c.agent] = true
	}
	if !strings.Contains(f.calls[1].msg, "origin/main") {
		t.Error("implement prompt lacks the base")
	}
	if !strings.Contains(f.calls[1].msg, "the design") || !strings.Contains(f.calls[1].msg, `"commit"`) {
		t.Error("implement prompt lacks design or commit protocol")
	}
	ciFix := f.calls[2]
	if ciFix.agent != "codex" || !strings.Contains(ciFix.msg, "--- FAIL: TestX") || strings.Contains(ciFix.msg, "2026-12-06T") {
		t.Errorf("fix prompt lacks clean CI log: %+v", ciFix)
	}
	reviewFix := f.calls[6]
	if reviewFix.agent != "codex" || !strings.Contains(reviewFix.msg, "grok-bot: off by one") || strings.Contains(reviewFix.msg, "TestX") {
		t.Errorf("review fix prompt: %+v", reviewFix)
	}
	if rv := f.calls[3]; rv.agent != "grok-bot" || !strings.Contains(rv.msg, "+added") || !strings.Contains(rv.msg, "main..."+sha) {
		t.Errorf("review prompt lacks the diff: %+v", rv)
	}
	for i, c := range f.calls {
		// Not the open-pr turn: only implement and fix may commit (calls 1, 2 and 6 here).
		if want := i == 1 || i == 2 || i == 6; c.commit != want {
			t.Errorf("call %d (%s): commit allowed = %v", i, c.agent, c.commit)
		}
	}
	if last := f.calls[len(f.calls)-1]; !strings.Contains(last.msg, "for feat/x against main") {
		t.Errorf("open-pr prompt lacks branch: %q", last.msg)
	}
	if len(c.opened) != 1 || c.opened[0] != "feat/x main Add a flag" || !strings.HasSuffix(c.bodies[0], "\nReviewed-SHA: "+strings.Repeat("a", 40)+"\n") {
		t.Errorf("opened: %v %q", c.opened, c.bodies)
	}
	var ciSteps []string
	for _, r := range res.Trace {
		if r.Step == "ci" {
			ciSteps = append(ciSteps, r.Event)
		}
	}
	if strings.Join(ciSteps, " ") != "tests-failed tests-passed tests-passed" {
		t.Errorf("ci trace: %v", ciSteps)
	}
	sigs := Signals(res, "run:1", time.Unix(0, 0))
	if len(sigs) != 2 || sigs[0].Agent != "codex" || sigs[0].Step != "ci" {
		t.Errorf("signals: %+v", sigs)
	}
}

func TestLoopWithoutCI(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{"claude": {"design"}, "codex": {push}}}
	res := (&Runner{Agents: f}).Run(context.Background(), factory.KindBuild, "add a flag")
	if res.Outcome != OutcomeEscalated || !strings.Contains(res.Reason, "no CI configured") {
		t.Errorf("got %s (%s)", res.Outcome, res.Reason)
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

func TestLoopActiveReviewers(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{"claude": {"design"}, "codex": {push, pr}, "gemini": {approve}, "claude-reviewer": {approve}}}
	r := &Runner{Agents: f, CI: &fakeCI{verdicts: []string{"pass"}}, CIPoll: time.Millisecond,
		Reviewers: []factory.Agent{factory.Gemini, factory.ClaudeReviewer}}
	res := r.Run(context.Background(), factory.KindBuild, "add a flag")
	if res.Outcome != OutcomePROpened || strings.Join(f.agents(), " ") != "claude codex gemini claude-reviewer codex" {
		t.Errorf("got %s, calls %v", res.Outcome, f.agents())
	}

	f = &fakeAgents{replies: map[string][]string{"claude": {"design"}, "codex": {push, pr}}}
	r = &Runner{Agents: f, CI: &fakeCI{verdicts: []string{"pass"}}, CIPoll: time.Millisecond, Reviewers: []factory.Agent{}}
	if res := r.Run(context.Background(), factory.KindBuild, "add a flag"); res.Outcome != OutcomeEscalated || !strings.Contains(res.Reason, "reviewers") {
		t.Errorf("no reviewers: got %s (%s)", res.Outcome, res.Reason)
	}
}

type movedCI struct {
	*fakeCI
	heads int
}

func (m *movedCI) Head(ctx context.Context, branch string) (string, error) {
	m.heads++
	if m.heads > 1 {
		return strings.Repeat("b", 40), nil
	}
	return m.fakeCI.Head(ctx, branch)
}

func TestOpenPRRefusesMovedBranch(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{"claude": {"design"}, "codex": {push, pr}, "grok-bot": {approve}, "gemini": {approve}, "claude-reviewer": {approve}}}
	c := &movedCI{fakeCI: &fakeCI{verdicts: []string{"pass"}}}
	res := (&Runner{Agents: f, CI: c, CIPoll: time.Millisecond}).Run(context.Background(), factory.KindBuild, "add a flag")
	if res.Outcome != OutcomeEscalated || !strings.Contains(res.Reason, "moved") || len(c.opened) != 0 {
		t.Errorf("got %s (%s), opened %v", res.Outcome, res.Reason, c.opened)
	}
}

func TestOpenPRClosesRacedBranch(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{"claude": {"design"}, "codex": {push, pr}, "grok-bot": {approve}, "gemini": {approve}, "claude-reviewer": {approve}}}
	c := &fakeCI{verdicts: []string{"pass"}, prSHA: strings.Repeat("c", 40)}
	res := (&Runner{Agents: f, CI: c, CIPoll: time.Millisecond}).Run(context.Background(), factory.KindBuild, "add a flag")
	if res.Outcome != OutcomeEscalated || !strings.Contains(res.Reason, "closed it") || len(c.closed) != 1 || c.closed[0] != 7 {
		t.Errorf("got %s (%s), closed %v", res.Outcome, res.Reason, c.closed)
	}
}

func TestWithReviewedSHA(t *testing.T) {
	sha := strings.Repeat("a", 40)
	got := withReviewedSHA("## Why\nx\n  Reviewed-SHA: "+strings.Repeat("f", 40)+"\n\n", sha)
	if got != "## Why\nx\n\nReviewed-SHA: "+sha+"\n" {
		t.Errorf("got %q", got)
	}
}
