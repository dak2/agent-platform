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

// Agents lists Agent names in the client's namespace.
func (c *Client) Agents(ctx context.Context) ([]string, error) {
	var names []string
	token := ""
	for {
		args := map[string]any{"namespace": c.Namespace}
		if token != "" {
			args["page_token"] = token
		}
		res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: "list_agents", Arguments: args})
		if err != nil {
			return nil, fmt.Errorf("list_agents: %w", err)
		}
		page, err := parseAgents(res)
		if err != nil {
			return nil, err
		}
		for _, a := range page.Agents {
			names = append(names, a.Name)
		}
		if page.NextPageToken == "" {
			return names, nil
		}
		token = page.NextPageToken
	}
}

type agentPage struct {
	Agents []struct {
		Name string `json:"name"`
	} `json:"agents"`
	NextPageToken string `json:"next_page_token"`
}

func parseAgents(res *mcp.CallToolResult) (agentPage, error) {
	var p agentPage
	if res.IsError {
		var texts []string
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				texts = append(texts, t.Text)
			}
		}
		return p, errors.New("list_agents: " + strings.Join(texts, "\n"))
	}
	// Not parse text content: kagent 1.0.1 returns the list as structuredContent.
	if res.StructuredContent == nil {
		return p, errors.New("list_agents: no structuredContent")
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("list_agents: %w", err)
	}
	return p, nil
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
