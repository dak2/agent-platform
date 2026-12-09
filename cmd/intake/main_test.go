package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/slack-go/slack"

	"github.com/dak2/agent-platform/internal/factory"
	"github.com/dak2/agent-platform/internal/orchestrator"
)

// Not a mock of slack.Client: a fake server also checks the wire format and acks.
type fakeSlack struct {
	mu     sync.Mutex
	posts  []string
	acks   []string
	events []string
}

func (f *fakeSlack) handler(t *testing.T, srvURL func() string) http.Handler {
	// Not the default origin check: slack-go sends Origin https://api.slack.com.
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/apps.connections.open", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ok":true,"url":"ws%s/ws"}`, strings.TrimPrefix(srvURL(), "http"))
	})
	mux.HandleFunc("/chat.postMessage", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		f.posts = append(f.posts, r.Form.Get("thread_ts")+"|"+r.Form.Get("text"))
		f.mu.Unlock()
		fmt.Fprint(w, `{"ok":true,"channel":"C1","ts":"9.9"}`)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		c.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","num_connections":1}`))
		for _, e := range f.events {
			c.WriteMessage(websocket.TextMessage, []byte(e))
		}
		for {
			_, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			var a struct {
				EnvelopeID string `json:"envelope_id"`
			}
			json.Unmarshal(msg, &a)
			f.mu.Lock()
			f.acks = append(f.acks, a.EnvelopeID)
			f.mu.Unlock()
		}
	})
	return mux
}

func envelope(id, event string) string {
	return fmt.Sprintf(`{"envelope_id":%q,"type":"events_api","accepts_response_payload":false,"payload":{"type":"event_callback","event":%s}}`, id, event)
}

func TestSocketModeRoundTrip(t *testing.T) {
	f := &fakeSlack{events: []string{
		envelope("e1", `{"type":"app_mention","user":"U1","text":"<@UBOT> research kagent A2A","ts":"1.1","channel":"C1"}`),
		envelope("e1", `{"type":"app_mention","user":"U1","text":"<@UBOT> research kagent A2A","ts":"1.1","channel":"C1"}`),
		envelope("e2", `{"type":"app_mention","user":"U2","text":"<@UBOT> build rm -rf","ts":"2.1","channel":"C1"}`),
		envelope("e3", `{"type":"message","channel_type":"im","user":"U1","text":"nonsense","ts":"3.1","channel":"D1"}`),
		envelope("e5", `{"type":"app_mention","user":"U2","text":"<@UBOT> help","ts":"5.1","channel":"C1"}`),
		envelope("e4", `{"type":"message","channel_type":"im","bot_id":"B1","user":"U9","text":"build x","ts":"4.1","channel":"D1"}`),
	}}
	var srv *httptest.Server
	srv = httptest.NewServer(f.handler(t, func() string { return srv.URL }))
	defer srv.Close()

	var ran []string
	var rmu sync.Mutex
	exec := func(_ context.Context, k factory.Kind, task string) (orchestrator.Result, error) {
		rmu.Lock()
		ran = append(ran, string(k)+":"+task)
		rmu.Unlock()
		return orchestrator.Result{Outcome: "answered", Agent: "gemini", Text: "done"}, nil
	}
	api := slack.New("xoxb-test", slack.OptionAppLevelToken("xapp-test"), slack.OptionAPIURL(srv.URL+"/"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go run(ctx, api, []string{"U1"}, exec)

	want := []string{
		"1.1|Queued `research`. I will reply in this thread.",
		"1.1|*gemini*: done",
		"2.1|Not allowed.",
		"5.1|Not allowed.",
		`3.1|unknown kind "nonsense". ` + "Usage: <kind> <task>. Kinds: build, design, review, research, critique, write. Example: build add a --json flag to kagent-chat",
	}
	for {
		f.mu.Lock()
		posts, acks := slices.Clone(f.posts), slices.Clone(f.acks)
		f.mu.Unlock()
		if len(posts) >= len(want) && len(acks) >= 6 {
			slices.Sort(posts)
			slices.Sort(want)
			if !slices.Equal(posts, want) {
				t.Fatalf("posts:\n%q\nwant:\n%q", posts, want)
			}
			rmu.Lock()
			defer rmu.Unlock()
			if !slices.Equal(ran, []string{"research:kagent A2A"}) {
				t.Fatalf("ran %q; want one research run", ran)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; posts=%q acks=%q", posts, acks)
		case <-time.After(20 * time.Millisecond):
		}
	}
}
