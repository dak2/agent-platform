package ci

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestGitHub(t *testing.T) {
	sha := strings.Repeat("a", 40)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/o/r/branches/feat/x", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no auth", http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"commit":{"sha":%q}}`, sha)
	})
	mux.HandleFunc("GET /repos/o/r/compare/{spec}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"files":[{"filename":"a.go"},{"filename":"b.yml","previous_filename":".github/workflows/ci.yml"}]}`)
	})
	mux.HandleFunc("GET /repos/o/r/commits/{sha}/check-runs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("filter") != "latest" {
			t.Errorf("filter = %q", r.URL.Query().Get("filter"))
		}
		fmt.Fprint(w, `{"check_runs":[{"id":7,"name":"test","status":"completed","conclusion":"failure"}]}`)
	})
	mux.HandleFunc("GET /repos/o/r/actions/jobs/7/logs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/signed/log", http.StatusFound)
	})
	mux.HandleFunc("GET /signed/log", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "2026-12-06T12:00:00.1234567Z --- FAIL: TestX\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	g := &GitHub{Base: srv.URL, Token: "tok", Repo: "o/r"}
	ctx := context.Background()

	if h, err := g.Head(ctx, "feat/x"); err != nil || h != sha {
		t.Errorf("Head: %q %v", h, err)
	}
	if c, err := g.Changed(ctx, "main", sha); err != nil || !slices.Equal(c, []string{"a.go", "b.yml", ".github/workflows/ci.yml"}) {
		t.Errorf("Changed: %v %v", c, err)
	}
	cs, err := g.Checks(ctx, sha)
	if err != nil || len(cs) != 1 || cs[0].ID != 7 || cs[0].Conclusion != "failure" {
		t.Errorf("Checks: %+v %v", cs, err)
	}
	if l, err := g.Log(ctx, 7); err != nil || Excerpt(l, 10, 100) != "--- FAIL: TestX" {
		t.Errorf("Log: %q %v", l, err)
	}
	if _, err := g.Head(ctx, "missing"); err == nil {
		t.Error("Head on 404: no error")
	}
}

func TestExcerpt(t *testing.T) {
	log := "a\nb\r\nc\nd\n"
	if got := Excerpt(log, 2, 100); got != "c\nd" {
		t.Errorf("lines: %q", got)
	}
	if got := Excerpt(log, 10, 3); got != "c\nd" {
		t.Errorf("bytes: %q", got)
	}
}
