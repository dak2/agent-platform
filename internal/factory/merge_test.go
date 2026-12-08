package factory

import (
	"math"
	"testing"
)

func TestClassify(t *testing.T) {
	ok := Eval{Ran: true, Before: 0.8, After: 0.8}
	tests := []struct {
		name  string
		paths []string
		ev    Eval
		want  MergeMode
	}{
		{"skill", []string{"skills/git/SKILL.md"}, ok, MergeAuto},
		{"prompt", []string{"prompts/claude.md"}, ok, MergeAuto},
		{"agents md", []string{"AGENTS.md"}, ok, MergeAuto},
		{"dashboard", []string{"observability/dashboards/agents-overview.json"}, ok, MergeAuto},
		{"mixed allow", []string{"skills/a.md", "prompts/claude.md"}, Eval{Ran: true, Before: 0.5, After: 0.9}, MergeAuto},

		{"no paths", nil, ok, MergeHuman},
		{"no eval", []string{"skills/a.md"}, Eval{}, MergeHuman},
		{"score dropped", []string{"skills/a.md"}, Eval{Ran: true, Before: 0.8, After: 0.79}, MergeHuman},
		{"NaN after", []string{"skills/a.md"}, Eval{Ran: true, Before: 0.8, After: math.NaN()}, MergeHuman},
		{"NaN before", []string{"skills/a.md"}, Eval{Ran: true, Before: math.NaN(), After: 1}, MergeHuman},
		{"-Inf before", []string{"skills/a.md"}, Eval{Ran: true, Before: math.Inf(-1), After: 0}, MergeHuman},
		{"+Inf after", []string{"skills/a.md"}, Eval{Ran: true, Before: 0.8, After: math.Inf(1)}, MergeHuman},
		{"one bad path", []string{"skills/a.md", "agents/agents.yaml"}, ok, MergeHuman},
		{"unlisted path", []string{"README.md"}, ok, MergeHuman},
		{"go code", []string{"internal/orchestrator/run.go"}, ok, MergeHuman},
		{"prompt yaml", []string{"prompts/claude.yaml"}, ok, MergeHuman},
		{"nested prompt", []string{"prompts/x/claude.md"}, ok, MergeHuman},
		{"skills dir itself", []string{"skills"}, ok, MergeHuman},
		{"prefix trick", []string{"skills-evil/a.md"}, ok, MergeHuman},
		{"case trick", []string{"agents.md"}, ok, MergeHuman},
		{"dotdot", []string{"skills/../agents/agents.yaml"}, ok, MergeHuman},
		{"leading dotdot", []string{"../x"}, ok, MergeHuman},
		{"absolute", []string{"/skills/a.md"}, ok, MergeHuman},
		{"dot slash", []string{"./skills/a.md"}, ok, MergeHuman},
		{"trailing slash", []string{"skills/a/"}, ok, MergeHuman},
		{"spec", []string{"spec/Factory/Merge.lean"}, ok, MergeHuman},
		{"policy doc", []string{"docs/self-improvement.md"}, ok, MergeHuman},
		{"codeowners", []string{".github/CODEOWNERS"}, ok, MergeHuman},
		{"eval set", []string{"eval/tasks.yaml"}, ok, MergeHuman},
	}
	for _, tt := range tests {
		got := Classify(tt.paths, tt.ev)
		if got.Mode != tt.want {
			t.Errorf("%s: got %s (%s), want %s", tt.name, got.Mode, got.Reason, tt.want)
		}
		if got.Reason == "" {
			t.Errorf("%s: empty reason", tt.name)
		}
	}
}

func TestP2ProtectedNeverAuto(t *testing.T) {
	protected := []string{".github/workflows/ci.yml", "CODEOWNERS", "spec/Factory.lean", "eval/x",
		"agents/agents.yaml", "internal/factory/merge.go", "docs/self-improvement.md", "docs/formal-spec.md"}
	best := Eval{Ran: true, Before: 0, After: 1}
	for _, p := range protected {
		if !matchAny(ProtectedPaths, p) {
			t.Errorf("%s: not in ProtectedPaths", p)
		}
		for _, extra := range [][]string{nil, {"skills/a.md"}, {"AGENTS.md", "prompts/a.md"}} {
			if m := Classify(append(extra, p), best); m.Mode != MergeHuman {
				t.Errorf("%s with %v: got %s", p, extra, m.Mode)
			}
		}
	}
}

func TestListsDisjoint(t *testing.T) {
	for _, a := range AutoMergePaths {
		for _, p := range ProtectedPaths {
			if a == p {
				t.Errorf("%s in both lists", a)
			}
		}
	}
}
