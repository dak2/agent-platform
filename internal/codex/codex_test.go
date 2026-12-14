package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const refresh = "rt-secret-refresh-token-0123456789"

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func setup(t *testing.T) (*Runner, string) {
	t.Helper()
	root := t.TempDir()
	src, remote := filepath.Join(root, "src"), filepath.Join(root, "remote.git")
	git(t, root, "init", "-q", "-b", "main", src)
	os.MkdirAll(filepath.Join(src, "prompts"), 0o755)
	os.WriteFile(filepath.Join(src, "prompts", "codex.md"), []byte("You are codex."), 0o644)
	git(t, src, "add", "-A")
	git(t, src, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	git(t, root, "clone", "-q", "--bare", src, remote)
	home := filepath.Join(root, "home")
	os.MkdirAll(home, 0o700)
	auth := `{"OPENAI_API_KEY":null,"tokens":{"id_token":"x","access_token":"at-secret-access-token-0123456789","refresh_token":"` + refresh + `","account_id":"acct"}}`
	os.WriteFile(filepath.Join(home, "auth.json"), []byte(auth), 0o600)
	bin, _ := filepath.Abs("testdata/codex")
	return &Runner{Bin: bin, Home: home, Work: filepath.Join(root, "work"), Remote: remote, Base: "main",
		Token: "github_pat_secret_0123456789", Name: "codex", Email: "codex@factory.invalid"}, remote
}

func plan(t *testing.T, r *Runner, p string) {
	t.Helper()
	os.WriteFile(filepath.Join(r.Home, "plan"), []byte(p), 0o600)
}

func read(t *testing.T, r *Runner, name string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(r.Home, name))
	return string(b)
}

func report(t *testing.T, text string) (branch, sha string) {
	t.Helper()
	lines := strings.Split(text, "\n")
	var p struct{ Branch, SHA string }
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &p); err != nil {
		t.Fatalf("no push report in %q", text)
	}
	return p.Branch, p.SHA
}

func TestBuildRounds(t *testing.T) {
	r, remote := setup(t)
	ctx := AllowCommit(context.Background())

	plan(t, r, "edit")
	rep, err := r.Invoke(ctx, "codex", "", "implement it")
	if err != nil {
		t.Fatal(err)
	}
	branch, sha := report(t, rep.Text)
	if !strings.HasPrefix(branch, "feat/codex-") || git(t, remote, "rev-parse", branch) != sha {
		t.Fatalf("push: %s %s", branch, sha)
	}
	if !strings.HasPrefix(rep.Text, "Done.") || !strings.Contains(rep.Text, "Commit message:\nAdd made.txt\n\nWhy: test") {
		t.Errorf("summary or commit message lost: %q", rep.Text)
	}
	if in := read(t, r, "stdin"); !strings.HasPrefix(in, "You are codex.") || !strings.HasSuffix(in, "implement it") {
		t.Errorf("first prompt: %q", in)
	}
	if git(t, remote, "log", "-1", "--format=%an %s%n%b", branch) != "codex Add made.txt\nWhy: test" {
		t.Errorf("commit: %s", git(t, remote, "log", "-1", "--format=%an %s%n%b", branch))
	}
	env := read(t, r, "env")
	for _, bad := range []string{r.Token, "GITHUB_", "OPENAI_API_KEY"} {
		if strings.Contains(env, bad) {
			t.Errorf("codex env has %q", bad)
		}
	}
	if !strings.Contains(env, "GOPROXY=off") || !strings.Contains(env, "CODEX_HOME="+r.Home) {
		t.Errorf("codex env: %s", env)
	}
	cfg := read(t, r, "factory.config.toml")
	cache := filepath.Join(r.Work, rep.SessionID, "cache")
	if !strings.Contains(cfg, `forced_login_method = "chatgpt"`) || !strings.Contains(cfg, `"`+r.Home+`" = "deny"`) ||
		!strings.Contains(cfg, `"`+cache+`" = "write"`) || !strings.Contains(cfg, "enabled = false") {
		t.Errorf("profile: %s", cfg)
	}
	if !strings.Contains(env, "GOMODCACHE="+filepath.Join(cache, "mod")) {
		t.Errorf("Go cache must sit beside the clone, not in it: %s", env)
	}

	plan(t, r, "edit")
	rep2, err := r.Invoke(ctx, "codex", rep.SessionID, "fix it")
	if err != nil {
		t.Fatal(err)
	}
	b2, sha2 := report(t, rep2.Text)
	if b2 != branch || git(t, remote, "rev-parse", sha2+"^") != sha {
		t.Errorf("fix round must add a commit on %s: %s", branch, sha2)
	}
	if args := strings.Split(strings.TrimSpace(read(t, r, "args")), "\n"); args[1] != "exec -p factory resume t-1 --json -" {
		t.Errorf("resume args: %q", args)
	}
	if read(t, r, "stdin") != "fix it" {
		t.Errorf("resume prompt: %q", read(t, r, "stdin"))
	}

	plan(t, r, "pr")
	rep3, err := r.Invoke(context.Background(), "codex", rep.SessionID, "write the PR")
	if err != nil || !strings.Contains(rep3.Text, `"title":"Add made"`) {
		t.Errorf("pr text: %q %v", rep3.Text, err)
	}

	plan(t, r, "edit")
	if _, err := r.Invoke(context.Background(), "codex", rep.SessionID, "write the PR"); err == nil || !strings.Contains(err.Error(), "outside implement or fix") {
		t.Errorf("commit on the PR-text turn: %v", err)
	}
	if git(t, remote, "rev-parse", branch) != sha2 {
		t.Error("PR-text turn pushed")
	}
}

func TestRefusals(t *testing.T) {
	for _, c := range []struct{ plan, want string }{
		{"leak", "credential"},
		{"dirty", "without a commit line"},
		{"fail", "usage limit reached"},
	} {
		t.Run(c.plan, func(t *testing.T) {
			r, remote := setup(t)
			plan(t, r, c.plan)
			_, err := r.Invoke(AllowCommit(context.Background()), "codex", "", "go")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if refs := git(t, remote, "for-each-ref", "refs/heads/feat"); refs != "" {
				t.Errorf("pushed after refusal: %s", refs)
			}
		})
	}
	r, _ := setup(t)
	if _, err := r.Invoke(context.Background(), "claude", "", "go"); err == nil {
		t.Error("runner accepted another agent")
	}
}

func TestLockStopsAtContext(t *testing.T) {
	p := filepath.Join(t.TempDir(), "l")
	unlock, err := lock(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := lock(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("second lock: %v", err)
	}
}

func TestLeaked(t *testing.T) {
	s := []string{refresh, "short"}
	if !leaked("x "+refresh+" y", s) || leaked("a short word", s) || leaked("nothing", s) {
		t.Error("leaked")
	}
}

func TestProfileDeniesHoldout(t *testing.T) {
	if p := profileTOML("/h", "/c", "/cfg/eval-holdout"); !strings.Contains(p, `"/cfg/eval-holdout" = "deny"`) {
		t.Fatalf("holdout not denied:\n%s", p)
	}
	if p := profileTOML("/h", "/c", ""); strings.Count(p, `"deny"`) != 1 {
		t.Fatalf("empty holdout added a deny:\n%s", p)
	}
}
