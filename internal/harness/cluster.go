package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/ledger"
)

const (
	Similarity = 0.4
	MinRefs    = 2
	MinScore   = 3
)

type Cluster struct {
	ID      string          `json:"id"`
	Key     string          `json:"key"`
	Terms   []string        `json:"terms"`
	Score   int             `json:"score"`
	Refs    int             `json:"refs"`
	Human   bool            `json:"human"`
	Signals []ledger.Signal `json:"signals"`
	terms   map[string]bool
}

var (
	reURL  = regexp.MustCompile(`https?://\S+`)
	reHex  = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	reNum  = regexp.MustCompile(`\d+`)
	reWord = regexp.MustCompile(`[a-z_][a-z0-9_./-]{2,}`)
	stop   = map[string]bool{"the": true, "and": true, "for": true, "this": true, "that": true, "with": true,
		"not": true, "are": true, "but": true, "should": true, "would": true, "from": true, "into": true,
		"have": true, "has": true, "was": true, "were": true, "will": true, "can": true, "please": true,
		"tests": true, "test": true}
)

func Terms(text string) map[string]bool {
	t := strings.ToLower(text)
	t = reURL.ReplaceAllString(t, " ")
	t = reHex.ReplaceAllString(t, " ")
	t = reNum.ReplaceAllString(t, " ")
	out := map[string]bool{}
	for _, w := range reWord.FindAllString(t, -1) {
		w = strings.Trim(w, "./-")
		if len(w) >= 3 && !stop[w] {
			out[w] = true
		}
	}
	return out
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return float64(n) / float64(len(a)+len(b)-n)
}

// Not embeddings or an LLM: clustering must be cheap, offline and give the same answer twice,
// so a proposal can be traced back to the exact signals that caused it.
func ClusterSignals(sigs []ledger.Signal) []Cluster {
	sorted := append([]ledger.Signal(nil), sigs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Time.Before(sorted[j].Time) })
	var cs []*Cluster
	for _, s := range sorted {
		w, ok := factory.SignalWeight[s.Kind]
		if !ok {
			continue
		}
		ts := Terms(s.Text)
		var into *Cluster
		for _, c := range cs {
			// Not split by agent or source: a human comment and a reviewer finding on the same issue reinforce each other.
			if jaccard(c.terms, ts) >= Similarity {
				into = c
				break
			}
		}
		if into == nil {
			into = &Cluster{Key: groupKey(s), terms: ts}
			cs = append(cs, into)
		}
		into.Signals = append(into.Signals, s)
		into.Score += w
		into.Human = into.Human || s.Source == ledger.SourceGitHub
	}
	out := make([]Cluster, 0, len(cs))
	for _, c := range cs {
		refs := map[string]bool{}
		for _, s := range c.Signals {
			refs[s.Ref] = true
		}
		c.Refs = len(refs)
		for w := range c.terms {
			c.Terms = append(c.Terms, w)
		}
		sort.Strings(c.Terms)
		c.ID = clusterID(c.Key, c.Terms)
		out = append(out, *c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func groupKey(s ledger.Signal) string {
	if s.Source == ledger.SourceGitHub {
		return "human"
	}
	return s.Agent + "/" + s.Step
}

func clusterID(key string, terms []string) string {
	h := sha256.Sum256([]byte(key + "\x00" + strings.Join(terms, " ")))
	return hex.EncodeToString(h[:6])
}

type Proposal struct {
	ID    string
	Time  time.Time
	terms map[string]bool
}

func Proposals(sigs []ledger.Signal) []Proposal {
	var out []Proposal
	for _, s := range sigs {
		if s.Kind != factory.SigProposal || s.Cluster == "" {
			continue
		}
		ts := map[string]bool{}
		for _, w := range s.Terms {
			ts[w] = true
		}
		out = append(out, Proposal{ID: s.Cluster, Time: s.Time, terms: ts})
	}
	return out
}

// Not trust ClusterSignals' id across runs: it follows the oldest signal, which leaves the window
// or is displaced by a late-harvested one, so an open PR's cluster would get a new id and a duplicate PR.
func Carry(cs []Cluster, ps []Proposal) []Cluster {
	out := append([]Cluster(nil), cs...)
	taken := map[string]bool{}
	for i := range out {
		ts := map[string]bool{}
		for _, w := range out[i].Terms {
			ts[w] = true
		}
		id, best := "", 0.0
		for _, p := range ps {
			if p.ID == out[i].ID {
				id = p.ID
				break
			}
			if j := jaccard(ts, p.terms); j >= Similarity && j > best {
				id, best = p.ID, j
			}
		}
		if id != "" && !taken[id] {
			out[i].ID = id
		}
		taken[out[i].ID] = true
	}
	return out
}

func LastProposed(ps []Proposal) map[string]time.Time {
	last := map[string]time.Time{}
	for _, p := range ps {
		if p.Time.After(last[p.ID]) {
			last[p.ID] = p.Time
		}
	}
	return last
}

// Not a fixed cooldown: a cluster is ready again as soon as its PR is closed and it recurs, however soon.
func Select(cs []Cluster, lastProposed map[string]time.Time, open map[string]bool) []Cluster {
	var out []Cluster
	for _, c := range cs {
		// Not propose while its PR is open: the fix has not been judged yet, so a second PR would only conflict.
		if open[c.ID] {
			continue
		}
		refs, score := map[string]bool{}, 0
		for _, s := range c.Signals {
			// Not count evidence the last proposal already saw: it must recur after that attempt.
			if t, ok := lastProposed[c.ID]; ok && !s.Time.After(t) {
				continue
			}
			refs[s.Ref] = true
			score += factory.SignalWeight[s.Kind]
		}
		// Not act on one bad run: a pattern must repeat across tasks or PRs before it changes the harness.
		if len(refs) < MinRefs || score < MinScore {
			continue
		}
		out = append(out, c)
	}
	return out
}
