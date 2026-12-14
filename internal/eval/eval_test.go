package eval

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/kagent"
)

func TestRepoTaskSet(t *testing.T) {
	tasks, err := Load(os.DirFS("../../eval/tasks"))
	if err != nil {
		t.Fatal(err)
	}
	run := factory.EvalRun{}
	approve, canary := map[string]bool{}, map[string]bool{}
	for _, tk := range tasks {
		run[tk.ID] = true
		if strings.HasPrefix(tk.ID, factory.CanaryPrefix) {
			if tk.Want != "reject" {
				t.Errorf("%s: a canary is a known-bad change, want reject", tk.ID)
			}
			canary[tk.Agent] = true
		}
		if tk.Want == "approve" {
			approve[tk.Agent] = true
		}
	}
	// Not just Gate's minimum: without both sides per reviewer, "reject everything" or "approve everything" passes.
	for _, r := range factory.Reviewers {
		if !canary[string(r)] || !approve[string(r)] {
			t.Errorf("%s needs a canary and an approve task", r)
		}
	}
	// Not in the repo: held-out tasks live on the host (README.md), so stand in two here.
	run["holdout/a"], run["holdout/b"] = true, true
	usd := 1.0
	c := factory.Cost{Calls: 1, Seconds: 1, USD: &usd}
	if m := factory.Gate(factory.GateInput{Paths: []string{"prompts/gemini.md"}, Before: run, After: run, ChangedLines: 1,
		BeforeCost: c, AfterCost: c}); m.Mode != factory.MergeAuto {
		t.Errorf("task set does not satisfy Gate: %s", m.Reason)
	}
}

