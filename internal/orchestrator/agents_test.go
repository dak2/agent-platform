package orchestrator

import (
	"context"
	"testing"
)

func TestAgentsRouteCodexToHost(t *testing.T) {
	k := &fakeAgents{replies: map[string][]string{"claude": {"k"}}}
	c := &fakeAgents{replies: map[string][]string{"codex": {"c"}}}
	a := Agents{Kagent: k, Codex: c}
	if r, err := a.Invoke(context.Background(), "codex", "", "x"); err != nil || r.Text != "c" || len(k.calls) != 0 {
		t.Errorf("codex: %+v %v", r, err)
	}
	if r, err := a.Invoke(context.Background(), "claude", "", "x"); err != nil || r.Text != "k" || len(c.calls) != 1 {
		t.Errorf("claude: %+v %v", r, err)
	}
	if _, err := (Agents{Kagent: k}).Invoke(context.Background(), "codex", "", "x"); err == nil {
		t.Error("codex without a runner must fail, not reach kagent")
	}
}
