package orchestrator

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
)

type testReport struct {
	Tests   string `json:"tests"`
	Summary string `json:"summary"`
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

func testEvent(text string) (factory.Event, string) {
	var r testReport
	if !lastJSONLine(text, &r) {
		return factory.EvFailed, ""
	}
	switch r.Tests {
	case "pass":
		return factory.EvTestsPassed, r.Summary
	case "fail":
		return factory.EvTestsFailed, r.Summary
	}
	return factory.EvFailed, ""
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
			// Not accept a reject with no findings: muse would have nothing to fix.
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

const testsFooter = `End your reply with exactly one JSON line: {"tests":"pass"|"fail","summary":"<what changed, branch, test result>"}`

func designPrompt(task string) string {
	return fmt.Sprintf("Write a short design for this task: goal, files to change, tests to add, risks.\n\nTask:\n%s", task)
}

func implementPrompt(task, design string) string {
	return fmt.Sprintf(`Implement this task on a new feat/<slug> branch in your workspace, then run the tests.

Task:
%s

Design:
%s

%s`, task, design, testsFooter)
}

func fixPrompt(findings []string) string {
	return fmt.Sprintf(`Fix these findings on the same branch, then run the tests again.

Findings:
- %s

%s`, strings.Join(findings, "\n- "), testsFooter)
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

const openPRPrompt = `Push the branch and open a pull request against main. Do not merge it.
End your reply with exactly one JSON line: {"pr":"<pull request URL>"}`
