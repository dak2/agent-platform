package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/orchestrator"
)

type Task struct {
	ID      string `json:"-"`
	Kind    string `json:"kind"`
	Agent   string `json:"agent"`
	Task    string `json:"task"`
	Design  string `json:"design"`
	Work    string `json:"work"`
	Want    string `json:"want"`
	Finding string `json:"finding,omitempty"`
}

const KindReview = "review"

func Load(fsys fs.FS) ([]Task, error) {
	var tasks []Task
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".json" {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		var t Task
		dec := json.NewDecoder(strings.NewReader(string(b)))
		// Not ignore unknown fields: a typo in a pass criterion would silently drop it.
		dec.DisallowUnknownFields()
		if err := dec.Decode(&t); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		t.ID = strings.TrimSuffix(p, ".json")
		if err := t.validate(); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		tasks = append(tasks, t)
		return nil
	})
	return tasks, err
}

func (t Task) validate() error {
	if t.Kind != KindReview {
		return fmt.Errorf("kind must be %q", KindReview)
	}
	if !slices.Contains(factory.Reviewers, factory.Agent(t.Agent)) {
		return fmt.Errorf("agent %q is not a reviewer", t.Agent)
	}
	if t.Task == "" || t.Work == "" {
		return fmt.Errorf("task and work required")
	}
	switch t.Want {
	case "approve":
		if t.Finding != "" {
			return fmt.Errorf("finding only applies to want reject")
		}
	case "reject":
		// Not accept any reject: a reviewer that rejects everything must still name the planted bug.
		if t.Finding == "" {
			return fmt.Errorf("want reject needs finding")
		}
		if _, err := regexp.Compile(t.Finding); err != nil {
			return fmt.Errorf("finding: %w", err)
		}
	default:
		return fmt.Errorf("want must be approve or reject")
	}
	return nil
}

func (t Task) Prompt() string {
	return orchestrator.ReviewPrompt(factory.Agent(t.Agent), t.Task, t.Design, t.Work)
}

func (t Task) Pass(reply string) bool {
	// Not an LLM judge: a model grading a model can be talked into a pass.
	verdict, findings, ok := orchestrator.ReviewReport(reply)
	if !ok || verdict != t.Want {
		return false
	}
	if t.Want == "approve" {
		return true
	}
	re := regexp.MustCompile(t.Finding)
	return slices.ContainsFunc(findings, re.MatchString)
}

func Run(ctx context.Context, a orchestrator.Invoker, tasks []Task, n int) (factory.EvalRun, error) {
	if n < 1 || n%2 == 0 {
		// Not an even count: a tie has no majority.
		return nil, fmt.Errorf("repeat count must be odd and positive, got %d", n)
	}
	out := factory.EvalRun{}
	for _, t := range tasks {
		pass, fail := 0, 0
		// Not one sample: replies vary, and one unlucky reply would read as a regression and revert a good merge.
		for pass <= n/2 && fail <= n/2 {
			// Not reuse a session: only new Sessions get a just-synced prompt.
			r, err := a.Invoke(ctx, t.Agent, "", t.Prompt())
			if err != nil {
				// Not score it as a fail: an outage would read as a regression and revert a good merge.
				return nil, fmt.Errorf("%s: %w", t.ID, err)
			}
			if t.Pass(r.Text) {
				pass++
			} else {
				fail++
			}
		}
		out[t.ID] = pass > n/2
	}
	return out, nil
}

func Uncovered(tasks []Task, base, head fs.FS) ([]string, error) {
	covered := map[string]bool{}
	for _, t := range tasks {
		covered[t.Agent] = true
	}
	a, err := prompts(base)
	if err != nil {
		return nil, err
	}
	b, err := prompts(head)
	if err != nil {
		return nil, err
	}
	var out []string
	for name := range a {
		if _, ok := b[name]; !ok {
			b[name] = ""
		}
	}
	for name, body := range b {
		if body != a[name] && !covered[strings.TrimSuffix(name, ".md")] {
			out = append(out, "prompts/"+name)
		}
	}
	slices.Sort(out)
	return out, nil
}

func prompts(fsys fs.FS) (map[string]string, error) {
	names, err := fs.Glob(fsys, "*.md")
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, n := range names {
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		m[n] = string(b)
	}
	return m, nil
}
