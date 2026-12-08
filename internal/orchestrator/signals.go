package orchestrator

import (
	"time"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/ledger"
)

func Signals(res Result, runID string, now time.Time) []ledger.Signal {
	var out []ledger.Signal
	add := func(kind, agent, step, text string) {
		out = append(out, ledger.Signal{Time: now, Source: ledger.SourceLoop, Kind: kind, Ref: runID,
			Agent: agent, Step: step, Text: text})
	}
	for _, r := range res.Trace {
		switch r.Event {
		case factory.EvTestsFailed.String():
			// Not the CI runner as agent: the failing code is the implementer's, so its prompt is what to improve.
			author, _ := factory.StepAgent(factory.StepImplement)
			for _, n := range r.Notes {
				add(factory.SigTestFail, string(author), r.Step, n)
			}
		case factory.EvRejected.String():
			// Not one signal per review: each finding may have a different root cause.
			for _, n := range r.Notes {
				add(factory.SigReject, r.Agent, r.Step, n)
			}
		}
	}
	if res.Outcome == OutcomeEscalated {
		agent, step := res.Agent, ""
		if n := len(res.Trace); n > 0 {
			agent, step = res.Trace[n-1].Agent, res.Trace[n-1].Step
		}
		add(factory.SigEscalation, agent, step, res.Reason)
	}
	return out
}
