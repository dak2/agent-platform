package main

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/dak2/agent-platform/internal/ledger"
)

// Not a lock in the cluster: every writer of the agent-prompts ConfigMap runs on this host.
func lockPrompts(how int) (unlock func(), err error) {
	p := filepath.Join(ledger.StateDir(), "prompts.lock")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
