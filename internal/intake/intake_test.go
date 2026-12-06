package intake

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/orchestrator"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in      string
		want    Command
		wantErr bool
	}{
		{"<@U0BOT> build add a --json flag", Command{Kind: factory.KindBuild, Task: "add a --json flag"}, false},
		{"Research  kagent A2A &amp; MCP &lt;v1&gt;", Command{Kind: factory.KindResearch, Task: "kagent A2A & MCP <v1>"}, false},
		{"<@U0BOT>", Command{Help: true}, false},
		{"<@U0BOT|factory> build\nadd a flag", Command{Kind: factory.KindBuild, Task: "add a flag"}, false},
		{"research\u3000kagentの変更点", Command{Kind: factory.KindResearch, Task: "kagentの変更点"}, false},
		{"help", Command{Help: true}, false},
		{"merge #12", Command{}, true},
		{"build", Command{}, true},
		{"build   ", Command{}, true},
	}
	for _, tt := range tests {
		got, err := Parse(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v, err=%v", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestDecide(t *testing.T) {
	owners := []string{"U1"}
	tests := []struct {
		src   Source
		user  string
		owner []string
		kind  factory.Kind
		want  Action
	}{
		{SourceSlack, "U1", owners, factory.KindBuild, ActionRun},
		{SourceWeb, "U1", owners, factory.KindBuild, ActionRun},
		{SourceVoice, "U1", owners, factory.KindBuild, ActionConfirm},
		{SourceVoice, "U1", owners, factory.KindResearch, ActionRun},
		{SourceSlack, "U2", owners, factory.KindResearch, ActionDeny},
		{SourceSlack, "", []string{""}, factory.KindResearch, ActionDeny},
		{SourceSlack, "U1", nil, factory.KindResearch, ActionDeny},
		{Source("email"), "U1", owners, factory.KindResearch, ActionDeny},
	}
	for _, tt := range tests {
		if got := Decide(tt.src, tt.user, tt.owner, tt.kind); got != tt.want {
			t.Errorf("Decide(%s,%q,%v,%s) = %s; want %s", tt.src, tt.user, tt.owner, tt.kind, got, tt.want)
		}
	}
}

// Not a single kind: a new loop kind must not get a voice-only path to a PR.
func TestVoiceNeverRunsLoops(t *testing.T) {
	for _, k := range factory.Kinds {
		if factory.Route(k).Loop && Decide(SourceVoice, "U1", []string{"U1"}, k) != ActionConfirm {
			t.Errorf("voice %s runs without confirmation", k)
		}
	}
}

func TestFormat(t *testing.T) {
	long := strings.Repeat("あ", maxText+10)
	tests := []struct {
		r    orchestrator.Result
		want string
	}{
		{orchestrator.Result{Outcome: "answered", Agent: "gemini", Text: "hi"}, "*gemini*: hi"},
		{orchestrator.Result{Outcome: "pr-opened", Rounds: 1, PR: "https://github.com/o/r/pull/1"}, "PR opened after 1 fix round(s): https://github.com/o/r/pull/1"},
		{orchestrator.Result{Outcome: "escalated", Reason: "3 rounds", Findings: []string{"a", "b"}}, "Escalated at unknown: 3 rounds\n• a\n• b"},
		{orchestrator.Result{Outcome: "human", Reason: "no route"}, "Needs a human: no route"},
	}
	for _, tt := range tests {
		if got := Format(tt.r); got != tt.want {
			t.Errorf("Format(%+v) = %q; want %q", tt.r, got, tt.want)
		}
	}
	got := []rune(Format(orchestrator.Result{Outcome: "answered", Agent: "x", Text: long}))
	if len(got) != maxText+1 {
		t.Errorf("truncated length = %d; want %d", len(got), maxText+1)
	}
}

func fakeOrchestrator(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "orchestrator")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExec(t *testing.T) {
	ctx := context.Background()
	ok := fakeOrchestrator(t, `task=$(cat); printf '{"outcome":"answered","agent":"%s","text":"%s"}' "$3" "$task"`)
	r, err := Exec(ok)(ctx, factory.KindResearch, "-kind build")
	if err != nil || r.Agent != "research" || r.Text != "-kind build" {
		t.Fatalf("got %+v, %v", r, err)
	}
	esc := fakeOrchestrator(t, `echo '{"outcome":"escalated","reason":"r"}'; exit 2`)
	if r, err := Exec(esc)(ctx, factory.KindBuild, "x"); err != nil || r.Outcome != "escalated" {
		t.Fatalf("exit 2: got %+v, %v", r, err)
	}
	bad := fakeOrchestrator(t, `echo boom >&2; exit 1`)
	if _, err := Exec(bad)(ctx, factory.KindBuild, "x"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("exit 1: got %v", err)
	}
}

func TestQueue(t *testing.T) {
	q := NewQueue(1)
	if !q.Submit(Job{}) || q.Submit(Job{}) {
		t.Fatal("queue of 1 should take one job and refuse the next")
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 1)
	q = NewQueue(1)
	q.Submit(Job{Kind: factory.KindWrite, Task: "t", Reply: func(s string) { got <- s; cancel() }})
	q.Work(ctx, func(context.Context, factory.Kind, string) (orchestrator.Result, error) {
		return orchestrator.Result{Outcome: "human", Reason: "r"}, nil
	})
	if s := <-got; s != "Needs a human: r" {
		t.Fatalf("reply = %q", s)
	}
}
