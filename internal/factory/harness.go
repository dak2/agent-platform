package factory

import (
	"fmt"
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
	// Not weighted: a gate verdict explains a rejected PR to the next proposal; it is not a new failure to cluster.
	SigEvalReject = "eval-reject"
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
	// Held-out tasks live outside the repo, so the proposer never reads them (eval/README.md).
	HoldoutPrefix   = "holdout/"
	MinHoldoutTasks = 2
	// Not zero tolerance: token counts and latency vary run to run, and noise would block every PR.
	MaxCostRise = 0.20
	// Not as tight as cost: provider latency swings more than token counts.
	MaxTimeRise = 0.50
	// Not a ratio alone: near-free calls (local model) would fail on a rounding difference.
	CostSlackUSD  = 0.001
	TimeSlackSecs = 1.0
)

// Cost of one eval run. USD is nil when spend could not be measured.
type Cost struct {
	Calls   int      `json:"calls"`
	Seconds float64  `json:"seconds"`
	USD     *float64 `json:"usd"`
}

// Not compare totals: majority-of-N stops early, so the number of calls differs between runs.
func CostRegressed(before, after Cost) string {
	if before.Calls <= 0 || after.Calls <= 0 || before.USD == nil || after.USD == nil || *before.USD < 0 || *after.USD < 0 {
		return "eval cost unknown"
	}
	b, a := *before.USD/float64(before.Calls), *after.USD/float64(after.Calls)
	// Not `a > limit`: NaN compares false and would pass.
	if !(a <= b*(1+MaxCostRise)+CostSlackUSD) {
		return fmt.Sprintf("cost per call rose: $%.4f -> $%.4f", b, a)
	}
	bs, as := before.Seconds/float64(before.Calls), after.Seconds/float64(after.Calls)
	if !(as <= bs*(1+MaxTimeRise)+TimeSlackSecs) {
		return fmt.Sprintf("time per call rose: %.1fs -> %.1fs", bs, as)
	}
	return ""
}

func Split(e EvalRun) (dev, holdout EvalRun) {
	dev, holdout = EvalRun{}, EvalRun{}
	for id, ok := range e {
		if strings.HasPrefix(id, HoldoutPrefix) {
			holdout[id] = ok
		} else {
			dev[id] = ok
		}
	}
	return dev, holdout
}

// Not name held-out tasks: reasons reach PR statuses and the proposer, which would learn the held-out set.
func Public(ids []string) []string {
	var out []string
	n := 0
	for _, id := range ids {
		if strings.HasPrefix(id, HoldoutPrefix) {
			n++
			continue
		}
		out = append(out, id)
	}
	if n > 0 {
		out = append(out, fmt.Sprintf("%d held-out task(s)", n))
	}
	return out
}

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
	BeforeCost   Cost
	AfterCost    Cost
	ChangedLines int
	History      map[string]AreaHistory
}

func Gate(in GateInput) Merge {
	ev := Eval{Ran: in.After != nil && in.Before != nil, Before: in.Before.Score(), After: in.After.Score()}
	if m := Classify(in.Paths, ev); m.Mode == MergeHuman {
		return m
	}
	dev, holdout := Split(in.Before)
	if len(dev) < MinEvalTasks {
		return Merge{MergeHuman, "eval set too small"}
	}
	if !hasCanary(dev) {
		// Not allow auto-merge without canaries: a prompt that makes reviewers approve everything would pass.
		return Merge{MergeHuman, "eval set has no canary task"}
	}
	if len(holdout) < MinHoldoutTasks {
		// Not trust the dev set alone: the proposer sees it, so a change can fit it and still fail elsewhere.
		return Merge{MergeHuman, "eval set has too few held-out tasks"}
	}
	for id := range in.After {
		if _, ok := in.Before[id]; !ok {
			return Merge{MergeHuman, "eval task set changed: " + strings.Join(Public([]string{id}), "")}
		}
	}
	if r := Regressions(in.Before, in.After); len(r) > 0 {
		// Not average only: trading one task for another can keep the score and still break a user.
		return Merge{MergeHuman, "task regressed: " + strings.Join(Public(r), ", ")}
	}
	if why := CostRegressed(in.BeforeCost, in.AfterCost); why != "" {
		// Not pass/fail alone: a prompt that doubles tokens per review passes every task and still costs more.
		return Merge{MergeHuman, why}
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
	return Merge{MergeAuto, "allowlisted, no dev or held-out task regressed, cost and time within tolerance, within budget"}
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
