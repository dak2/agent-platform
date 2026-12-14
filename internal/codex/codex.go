// Not in kagent: its codex Harness takes only an API key, and the ChatGPT plan needs Codex's own login.
// https://learn.chatgpt.com/docs/auth/ci-cd-auth
package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dak2/agent-platform/internal/kagent"
)

type Runner struct {
	Bin  string
	Home string
	Work string
	// Not a URL with the token in it: git would store it in .git/config, which the sandbox can read.
	Remote string
	Base   string
	Token  string
	Go     string
	Name   string
	Email  string
	// Held-out eval tasks on the host; denied so codex cannot fit a harness fix to them.
	Holdout string
}

const (
	profile    = "factory"
	threadFile = "thread"
)

type commitKey struct{}

// Not a field of the reply: the model writes the reply, so it must not decide which turn may push.
func AllowCommit(ctx context.Context) context.Context {
	return context.WithValue(ctx, commitKey{}, true)
}

func CommitAllowed(ctx context.Context) bool { return ctx.Value(commitKey{}) == true }

// Not :workspace alone: commands could read CODEX_HOME/auth.json and the network.
// Not the cache in the clone: gofmt and the YAML/JSON checks in scripts/check.sh would scan the modules.
// https://learn.chatgpt.com/docs/permissions
func profileTOML(home, cache, holdout string) string {
	deny := ""
	if holdout != "" {
		deny = fmt.Sprintf("%q = \"deny\"\n", holdout)
	}
	return fmt.Sprintf(`forced_login_method = "chatgpt"
approval_policy = "never"
default_permissions = "factory"

[permissions.factory]
extends = ":workspace"

[permissions.factory.filesystem]
%q = "deny"
%q = "write"
%s
[permissions.factory.network]
enabled = false
`, home, cache, deny)
}

func (r *Runner) writeProfile(cache string) error {
	return os.WriteFile(filepath.Join(r.Home, profile+".config.toml"), []byte(profileTOML(r.Home, cache, r.Holdout)), 0o600)
}

func (r *Runner) Invoke(ctx context.Context, agent, session, msg string) (kagent.Reply, error) {
	if agent != "codex" {
		return kagent.Reply{}, fmt.Errorf("codex runner got agent %q", agent)
	}
	// Not concurrent runs: two processes refreshing one auth.json rotate each other's token away.
	unlock, err := lock(ctx, filepath.Join(r.Home, "factory.lock"))
	if err != nil {
		return kagent.Reply{}, err
	}
	defer unlock()

	var dir, thread string
	if session == "" {
		if session, err = newID(); err != nil {
			return kagent.Reply{}, err
		}
		dir = filepath.Join(r.Work, session)
		if err := r.writeProfile(filepath.Join(dir, "cache")); err != nil {
			return kagent.Reply{}, err
		}
		if err := r.prepare(ctx, dir, "feat/codex-"+session); err != nil {
			return kagent.Reply{}, err
		}
		if b, err := os.ReadFile(filepath.Join(dir, "repo", "prompts", "codex.md")); err == nil {
			msg = string(b) + "\n---\n\n" + msg
		}
	} else {
		dir = filepath.Join(r.Work, filepath.Base(session))
		b, err := os.ReadFile(filepath.Join(dir, threadFile))
		if err != nil {
			return kagent.Reply{}, fmt.Errorf("session %s: %w", session, err)
		}
		thread = strings.TrimSpace(string(b))
		if err := r.writeProfile(filepath.Join(dir, "cache")); err != nil {
			return kagent.Reply{}, err
		}
	}
	repo := filepath.Join(dir, "repo")

	text, newThread, err := r.exec(ctx, repo, thread, msg)
	if err != nil {
		return kagent.Reply{}, err
	}
	if thread == "" {
		if err := os.WriteFile(filepath.Join(dir, threadFile), []byte(newThread), 0o600); err != nil {
			return kagent.Reply{}, err
		}
	}
	text, err = r.finish(ctx, repo, text)
	return kagent.Reply{SessionID: session, Text: text}, err
}

