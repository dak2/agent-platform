package orchestrator

import (
	"context"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/kagent"
)

type Invoker interface {
	Invoke(ctx context.Context, agent, sessionID, message string) (kagent.Reply, error)
}

type Record struct {
	Step  string   `json:"step"`
	Agent string   `json:"agent"`
	Event string   `json:"event"`
	Error string   `json:"error,omitempty"`
	Notes []string `json:"notes,omitempty"`
}

type Result struct {
	Outcome  string   `json:"outcome"`
	Agent    string   `json:"agent,omitempty"`
	Rounds   int      `json:"rounds"`
	Reason   string   `json:"reason,omitempty"`
	Text     string   `json:"text,omitempty"`
	PR       string   `json:"pr,omitempty"`
	Findings []string `json:"findings,omitempty"`
	Trace    []Record `json:"trace,omitempty"`
}

const (
	OutcomeAnswered  = "answered"
	OutcomePROpened  = "pr-opened"
	OutcomeEscalated = "escalated"
	OutcomeHuman     = "human"
)

type Runner struct {
	Agents Invoker
}

func (r *Runner) Run(ctx context.Context, kind factory.Kind, task string) Result {
	t := factory.Route(kind)
	switch {
	case t.Human:
		return Result{Outcome: OutcomeHuman, Reason: "no route for kind " + string(kind)}
	case t.Loop:
		return r.loop(ctx, task)
	}
	rep, err := r.Agents.Invoke(ctx, string(t.Agent), "", task)
	if err != nil {
		return Result{Outcome: OutcomeEscalated, Agent: string(t.Agent), Reason: err.Error()}
	}
	// Not return a decline as an answer: scribe's prompt fixes this prefix for out-of-scope work.
	if t.Agent == factory.Scribe && strings.HasPrefix(strings.TrimSpace(rep.Text), scribeDecline) {
		return Result{Outcome: OutcomeEscalated, Agent: string(t.Agent), Reason: "scribe declined", Text: rep.Text}
	}
	return Result{Outcome: OutcomeAnswered, Agent: string(t.Agent), Text: rep.Text}
}

const scribeDecline = "Not for scribe:"

type run struct {
	r        *Runner
	task     string
	design   string
	work     string
	pr       string
	findings []string
	sessions map[factory.Agent]string
	trace    []Record
}

func (r *Runner) loop(ctx context.Context, task string) Result {
	s := &run{r: r, task: task, sessions: map[factory.Agent]string{}}
	l := factory.Start()
	// Not a step counter guard: factory.Next ends every path within MaxFixRounds (P1, tested).
	for !l.Step.Terminal() {
		l = factory.Next(l, s.step(ctx, l.Step))
	}
	res := Result{Rounds: l.Rounds, Reason: l.Reason, PR: s.pr, Findings: s.findings, Trace: s.trace, Text: s.work}
	res.Outcome = OutcomeEscalated
	if l.Step == factory.StepPROpened {
		res.Outcome = OutcomePROpened
	}
	return res
}

func (s *run) step(ctx context.Context, st factory.Step) factory.Event {
	if st == factory.StepReview {
		return s.review(ctx)
	}
	a, _ := factory.StepAgent(st)
	var msg string
	switch st {
	case factory.StepDesign:
		msg = designPrompt(s.task)
	case factory.StepImplement:
		msg = implementPrompt(s.task, s.design)
	case factory.StepFix:
		msg = fixPrompt(s.findings)
	case factory.StepOpenPR:
		msg = openPRPrompt
	}
	text, err := s.call(ctx, a, msg)
	e := factory.EvFailed
	var notes []string
	if err == nil {
		switch st {
		case factory.StepDesign:
			if text != "" {
				s.design, e = text, factory.EvDone
			}
		case factory.StepImplement, factory.StepFix:
			var sum string
			e, sum = testEvent(text)
			s.work = text
			if e == factory.EvTestsFailed {
				s.findings = []string{"tests: " + sum}
				notes = []string{sum}
			}
		case factory.StepOpenPR:
			e, s.pr = prEvent(text)
		}
	}
	s.note(st, a, e, err, notes)
	return e
}

func (s *run) review(ctx context.Context) factory.Event {
	var all []string
	for _, a := range factory.Reviewers {
		text, err := s.call(ctx, a, reviewPrompt(a, s.task, s.design, s.work))
		e, f := factory.EvFailed, []string(nil)
		if err == nil {
			e, f = reviewEvent(text)
		}
		s.note(factory.StepReview, a, e, err, f)
		if e == factory.EvFailed {
			return e
		}
		for _, x := range f {
			all = append(all, string(a)+": "+x)
		}
	}
	s.findings = all
	if len(all) > 0 {
		return factory.EvRejected
	}
	return factory.EvApproved
}

func (s *run) call(ctx context.Context, a factory.Agent, msg string) (string, error) {
	// Not a new session per call: muse must reuse its clone, reviewers their context.
	rep, err := s.r.Agents.Invoke(ctx, string(a), s.sessions[a], msg)
	if err != nil {
		return "", err
	}
	s.sessions[a] = rep.SessionID
	return rep.Text, nil
}

func (s *run) note(st factory.Step, a factory.Agent, e factory.Event, err error, notes []string) {
	r := Record{Step: st.String(), Agent: string(a), Event: e.String(), Notes: notes}
	if err != nil {
		r.Error = err.Error()
	}
	s.trace = append(s.trace, r)
}
