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
	Title string `json:"title"`
	Body  string `json:"body"`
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
	// Not accept the base branch: CI on main says nothing about the implementer's change.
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
			// Not accept a reject with no findings: the implementer would have nothing to fix.
			return factory.EvFailed, nil
		}
		return factory.EvRejected, r.Findings
	}
	return factory.EvFailed, nil
}

const maxTitle = 256

// Not a free-form line: scripts/harness-loop.sh merges a PR only when its last trailer is the head SHA.
const ReviewedSHATrailer = "Reviewed-SHA: "

// Not keep the implementer's own trailer lines: a forged one would name a SHA nobody reviewed.
func withReviewedSHA(body, sha string) string {
	var keep []string
	for _, l := range strings.Split(body, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), strings.TrimSpace(ReviewedSHATrailer)) {
			keep = append(keep, l)
		}
	}
	return strings.TrimRight(strings.Join(keep, "\n"), "\n") + "\n\n" + ReviewedSHATrailer + sha + "\n"
}

func prEvent(text string) (factory.Event, prReport) {
	var r prReport
	if !lastJSONLine(text, &r) {
		return factory.EvFailed, prReport{}
	}
	r.Title = strings.TrimSpace(r.Title)
	if r.Title == "" || len(r.Title) > maxTitle || strings.Contains(r.Title, "\n") || strings.TrimSpace(r.Body) == "" {
		return factory.EvFailed, prReport{}
	}
	return factory.EvDone, r
}

// Not "commit and push": codex's sandbox cannot write .git or reach the network; its runner does both (internal/codex).
const commitFooter = `Edit files only. Do not commit, push or change .github/: the runner commits your edits and pushes them, and CI results for .github/ changes are not trusted.
The sandbox has no network; Go modules are already downloaded. Run scripts/check.sh before you finish.
GitHub Actions runs the tests on the pushed commit; failures come back to you.
End your reply with exactly one JSON line: {"commit":"<subject, under 72 chars>\n\n<why, one or two lines>"}`

func designPrompt(task string) string {
	return fmt.Sprintf("Write a short design for this task: goal, files to change, tests to add, risks.\n\nTask:\n%s", task)
}

func implementPrompt(base, task, design string) string {
	return fmt.Sprintf(`Implement this task with tests. The current directory is a fresh clone on a new branch from origin/%s.

Task:
%s

Design:
%s

%s`, base, task, design, commitFooter)
}

func fixPrompt(findings []string) string {
	return fmt.Sprintf(`Fix these findings in the same working tree.

Findings:
- %s

%s`, strings.Join(findings, "\n- "), commitFooter)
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
	// Not codex's runner opening it: its GitHub token can only push, so it cannot open or merge PRs.
	return fmt.Sprintf(`Write the pull request for %s against %s. Do not edit files; the orchestrator opens the PR.
Title: one line, under 72 characters, says what the change does.
Body in English Markdown with these sections: ## Why, ## What, ## Checked, ## Out of scope. Be brief.
End your reply with exactly one JSON line: {"title":"<title>","body":"<body, newlines as \\n>"}`, branch, base)
}

func ciFinding(name, excerpt string) string {
	// Not raw text in the list: the log is output of codex's code, so fence it as data.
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
