package intake

import (
	"fmt"
	"strings"

	"github.com/dak2/agent-platform/internal/orchestrator"
)

// Not Slack's 40k limit: Slack advises keeping text under 4,000 characters.
// https://docs.slack.dev/reference/methods/chat.postMessage
const maxText = 3500

func Format(r orchestrator.Result) string {
	var s string
	switch r.Outcome {
	case orchestrator.OutcomeAnswered:
		s = fmt.Sprintf("*%s*: %s", r.Agent, r.Text)
	case orchestrator.OutcomePROpened:
		s = fmt.Sprintf("PR opened after %d fix round(s): %s", r.Rounds, r.PR)
	case orchestrator.OutcomeEscalated:
		s = fmt.Sprintf("Escalated at %s: %s", orUnknown(r.Agent), r.Reason)
		if len(r.Findings) > 0 {
			s += "\n• " + strings.Join(r.Findings, "\n• ")
		}
	case orchestrator.OutcomeHuman:
		s = "Needs a human: " + r.Reason
	default:
		s = fmt.Sprintf("Unknown outcome %q", r.Outcome)
	}
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText]) + "…"
	}
	return s
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