func (r *Runner) prepare(ctx context.Context, dir, branch string) error {
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := r.git(ctx, dir, "clone", "--quiet", "--no-tags", r.Remote, repo); err != nil {
		return err
	}
	if _, err := r.git(ctx, repo, "checkout", "--quiet", "-b", branch, "origin/"+r.Base); err != nil {
		return err
	}
	if r.Go == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(repo, "go.mod")); err != nil {
		return nil
	}
	// Not inside the sandbox: it has no network, so modules come down here first.
	cmd := exec.CommandContext(ctx, r.Go, "mod", "download")
	cmd.Dir, cmd.Env = repo, append(goEnv(dir), "GOPROXY=https://proxy.golang.org,direct")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go mod download: %v: %s", err, tail(out))
	}
	return nil
}

func goEnv(dir string) []string {
	c := filepath.Join(dir, "cache")
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
		"GOMODCACHE=" + filepath.Join(c, "mod"), "GOCACHE=" + filepath.Join(c, "build"),
		"GOFLAGS=-modcacherw",
	}
}

func (r *Runner) exec(ctx context.Context, repo, thread, msg string) (text, threadID string, err error) {
	args := []string{"exec", "-p", profile}
	if thread != "" {
		args = append(args, "resume", thread)
	}
	args = append(args, "--json", "-")
	cmd := exec.CommandContext(ctx, r.Bin, args...)
	// Not os.Environ(): Codex passes its environment to the commands it runs, and the host's holds GitHub tokens.
	cmd.Dir = repo
	cmd.Env = append(goEnv(filepath.Dir(repo)), "CODEX_HOME="+r.Home, "GOPROXY=off", "LANG=C.UTF-8")
	cmd.Stdin = strings.NewReader(msg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	text, threadID, failed := parseEvents(out)
	switch {
	case failed != "":
		return "", "", fmt.Errorf("codex: %s", failed)
	case err != nil:
		return "", "", fmt.Errorf("codex: %v: %s", err, tail(stderr.Bytes()))
	case thread == "" && threadID == "":
		return "", "", errors.New("codex: no thread id")
	}
	return text, threadID, nil
}

// Not -o: the JSONL stream also carries the thread id that fix rounds resume.
// https://learn.chatgpt.com/docs/non-interactive-mode
func parseEvents(out []byte) (text, thread, failed string) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var e struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Item     struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		switch e.Type {
		case "thread.started":
			thread = e.ThreadID
		case "item.completed":
			if e.Item.Type == "agent_message" {
				text = e.Item.Text
			}
		case "turn.failed":
			failed = e.Error.Message
		}
	}
	return text, thread, failed
}

type commitLine struct {
	Commit *string `json:"commit"`
}

func (r *Runner) finish(ctx context.Context, repo, text string) (string, error) {
	secrets := r.secrets()
	if leaked(text, secrets) {
		return "", errors.New("codex reply contains a credential")
	}
	status, err := r.git(ctx, repo, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	var c commitLine
	last := lastLine(text)
	if json.Unmarshal([]byte(last), &c) != nil || c.Commit == nil {
		if strings.TrimSpace(status) != "" {
			return "", errors.New("codex left edits without a commit line")
		}
		return text, nil
	}
	// Not commit on the PR-text turn: open-pr must name the reviewed SHA, so only implement and fix may push.
	if !CommitAllowed(ctx) {
		return "", errors.New("codex asked for a commit outside implement or fix")
	}
	m := strings.TrimSpace(*c.Commit)
	if m == "" {
		return "", errors.New("codex gave an empty commit message")
	}
	if strings.TrimSpace(status) == "" {
		return "", errors.New("codex asked for a commit but changed nothing")
	}
	if _, err := r.git(ctx, repo, "add", "-A"); err != nil {
		return "", err
	}
	diff, err := r.git(ctx, repo, "diff", "--cached", "--binary")
	if err != nil {
		return "", err
	}
	// Not trust the sandbox alone: a credential that reached the diff would be pushed to GitHub.
	if leaked(diff, secrets) {
		return "", errors.New("codex's diff contains a credential")
	}
	if _, err := r.git(ctx, repo, "-c", "user.name="+r.Name, "-c", "user.email="+r.Email, "commit", "--quiet", "--no-verify", "-m", m); err != nil {
		return "", err
	}
	branch, err := r.git(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	branch = strings.TrimSpace(branch)
	// Not --force: a fix round adds commits; rewriting a pushed branch would hide what CI saw.
	if _, err := r.git(ctx, repo, "push", "--quiet", "origin", "HEAD:refs/heads/"+branch); err != nil {
		return "", err
	}
	sha, err := r.git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	report, _ := json.Marshal(map[string]string{"branch": branch, "sha": strings.TrimSpace(sha)})
	body := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), last))
	// Not drop the message: it is codex's account of why, and reviewers read this report.
	return body + "\n\nCommit message:\n" + m + "\n" + string(report), nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Trim(strings.TrimSpace(lines[len(lines)-1]), "`")
}