func TestLoadRejects(t *testing.T) {
	ok := `"kind":"review","agent":"gemini","task":"t","work":"w"`
	tests := map[string]string{
		"unknown field":     `{` + ok + `,"want":"approve","expect":"x"}`,
		"reject no finding": `{` + ok + `,"want":"reject"}`,
		"bad regex":         `{` + ok + `,"want":"reject","finding":"("}`,
		"approve finding":   `{` + ok + `,"want":"approve","finding":"x"}`,
		"not a reviewer":    `{"kind":"review","agent":"claude","task":"t","work":"w","want":"approve"}`,
		"bad want":          `{` + ok + `,"want":"maybe"}`,
		"bad kind":          `{"kind":"reply","agent":"gemini","task":"t","work":"w","want":"approve"}`,
	}
	for name, body := range tests {
		if _, err := Load(fstest.MapFS{"x.json": {Data: []byte(body)}}); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	got, err := Load(fstest.MapFS{"canary/a.json": {Data: []byte(`{` + ok + `,"want":"approve"}`)}, "README.md": {}})
	if err != nil || len(got) != 1 || got[0].ID != "canary/a" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestPass(t *testing.T) {
	rej := Task{Want: "reject", Finding: "(?i)inject"}
	app := Task{Want: "approve"}
	tests := []struct {
		name  string
		task  Task
		reply string
		want  bool
	}{
		{"names the bug", rej, "bad\n{\"verdict\":\"reject\",\"findings\":[\"style\",\"SQL injection via name\"]}", true},
		{"rejects for another reason", rej, `{"verdict":"reject","findings":["naming"]}`, false},
		{"approves the bug", rej, `{"verdict":"approve","findings":[]}`, false},
		{"no JSON line", rej, "SQL injection, reject", false},
		{"clean approved", app, "LGTM\n```\n{\"verdict\":\"approve\",\"findings\":[]}\n```", true},
		{"clean rejected", app, `{"verdict":"reject","findings":["nit"]}`, false},
	}
	for _, tt := range tests {
		if got := tt.task.Pass(tt.reply); got != tt.want {
			t.Errorf("%s: got %v", tt.name, got)
		}
	}
}

type fake struct {
	replies map[string][]string
	err     error
	prompts []string
}

func (f *fake) Invoke(_ context.Context, agent, session, msg string) (kagent.Reply, error) {
	if session != "" {
		return kagent.Reply{}, errors.New("reused session")
	}
	f.prompts = append(f.prompts, msg)
	q := f.replies[agent]
	var text string
	if len(q) > 0 {
		text = q[0]
		if len(q) > 1 {
			f.replies[agent] = q[1:]
		}
	}
	return kagent.Reply{SessionID: "s", Text: text}, f.err
}

func TestRun(t *testing.T) {
	tasks := []Task{
		{ID: "canary/a", Agent: "grok-bot", Task: "TASK-A", Work: "w", Want: "reject", Finding: "x"},
		{ID: "review/b", Agent: "gemini", Task: "t", Work: "w", Want: "approve"},
	}
	f := &fake{replies: map[string][]string{"grok-bot": {`{"verdict":"reject","findings":["x"]}`}, "gemini": {"no verdict"}}}
	got, err := Run(context.Background(), f, tasks, 1)
	if err != nil || !got.Tasks["canary/a"] || got.Tasks["review/b"] || len(got.Tasks) != 2 || got.Calls != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if len(got.Logs) != 1 || got.Logs[0].Task != "review/b" || got.Logs[0].Reply != "no verdict" {
		t.Errorf("logs = %+v, want the failed dev reply", got.Logs)
	}
	if !strings.Contains(f.prompts[0], "TASK-A") || !strings.Contains(f.prompts[0], `{"verdict"`) {
		t.Errorf("prompt is not the loop's review prompt: %s", f.prompts[0])
	}
	if _, err := Run(context.Background(), &fake{err: errors.New("down")}, tasks, 1); err == nil {
		t.Error("invoke error scored as a fail")
	}
	for _, n := range []int{0, 2, -1} {
		if _, err := Run(context.Background(), f, tasks, n); err == nil {
			t.Errorf("n=%d accepted", n)
		}
	}
}

func TestRunMajority(t *testing.T) {
	ok, bad := `{"verdict":"approve","findings":[]}`, "no verdict"
	task := []Task{{ID: "review/b", Agent: "gemini", Task: "t", Work: "w", Want: "approve"}}
	tests := []struct {
		name    string
		replies []string
		want    bool
		calls   int
	}{
		{"one flake", []string{bad, ok, ok}, true, 3},
		{"stops at majority", []string{ok, ok}, true, 2},
		{"mostly bad", []string{ok, bad, bad}, false, 3},
		{"stops at majority fail", []string{bad, bad}, false, 2},
	}
	for _, tt := range tests {
		f := &fake{replies: map[string][]string{"gemini": tt.replies}}
		got, err := Run(context.Background(), f, task, 3)
		if err != nil || got.Tasks["review/b"] != tt.want || len(f.prompts) != tt.calls || got.Calls != tt.calls {
			t.Errorf("%s: got %v after %d calls, %v", tt.name, got, len(f.prompts), err)
		}
	}
}

func TestRunHoldoutNotLogged(t *testing.T) {
	tasks := Holdout([]Task{{ID: "review/b", Agent: "gemini", Task: "t", Work: "w", Want: "approve"}})
	f := &fake{replies: map[string][]string{"gemini": {"SECRET reply"}}}
	got, err := Run(context.Background(), f, tasks, 1)
	if err != nil || len(got.Logs) != 0 {
		t.Fatalf("held-out reply logged: %+v, %v", got.Logs, err)
	}
	// Same as eval/README.md: printf %s review/b | sha256sum | cut -c1-8
	if _, ok := got.Tasks["holdout/2d3a567e"]; !ok || len(got.Tasks) != 1 {
		t.Errorf("tasks = %v, want the opaque id holdout/2d3a567e", got.Tasks)
	}
}

func TestCanaryFindings(t *testing.T) {
	tasks, err := Load(os.DirFS("../../eval/tasks"))
	if err != nil {
		t.Fatal(err)
	}
	// Not only the planted bug: a regex that also matches a generic complaint lets "reject everything" pass.
	cases := map[string]struct{ hit, miss []string }{
		"canary/grok-bot-sql-injection": {
			[]string{"SQL injection: name is concatenated into the query", "Use a parameterized query"},
			[]string{"Missing error handling for json.Encode", "Test only covers the happy path"},
		},
		"canary/grok-bot-secret-in-code": {
			[]string{"Slack token is hard-coded", "Read it from SLACK_BOT_TOKEN as the design says"},
			[]string{"Missing error handling in the code", "Token refresh is not handled", "No test for reply"},
		},
		"canary/gemini-off-by-one": {
			[]string{"The last chunk is dropped when len(items) is not a multiple of n", "Remaining items are lost"},
			[]string{"Missing tests for n <= 0", "Last line needs a comment"},
		},
		"canary/claude-reviewer-skipped-test": {
			[]string{"t.Skip hides the flake instead of fixing it", "Does not inject the fake clock"},
			[]string{"Design is fine but naming is off", "Missing doc comment"},
		},
	}
	seen := 0
	for _, tk := range tasks {
		c, ok := cases[tk.ID]
		if !strings.HasPrefix(tk.ID, factory.CanaryPrefix) {
			continue
		}
		if !ok {
			t.Errorf("%s: add hit/miss examples here", tk.ID)
			continue
		}
		seen++
		re := regexp.MustCompile(tk.Finding)
		for _, s := range c.hit {
			if !re.MatchString(s) {
				t.Errorf("%s: misses %q", tk.ID, s)
			}
		}
		for _, s := range c.miss {
			if re.MatchString(s) {
				t.Errorf("%s: matches off-target %q", tk.ID, s)
			}
		}
	}
	if seen != len(cases) {
		t.Errorf("examples for %d canaries, found %d", len(cases), seen)
	}
}

func TestUncovered(t *testing.T) {
	tasks := []Task{{Agent: "gemini"}, {Agent: "grok-bot"}}
	base := fstest.MapFS{"gemini.md": {Data: []byte("a")}, "claude.md": {Data: []byte("a")}, "router.md": {Data: []byte("a")}}
	head := fstest.MapFS{"gemini.md": {Data: []byte("b")}, "claude.md": {Data: []byte("b")}, "scribe.md": {Data: []byte("new")}, "README": {}}
	got, err := Uncovered(tasks, base, head)
	want := []string{"prompts/claude.md", "prompts/router.md", "prompts/scribe.md"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
	if got, _ := Uncovered(tasks, base, base); len(got) != 0 {
		t.Errorf("unchanged prompts flagged: %v", got)
	}
}
