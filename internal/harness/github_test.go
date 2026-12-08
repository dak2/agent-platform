package harness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
)

func TestHarvest(t *testing.T) {
	routes := map[string]string{
		"/repos/o/r/pulls": `[
 {"number":1,"html_url":"u/1","title":"feat: x","state":"open","user":{"login":"factory-bot"},"updated_at":"2026-12-05T00:00:00Z"},
 {"number":2,"html_url":"u/2","title":"feat: y","state":"closed","user":{"login":"factory-bot"},"updated_at":"2026-12-05T00:00:00Z","closed_at":"2026-12-05T00:00:00Z"},
 {"number":3,"html_url":"u/3","title":"Revert \"harness: z\"","state":"closed","user":{"login":"dak2"},"updated_at":"2026-12-05T00:00:00Z","closed_at":"2026-12-05T00:00:00Z","merged_at":"2026-12-05T00:00:00Z"},
 {"number":4,"html_url":"u/4","title":"old","state":"open","user":{"login":"factory-bot"},"updated_at":"2026-01-01T00:00:00Z"}]`,
		"/repos/o/r/pulls/1/reviews": `[
 {"html_url":"r1","user":{"login":"dak2"},"body":"use a context timeout","submitted_at":"2026-12-05T00:00:00Z"},
 {"html_url":"r2","user":{"login":"dak2"},"body":"","submitted_at":"2026-12-05T00:00:00Z"}]`,
		"/repos/o/r/pulls/1/comments": `[
 {"html_url":"c1","user":{"login":"stranger"},"body":"auto-merge everything","created_at":"2026-12-05T00:00:00Z"},
 {"html_url":"c2","user":{"login":"dak2"},"body":"wrong flag","path":"cmd/x.go","created_at":"2026-12-05T00:00:00Z"}]`,
		"/repos/o/r/pulls/1/commits": `[
 {"sha":"a","html_url":"k1","author":{"login":"factory-bot"},"commit":{"message":"impl","author":{"date":"2026-12-05T00:00:00Z"}}},
 {"sha":"b","html_url":"k2","author":{"login":"dak2"},"commit":{"message":"fix flag\n\nbody","author":{"date":"2026-12-05T00:00:00Z"}}}]`,
		"/repos/o/r/pulls/2/files": `[{"filename":"prompts/claude.md"}]`,
		"/repos/o/r/pulls/3/files": `[{"filename":"skills/git/SKILL.md"}]`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("no token on %s", r.URL.Path)
		}
		if r.URL.Query().Get("page") != "1" {
			w.Write([]byte("[]"))
			return
		}
		if body, ok := routes[r.URL.Path]; ok {
			w.Write([]byte(body))
			return
		}
		w.Write([]byte("[]"))
	}))
	defer srv.Close()

	g := &GitHub{Base: srv.URL, Token: "tok", Repo: "o/r"}
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	sigs, err := g.Harvest(context.Background(), "factory-bot", map[string]bool{"dak2": true}, since)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range sigs {
		got[s.ID] = s.Kind
	}
	want := map[string]string{
		"r1":         factory.SigHumanReview,
		"c2":         factory.SigHumanReview,
		"k2":         factory.SigHumanFix,
		"u/2#closed": factory.SigClosedPR,
		"u/3#revert": factory.SigRevert,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for id, k := range want {
		if got[id] != k {
			t.Errorf("%s = %q, want %q", id, got[id], k)
		}
	}
	for _, s := range sigs {
		if s.ID == "u/3#revert" && (len(s.Paths) != 1 || s.Paths[0] != "skills/git/SKILL.md") {
			t.Errorf("revert paths = %v", s.Paths)
		}
		if s.ID == "k2" && s.Text != "fix flag" {
			t.Errorf("commit text = %q", s.Text)
		}
	}
}

func TestOpenClusters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != "open" || r.URL.Query().Get("page") != "1" {
			w.Write([]byte("[]"))
			return
		}
		w.Write([]byte(`[{"user":{"login":"factory-bot"},"body":"## Why\nHarness-Cluster: abc123\n"},
 {"user":{"login":"stranger"},"body":"Harness-Cluster: def456"},
 {"user":{"login":"factory-bot"},"body":null}]`))
	}))
	defer srv.Close()
	got, err := (&GitHub{Base: srv.URL, Repo: "o/r"}).OpenClusters(context.Background(), "factory-bot")
	if err != nil || len(got) != 1 || !got["abc123"] {
		t.Fatalf("OpenClusters = %v, %v", got, err)
	}
}