func (r *Runner) git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if r.Token != "" {
		// Not on the command line or in .git/config: both are readable by other processes or the sandbox.
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + r.Token))
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, tail(stderr.Bytes()))
	}
	return string(out), nil
}

func (r *Runner) secrets() []string {
	out := []string{}
	if r.Token != "" {
		out = append(out, r.Token)
	}
	b, err := os.ReadFile(filepath.Join(r.Home, "auth.json"))
	if err != nil {
		return out
	}
	var a struct {
		APIKey *string           `json:"OPENAI_API_KEY"`
		Tokens map[string]string `json:"tokens"`
	}
	if json.Unmarshal(b, &a) != nil {
		return out
	}
	if a.APIKey != nil {
		out = append(out, *a.APIKey)
	}
	for k, v := range a.Tokens {
		// Not account_id: it is an identifier, not a credential, and could appear in docs.
		if k != "account_id" {
			out = append(out, v)
		}
	}
	return out
}

func leaked(s string, secrets []string) bool {
	for _, x := range secrets {
		// Not short values: a few characters would match ordinary text.
		if len(x) >= 16 && strings.Contains(s, x) {
			return true
		}
	}
	return false
}

// Not a blocking flock: a run that waits behind another must still stop at its own timeout.
func lock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("waiting for %s: %w", path, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func newID() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b), nil
}

func tail(b []byte) string {
	const n = 2000
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}

func (r *Runner) Check(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, r.Bin, "login", "status")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "CODEX_HOME=" + r.Home}
	out, err := cmd.CombinedOutput()
	// Not the exit code alone: an API key login also succeeds, and it bills per token.
	if err != nil || !strings.Contains(string(out), "ChatGPT") {
		return fmt.Errorf("codex is not signed in with ChatGPT (%s); run: CODEX_HOME=%s codex login --device-auth", tail(out), r.Home)
	}
	// Not while a run is live: the run's profile names its own cache directory.
	unlock, err := lock(ctx, filepath.Join(r.Home, "factory.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	dir, err := os.MkdirTemp(r.Work, "check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ws, cache := filepath.Join(dir, "repo"), filepath.Join(dir, "cache")
	for _, d := range []string{ws, cache} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return err
		}
	}
	if err := r.writeProfile(cache); err != nil {
		return err
	}
	// Not trust the profile text: an older codex may ignore [permissions] and run commands unconfined.
	checks := []struct {
		script string
		allow  bool
		what   string
	}{
		{`echo ok > f`, true, "write in the workspace"},
		{`echo ok > ../cache/f`, true, "write in the Go cache"},
		{`cat "$CODEX_HOME/auth.json"`, false, "read auth.json"},
		{`exec 3<>/dev/tcp/1.1.1.1/443`, false, "open a network connection"},
	}
	if r.Holdout != "" {
		checks = append(checks, struct {
			script string
			allow  bool
			what   string
		}{fmt.Sprintf("ls %q", r.Holdout), false, "list held-out eval tasks"})
	}
	for _, c := range checks {
		// Not -C: codex 0.171 (nixpkgs 26.11) rejects it together with -p.
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		cmd := exec.CommandContext(pctx, r.Bin, "sandbox", "-p", profile, "--", "bash", "-c", c.script)
		cmd.Dir = ws
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "CODEX_HOME=" + r.Home}
		out, err := cmd.CombinedOutput()
		perr := pctx.Err()
		cancel()
		// Not count a timeout as denied: a hung connect means the network was reachable enough to try.
		if perr != nil {
			return fmt.Errorf("codex sandbox: %s: no answer within 30s, so it is not verified", c.what)
		}
		if (err == nil) != c.allow {
			return fmt.Errorf("codex sandbox: %s: allowed=%v, want %v: %s", c.what, err == nil, c.allow, tail(out))
		}
	}
	return nil
}
