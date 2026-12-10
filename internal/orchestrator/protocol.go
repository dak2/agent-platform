package orchestrator

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
)

type pushReport struct {
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
}

type reviewReport struct {
	Verdict  string   `json:"verdict"`
	Findings []string `json:"findings"`
}

type prReport struct {
	PR string `json:"pr"`
}

// Not parse free text: the loop's control must not depend on how a model phrases things.
func lastJSONLine(text string, v any) bool {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.Trim(strings.TrimSpace(lines[i]), "`")
		if strings.HasPrefix(l, "{") {
			return json.Unmarshal([]byte(l), v) == nil
		}
	}
	return false
}

var (
	shaRe    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

func pushEvent(text, base string) (factory.Event, pushReport) {
	var r pushReport
	if !lastJSONLine(text, &r) || !shaRe.MatchString(r.SHA) || !branchRe.MatchString(r.Branch) {
		return factory.EvFailed, pushReport{}
	}
	// Not accept the base branch: CI on main says nothing about claude's change.
	if r.Branch == base {
		return factory.EvFailed, pushReport{}
	}
	return factory.EvDone, r
}

func reviewEvent(text string) (factory.Event, []string) {
	var r reviewReport
	if !lastJSONLine(text, &r) {
		return factory.EvFailed, nil
	}
	switch r.Verdict {
	case "approve":
		return factory.EvApproved, nil
	case "reject":
		if len(r.Findings) == 0 {
			// Not accept a reject with no findings: claude would have nothing to fix.
			return factory.EvFailed, nil
		}
		return factory.EvRejected, r.Findings
	}
	return factory.EvFailed, nil
}

func prEvent(text string) (factory.Event, string) {
	var r prReport
	if !lastJSONLine(text, &r) || r.PR == "" {
		return factory.EvFailed, ""
	}
	return factory.EvDone, r.PR
}

const pushFooter = `Commit, then push the branch to origin. Do not open a pull request. Do not change .github/: CI results for such branches are not trusted.
GitHub Actions runs the tests on the pushed commit; failures come back to you.
End your reply with exactly one JSON line: {"branch":"<branch>","sha":"<full 40-char SHA of the pushed commit>"}`

func designPrompt(task string) string {
	return fmt.Sprintf("Write a short design for this task: goal, files to change, tests to add, risks.\n\nTask:\n%s", task)
}

func implementPrompt(task, design string) string {
	return fmt.Sprintf(`Implement this task with tests on a new feat/<slug> branch in your workspace.

Task:
%s

Design:
%s

%s`, task, design, pushFooter)
}

func fixPrompt(findings []string) string {
	return fmt.Sprintf(`Fix these findings on the same branch.

Findings:
- %s

%s`, strings.Join(findings, "\n- "), pushFooter)
}

func reviewPrompt(reviewer factory.Agent, task, design, work string) string {
	focus := "Check that it meets the task and design, and that the code is correct and maintainable."
	if reviewer == factory.GrokBot {
		focus = "Attack it: bugs, edge cases, security holes."
	}
	return fmt.Sprintf(`Review this change. %s
Reject only for blocking findings; list each one concretely.

Task:
%s

Design:
%s

Implementer's report:
%s

End your reply with exactly one JSON line: {"verdict":"approve"|"reject","findings":["..."]}`, focus, task, design, work)
}

func openPRPrompt(branch, base string) string {
	return fmt.Sprintf(`Open a pull request from %s against %s. Do not push new commits and do not merge it.
End your reply with exactly one JSON line: {"pr":"<pull request URL>"}`, branch, base)
}

func ciFinding(name, excerpt string) string {
	// Not raw text in the list: the log is output of claude's code, so fence it as data.
	return fmt.Sprintf("CI check %q failed. Log tail:\n```\n%s\n```", name, strings.ReplaceAll(excerpt, "```", "'''"))
}

// Not a copy in internal/eval: eval must test reviewers on the exact prompt and parser the loop uses.
func ReviewPrompt(reviewer factory.Agent, task, design, work string) string {
	return reviewPrompt(reviewer, task, design, work)
}

func ReviewReport(text string) (verdict string, findings []string, ok bool) {
	switch e, f := reviewEvent(text); e {
	case factory.EvApproved:
		return "approve", nil, true
	case factory.EvRejected:
		return "reject", f, true
	}
	return "", nil, false
}
