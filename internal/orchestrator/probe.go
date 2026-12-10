package orchestrator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
)

type ProbeResult struct {
	Agent     string `json:"agent"`
	SessionID string `json:"session_id,omitempty"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Got       string `json:"got,omitempty"`
}

const protocolProbe = `Health check from the orchestrator. Do not use any tools and do not change anything.
End your reply with exactly one JSON line: {"verdict":"approve","findings":[]}`

// Not scripts/check.sh: claude's sandbox has no clone of this repo before it gets GitHub access (Phase 4).
// Not a self-reported true/false: a model can claim it ran a command; only a run prints the nonce's SHA-256.
const sandboxProbe = `Health check from the orchestrator. In your sandbox, run exactly:
  go version
  mkdir -p /tmp/probe && cd /tmp/probe && cat > main.go <<'GO'
package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	home, _ := os.UserHomeDir()
	if err := os.WriteFile(filepath.Join(home, ".probe"), []byte(os.Args[1]), 0o600); err != nil {
		fmt.Println("home:", err)
		os.Exit(1)
	}
	fmt.Printf("%x\n", sha256.Sum256([]byte(os.Args[1])))
}
GO
  go run main.go NONCE
Do not change anything else. End your reply with exactly one JSON line:
{"go":"<output of go version>","out":"<last line go run printed>"}`

type sandboxReport struct {
	Go  string `json:"go"`
	Out string `json:"out"`
}

func Probe(ctx context.Context, inv Invoker, agents []string, sandbox bool) []ProbeResult {
	out := make([]ProbeResult, 0, len(agents))
	for _, a := range agents {
		r := ProbeResult{Agent: a}
		msg, nonce := protocolProbe, newNonce()
		if sandbox {
			msg = strings.Replace(sandboxProbe, "NONCE", nonce, 1)
		}
		rep, err := inv.Invoke(ctx, a, "", msg)
		if err != nil {
			r.Error = err.Error()
			out = append(out, r)
			continue
		}
		r.SessionID = rep.SessionID
		r.Got = lastLine(rep.Text)
		var s sandboxReport
		switch {
		case sandbox && !lastJSONLine(rep.Text, &s):
			r.Error = "reply does not end with the expected JSON line"
		case sandbox:
			sum := sha256.Sum256([]byte(nonce))
			switch {
			case !strings.HasPrefix(strings.TrimPrefix(s.Go, "go version "), "go1."):
				r.Error = "no Go toolchain in the sandbox"
			case strings.TrimSpace(s.Out) != hex.EncodeToString(sum[:]):
				r.Error = "go run did not print the nonce's hash: no exec in /tmp, no writable $HOME, or no command was run"
			default:
				r.OK = true
			}
		default:
			ev, _ := reviewEvent(rep.Text)
			r.OK = ev == factory.EvApproved
			if !r.OK {
				r.Error = "reply does not end with the expected JSON line"
			}
		}
		out = append(out, r)
	}
	return out
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func newNonce() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
