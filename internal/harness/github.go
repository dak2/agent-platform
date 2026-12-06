package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/ledger"
)

type GitHub struct {
	Base  string
	Token string
	Repo  string
	HTTP  *http.Client
}

type user struct {
	Login string `json:"login"`
}

type pull struct {
	Number   int        `json:"number"`
	URL      string     `json:"html_url"`
	Title    string     `json:"title"`
	State    string     `json:"state"`
	User     user       `json:"user"`
	Updated  time.Time  `json:"updated_at"`
	Closed   *time.Time `json:"closed_at"`
	MergedAt *time.Time `json:"merged_at"`
}

type comment struct {
	URL       string    `json:"html_url"`
	User      user      `json:"user"`
	Body      string    `json:"body"`
	Path      string    `json:"path"`
	Created   time.Time `json:"created_at"`
	Submitted time.Time `json:"submitted_at"`
}

type commit struct {
	SHA    string `json:"sha"`
	URL    string `json:"html_url"`
	Author *user  `json:"author"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Date time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
}

type file struct {
	Name string `json:"filename"`
}

// Not count every commenter: PR text is untrusted, so only listed humans can steer the harness.
func (g *GitHub) Harvest(ctx context.Context, bot string, humans map[string]bool, since time.Time) ([]ledger.Signal, error) {
	var out []ledger.Signal
	for page := 1; ; page++ {
		var ps []pull
		if err := g.get(ctx, fmt.Sprintf("/repos/%s/pulls?state=all&sort=updated&direction=desc&per_page=100&page=%d", g.Repo, page), &ps); err != nil {
			return nil, err
		}
		stop := len(ps) < 100
		for _, p := range ps {
			if p.Updated.Before(since) {
				stop = true
				continue
			}
			sigs, err := g.pullSignals(ctx, p, bot, humans, since)
			if err != nil {
				return nil, err
			}
			out = append(out, sigs...)
		}
		if stop {
			return out, nil
		}
	}
}

func (g *GitHub) pullSignals(ctx context.Context, p pull, bot string, humans map[string]bool, since time.Time) ([]ledger.Signal, error) {
	sig := func(id, kind, author, text string, t time.Time, paths []string) ledger.Signal {
		return ledger.Signal{ID: id, Time: t, Source: ledger.SourceGitHub, Kind: kind, Ref: p.URL,
			Author: author, Text: text, Paths: paths}
	}
	var out []ledger.Signal
	if p.MergedAt != nil && !p.MergedAt.Before(since) && strings.HasPrefix(p.Title, `Revert "`) {
		fs, err := g.files(ctx, p.Number)
		if err != nil {
			return nil, err
		}
		out = append(out, sig(p.URL+"#revert", factory.SigRevert, p.User.Login, p.Title, *p.MergedAt, fs))
	}
	if p.User.Login != bot {
		return out, nil
	}
	if p.State == "closed" && p.MergedAt == nil && p.Closed != nil && !p.Closed.Before(since) {
		fs, err := g.files(ctx, p.Number)
		if err != nil {
			return nil, err
		}
		out = append(out, sig(p.URL+"#closed", factory.SigClosedPR, "", p.Title, *p.Closed, fs))
	}
	for _, src := range []string{
		fmt.Sprintf("/repos/%s/pulls/%d/reviews", g.Repo, p.Number),
		fmt.Sprintf("/repos/%s/pulls/%d/comments", g.Repo, p.Number),
		fmt.Sprintf("/repos/%s/issues/%d/comments", g.Repo, p.Number),
	} {
		cs, err := getAll[comment](ctx, g, src)
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			t := c.Created
			if t.IsZero() {
				t = c.Submitted
			}
			if !humans[c.User.Login] || strings.TrimSpace(c.Body) == "" || t.Before(since) {
				continue
			}
			var paths []string
			if c.Path != "" {
				paths = []string{c.Path}
			}
			out = append(out, sig(c.URL, factory.SigHumanReview, c.User.Login, c.Body, t, paths))
		}
	}
	cms, err := getAll[commit](ctx, g, fmt.Sprintf("/repos/%s/pulls/%d/commits", g.Repo, p.Number))
	if err != nil {
		return nil, err
	}
	for _, c := range cms {
		if c.Author == nil || !humans[c.Author.Login] || c.Commit.Author.Date.Before(since) {
			continue
		}
		msg, _, _ := strings.Cut(c.Commit.Message, "\n")
		out = append(out, sig(c.URL, factory.SigHumanFix, c.Author.Login, msg, c.Commit.Author.Date, nil))
	}
	return out, nil
}

var reCluster = regexp.MustCompile(`Harness-Cluster: ([0-9a-f]+)`)

func (g *GitHub) OpenClusters(ctx context.Context, bot string) (map[string]bool, error) {
	type pr struct {
		User user   `json:"user"`
		Body string `json:"body"`
	}
	ps, err := getAllQ[pr](ctx, g, fmt.Sprintf("/repos/%s/pulls?state=open", g.Repo))
	out := map[string]bool{}
	for _, p := range ps {
		if p.User.Login != bot {
			continue
		}
		for _, m := range reCluster.FindAllStringSubmatch(p.Body, -1) {
			out[m[1]] = true
		}
	}
	return out, err
}

func (g *GitHub) files(ctx context.Context, n int) ([]string, error) {
	fs, err := getAll[file](ctx, g, fmt.Sprintf("/repos/%s/pulls/%d/files", g.Repo, n))
	var out []string
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out, err
}

// Not follow Link headers: page numbers are simpler and the REST API accepts them on every list endpoint used here.
func getAll[T any](ctx context.Context, g *GitHub, path string) ([]T, error) {
	return getAllQ[T](ctx, g, path+"?")
}

func getAllQ[T any](ctx context.Context, g *GitHub, path string) ([]T, error) {
	sep := "&"
	if strings.HasSuffix(path, "?") {
		sep = ""
	}
	var out []T
	for page := 1; ; page++ {
		var xs []T
		if err := g.get(ctx, fmt.Sprintf("%s%sper_page=100&page=%d", path, sep, page), &xs); err != nil {
			return nil, err
		}
		out = append(out, xs...)
		if len(xs) < 100 {
			return out, nil
		}
	}
}

func (g *GitHub) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(g.Base, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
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
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
