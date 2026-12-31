package mcpkit_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// resource.Protection is the Protector hosts are expected to use.
var _ mcpkit.Protector = (*resource.Protection)(nil)

// listBody is a minimal valid request at the served protocol revision,
// which carries the revision in the body as well as in a header.
const listBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{` +
	`"io.modelcontextprotocol/protocolVersion":"` + mcpkit.ProtocolVersion + `",` +
	`"io.modelcontextprotocol/clientCapabilities":{}}}}`

// noteCallBody is a raw tools/call request for get_note.
const noteCallBody = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_note","arguments":{"id":"n1"},"_meta":{` +
	`"io.modelcontextprotocol/protocolVersion":"` + mcpkit.ProtocolVersion + `",` +
	`"io.modelcontextprotocol/clientCapabilities":{}}}}`

// do sends a raw MCP request and returns the status code.
func (h *harness) do(t *testing.T, method, body string, change func(*http.Request)) int {
	t.Helper()

	status, _ := h.doHeader(t, method, body, change)

	return status
}

// doHeader sends a raw MCP request and returns the status code and the
// response headers.
func (h *harness) doHeader(t *testing.T, method, body string, change func(*http.Request)) (int, http.Header) {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, h.url, reader)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpkit.ProtocolVersion)
	req.Header.Set("Mcp-Method", "tools/list")
	if change != nil {
		change(req)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("Body.Close() error = %v", closeErr)
		}
	}()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body: %v", err)
	}
	t.Logf("%s %s -> %d %s", method, h.url, resp.StatusCode, payload)

	return resp.StatusCode, resp.Header
}

func TestHTTPRequestChecks(t *testing.T) {
	t.Parallel()

	const allowedOrigin = "https://app.example.test"

	tests := []struct {
		name   string
		method string
		body   string
		change func(*http.Request)
		want   int
	}{
		{name: "valid request", method: http.MethodPost, body: listBody, want: http.StatusOK},
		{
			name: "another host", method: http.MethodPost, body: listBody,
			change: func(r *http.Request) { r.Host = "guardian.example.test" },
			want:   http.StatusMisdirectedRequest,
		},
		{
			name: "allowed host in another case", method: http.MethodPost, body: listBody,
			change: func(r *http.Request) { r.Host = strings.ToUpper(r.URL.Host) },
			want:   http.StatusOK,
		},
		{
			name: "allowed origin", method: http.MethodPost, body: listBody,
			change: func(r *http.Request) { r.Header.Set("Origin", allowedOrigin) },
			want:   http.StatusOK,
		},
		{
			name: "another origin", method: http.MethodPost, body: listBody,
			change: func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.test") },
			want:   http.StatusForbidden,
		},
		{
			name: "origin that only starts like the allowed one", method: http.MethodPost, body: listBody,
			change: func(r *http.Request) { r.Header.Set("Origin", allowedOrigin+".evil.example.test") },
			want:   http.StatusForbidden,
		},
		{
			// Only one protocol revision is served. A request that names
			// none is a legacy client.
			name: "no protocol version", method: http.MethodPost, body: listBody,
			change: func(r *http.Request) { r.Header.Del("MCP-Protocol-Version") },
			want:   http.StatusBadRequest,
		},
		{name: "GET has no session to resume", method: http.MethodGet, want: http.StatusMethodNotAllowed},
		{name: "DELETE has no session to end", method: http.MethodDelete, want: http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := &harnessOptions{origins: []string{allowedOrigin}}
			registry, audit := newRegistry(t, opts)
			h := serve(t, registry, audit, opts)

			if got := h.do(t, tt.method, tt.body, tt.change); got != tt.want {
				t.Errorf("%s status = %d, want %d", tt.method, got, tt.want)
			}
		})
	}
}

func TestAnyOriginIsRefusedWhenNoneIsAllowed(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})
	h := serve(t, registry, audit, &harnessOptions{})

	got := h.do(t, http.MethodPost, listBody, func(r *http.Request) {
		r.Header.Set("Origin", "https://app.example.test")
	})
	if got != http.StatusForbidden {
		t.Errorf("POST with an Origin header status = %d, want %d", got, http.StatusForbidden)
	}
}

// TestChecksRunBeforeTheProtector proves that a request for the wrong host
// or origin is refused without verifying its credential.
func TestChecksRunBeforeTheProtector(t *testing.T) {
	t.Parallel()

	var verified atomic.Bool
	opts := &harnessOptions{protector: fakeProtector{pick: func(*http.Request) *identity.Principal {
		verified.Store(true)

		return alice()
	}}}
	registry, audit := newRegistry(t, opts)
	h := serve(t, registry, audit, opts)

	h.do(t, http.MethodPost, listBody, func(r *http.Request) { r.Host = "other.example.test" })
	h.do(t, http.MethodPost, listBody, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.test") })
	if verified.Load() {
		t.Error("the protector ran for a request that failed the host or origin check")
	}
}

func TestOversizedBodyIsRefusedBeforeDispatch(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})
	calls := countingTool(t, registry, nil)

	server, host := newListener(t)
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:    fakeProtector{pick: always(alice())},
		AllowedHosts: []string{host},
		MaxBodyBytes: 512,
	})
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}
	h := start(t, server, endpoints, registry, audit)

	padding := bytes.Repeat([]byte("a"), 2048)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_note","arguments":{"id":"` +
		string(padding) + `"}}}`
	if got := h.do(t, http.MethodPost, body, nil); got != http.StatusRequestEntityTooLarge {
		t.Errorf("POST with an oversized body status = %d, want %d", got, http.StatusRequestEntityTooLarge)
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("handler calls = %d, want 0", got)
	}
}

func TestMetadataHandlersComeFromTheProtector(t *testing.T) {
	t.Parallel()
	registry, _ := newRegistry(t, &harnessOptions{})

	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:    fakeProtector{pick: always(alice())},
		AllowedHosts: []string{"docs.example.test"},
	})
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}
	const path = "/.well-known/oauth-protected-resource/mcp"
	handler, ok := endpoints.Metadata[path]
	if !ok || len(endpoints.Metadata) != 1 {
		t.Fatalf("Metadata paths = %v, want only the protector's path", endpoints.Metadata)
	}

	// The stand-in protector answers 404, so 404 means the handler ran.
	tests := []struct {
		host string
		want int
	}{
		{host: "docs.example.test", want: http.StatusNotFound},
		{host: "guardian.example.test", want: http.StatusMisdirectedRequest},
	}
	for _, tt := range tests {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+tt.host+path, http.NoBody)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("GET metadata with Host %s status = %d, want %d", tt.host, rec.Code, tt.want)
		}
	}
}
