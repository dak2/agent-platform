package ci

import (
	"context"
	"encoding/json"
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
		if r.Header.Get("Accept") == "application/vnd.github.diff" {
			fmt.Fprint(w, "diff --git a/a.go b/a.go\n")
			return
		}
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
	if d, err := g.Diff(ctx, "main", sha); err != nil || d != "diff --git a/a.go b/a.go\n" {
		t.Errorf("Diff: %q %v", d, err)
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

func TestOpenPR(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/o/r/pulls", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in["head"] != "feat/x" || in["base"] != "main" || in["title"] != "T" || in["body"] != "B" {
			http.Error(w, `{"message":"Validation Failed"}`, http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"html_url":"https://github.com/o/r/pull/9","number":9,"head":{"sha":"abc"}}`)
	})
	closed := false
	mux.HandleFunc("PATCH /repos/o/r/pulls/9", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		closed = json.NewDecoder(r.Body).Decode(&in) == nil && in["state"] == "closed"
		fmt.Fprint(w, `{}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	g := &GitHub{Base: srv.URL, Token: "tok", Repo: "o/r"}
	if pr, err := g.OpenPR(context.Background(), "feat/x", "main", "T", "B"); err != nil || pr != (PR{URL: "https://github.com/o/r/pull/9", Number: 9, SHA: "abc"}) {
		t.Errorf("OpenPR: %+v %v", pr, err)
	}
	if err := g.ClosePR(context.Background(), 9); err != nil || !closed {
		t.Errorf("ClosePR: %v closed=%v", err, closed)
	}
	_, err := g.OpenPR(context.Background(), "feat/y", "main", "T", "B")
	if err == nil || !strings.Contains(err.Error(), "Validation Failed") {
		t.Errorf("422: %v", err)
	}
}
