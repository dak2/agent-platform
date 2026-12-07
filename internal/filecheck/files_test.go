package filecheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Not a filesystem walk: untracked scratch files must not fail CI, and git knows what is committed.
func tracked(t *testing.T, patterns ...string) []string {
	t.Helper()
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skip("not a git checkout")
	}
	dir := strings.TrimSpace(string(root))
	out, err := exec.Command("git", append([]string{"-C", dir, "ls-files", "-z", "--"}, patterns...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if f != "" {
			files = append(files, filepath.Join(dir, f))
		}
	}
	return files
}

func TestYAMLParses(t *testing.T) {
	files := tracked(t, "*.yaml", "*.yml")
	if len(files) == 0 {
		t.Fatal("no YAML files found")
	}
	for _, f := range files {
		b := mustRead(t, f)
		d := yaml.NewDecoder(bytes.NewReader(b))
		for {
			var v any
			err := d.Decode(&v)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Errorf("%s: %v", f, err)
				break
			}
		}
	}
}

func TestJSONParses(t *testing.T) {
	for _, f := range tracked(t, "*.json") {
		if !json.Valid(mustRead(t, f)) {
			t.Errorf("%s: invalid JSON", f)
		}
	}
}

func mustRead(t *testing.T, f string) []byte {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
