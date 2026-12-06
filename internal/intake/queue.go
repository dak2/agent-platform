package intake

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/orchestrator"
)

type Job struct {
	Kind  factory.Kind
	Task  string
	Reply func(string)
}

type RunFunc func(ctx context.Context, k factory.Kind, task string) (orchestrator.Result, error)

// Not in-process Runner: exec keeps one code path (ledger, exit codes) shared with the CLI.
func Exec(bin string) RunFunc {
	return func(ctx context.Context, k factory.Kind, task string) (orchestrator.Result, error) {
		var out, errb bytes.Buffer
		// Not the task in argv: stdin cannot be mistaken for a flag.
		cmd := exec.CommandContext(ctx, bin, "run", "-kind", string(k))
		cmd.Stdin = strings.NewReader(task)
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		var ee *exec.ExitError
		// Not treat exit 2 as failure: it means escalated or human, with a JSON result.
		if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 2) {
			return orchestrator.Result{}, fmt.Errorf("%w: %s", err, tail(errb.String(), 500))
		}
		var r orchestrator.Result
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			return orchestrator.Result{}, fmt.Errorf("orchestrator output: %w", err)
		}
		return r, nil
	}
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

type Queue struct{ jobs chan Job }

func NewQueue(size int) *Queue { return &Queue{jobs: make(chan Job, size)} }

// Not block when full: the sender should hear "busy" now instead of hanging.
func (q *Queue) Submit(j Job) bool {
	select {
	case q.jobs <- j:
		return true
	default:
		return false
	}
}

// Not parallel workers: concurrent build loops would race on the same repo and GPU.
func (q *Queue) Work(ctx context.Context, run RunFunc) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-q.jobs:
			r, err := run(ctx, j.Kind, j.Task)
			if err != nil {
				j.Reply("Failed: " + err.Error())
				continue
			}
			j.Reply(Format(r))
		}
	}
}
