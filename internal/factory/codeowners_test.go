package factory

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// Not generate CODEOWNERS from Go yet: Lean will emit it (roadmap phase 7); until then this test keeps them equal.
func TestCodeownersMatchesMergePolicy(t *testing.T) {
	b, err := os.ReadFile("../../.github/CODEOWNERS")
	if err != nil {
		t.Fatal(err)
	}
	var first []string
	var unowned []string
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if first == nil {
			first = f
		}
		if len(f) == 1 {
			unowned = append(unowned, f[0])
		}
	}
	// Not list protected paths: a path nobody listed must default to human review, like Classify.
	if len(first) < 2 || first[0] != "*" {
		t.Fatalf("first rule must be '* @owner', got %v", first)
	}
	var want []string
	for _, p := range AutoMergePaths {
		want = append(want, "/"+p)
	}
	slices.Sort(want)
	slices.Sort(unowned)
	if !slices.Equal(unowned, want) {
		t.Errorf("unowned CODEOWNERS patterns %v, want AutoMergePaths %v", unowned, want)
	}
}

func TestRulesetEnforcesMergePolicy(t *testing.T) {
	b, err := os.ReadFile("../../.github/rulesets/main.json")
	if err != nil {
		t.Fatal(err)
	}
	var rs struct {
		Rules []struct {
			Type       string `json:"type"`
			Parameters struct {
				RequireCodeOwnerReview bool `json:"require_code_owner_review"`
				RequiredApprovals      *int `json:"required_approving_review_count"`
				Strict                 bool `json:"strict_required_status_checks_policy"`
				Checks                 []struct {
					Context string `json:"context"`
				} `json:"required_status_checks"`
			} `json:"parameters"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(b, &rs); err != nil {
		t.Fatal(err)
	}
	var checks []string
	pr := false
	for _, r := range rs.Rules {
		p := r.Parameters
		switch r.Type {
		case "pull_request":
			pr = true
			if !p.RequireCodeOwnerReview {
				t.Error("pull_request rule must require code owner review")
			}
			// Not require approvals: auto-merge paths have no owner and no human approves them.
			if p.RequiredApprovals == nil || *p.RequiredApprovals != 0 {
				t.Error("required_approving_review_count must be 0")
			}
		case "required_status_checks":
			// Not strict: the harness merges at the evaluated SHA, and a forced rebase would change it.
			if p.Strict {
				t.Error("strict status checks would block SHA-pinned harness merges")
			}
			for _, c := range p.Checks {
				checks = append(checks, c.Context)
			}
		}
	}
	if !pr {
		t.Error("no pull_request rule")
	}
	for _, c := range CIChecks {
		if !slices.Contains(checks, c) {
			t.Errorf("ruleset does not require check %q", c)
		}
	}
}
