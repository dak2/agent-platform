package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dak2/agent-platform/internal/ci"
	"github.com/dak2/agent-platform/internal/codex"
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

type CI interface {
	Head(ctx context.Context, branch string) (string, error)
	Changed(ctx context.Context, base, sha string) ([]string, error)
	Diff(ctx context.Context, base, sha string) (string, error)
	Checks(ctx context.Context, sha string) ([]factory.Check, error)
	Log(ctx context.Context, id int64) (string, error)
	OpenPR(ctx context.Context, head, base, title, body string) (ci.PR, error)
	ClosePR(ctx context.Context, number int) error
}

type Runner struct {
	Agents Invoker
	CI     CI
	Base   string
	// Not wait forever: a workflow that never starts would hold the loop, so a missing result escalates.
	CIWait time.Duration
	CIPoll time.Duration
	// Reviewers for the review step; nil means factory.Reviewers. Set from factory.ActiveReviewers.
	Reviewers []factory.Agent
}

const (
	ciAgent     = "github-actions"
	logLines    = 80
	logBytes    = 6000
	diffBytes   = 60000
	defaultWait = 30 * time.Minute
	defaultPoll = 20 * time.Second
	defaultBase = "main"
)

func (r *Runner) Run(ctx context.Context, kind factory.Kind, task string) Result {
	t := factory.Route(kind)
	switch {
	case t.Human:
		return Result{Outcome: OutcomeHuman, Reason: fmt.Sprintf("no route for kind %q", kind)}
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
	push     pushReport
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
	reason := l.Reason
	if n := len(s.trace); l.Step == factory.StepEscalated && n > 0 && s.trace[n-1].Error != "" {
		reason += ": " + s.trace[n-1].Error
	}
	res := Result{Rounds: l.Rounds, Reason: reason, PR: s.pr, Findings: s.findings, Trace: s.trace, Text: s.work}
	res.Outcome = OutcomeEscalated
	if l.Step == factory.StepPROpened {
		res.Outcome = OutcomePROpened
	}
	return res
}

func (s *run) step(ctx context.Context, st factory.Step) factory.Event {
	switch st {
	case factory.StepReview:
		return s.review(ctx)
	case factory.StepCI:
		return s.ci(ctx)
	}
	a, _ := factory.StepAgent(st)
	var msg string
	switch st {
	case factory.StepDesign:
		msg = designPrompt(s.task)
	case factory.StepImplement:
		msg = implementPrompt(s.r.base(), s.task, s.design)
	case factory.StepFix:
		msg = fixPrompt(s.findings)
	case factory.StepOpenPR:
		msg = openPRPrompt(s.push.Branch, s.r.base())
	}
	cctx := ctx
	if st == factory.StepImplement || st == factory.StepFix {
		cctx = codex.AllowCommit(ctx)
	}
	text, err := s.call(cctx, a, msg)
	e := factory.EvFailed
	var notes []string
	if err == nil {
		switch st {
		case factory.StepDesign:
			if text != "" {
				s.design, e = text, factory.EvDone
			}
		case factory.StepImplement, factory.StepFix:
			e, s.push = pushEvent(text, s.r.base())
			s.work = text
		case factory.StepOpenPR:
			var r prReport
			if e, r = prEvent(text); e == factory.EvDone {
				if s.pr, err = s.openPR(ctx, r); err != nil {
					e = factory.EvFailed
				}
			}
		}
	}
	s.note(st, a, e, err, notes)
	return e
}

func (s *run) openPR(ctx context.Context, r prReport) (string, error) {
	if s.r.CI == nil {
		return "", errors.New("no CI configured")
	}
	// Not open on a moved branch: commits after the CI-checked SHA were neither tested nor reviewed.
	head, err := s.r.CI.Head(ctx, s.push.Branch)
	if err != nil {
		return "", err
	}
	if head != s.push.SHA {
		return "", fmt.Errorf("branch %s moved to %s after review of %s", s.push.Branch, head, s.push.SHA)
	}
	pr, err := s.r.CI.OpenPR(ctx, s.push.Branch, s.r.base(), r.Title, withReviewedSHA(r.Body, s.push.SHA))
	if err != nil {
		return "", err
	}
	// Not trust the check above alone: the push token can move the branch between it and the POST.
	if pr.SHA != s.push.SHA {
		if cerr := s.r.CI.ClosePR(ctx, pr.Number); cerr != nil {
			return "", fmt.Errorf("%s opened at %s, not reviewed %s, and close failed: %w", pr.URL, pr.SHA, s.push.SHA, cerr)
		}
		return "", fmt.Errorf("%s opened at %s, not reviewed %s; closed it", pr.URL, pr.SHA, s.push.SHA)
	}
	return pr.URL, nil
}

func (s *run) ci(ctx context.Context) factory.Event {
	res, err := s.waitCI(ctx)
	if err == nil && res.State == factory.CIUntrusted {
		err = errors.New(res.Reason)
	}
	if err != nil {
		s.note(factory.StepCI, ciAgent, factory.EvFailed, err, nil)
		return factory.EvFailed
	}
	if res.State == factory.CIPassed {
		s.note(factory.StepCI, ciAgent, factory.EvTestsPassed, nil, nil)
		return factory.EvTestsPassed
	}
	s.findings = nil
	var notes []string
	for _, c := range res.Failed {
		log, err := s.r.CI.Log(ctx, c.ID)
		if err != nil {
			// Not escalate: the verdict is known; only the detail is missing.
			log = "log unavailable: " + err.Error()
		}
		s.findings = append(s.findings, ciFinding(c.Name, ci.Excerpt(log, logLines, logBytes)))
		notes = append(notes, "CI check "+c.Name+" failed on "+s.push.Branch)
	}
	s.note(factory.StepCI, ciAgent, factory.EvTestsFailed, nil, notes)
	return factory.EvTestsFailed
}

func (s *run) waitCI(ctx context.Context) (factory.CIResult, error) {
	r := s.r
	if r.CI == nil {
		return factory.CIResult{}, errors.New("no CI configured")
	}
	sha := s.push.SHA
	// Not trust the reported SHA alone: the pusher could name a commit other than its branch head.
	head, err := r.CI.Head(ctx, s.push.Branch)
	if err != nil {
		return factory.CIResult{}, err
	}
	if head != sha {
		pusher, _ := factory.StepAgent(factory.StepImplement)
		return factory.CIResult{}, fmt.Errorf("branch %s head is %s, %s reported %s", s.push.Branch, head, pusher, sha)
	}
	changed, err := r.CI.Changed(ctx, r.base(), sha)
	if err != nil {
		return factory.CIResult{}, err
	}
	wait, poll := r.CIWait, r.CIPoll
	if wait <= 0 {
		wait = defaultWait
	}
	if poll <= 0 {
		poll = defaultPoll
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		checks, err := r.CI.Checks(ctx, sha)
		if err != nil {
			return factory.CIResult{}, err
		}
		if res := factory.CIVerdict(checks, changed); res.State != factory.CIPending {
			return res, nil
		}
		select {
		case <-ctx.Done():
			return factory.CIResult{}, ctx.Err()
		case <-deadline.C:
			return factory.CIResult{}, fmt.Errorf("no CI result for %s within %s", sha, wait)
		case <-time.After(poll):
		}
	}
}

func (r *Runner) base() string {
	if r.Base == "" {
		return defaultBase
	}
	return r.Base
}

func (s *run) review(ctx context.Context) factory.Event {
	var all []string
	reviewers := s.r.Reviewers
	if reviewers == nil {
		reviewers = factory.Reviewers
	}
	// Not approve with too few reviewers: an empty list would approve unseen work.
	if len(reviewers) < factory.MinReviewers {
		s.note(factory.StepReview, "", factory.EvFailed, fmt.Errorf("%d reviewers, need %d", len(reviewers), factory.MinReviewers), nil)
		return factory.EvFailed
	}
	work, err := s.reviewInput(ctx)
	if err != nil {
		s.note(factory.StepReview, "", factory.EvFailed, err, nil)
		return factory.EvFailed
	}
	for _, a := range reviewers {
		text, err := s.call(ctx, a, reviewPrompt(a, s.task, s.design, work))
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

// Not the implementer's report alone: reviewers have no clone or GitHub access, so they would judge a summary.
func (s *run) reviewInput(ctx context.Context) (string, error) {
	if s.r.CI == nil {
		return "", errors.New("no CI configured")
	}
	d, err := s.r.CI.Diff(ctx, s.r.base(), s.push.SHA)
	if err != nil {
		return "", err
	}
	note := ""
	if len(d) > diffBytes {
		// Not approve on a partial view: the note tells reviewers the rest is unseen.
		d, note = d[:diffBytes], fmt.Sprintf("\n[diff truncated at %d of %d bytes; reject if the unseen part matters]", diffBytes, len(d))
	}
	return fmt.Sprintf("%s\n\nDiff %s...%s (from GitHub):\n```diff\n%s\n```%s",
		s.work, s.r.base(), s.push.SHA, strings.ReplaceAll(d, "```", "'''"), note), nil
}

func (s *run) call(ctx context.Context, a factory.Agent, msg string) (string, error) {
	// Not a new session per call: codex must reuse its clone, reviewers their context.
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
