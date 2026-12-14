package harness

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/ledger"
)

const (
	maxRejected = 3
	maxDiff     = 6000
	maxWhy      = 3000
)

// Candidate is an earlier fix for a cluster that was closed unmerged or reverted.
type Candidate struct {
	PR   string    `json:"pr"`
	Time time.Time `json:"time"`
	Why  []string  `json:"why"`
	Diff string    `json:"diff,omitempty"`
}

var rePR = regexp.MustCompile(`https://github\.com/[^/\s]+/[^/\s]+/pull/(\d+)`)

// Not every earlier proposal: an open or merged PR is not a failure, and listing it would steer away from what worked.
func Rejected(sigs []ledger.Signal, cluster string) []Candidate {
	proposed := map[string]time.Time{}
	for _, s := range sigs {
		if s.Kind == factory.SigProposal && s.Cluster == cluster {
			if u := rePR.FindString(s.Text); u != "" {
				proposed[u] = s.Time
			}
		}
	}
	by, rejected := map[string]*Candidate{}, map[string]bool{}
	for _, s := range sigs {
		t, ok := proposed[s.Ref]
		if !ok {
			continue
		}
		c := by[s.Ref]
		if c == nil {
			c = &Candidate{PR: s.Ref, Time: t}
			by[s.Ref] = c
		}
		why := ""
		switch s.Kind {
		case factory.SigClosedPR:
			rejected[s.Ref], why = true, "closed without merge by a human"
		case factory.SigWatchRevert:
			rejected[s.Ref], why = true, "auto-merged, then reverted: eval on main regressed"
		case factory.SigEvalReject:
			why = "gate: " + s.Text
		case factory.SigHumanReview:
			why = "human " + s.Author + " commented: " + s.Text
		case factory.SigHumanFix:
			why = "human " + s.Author + " pushed a fix: " + s.Text
		}
		if why != "" {
			c.Why = append(c.Why, clip(why, maxWhy))
		}
	}
	var out []Candidate
	for u, c := range by {
		if rejected[u] {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	if len(out) > maxRejected {
		out = out[:maxRejected]
	}
	return out
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

func (g *GitHub) Diff(ctx context.Context, prURL string) (string, error) {
	m := rePR.FindStringSubmatch(prURL)
	if m == nil {
		return "", fmt.Errorf("not a PR URL: %s", prURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/pulls/%s", strings.TrimSuffix(g.Base, "/"), g.Repo, m[1]), nil)
	if err != nil {
		return "", err
	}
	// https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request (media type diff)
	req.Header.Set("Accept", "application/vnd.github.diff")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	c := g.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("diff %s: %s", prURL, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDiff+1))
	return clip(string(b), maxDiff), err
}
