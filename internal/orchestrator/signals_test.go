package orchestrator

import (
	"testing"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
)

func TestSignals(t *testing.T) {
	res := Result{Outcome: OutcomeEscalated, Reason: "review still rejects after max fix rounds", Trace: []Record{
		{Step: "implement", Agent: "claude", Event: "tests-failed", Notes: []string{"go vet fails"}},
		{Step: "review", Agent: "grok-bot", Event: "rejected", Notes: []string{"nil deref", "no timeout"}},
		{Step: "review", Agent: "claude", Event: "approved"},
	}}
	got := Signals(res, "run:1", time.Unix(0, 0))
	want := []string{factory.SigTestFail, factory.SigReject, factory.SigReject, factory.SigEscalation}
	if len(got) != len(want) {
		t.Fatalf("got %d signals: %+v", len(got), got)
	}
	for i, k := range want {
		if got[i].Kind != k || got[i].Ref != "run:1" {
			t.Errorf("signal %d = %+v, want kind %s", i, got[i], k)
		}
	}
	if e := got[3]; e.Agent != "claude" || e.Step != "review" || e.Text != res.Reason {
		t.Errorf("escalation = %+v", e)
	}
	if s := Signals(Result{Outcome: OutcomePROpened}, "r", time.Now()); len(s) != 0 {
		t.Errorf("clean run produced %+v", s)
	}
}
