package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dak2/agent-platform/internal/ci"
	"github.com/dak2/agent-platform/internal/codex"
	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/kagent"
	"github.com/dak2/agent-platform/internal/ledger"
	"github.com/dak2/agent-platform/internal/orchestrator"
)

const usage = `usage:
  orchestrator run -kind <kind> [task]     task from args or stdin; kinds: %s
  orchestrator merge-mode [-before N -after N] < paths   changed paths, one per line
  orchestrator probe [-sandbox] [agent...]  each agent answers in the reply protocol (-sandbox: runs Go); scripts/doctor.sh
  orchestrator codex-check                  codex is signed in with ChatGPT and its sandbox denies auth.json and network

Harness loop (docs/harness-loop.md):
  orchestrator harvest [-repo o/n] [-since 720h]     human interventions on GitHub -> ledger
  orchestrator propose [-dry-run]                    cluster ledger, run a build loop per cluster
  orchestrator gate -before b.json -after a.json -lines N < paths   merge mode with anti-gaming rules
  orchestrator watch -before b.json -after a.json    post-merge check; exit 2 means revert
  orchestrator record -kind auto-merge|watch-revert -ref URL < paths
  orchestrator record -kind eval-reject -ref URL -sha S -text why [-log dev.jsonl] < paths
  orchestrator eval [-n 3] -tasks eval/tasks [-holdout D] [-log f]   live agents -> {"tasks":{id:bool},"calls","seconds"}
  orchestrator eval -check -tasks T [-holdout D] <base> <head>  fail if a prompt changed between dirs has no task

Env: KAGENT_MCP_URL (default http://127.0.0.1:8083/mcp), KAGENT_USER (admin@kagent.dev),
KAGENT_NAMESPACE (kagent), FACTORY_LEDGER (~/.local/state/agent-platform/ledger.jsonl),
GITHUB_TOKEN, GITHUB_REPOSITORY (dak2/agent-platform), FACTORY_BOT, FACTORY_HUMANS,
GITHUB_PUSH_TOKEN (codex's pushes), CODEX_BIN (codex), FACTORY_CODEX_HOME (<state>/codex-home),
FACTORY_HOLDOUT (~/.config/agent-platform/eval-holdout; codex's sandbox denies it).
run -kind build waits for the "test" check on each commit codex's runner pushes (-ci-wait, default 30m).
Exit: 0 answered / pr-opened / auto, 2 escalated / human, 1 error.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, kinds())
		os.Exit(1)
	}
	var code int
	var err error
	switch os.Args[1] {
	case "run":
		code, err = runCmd(os.Args[2:])
	case "merge-mode":
		code, err = mergeCmd(os.Args[2:], os.Stdin)
	case "probe":
		code, err = probeCmd(os.Args[2:])
	case "codex-check":
		code, err = codexCheckCmd()
	case "harvest":
		code, err = harvestCmd(os.Args[2:])
	case "propose":
		code, err = proposeCmd(os.Args[2:])
	case "gate":
		code, err = gateCmd(os.Args[2:], os.Stdin)
	case "watch":
		code, err = watchCmd(os.Args[2:])
	case "record":
		code, err = recordCmd(os.Args[2:], os.Stdin)
	case "eval":
		code, err = evalCmd(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, usage, kinds())
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "orchestrator:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func runCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	kind := fs.String("kind", "", "request kind")
	timeout := fs.Duration("timeout", 2*time.Hour, "whole run")
	ciWait := fs.Duration("ci-wait", 30*time.Minute, "max wait for the CI check per push")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	// Not route an empty kind to a human: it is a typo, usually -kind placed after the task, where flag parsing has stopped.
	if *kind == "" {
		return 0, fmt.Errorf("missing -kind (put flags before the task); kinds: %s", kinds())
	}
	task := strings.Join(fs.Args(), " ")
	if task == "" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return 0, err
		}
		task = strings.TrimSpace(string(b))
	}
	if task == "" {
		return 0, fmt.Errorf("empty task")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	// Not run on an unmerged PR's prompts: eval/run holds this lock exclusively while they are live.
	unlock, err := lockPrompts(syscall.LOCK_SH)
	if err != nil {
		return 0, err
	}
	defer unlock()
	r := newRunner(nil)
	r.CIWait = *ciWait
	// Not dial first: a request with no route must reach a human even when kagent is down.
	if !factory.Route(factory.Kind(*kind)).Human {
		c, err := dial(ctx)
		if err != nil {
			return 0, err
		}
		defer c.Close()
		agents := orchestrator.Agents{Kagent: c}
		if factory.Route(factory.Kind(*kind)).Loop {
			if r.Reviewers, err = deployedReviewers(ctx, c); err != nil {
				return 0, err
			}
			if agents.Codex, err = codexRunner(); err != nil {
				return 0, err
			}
		}
		r.Agents = agents
	}
	res := r.Run(ctx, factory.Kind(*kind), task)
	// Not fail the run on a ledger error: the answer matters more than the signal.
	if err := book().Append(orchestrator.Signals(res, runID(), time.Now())...); err != nil {
		fmt.Fprintln(os.Stderr, "orchestrator: ledger:", err)
	}
	if err := printJSON(res); err != nil {
		return 0, err
	}
	if res.Outcome == orchestrator.OutcomeEscalated || res.Outcome == orchestrator.OutcomeHuman {
		return 2, nil
	}
	return 0, nil
}

func probeCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	sandbox := fs.Bool("sandbox", false, "ask the agent to run Go in its sandbox (roadmap check 12)")
	timeout := fs.Duration("timeout", 10*time.Minute, "whole probe")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	agents := fs.Args()
	if len(agents) == 0 {
		if *sandbox {
			agents = []string{string(factory.Claude)}
		} else {
			// Not scribe: it is optional (09-local-llm.sh) and never gets a loop step that needs the JSON line.
			agents = []string{string(factory.Claude), string(factory.ClaudeReviewer), string(factory.Gemini), string(factory.GrokBot)}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	c, err := dial(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	res := orchestrator.Probe(ctx, c, agents, *sandbox)
	if err := printJSON(res); err != nil {
		return 0, err
	}
	for _, r := range res {
		if !r.OK {
			return 2, nil
		}
	}
	return 0, nil
}

func mergeCmd(args []string, in io.Reader) (int, error) {
	fs := flag.NewFlagSet("merge-mode", flag.ContinueOnError)
	before := fs.Float64("before", 0, "eval score on main")
	after := fs.Float64("after", 0, "eval score on the PR")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	ev := factory.Eval{Before: *before, After: *after}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	// Not -after alone: a missing baseline would default to 0 and auto-merge any score.
	ev.Ran = set["before"] && set["after"]

	var paths []string
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		if p := strings.TrimSpace(sc.Text()); p != "" {
			paths = append(paths, p)
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	m := factory.Classify(paths, ev)
	if err := printJSON(m); err != nil {
		return 0, err
	}
	if m.Mode == factory.MergeHuman {
		return 2, nil
	}
	return 0, nil
}

// Not codex's own report: CI on the pushed commit is the test gate (docs/orchestrator.md).
func newRunner(a orchestrator.Invoker) *orchestrator.Runner {
	repo := env("GITHUB_REPOSITORY", "dak2/agent-platform")
	return &orchestrator.Runner{Agents: a, CI: &ci.GitHub{Base: env("GITHUB_API_URL", "https://api.github.com"),
		Token: os.Getenv("GITHUB_TOKEN"), Repo: repo}}
}

// Not ~/.codex: one auth.json per runner, so the user's own Codex sessions never rotate the factory's token.
// https://learn.chatgpt.com/docs/auth/ci-cd-auth
func codexRunner() (*codex.Runner, error) {
	state := ledger.StateDir()
	g, _ := exec.LookPath("go")
	c := &codex.Runner{
		Bin: env("CODEX_BIN", "codex"), Home: env("FACTORY_CODEX_HOME", filepath.Join(state, "codex-home")),
		Work: filepath.Join(state, "codex-work"), Base: "main",
		Remote: "https://github.com/" + env("GITHUB_REPOSITORY", "dak2/agent-platform") + ".git",
		Token:  os.Getenv("GITHUB_PUSH_TOKEN"), Go: g,
		Name: "codex (factory)", Email: "codex@factory.invalid",
	}
	// Not deny a missing path: codex may reject a profile entry that does not exist.
	if h := holdoutDir(); dirExists(h) {
		c.Holdout = h
	}
	// Not fail later at clone: the repo is private and a run without the token would only escalate.
	if c.Token == "" {
		return nil, fmt.Errorf("GITHUB_PUSH_TOKEN is empty: codex's runner cannot clone or push (docs/operations.md)")
	}
	for _, d := range []string{c.Home, c.Work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Not in the repo: codex clones it, so tasks there would be visible to the proposer.
func holdoutDir() string {
	if p := os.Getenv("FACTORY_HOLDOUT"); p != "" {
		// Not a relative path: codex resolves a deny entry against its own cwd and would deny nothing.
		if a, err := filepath.Abs(p); err == nil {
			return a
		}
		return p
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "agent-platform", "eval-holdout")
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func codexCheckCmd() (int, error) {
	c, err := codexRunner()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := c.Check(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "orchestrator:", err)
		return 2, nil
	}
	fmt.Println("codex: signed in with ChatGPT; sandbox denies auth.json and network")
	return 0, nil
}

// Not the fixed list: an optional reviewer left out by 04 (no API key) would escalate every review.
func deployedReviewers(ctx context.Context, c *kagent.Client) ([]factory.Agent, error) {
	names, err := c.Agents(ctx)
	if err != nil {
		return nil, err
	}
	var deployed []factory.Agent
	for _, n := range names {
		deployed = append(deployed, factory.Agent(n))
	}
	rs, ok := factory.ActiveReviewers(deployed)
	if !ok {
		return nil, fmt.Errorf("reviewers deployed: %v, need %d of %v", rs, factory.MinReviewers, factory.Reviewers)
	}
	return rs, nil
}

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func kinds() string {
	var s []string
	for _, k := range factory.Kinds {
		s = append(s, string(k))
	}
	return strings.Join(s, ", ")
}
