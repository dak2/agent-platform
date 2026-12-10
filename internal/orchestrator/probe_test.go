package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"testing"

	"github.com/dak2/agent-platform/internal/kagent"
)

func TestProbe(t *testing.T) {
	f := &fakeAgents{replies: map[string][]string{
		"claude":   {"ok\n```{\"verdict\":\"approve\",\"findings\":[]}```"},
		"gemini":   {"Sure, all good."},
		"grok-bot": {"ERR"},
	}}
	got := Probe(context.Background(), f, []string{"claude", "gemini", "grok-bot"}, false)
	want := map[string]bool{"claude": true, "gemini": false, "grok-bot": false}
	for _, r := range got {
		if r.OK != want[r.Agent] {
			t.Errorf("%s: ok=%v want %v (%s)", r.Agent, r.OK, want[r.Agent], r.Error)
		}
	}
	if got[0].SessionID != "claude-s1" || got[2].Error == "" {
		t.Errorf("unexpected results: %+v", got)
	}
	for _, c := range f.calls {
		if c.session != "" {
			t.Errorf("%s: probe must start a new Session, got %q", c.agent, c.session)
		}
	}
}

type sandboxFake struct{ reply func(nonce string) string }

func (f sandboxFake) Invoke(_ context.Context, agent, session, msg string) (kagent.Reply, error) {
	m := regexp.MustCompile(`go run main.go ([0-9a-f]+)`).FindStringSubmatch(msg)
	if m == nil {
		return kagent.Reply{}, errors.New("no nonce in prompt")
	}
	return kagent.Reply{SessionID: "s", Text: "output...\n" + f.reply(m[1])}, nil
}

func TestProbeSandbox(t *testing.T) {
	hash := func(n string) string { s := sha256.Sum256([]byte(n)); return hex.EncodeToString(s[:]) }
	cases := map[string]struct {
		reply func(string) string
		want  bool
	}{
		"ran it": {func(n string) string {
			return `{"go":"go version go1.25.4 linux/amd64","out":"` + hash(n) + `"}`
		}, true},
		"bare version": {func(n string) string { return `{"go":"go1.25.4","out":"` + hash(n) + `"}` }, true},
		"no go":        {func(n string) string { return `{"go":"bash: go: command not found","out":""}` }, false},
		"home not writable": {func(string) string {
			return `{"go":"go version go1.25.4 linux/amd64","out":"home: open /home/u/.probe: read-only file system"}`
		}, false},
		// Not trusted: a model that did not run the program cannot know the hash.
		"made up": {func(string) string {
			return `{"go":"go version go1.25.4 linux/amd64","out":"` + hash("guess") + `"}`
		}, false},
		"no JSON": {func(string) string { return "ran it, looks fine" }, false},
	}
	for name, c := range cases {
		r := Probe(context.Background(), sandboxFake{c.reply}, []string{"claude"}, true)[0]
		if r.OK != c.want {
			t.Errorf("%s: ok=%v want %v (%s)", name, r.OK, c.want, r.Error)
		}
	}
}
