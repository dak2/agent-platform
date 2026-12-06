package factory

import (
	"math"
	"sort"
	"strings"
)

const (
	SigTestFail    = "test-fail"
	SigReject      = "review-reject"
	SigEscalation  = "escalation"
	SigHumanReview = "human-review"
	SigHumanFix    = "human-fix"
	SigClosedPR    = "closed-unmerged"
	SigRevert      = "revert"
	SigProposal    = "proposal"
	SigAutoMerge   = "auto-merge"
	SigWatchRevert = "watch-revert"
)

// Not weigh all signals alike: a human correction is stronger evidence than a model's complaint.
var SignalWeight = map[string]int{
	SigTestFail:    1,
	SigReject:      1,
	SigEscalation:  2,
	SigHumanReview: 3,
	SigHumanFix:    4,
	SigClosedPR:    4,
	SigRevert:      5,
	SigWatchRevert: 5,
}

const (
	MaxAutoLines      = 200
	MaxAutoPerArea    = 3
	PauseAfterReverts = 2
	MinEvalTasks      = 5
	CanaryPrefix      = "canary/"
)

type EvalRun map[string]bool

func (e EvalRun) Score() float64 {
	if len(e) == 0 {
		return math.NaN()
	}
	n := 0
	for _, ok := range e {
		if ok {
			n++
		}
	}
	return float64(n) / float64(len(e))
}

func Regressions(before, after EvalRun) []string {
	var r []string
	for id, ok := range before {
		// Not trust a missing task as neutral: dropping a task must not hide a failure.
		if ok && !after[id] {
			r = append(r, id)
		}
	}
	sort.Strings(r)
	return r
}

func Area(p string) string {
	if rest, ok := strings.CutPrefix(p, "skills/"); ok {
		if name, _, ok := strings.Cut(rest, "/"); ok {
			return "skills/" + name
		}
	}
	if strings.HasPrefix(p, "observability/dashboards/") {
		return "observability/dashboards"
	}
	return p
}

type AreaHistory struct {
	AutoMerges int
	Reverts    int
}

type GateInput struct {
	Paths        []string
	Before       EvalRun
	After        EvalRun
	ChangedLines int
	History      map[string]AreaHistory
}

func Gate(in GateInput) Merge {
	ev := Eval{Ran: in.After != nil && in.Before != nil, Before: in.Before.Score(), After: in.After.Score()}
	if m := Classify(in.Paths, ev); m.Mode == MergeHuman {
		return m
	}
	if len(in.Before) < MinEvalTasks {
		return Merge{MergeHuman, "eval set too small"}
	}
	if !hasCanary(in.Before) {
		// Not allow auto-merge without canaries: a prompt that makes reviewers approve everything would pass.
		return Merge{MergeHuman, "eval set has no canary task"}
	}
	for id := range in.After {
		if _, ok := in.Before[id]; !ok {
			return Merge{MergeHuman, "eval task set changed: " + id}
		}
	}
	if r := Regressions(in.Before, in.After); len(r) > 0 {
		// Not average only: trading one task for another can keep the score and still break a user.
		return Merge{MergeHuman, "task regressed: " + strings.Join(r, ", ")}
	}
	if in.ChangedLines <= 0 || in.ChangedLines > MaxAutoLines {
		return Merge{MergeHuman, "diff size outside auto range"}
	}
	for _, p := range in.Paths {
		a := Area(p)
		h := in.History[a]
		if h.Reverts >= PauseAfterReverts {
			return Merge{MergeHuman, "area paused after reverts: " + a}
		}
		if h.AutoMerges >= MaxAutoPerArea {
			return Merge{MergeHuman, "area auto-merge budget used: " + a}
		}
	}
	return Merge{MergeAuto, "allowlisted, no task regressed, within budget"}
}

func Regressed(before, after EvalRun) bool {
	// Not `a < b`: NaN compares false and would keep a broken merge.
	return len(Regressions(before, after)) > 0 || !(after.Score() >= before.Score())
}

func hasCanary(e EvalRun) bool {
	for id := range e {
		if strings.HasPrefix(id, CanaryPrefix) {
			return true
		}
	}
	return false
}
