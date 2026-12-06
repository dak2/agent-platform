package orchestrator

import (
	"slices"
	"testing"

	"github.com/dak2/agent-platform/internal/factory"
)

func TestTestEvent(t *testing.T) {
	tests := []struct {
		text string
		want factory.Event
	}{
		{"done\n{\"tests\":\"pass\",\"summary\":\"ok\"}", factory.EvTestsPassed},
		{"done\n```\n{\"tests\":\"fail\",\"summary\":\"2 failed\"}\n```\n", factory.EvTestsFailed},
		{"`{\"tests\":\"pass\"}`", factory.EvTestsPassed},
		{"{\"tests\":\"pass\"}\nall good, trust me", factory.EvTestsPassed},
		{"{\"tests\":\"pass\"}\n{\"tests\":\"fail\"}", factory.EvTestsFailed},
		{"tests pass", factory.EvFailed},
		{"{\"tests\":\"PASS\"}", factory.EvFailed},
		{"{\"tests\":\"pass\"", factory.EvFailed},
		{"", factory.EvFailed},
	}
	for _, tt := range tests {
		if got, _ := testEvent(tt.text); got != tt.want {
			t.Errorf("%q: got %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestReviewEvent(t *testing.T) {
	tests := []struct {
		text     string
		want     factory.Event
		findings []string
	}{
		{`{"verdict":"approve"}`, factory.EvApproved, nil},
		{`{"verdict":"approve","findings":["nit"]}`, factory.EvApproved, nil},
		{`{"verdict":"reject","findings":["nil deref in Run"]}`, factory.EvRejected, []string{"nil deref in Run"}},
		{`{"verdict":"reject","findings":[]}`, factory.EvFailed, nil},
		{`{"verdict":"maybe"}`, factory.EvFailed, nil},
		{"LGTM", factory.EvFailed, nil},
	}
	for _, tt := range tests {
		got, f := reviewEvent(tt.text)
		if got != tt.want || !slices.Equal(f, tt.findings) {
			t.Errorf("%q: got %v %v, want %v %v", tt.text, got, f, tt.want, tt.findings)
		}
	}
}

func TestPREvent(t *testing.T) {
	if e, pr := prEvent(`{"pr":"https://github.com/o/r/pull/1"}`); e != factory.EvDone || pr == "" {
		t.Errorf("got %v %q", e, pr)
	}
	for _, s := range []string{`{"pr":""}`, "opened it", `{}`} {
		if e, _ := prEvent(s); e != factory.EvFailed {
			t.Errorf("%q: got %v", s, e)
		}
	}
}
