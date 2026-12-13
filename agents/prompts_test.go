package agents

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Not a YAML parser: line matching avoids a dependency, and the manifests keep this shape.
var (
	inlineRe = regexp.MustCompile(`(?m)^  systemPrompt:`)
	fromRe   = regexp.MustCompile(`(?m)^  systemPromptFrom:\n    name: (\S+)\n    key: (\S+)$`)
	keyRe    = regexp.MustCompile(`^[-._a-zA-Z0-9]+$`)
)

func TestPromptsLoadFromFiles(t *testing.T) {
	manifests, _ := filepath.Glob("*.yaml")
	files, _ := filepath.Glob("../prompts/*.md")
	var have []string
	for _, f := range files {
		have = append(have, filepath.Base(f))
	}
	var used []string
	templates := 0
	for _, m := range manifests {
		b, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, doc := range strings.Split(string(b), "\n---\n") {
			if !strings.Contains(doc, "\nkind: AgentTemplate\n") {
				continue
			}
			templates++
			if inlineRe.MatchString(doc) {
				t.Errorf("%s: inline systemPrompt; move it to prompts/", m)
			}
			sm := fromRe.FindStringSubmatch(doc)
			if sm == nil {
				t.Errorf("%s: AgentTemplate without systemPromptFrom", m)
				continue
			}
			if sm[1] != "agent-prompts" {
				t.Errorf("%s: ConfigMap %q, want agent-prompts (scripts/lib.sh apply_prompts)", m, sm[1])
			}
			if !slices.Contains(have, sm[2]) {
				t.Errorf("%s: key %q has no prompts/%s", m, sm[2], sm[2])
			}
			used = append(used, sm[2])
		}
	}
	if templates == 0 {
		t.Fatal("no AgentTemplates found")
	}
	for _, h := range have {
		// Not an AgentTemplate: codex runs on the host (internal/codex), which reads prompts/codex.md from its clone.
		if h == "codex.md" {
			continue
		}
		if !slices.Contains(used, h) {
			t.Errorf("prompts/%s is not used by any AgentTemplate", h)
		}
		if !keyRe.MatchString(h) {
			t.Errorf("prompts/%s is not a valid ConfigMap key", h)
		}
		b, _ := os.ReadFile(filepath.Join("../prompts", h))
		if strings.Contains(string(b), "You have no tools") {
			t.Errorf("prompts/%s says it has no tools; kagent agents have workspace tools", h)
		}
	}
}
