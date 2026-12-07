package intake

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"

	"github.com/dak2/agent-platform/internal/factory"
)

// Not hand-written cases: spec/ (Lean) generates these and proves P7 on the same function.
func TestSpecIntake(t *testing.T) {
	type vec struct {
		Source string   `json:"source"`
		User   string   `json:"user"`
		Owners []string `json:"owners"`
		Kind   string   `json:"kind"`
		Action string   `json:"action"`
	}
	f, err := os.Open("../../spec/vectors/intake.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var v vec
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		n++
		got := Decide(Source(v.Source), v.User, v.Owners, factory.Kind(v.Kind))
		if string(got) != v.Action {
			t.Errorf("%+v: got %s", v, got)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no vectors")
	}
}
