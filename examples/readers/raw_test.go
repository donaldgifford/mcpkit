package readers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"testing"

	"github.com/donaldgifford/mcpkit"
)

// rawCall is one tools/call request sent without the SDK client, so a test
// can see the HTTP status and headers of a refusal.
type rawCall struct {
	url       string
	token     string
	tool      string
	arguments map[string]any
}

// rawResponse is what came back.
type rawResponse struct {
	status    int
	challenge string
	body      []byte
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// param returns one parameter of the WWW-Authenticate challenge, or "".
func (r *rawResponse) param(name string) string {
	for _, match := range challengeParam.FindAllStringSubmatch(r.challenge, -1) {
		if match[1] == name {
			return match[2]
		}
	}

	return ""
}

// send performs the call through client.
func (c *rawCall) send(ctx context.Context, t *testing.T, client *http.Client) *rawResponse {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  mcpkit.MethodCallTool,
		"params": map[string]any{
			"name":      c.tool,
			"arguments": c.arguments,
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    mcpkit.ProtocolVersion,
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			},
		},
	})
	if err != nil {
		t.Fatalf("encoding the request: %v", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpkit.ProtocolVersion)
	req.Header.Set("Mcp-Method", mcpkit.MethodCallTool)
	req.Header.Set("Mcp-Name", c.tool)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s error = %v", c.url, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("Body.Close() error = %v", closeErr)
		}
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body: %v", err)
	}

	return &rawResponse{
		status:    resp.StatusCode,
		challenge: resp.Header.Get("WWW-Authenticate"),
		body:      body,
	}
}
