package factory

import (
	"math"
	"path"
	"strings"
)

type MergeMode string

const (
	MergeAuto  MergeMode = "auto"
	MergeHuman MergeMode = "human"
)

var AutoMergePaths = []string{
	"skills/**",
	"prompts/*.md",
	"AGENTS.md",
	"observability/dashboards/**",
}

// Not rely on the allowlist alone: a broad future pattern must not open these.
var ProtectedPaths = []string{
	".github/**",
	"CODEOWNERS",
	"spec/**",
	"eval/**",
	"agents/**",
	"internal/factory/**",
	"docs/self-improvement.md",
	"docs/formal-spec.md",
}

type Eval struct {
	Ran           bool
	Before, After float64
}

type Merge struct {
	Mode   MergeMode `json:"mode"`
	Reason string    `json:"reason"`
}

func Classify(paths []string, ev Eval) Merge {
	if len(paths) == 0 {
		return Merge{MergeHuman, "no changed paths"}
	}
	for _, p := range paths {
		if !cleanPath(p) {
			return Merge{MergeHuman, "unclean path: " + p}
		}
		if matchAny(ProtectedPaths, p) {
			return Merge{MergeHuman, "protected path: " + p}
		}
		if !matchAny(AutoMergePaths, p) {
			return Merge{MergeHuman, "not on auto-merge allowlist: " + p}
		}
	}
	if !ev.Ran {
		return Merge{MergeHuman, "no eval result"}
	}
	// Not trust any float: NaN compares false and ±Inf beats every real score.
	if !finite(ev.Before) || !finite(ev.After) {
		return Merge{MergeHuman, "eval score not finite"}
	}
	if ev.After < ev.Before {
		return Merge{MergeHuman, "eval score dropped"}
	}
	return Merge{MergeAuto, "allowlisted paths, eval did not drop"}
}

// Not clean them ourselves: "a/../agents/x" must not slip past a prefix match as "a/...".
func cleanPath(p string) bool {
	return p != "" && !strings.HasPrefix(p, "/") && path.Clean(p) == p && p != "." &&
		!strings.HasPrefix(p, "../") && p != ".."
}

func matchAny(patterns []string, p string) bool {
	for _, pat := range patterns {
		if match(pat, p) {
			return true
		}
	}
	return false
}

func match(pat, p string) bool {
	if dir, ok := strings.CutSuffix(pat, "/**"); ok {
		return strings.HasPrefix(p, dir+"/")
	}
	ok, err := path.Match(pat, p)
	return err == nil && ok
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
