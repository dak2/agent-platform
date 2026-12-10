package ledger

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type Signal struct {
	ID     string    `json:"id,omitempty"`
	Time   time.Time `json:"time"`
	Source string    `json:"source"`
	Kind   string    `json:"kind"`
	Ref    string    `json:"ref"`
	Agent  string    `json:"agent,omitempty"`
	Step   string    `json:"step,omitempty"`
	Author string    `json:"author,omitempty"`
	Text   string    `json:"text,omitempty"`
	Paths  []string  `json:"paths,omitempty"`
	// Not reuse Text: proposals and merges are matched by cluster id, not by wording.
	Cluster string `json:"cluster,omitempty"`
	// Not the id alone: ids drift as old signals leave the window, so proposals are also matched by terms.
	Terms []string `json:"terms,omitempty"`
}

const (
	SourceLoop    = "loop"
	SourceGitHub  = "github"
	SourceHarness = "harness"
)

// Not a database: one JSONL file is greppable, ships to Loki as-is, and diffs in a PR.
type Ledger struct{ Path string }

func DefaultPath() string {
	if p := os.Getenv("FACTORY_LEDGER"); p != "" {
		return p
	}
	return filepath.Join(StateDir(), "ledger.jsonl")
}

func StateDir() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "agent-platform")
}

func (l Ledger) Append(sigs ...Signal) error {
	if len(sigs) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(l.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	for _, s := range sigs {
		if err := enc.Encode(s); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

func (l Ledger) Since(t time.Time) ([]Signal, error) {
	f, err := os.Open(l.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Signal
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var s Signal
		// Not fail the whole read: one torn line from a crash must not stop the loop.
		if json.Unmarshal(sc.Bytes(), &s) != nil {
			continue
		}
		if !s.Time.Before(t) {
			out = append(out, s)
		}
	}
	return out, sc.Err()
}

func (l Ledger) IDs() (map[string]bool, error) {
	all, err := l.Since(time.Time{})
	ids := map[string]bool{}
	for _, s := range all {
		if s.ID != "" {
			ids[s.ID] = true
		}
	}
	return ids, err
}
