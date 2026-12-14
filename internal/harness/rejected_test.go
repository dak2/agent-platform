package harness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/ledger"
)

func TestRejected(t *testing.T) {
	day := func(d int) time.Time { return time.Unix(int64(d)*86400, 0) }
	pr := func(n string) string { return "https://github.com/o/r/pull/" + n }
	sigs := []ledger.Signal{
		{Time: day(1), Kind: factory.SigProposal, Cluster: "c1", Text: "pr-opened " + pr("1")},
		{Time: day(2), Kind: factory.SigProposal, Cluster: "c1", Text: "pr-opened " + pr("2")},
		{Time: day(3), Kind: factory.SigProposal, Cluster: "c1", Text: "pr-opened " + pr("3")},
		{Time: day(3), Kind: factory.SigProposal, Cluster: "other", Text: "pr-opened " + pr("4")},
		{Time: day(4), Kind: factory.SigEvalReject, Ref: pr("1"), Text: "task regressed: canary/x"},
		{Time: day(4), Kind: factory.SigHumanReview, Ref: pr("1"), Author: "dak2", Text: "too broad"},
		{Time: day(5), Kind: factory.SigClosedPR, Ref: pr("1")},
		{Time: day(5), Kind: factory.SigWatchRevert, Ref: pr("2")},
		{Time: day(5), Kind: factory.SigEvalReject, Ref: pr("3"), Text: "cost per call rose"}, // still open
		{Time: day(5), Kind: factory.SigClosedPR, Ref: pr("4")},
	}
	got := Rejected(sigs, "c1")
	if len(got) != 2 || got[0].PR != pr("2") || got[1].PR != pr("1") {
		t.Fatalf("got %+v, want PRs 2 then 1", got)
	}
	why := strings.Join(got[1].Why, "|")
	for _, w := range []string{"gate: task regressed", "human dak2 commented: too broad", "closed without merge"} {
		if !strings.Contains(why, w) {
			t.Errorf("why lacks %q: %s", w, why)
		}
	}
	if !strings.Contains(got[0].Why[0], "reverted") {
		t.Errorf("revert reason missing: %v", got[0].Why)
	}
}

func TestTaskRejected(t *testing.T) {
	task := Task(Cluster{ID: "abc"}, []Candidate{{PR: "https://github.com/o/r/pull/1",
		Why: []string{"gate: cost\nrose"}, Diff: "--- a/prompts/x.md\n+++ b/prompts/x.md\n"}})
	for _, want := range []string{"were rejected", "pull/1", `"gate: cost rose"`, "~~~~diff\n--- a/prompts/x.md", "Do not repeat"} {
		if !strings.Contains(task, want) {
			t.Errorf("task lacks %q:\n%s", want, task)
		}
	}
	if strings.Contains(Task(Cluster{ID: "abc"}, nil), "rejected") {
		t.Error("rejected section without candidates")
	}
}

func TestDiff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls/7" || r.Header.Get("Accept") != "application/vnd.github.diff" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(strings.Repeat("x", maxDiff+10)))
	}))
	defer srv.Close()
	g := &GitHub{Base: srv.URL, Repo: "o/r"}
	d, err := g.Diff(context.Background(), "https://github.com/o/r/pull/7")
	if err != nil || len(d) != maxDiff+3 {
		t.Fatalf("diff len %d, %v", len(d), err)
	}
	if _, err := g.Diff(context.Background(), "nope"); err == nil {
		t.Error("non-PR URL accepted")
	}
}
