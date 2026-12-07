package factory

import "strings"

var CIChecks = []string{"test"}

// Not trust a run the branch could have rewritten: CI runs the workflow file from the pushed commit.
var CIUntrustedPrefixes = []string{".github/"}

type Check struct {
	ID         int64
	Name       string
	Status     string
	Conclusion string
}

type CIState int

const (
	CIPending CIState = iota
	CIPassed
	CIFailed
	CIUntrusted
)

type CIResult struct {
	State  CIState
	Reason string
	Failed []Check
}

func CIVerdict(checks []Check, changed []string) CIResult {
	for _, p := range changed {
		for _, pre := range CIUntrustedPrefixes {
			if strings.HasPrefix(p, pre) {
				return CIResult{State: CIUntrusted, Reason: "branch changes " + p}
			}
		}
	}
	pending := false
	var failed []Check
	for _, name := range CIChecks {
		seen := false
		for _, c := range checks {
			if c.Name != name {
				continue
			}
			seen = true
			if c.Status != "completed" {
				pending = true
				continue
			}
			switch c.Conclusion {
			case "success":
			case "failure", "timed_out":
				failed = append(failed, c)
			default:
				// Not retry or wait: cancelled, skipped or action_required runs say nothing about the code.
				return CIResult{State: CIUntrusted, Reason: "check " + name + " concluded " + c.Conclusion}
			}
		}
		if !seen {
			pending = true
		}
	}
	switch {
	case pending:
		return CIResult{State: CIPending}
	case len(failed) > 0:
		return CIResult{State: CIFailed, Reason: "check failed", Failed: failed}
	}
	return CIResult{State: CIPassed}
}
