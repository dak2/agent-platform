package kagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Reply struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	State     string `json:"state"`
}

type Client struct {
	Namespace string
	session   *mcp.ClientSession
}

func Dial(ctx context.Context, url, userID, namespace string) (*Client, error) {
	hc := &http.Client{Transport: userHeader{userID, http.DefaultTransport}}
	t := &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: hc, DisableStandaloneSSE: true}
	c := mcp.NewClient(&mcp.Implementation{Name: "agent-platform", Version: "0.1.0"}, nil)
	s, err := c.Connect(ctx, t, nil)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", url, err)
	}
	return &Client{Namespace: namespace, session: s}, nil
}

func (c *Client) Close() error { return c.session.Close() }

func (c *Client) Invoke(ctx context.Context, agent, sessionID, message string) (Reply, error) {
	args := map[string]any{"message": message}
	if sessionID != "" {
		args["session_id"] = sessionID
	} else {
		args["agent"] = map[string]string{"namespace": c.Namespace, "name": agent}
	}
	res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: "invoke_agent", Arguments: args})
	if err != nil {
		return Reply{}, fmt.Errorf("invoke_agent %s: %w", agent, err)
	}
	return ParseReply(res)
}

func ParseReply(res *mcp.CallToolResult) (Reply, error) {
	var texts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, t.Text)
		}
	}
	if res.IsError {
		return Reply{}, errors.New("invoke_agent: " + strings.Join(texts, "\n"))
	}
	var r Reply
	if res.StructuredContent != nil {
		b, err := json.Marshal(res.StructuredContent)
		if err != nil {
			return Reply{}, err
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return Reply{}, fmt.Errorf("structuredContent: %w", err)
		}
	} else if len(texts) > 0 {
		// Not fail on non-JSON text: older servers put only the reply in content.
		_ = json.Unmarshal([]byte(texts[0]), &r)
	}
	if r.Text == "" {
		r.Text = strings.Join(texts, "\n")
	}
	if r.SessionID == "" {
		return r, errors.New("invoke_agent: reply has no session_id")
	}
	return r, nil
}

type userHeader struct {
	user string
	next http.RoundTripper
}

func (u userHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-User-Id", u.user)
	return u.next.RoundTrip(r)
}
