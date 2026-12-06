package ledger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppendSince(t *testing.T) {
	l := Ledger{Path: filepath.Join(t.TempDir(), "sub", "ledger.jsonl")}
	if got, err := l.Since(time.Time{}); err != nil || got != nil {
		t.Fatalf("missing file: %v %v", got, err)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := l.Append(Signal{ID: "a", Time: t0, Kind: "x"}, Signal{ID: "b", Time: t0.Add(time.Hour), Kind: "y"}); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(l.Path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{torn\n")
	f.Close()
	if err := l.Append(Signal{ID: "c", Time: t0.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got, err := l.Since(t0.Add(time.Hour))
	if err != nil || len(got) != 2 || got[0].ID != "b" || got[1].ID != "c" {
		t.Fatalf("Since = %+v, %v", got, err)
	}
	ids, err := l.IDs()
	if err != nil || len(ids) != 3 || !ids["a"] {
		t.Fatalf("IDs = %v, %v", ids, err)
	}
}
