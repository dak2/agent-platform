package kagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeKagent struct {
	mu    sync.Mutex
	users []string
	args  []map[string]any
}

func (f *fakeKagent) server(t *testing.T) *httptest.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "fake-kagent"}, nil)
	s.AddTool(&mcp.Tool{Name: "invoke_agent", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a map[string]any
			if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.args = append(f.args, a)
			f.mu.Unlock()
			sid, _ := a["session_id"].(string)
			if sid == "" {
				sid = "s-123"
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "hi"}},
				StructuredContent: map[string]any{"session_id": sid, "text": "hi", "state": "TASK_STATE_COMPLETED"},
			}, nil
		})
	s.AddTool(&mcp.Tool{Name: "list_agents", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a map[string]any
			if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.args = append(f.args, a)
			f.mu.Unlock()
			// Two pages, as kagent pages with next_page_token.
			page := map[string]any{"agents": []any{map[string]any{"namespace": "kagent", "name": "claude"}}, "next_page_token": "p2"}
			if a["page_token"] == "p2" {
				page = map[string]any{"agents": []any{map[string]any{"namespace": "kagent", "name": "gemini"}}}
			}
			return &mcp.CallToolResult{StructuredContent: page}, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.users = append(f.users, r.Header.Get("X-User-Id"))
		f.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestInvokeOverMCP(t *testing.T) {
	f := &fakeKagent{}
	ts := f.server(t)
	ctx := context.Background()
	c, err := Dial(ctx, ts.URL, "me@example.com", "kagent")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	r, err := c.Invoke(ctx, "claude", "", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if r.SessionID != "s-123" || r.Text != "hi" || r.State != "TASK_STATE_COMPLETED" {
		t.Errorf("reply: %+v", r)
	}
	if _, err := c.Invoke(ctx, "claude", r.SessionID, "again"); err != nil {
		t.Fatal(err)
	}

	first, second := f.args[0], f.args[1]
	agent, _ := first["agent"].(map[string]any)
	if agent["namespace"] != "kagent" || agent["name"] != "claude" || first["session_id"] != nil || first["message"] != "hello" {
		t.Errorf("first call args: %v", first)
	}
	if second["session_id"] != "s-123" || second["agent"] != nil {
		t.Errorf("follow-up args: want only session_id, got %v", second)
	}
	for _, u := range f.users {
		if u != "me@example.com" {
			t.Errorf("X-User-Id = %q", u)
		}
	}
}

func TestParseReply(t *testing.T) {
	text := func(s ...string) []mcp.Content {
		var c []mcp.Content
		for _, x := range s {
			c = append(c, &mcp.TextContent{Text: x})
		}
		return c
	}
	tests := []struct {
		name    string
		res     *mcp.CallToolResult
		want    Reply
		wantErr bool
	}{
		{"structured", &mcp.CallToolResult{StructuredContent: map[string]any{"session_id": "s", "text": "t"}}, Reply{SessionID: "s", Text: "t"}, false},
		{"structured without text", &mcp.CallToolResult{Content: text("a", "b"), StructuredContent: map[string]any{"session_id": "s"}}, Reply{SessionID: "s", Text: "a\nb"}, false},
		{"json in text", &mcp.CallToolResult{Content: text(`{"session_id":"s","text":"t"}`)}, Reply{SessionID: "s", Text: "t"}, false},
		{"plain text, no session", &mcp.CallToolResult{Content: text("t")}, Reply{}, true},
		{"tool error", &mcp.CallToolResult{IsError: true, Content: text("agent not found")}, Reply{}, true},
		{"bad structured", &mcp.CallToolResult{StructuredContent: []any{1}}, Reply{}, true},
	}
	for _, tt := range tests {
		got, err := ParseReply(tt.res)
		if (err != nil) != tt.wantErr || (!tt.wantErr && got != tt.want) {
			t.Errorf("%s: got %+v, %v", tt.name, got, err)
		}
	}
}

func TestAgentsPages(t *testing.T) {
	f := &fakeKagent{}
	ts := f.server(t)
	ctx := context.Background()
	c, err := Dial(ctx, ts.URL, "me@example.com", "kagent")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got, err := c.Agents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "claude" || got[1] != "gemini" {
		t.Errorf("agents: %v", got)
	}
	if f.args[0]["namespace"] != "kagent" {
		t.Errorf("namespace not sent: %v", f.args[0])
	}
}

func TestParseAgentsError(t *testing.T) {
	if _, err := parseAgents(&mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "denied"}}}); err == nil {
		t.Error("tool error accepted")
	}
	if _, err := parseAgents(&mcp.CallToolResult{}); err == nil {
		t.Error("missing structuredContent accepted")
	}
}
