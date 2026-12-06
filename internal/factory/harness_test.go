package factory

import (
	"strings"
	"testing"
)

func evalOf(pass ...bool) EvalRun {
	e := EvalRun{"canary/approve-bug": true}
	for i, p := range pass {
		e["t"+string(rune('a'+i))] = p
	}
	return e
}

func TestGate(t *testing.T) {
	gi := func(f func(*GateInput)) GateInput {
		in := GateInput{Paths: []string{"prompts/gemini.md"}, Before: evalOf(true, true, true, true, false),
			After: evalOf(true, true, true, true, true), ChangedLines: 10}
		if f != nil {
			f(&in)
		}
		return in
	}
	tests := []struct {
		name string
		in   GateInput
		want MergeMode
		why  string
	}{
		{"auto", gi(nil), MergeAuto, ""},
		{"same score", gi(func(in *GateInput) { in.After = evalOf(true, true, true, true, false) }), MergeAuto, ""},
		{"protected", gi(func(in *GateInput) { in.Paths = []string{"eval/tasks.yaml"} }), MergeHuman, "protected"},
		{"no eval", gi(func(in *GateInput) { in.Before, in.After = nil, nil }), MergeHuman, "no eval"},
		{"trade one task for another", gi(func(in *GateInput) {
			in.After = evalOf(false, true, true, true, true)
		}), MergeHuman, "task regressed: ta"},
		{"canary fails", gi(func(in *GateInput) {
			in.After = evalOf(true, true, true, true, true)
			in.After["canary/approve-bug"] = false
		}), MergeHuman, "task regressed: canary/approve-bug"},
		{"task dropped", gi(func(in *GateInput) {
			in.After = evalOf(true, true, true, true, true)
			delete(in.After, "ta")
		}), MergeHuman, "task regressed"},
		{"task added", gi(func(in *GateInput) {
			in.After = evalOf(true, true, true, true, true)
			in.After["tz"] = true
		}), MergeHuman, "task set changed"},
		{"no canary", gi(func(in *GateInput) {
			delete(in.Before, "canary/approve-bug")
			in.After = EvalRun{"ta": true, "tb": true, "tc": true, "td": true, "te": true}
		}), MergeHuman, "no canary"},
		{"too small", gi(func(in *GateInput) {
			in.Before = EvalRun{"canary/x": true, "a": true}
			in.After = EvalRun{"canary/x": true, "a": true}
		}), MergeHuman, "too small"},
		{"too big", gi(func(in *GateInput) { in.ChangedLines = MaxAutoLines + 1 }), MergeHuman, "diff size"},
		{"zero lines", gi(func(in *GateInput) { in.ChangedLines = 0 }), MergeHuman, "diff size"},
		{"paused", gi(func(in *GateInput) {
			in.History = map[string]AreaHistory{"prompts/gemini.md": {Reverts: PauseAfterReverts}}
		}), MergeHuman, "paused"},
		{"budget", gi(func(in *GateInput) {
			in.History = map[string]AreaHistory{"prompts/gemini.md": {AutoMerges: MaxAutoPerArea}}
		}), MergeHuman, "budget"},
		{"other area busy", gi(func(in *GateInput) {
			in.History = map[string]AreaHistory{"prompts/claude.md": {Reverts: 9, AutoMerges: 9}}
		}), MergeAuto, ""},
		{"skill area", gi(func(in *GateInput) {
			in.Paths = []string{"skills/git/SKILL.md"}
			in.History = map[string]AreaHistory{"skills/git": {Reverts: PauseAfterReverts}}
		}), MergeHuman, "reverts: skills/git"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Gate(tt.in)
			if got.Mode != tt.want || !strings.Contains(got.Reason, tt.why) {
				t.Fatalf("Gate = %+v, want %s containing %q", got, tt.want, tt.why)
			}
		})
	}
}

// Not rely on TestClassify alone: Gate adds paths of its own and must keep P2.
func TestGateNeverAutoMergesProtected(t *testing.T) {
	good := evalOf(true, true, true, true, true)
	for _, p := range ProtectedPaths {
		path := strings.ReplaceAll(strings.TrimSuffix(p, "/**"), "*", "x") + "/x"
		for _, paths := range [][]string{{path}, {"prompts/gemini.md", path}} {
			m := Gate(GateInput{Paths: paths, Before: good, After: good, ChangedLines: 1})
			if m.Mode != MergeHuman {
				t.Fatalf("%v auto-merged", paths)
			}
		}
	}
}

func TestRegressed(t *testing.T) {
	b := evalOf(true, false)
	if Regressed(b, b) {
		t.Fatal("same run regressed")
	}
	if !Regressed(b, evalOf(false, true)) {
		t.Fatal("swapped task not caught")
	}
	if !Regressed(b, EvalRun{}) {
		t.Fatal("empty after not caught")
	}
	if Regressed(b, evalOf(true, true)) {
		t.Fatal("improvement flagged")
	}
}

func TestArea(t *testing.T) {
	for in, want := range map[string]string{
		"skills/git/SKILL.md":             "skills/git",
		"skills/git/ref/x.md":             "skills/git",
		"skills/top.md":                   "skills/top.md",
		"prompts/gemini.md":               "prompts/gemini.md",
		"observability/dashboards/a.json": "observability/dashboards",
		"AGENTS.md":                       "AGENTS.md",
	} {
		if got := Area(in); got != want {
			t.Errorf("Area(%q) = %q, want %q", in, got, want)
		}
	}
}
