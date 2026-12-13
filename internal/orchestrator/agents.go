package orchestrator

import (
	"context"
	"errors"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/kagent"
)

// Not codex in kagent: kagent 1.0.1's codex Harness takes only an API key, so codex runs on the host.
type Agents struct {
	Kagent Invoker
	Codex  Invoker
}

func (a Agents) Invoke(ctx context.Context, agent, sessionID, message string) (kagent.Reply, error) {
	if agent == string(factory.Codex) {
		if a.Codex == nil {
			return kagent.Reply{}, errors.New("codex runner not configured")
		}
		return a.Codex.Invoke(ctx, agent, sessionID, message)
	}
	if a.Kagent == nil {
		return kagent.Reply{}, errors.New("kagent not configured")
	}
	return a.Kagent.Invoke(ctx, agent, sessionID, message)
}
