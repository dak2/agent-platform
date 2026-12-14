package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/dak2/agent-platform/internal/eval"
	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/harness"
	"github.com/dak2/agent-platform/internal/kagent"
	"github.com/dak2/agent-platform/internal/ledger"
	"github.com/dak2/agent-platform/internal/orchestrator"
)

const (
	defaultWindow = 30 * 24 * time.Hour
	budgetWindow  = 7 * 24 * time.Hour
	pauseWindow   = 30 * 24 * time.Hour
)

func book() ledger.Ledger { return ledger.Ledger{Path: ledger.DefaultPath()} }

func runID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return "run:" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b)
}

func harvestCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("harvest", flag.ContinueOnError)
	repo := fs.String("repo", env("GITHUB_REPOSITORY", "dak2/agent-platform"), "owner/name")
	// Not one week: a missed pass (desktop off) would drop signals; the ledger dedupes the overlap.
	since := fs.Duration("since", defaultWindow, "look back")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	bot, humans := os.Getenv("FACTORY_BOT"), set(os.Getenv("FACTORY_HUMANS"))
	if bot == "" || len(humans) == 0 {
		// Not guess them: a wrong bot or human list would feed strangers' comments into the harness.
		return 0, fmt.Errorf("set FACTORY_BOT (claude's GitHub login) and FACTORY_HUMANS (comma-separated owners)")
	}
	g := &harness.GitHub{Base: env("GITHUB_API_URL", "https://api.github.com"), Token: os.Getenv("GITHUB_TOKEN"), Repo: *repo}
	sigs, err := g.Harvest(context.Background(), bot, humans, time.Now().Add(-*since))
	if err != nil {
		return 0, err
	}
	l := book()
	seen, err := l.IDs()
	if err != nil {
		return 0, err
	}
	var fresh []ledger.Signal
	for _, s := range sigs {
		// Not re-append: harvest overlaps the last run on purpose, so the ledger dedupes by id.
		if !seen[s.ID] {
			fresh = append(fresh, s)
			seen[s.ID] = true
		}
	}
	if err := l.Append(fresh...); err != nil {
		return 0, err
	}
	return 0, printJSON(map[string]int{"harvested": len(sigs), "new": len(fresh)})
}

func proposeCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("propose", flag.ContinueOnError)
	window := fs.Duration("window", defaultWindow, "signals to cluster")
	dry := fs.Bool("dry-run", false, "print clusters, call no agent")
	timeout := fs.Duration("timeout", 6*time.Hour, "whole run")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	l := book()
	now := time.Now()
	all, err := l.Since(time.Time{})
	if err != nil {
		return 0, err
	}
	var sigs []ledger.Signal
	for _, s := range all {
		if !s.Time.Before(now.Add(-*window)) {
			sigs = append(sigs, s)
		}
	}
	// Not only proposals in the window: a PR open longer than the window must still block a duplicate.
	props := harness.Proposals(all)
	open := map[string]bool{}
	var g *harness.GitHub
	if bot := os.Getenv("FACTORY_BOT"); bot != "" {
		g = &harness.GitHub{Base: env("GITHUB_API_URL", "https://api.github.com"), Token: os.Getenv("GITHUB_TOKEN"),
			Repo: env("GITHUB_REPOSITORY", "dak2/agent-platform")}
		if open, err = g.OpenClusters(context.Background(), bot); err != nil {
			return 0, err
		}
	} else if !*dry {
		// Not propose blind: without the open-PR list every run would duplicate PRs still under review.
		return 0, fmt.Errorf("set FACTORY_BOT to check open harness PRs")
	}
	picked := harness.Select(harness.Carry(harness.ClusterSignals(sigs), props), harness.LastProposed(props), open)
	// Not only signals in the window: a fix rejected long ago is still a fix not to repeat.
	task := func(ctx context.Context, cl harness.Cluster) string {
		rej := harness.Rejected(all, cl.ID)
		for i := range rej {
			if g == nil {
				break
			}
			var err error
			// Not fail the proposal on a missing diff: the reasons alone still steer it.
			if rej[i].Diff, err = g.Diff(ctx, rej[i].PR); err != nil {
				fmt.Fprintln(os.Stderr, "orchestrator: rejected diff:", err)
			}
		}
		return harness.Task(cl, rej)
	}
	if *dry {
		out := []map[string]any{}
		for _, c := range picked {
			out = append(out, map[string]any{"cluster": c, "task": task(context.Background(), c)})
		}
		return 0, printJSON(out)
	}
	if len(picked) == 0 {
		return 0, printJSON([]any{})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	c, err := dial(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	// Not run on an unmerged PR's prompts: eval/run holds this lock exclusively while they are live.
	unlock, err := lockPrompts(syscall.LOCK_SH)
	if err != nil {
		return 0, err
	}
	defer unlock()
	cx, err := codexRunner()
	if err != nil {
		return 0, err
	}
	r := newRunner(orchestrator.Agents{Kagent: c, Codex: cx})
	if r.Reviewers, err = deployedReviewers(ctx, c); err != nil {
		return 0, err
	}
	var results []orchestrator.Result
	for _, cl := range picked {
		// Not start more after the deadline: a cancelled run would be recorded and its evidence spent unworked.
		if ctx.Err() != nil {
			break
		}
		id := runID()
		res := r.Run(ctx, factory.KindBuild, task(ctx, cl))
		// Not skip the proposal record on failure: retrying a cluster the loop cannot fix burns model calls every pass.
		sigs := append(orchestrator.Signals(res, id, time.Now()), ledger.Signal{
			Time: time.Now(), Source: ledger.SourceHarness, Kind: factory.SigProposal, Ref: id,
			Cluster: cl.ID, Terms: cl.Terms, Text: res.Outcome + " " + res.PR})
		if err := l.Append(sigs...); err != nil {
			return 0, err
		}
		results = append(results, res)
	}
	return 0, printJSON(results)
}

func gateCmd(args []string, in io.Reader) (int, error) {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	before := fs.String("before", "", "eval JSON on main")
	after := fs.String("after", "", "eval JSON on the PR")
	lines := fs.Int("lines", 0, "changed lines (added+deleted)")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	paths, err := readLines(in)
	if err != nil {
		return 0, err
	}
	gi := factory.GateInput{Paths: paths, ChangedLines: *lines}
	// Not fail on a missing eval file: no eval result means human merge, which Gate already decides.
	if *before != "" && *after != "" {
		if gi.Before, gi.BeforeCost, err = harness.ReadEval(*before); err != nil {
			return 0, err
		}
		if gi.After, gi.AfterCost, err = harness.ReadEval(*after); err != nil {
			return 0, err
		}
	}
	now := time.Now()
	sigs, err := book().Since(now.Add(-pauseWindow))
	if err != nil {
		return 0, err
	}
	gi.History = harness.History(sigs, now.Add(-budgetWindow), now.Add(-pauseWindow))
	m := factory.Gate(gi)
	if err := printJSON(m); err != nil {
		return 0, err
	}
	if m.Mode == factory.MergeHuman {
		return 2, nil
	}
	return 0, nil
}

func watchCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	before := fs.String("before", "", "eval JSON before the merge")
	after := fs.String("after", "", "eval JSON after the merge")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	b, _, err := harness.ReadEval(*before)
	if err != nil {
		return 0, err
	}
	a, _, err := harness.ReadEval(*after)
	if err != nil {
		return 0, err
	}
	// Not cost here: one noisy post-merge run would revert a change that passed the gate's cost check.
	reg := factory.Regressed(b, a)
	if err := printJSON(map[string]any{"revert": reg, "regressions": factory.Public(factory.Regressions(b, a)),
		"before": b.Score(), "after": a.Score()}); err != nil {
		return 0, err
	}
	if reg {
		return 2, nil
	}
	return 0, nil
}

func recordCmd(args []string, in io.Reader) (int, error) {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	kind := fs.String("kind", "", "auto-merge | watch-revert | eval-reject")
	ref := fs.String("ref", "", "PR URL")
	sha := fs.String("sha", "", "eval-reject: evaluated head SHA")
	text := fs.String("text", "", "eval-reject: gate or eval reason")
	logPath := fs.String("log", "", "eval-reject: failed dev-task replies (orchestrator eval -log)")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	// Not accept any kind: only the merge script's own events belong here; others come from harvest or run.
	switch *kind {
	case factory.SigAutoMerge, factory.SigWatchRevert, factory.SigEvalReject:
	default:
		return 0, fmt.Errorf("kind must be %s, %s or %s", factory.SigAutoMerge, factory.SigWatchRevert, factory.SigEvalReject)
	}
	if *ref == "" {
		return 0, fmt.Errorf("-ref required")
	}
	paths, err := readLines(in)
	if err != nil {
		return 0, err
	}
	id := *ref + "#" + *kind
	msg := ""
	if *kind == factory.SigEvalReject {
		if *sha == "" || *text == "" {
			return 0, fmt.Errorf("eval-reject needs -sha and -text")
		}
		// Not one per PR: each pushed SHA gets its own verdict.
		id += "#" + *sha
		if msg, err = rejectText(*text, *logPath); err != nil {
			return 0, err
		}
	}
	l := book()
	seen, err := l.IDs()
	if err != nil {
		return 0, err
	}
	if seen[id] {
		return 0, nil
	}
	return 0, l.Append(ledger.Signal{ID: id, Time: time.Now(), Source: ledger.SourceHarness,
		Kind: *kind, Ref: *ref, Text: msg, Paths: paths})
}

