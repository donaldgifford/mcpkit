package sdkbaseline

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// protocolRevision is the MCP revision recorded in INV-0001.
const protocolRevision = "2026-07-28"

type echoInput struct {
	Message string `json:"message" jsonschema:"text to echo back"`
}

type echoOutput struct {
	Echo string `json:"echo"`
}

// fixture is a stateless SDK server with one typed tool, and a disposable
// client session connected to it over HTTP.
type fixture struct {
	session *mcp.ClientSession
	calls   *atomic.Int64
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	var calls atomic.Int64
	server := mcp.NewServer(&mcp.Implementation{Name: "sdkbaseline", Version: "v0.0.0"}, nil)
	mcp.AddTool(
		server,
		&mcp.Tool{Name: "echo", Description: "Echo a message."},
		func(_ context.Context, _ *mcp.CallToolRequest, in echoInput) (*mcp.CallToolResult, echoOutput, error) {
			calls.Add(1)
			return nil, echoOutput{Echo: in.Message}, nil
		},
	)

	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)

	client := mcp.NewClient(&mcp.Implementation{Name: "sdkbaseline-client", Version: "v0.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL,
		HTTPClient:           httpServer.Client(),
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("session.Close() error = %v", err)
		}
	})

	return fixture{session: session, calls: &calls}
}

func TestSDKSupportsRecordedRevision(t *testing.T) {
	t.Parallel()

	if got := mcp.SupportedProtocolVersions(); !slices.Contains(got, protocolRevision) {
		t.Errorf("SupportedProtocolVersions() = %v, want it to contain %q", got, protocolRevision)
	}
}

func TestStatelessCallSucceeds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	result, err := f.session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"message": "hello"},
	})
	if err != nil {
		t.Fatalf("CallTool(echo) error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool(echo) IsError = true, content = %v", result.Content)
	}

	structured, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent type = %T, want map[string]any", result.StructuredContent)
	}
	if got := structured["echo"]; got != "hello" {
		t.Errorf("StructuredContent[echo] = %v, want %q", got, "hello")
	}
	if got := f.calls.Load(); got != 1 {
		t.Errorf("handler calls = %d, want 1", got)
	}
}

// TestInvalidArgumentsAreToolErrors records that SDK v1.9.1 reports
// arguments failing the input schema as a tool result with IsError set, not
// as a JSON-RPC error, and that it does so before the handler runs.
func TestInvalidArgumentsAreToolErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments map[string]any
	}{
		{name: "missing required argument", arguments: map[string]any{}},
		{name: "wrong argument type", arguments: map[string]any{"message": 42}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)

			result, err := f.session.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "echo",
				Arguments: tt.arguments,
			})
			if err != nil {
				t.Fatalf("CallTool(echo) error = %v, want a tool result", err)
			}
			if !result.IsError {
				t.Errorf("CallTool(echo) IsError = false, want true")
			}
			if result.StructuredContent != nil {
				t.Errorf("StructuredContent = %v, want nil", result.StructuredContent)
			}
			if got := f.calls.Load(); got != 0 {
				t.Errorf("handler calls = %d, want 0", got)
			}
		})
	}
}

// TestUnknownToolIsProtocolError records that an unregistered tool name is a
// JSON-RPC invalid-params error rather than a tool result.
func TestUnknownToolIsProtocolError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	result, err := f.session.CallTool(t.Context(), &mcp.CallToolParams{Name: "missing"})

	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("CallTool(missing) error = %v (result %+v), want a JSON-RPC error", err, result)
	}
	if rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Errorf("CallTool(missing) code = %d, want %d", rpcErr.Code, jsonrpc.CodeInvalidParams)
	}
	if got := f.calls.Load(); got != 0 {
		t.Errorf("handler calls = %d, want 0", got)
	}
}
