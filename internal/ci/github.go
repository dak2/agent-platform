package ci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/dak2/agent-platform/internal/factory"
)

type GitHub struct {
	Base  string
	Token string
	Repo  string
	HTTP  *http.Client
}

func (g *GitHub) Head(ctx context.Context, branch string) (string, error) {
	var b struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	err := g.get(ctx, fmt.Sprintf("/repos/%s/branches/%s", g.Repo, escapeRef(branch)), &b)
	return b.Commit.SHA, err
}

// Not the PR files list: the loop checks CI before claude opens the PR.
func (g *GitHub) Changed(ctx context.Context, base, sha string) ([]string, error) {
	var c struct {
		Files []struct {
			Name     string `json:"filename"`
			Previous string `json:"previous_filename"`
		} `json:"files"`
	}
	if err := g.get(ctx, fmt.Sprintf("/repos/%s/compare/%s...%s", g.Repo, escapeRef(base), sha), &c); err != nil {
		return nil, err
	}
	// Not trust a capped list: compare returns at most 300 files, so a .github/ change could hide past it.
	if len(c.Files) >= 300 {
		return nil, fmt.Errorf("compare %s...%s: 300+ files", base, sha)
	}
	var out []string
	for _, f := range c.Files {
		out = append(out, f.Name)
		// Not only the new name: a rename out of .github/ still changes the workflow.
		if f.Previous != "" {
			out = append(out, f.Previous)
		}
	}
	return out, nil
}

// Not the implementer's summary: reviewers must see what was pushed, and they have no clone or GitHub access.
// https://docs.github.com/en/rest/commits/commits#compare-two-commits
func (g *GitHub) Diff(ctx context.Context, base, sha string) (string, error) {
	resp, err := g.request(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/compare/%s...%s", g.Repo, escapeRef(base), sha),
		"application/vnd.github.diff", nil, http.StatusOK)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return string(b), err
}

func (g *GitHub) Checks(ctx context.Context, sha string) ([]factory.Check, error) {
	var out []factory.Check
	for page := 1; ; page++ {
		var r struct {
			Runs []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		if err := g.get(ctx, fmt.Sprintf("/repos/%s/commits/%s/check-runs?filter=latest&per_page=100&page=%d", g.Repo, sha, page), &r); err != nil {
			return nil, err
		}
		for _, c := range r.Runs {
			out = append(out, factory.Check{ID: c.ID, Name: c.Name, Status: c.Status, Conclusion: c.Conclusion})
		}
		if len(r.Runs) < 100 {
			return out, nil
		}
	}
}

// Not the check-run output: Actions puts the test output only in the job log, and a check-run id is its job id.
func (g *GitHub) Log(ctx context.Context, id int64) (string, error) {
	resp, err := g.do(ctx, fmt.Sprintf("/repos/%s/actions/jobs/%d/logs", g.Repo, id))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return string(b), err
}

// Not url.PathEscape on the whole ref: it turns "/" into %2F, and branch names like feat/x keep slashes in REST paths.
func escapeRef(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

var stamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[\d:.]+Z `)

// Not the whole log: it would swamp claude's context; the failure is near the end.
func Excerpt(log string, maxLines, maxBytes int) string {
	lines := strings.Split(strings.TrimRight(log, "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	for i, l := range lines {
		lines[i] = stamp.ReplaceAllString(strings.TrimRight(l, "\r"), "")
	}
	s := strings.Join(lines, "\n")
	if len(s) > maxBytes {
		s = s[len(s)-maxBytes:]
	}
	return s
}

// PR is an opened pull request; SHA is its head when GitHub created it.
type PR struct {
	URL    string
	Number int
	SHA    string
}

// OpenPR opens a pull request from head to base.
func (g *GitHub) OpenPR(ctx context.Context, head, base, title, body string) (PR, error) {
	in, err := json.Marshal(map[string]any{"head": head, "base": base, "title": title, "body": body})
	if err != nil {
		return PR{}, err
	}
	resp, err := g.send(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/pulls", g.Repo), in, http.StatusCreated)
	if err != nil {
		return PR{}, err
	}
	defer resp.Body.Close()
	var pr struct {
		URL    string `json:"html_url"`
		Number int    `json:"number"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		return PR{}, err
	}
	if pr.URL == "" || pr.Number == 0 || pr.Head.SHA == "" {
		return PR{}, fmt.Errorf("POST pulls: incomplete response")
	}
	return PR{URL: pr.URL, Number: pr.Number, SHA: pr.Head.SHA}, nil
}

// ClosePR closes a pull request without merging it.
func (g *GitHub) ClosePR(ctx context.Context, number int) error {
	resp, err := g.send(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/pulls/%d", g.Repo, number), []byte(`{"state":"closed"}`), http.StatusOK)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (g *GitHub) get(ctx context.Context, path string, v any) error {
	resp, err := g.do(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

func (g *GitHub) do(ctx context.Context, path string) (*http.Response, error) {
	return g.send(ctx, http.MethodGet, path, nil, http.StatusOK)
}

func (g *GitHub) send(ctx context.Context, method, path string, body []byte, want int) (*http.Response, error) {
	return g.request(ctx, method, path, "application/vnd.github+json", body, want)
}

func (g *GitHub) request(ctx context.Context, method, path, accept string, body []byte, want int) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(g.Base, "/")+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", accept)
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
		return nil, err
	}
	if resp.StatusCode != want {
		// Not drop the reason: a 422 names the cause, e.g. a PR already exists for the branch.
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		return nil, fmt.Errorf("%s %s: %s %s", method, path, resp.Status, strings.TrimSpace(string(msg)))
	}
	return resp, nil
}