func rejectText(reason, logPath string) (string, error) {
	var b strings.Builder
	b.WriteString(reason)
	if logPath == "" {
		return b.String(), nil
	}
	f, err := os.Open(logPath)
	if os.IsNotExist(err) {
		return b.String(), nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for {
		var l eval.Log
		if err := dec.Decode(&l); err == io.EOF {
			break
		} else if err != nil {
			return "", fmt.Errorf("%s: %w", logPath, err)
		}
		// Not trust the file blindly: a held-out reply here would leak the held-out set to the proposer.
		if strings.HasPrefix(l.Task, factory.HoldoutPrefix) {
			continue
		}
		fmt.Fprintf(&b, "\ndev task %s (%s, want %s) replied: %s", l.Task, l.Agent, l.Want, l.Reply)
	}
	return b.String(), nil
}

func writeJSONL[T any](path string, xs []T) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	for _, x := range xs {
		if err := enc.Encode(x); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

func dial(ctx context.Context) (*kagent.Client, error) {
	return kagent.Dial(ctx, env("KAGENT_MCP_URL", "http://127.0.0.1:8083/mcp"),
		env("KAGENT_USER", "admin@kagent.dev"), env("KAGENT_NAMESPACE", "kagent"))
}

func readLines(in io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		if p := strings.TrimSpace(sc.Text()); p != "" {
			out = append(out, p)
		}
	}
	return out, sc.Err()
}

func set(csv string) map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Split(csv, ",") {
		if s = strings.TrimSpace(s); s != "" {
			m[s] = true
		}
	}
	return m
}

func evalCmd(args []string) (int, error) {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	dir := fs.String("tasks", "eval/tasks", "task directory")
	holdout := fs.String("holdout", "", "held-out task directory, outside the repo (ids get holdout/)")
	logPath := fs.String("log", "", "write failed dev-task replies here as JSONL (never held-out ones)")
	timeout := fs.Duration("timeout", time.Hour, "whole eval")
	repeat := fs.Int("n", 1, "runs per task; a task passes on a majority (odd)")
	check := fs.Bool("check", false, "only check that every prompt changed from <base> to <head> has a task")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	tasks, err := eval.Load(os.DirFS(*dir))
	if err != nil {
		return 0, err
	}
	if len(tasks) == 0 {
		return 0, fmt.Errorf("no tasks in %s", *dir)
	}
	if *holdout != "" {
		h, err := eval.Load(os.DirFS(*holdout))
		if err != nil {
			// Not the error text: it names the file, and the last stderr line becomes the PR's eval status.
			return 0, fmt.Errorf("held-out task set does not load; run orchestrator eval -check -tasks %s prompts prompts to see why", *holdout)
		}
		tasks = append(tasks, eval.Holdout(h)...)
	}
	if *check {
		if fs.NArg() != 2 {
			return 0, fmt.Errorf("-check needs <base prompts dir> <head prompts dir>")
		}
		u, err := eval.Uncovered(tasks, os.DirFS(fs.Arg(0)), os.DirFS(fs.Arg(1)))
		if err != nil {
			return 0, err
		}
		if len(u) > 0 {
			// Not run it: with no task on the agent the score cannot drop, so Gate would auto-merge it unseen.
			return 0, fmt.Errorf("no eval task covers %s: needs a human merge", strings.Join(u, ", "))
		}
		return 0, nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	c, err := dial(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	res, err := eval.Run(ctx, c, tasks, *repeat)
	if err != nil {
		return 0, err
	}
	if *logPath != "" {
		if err := writeJSONL(*logPath, res.Logs); err != nil {
			return 0, err
		}
	}
	return 0, printJSON(res)
}
