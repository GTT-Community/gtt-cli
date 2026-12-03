package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// gtt_permission exists only in the MCP server that Sonar starts for the agent it launched (the environment carries the address and the
// token of that run). The agent's command asks it, as its permission tool, whether a tool may run: it forwards the question to Sonar,
// waits for the answer the person gives in the page and returns it in the form the command expects. It can only ask: the answer is
// the person's, and the token authorises nothing else.

type permissionIn struct {
	ToolName  string         `json:"tool_name" jsonschema:"the tool the agent wants to use"`
	Input     map[string]any `json:"input" jsonschema:"what it wants to do with it"`
	ToolUseID string         `json:"tool_use_id,omitempty"`
}

func registerBridge(s *mcp.Server) {
	base, token := os.Getenv("GTT_SONAR_BRIDGE"), os.Getenv("GTT_SONAR_BRIDGE_TOKEN")
	if base == "" || token == "" || !strings.HasPrefix(base, "http://127.0.0.1:") {
		return
	}
	no := false
	mcp.AddTool(s, &mcp.Tool{Name: "gtt_permission", Title: "Ask the person for a permission", Annotations: &mcp.ToolAnnotations{Title: "Ask the person for a permission", OpenWorldHint: &no},
		Description: "Used by the agent's command, not by you: it asks the person, in Sonar, whether a tool may run, and returns their answer."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in permissionIn) (*mcp.CallToolResult, any, error) {
			body, _ := json.Marshal(in)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/_bridge/permission", bytes.NewReader(body))
			if err != nil {
				return nil, nil, err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			res, err := (&http.Client{Timeout: 11 * time.Minute}).Do(req)
			if err != nil {
				return denied("Sonar could not be reached to ask the person"), nil, nil
			}
			defer res.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
			if res.StatusCode != http.StatusOK || !json.Valid(raw) {
				return denied("Sonar did not answer"), nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.TrimSpace(string(raw))}}}, nil, nil
		})
}

func denied(why string) *mcp.CallToolResult {
	raw, _ := json.Marshal(map[string]any{"behavior": "deny", "message": why})
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}
}
