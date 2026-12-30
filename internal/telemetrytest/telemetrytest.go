// Package telemetrytest is the scenario both telemetry packages are tested
// against: one protected resource, served over the test network, receiving
// a fixed set of requests that covers every stage and every way a label
// could pick up caller-chosen text.
package telemetrytest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// Planted is text that appears in every caller-controlled position of the
// scenario and in the handler's error. Finding it in telemetry is a leak.
const Planted = "PLANTED"

// Names used by the scenario.
const (
	IssuerAlias = "lab"
	Subject     = "alice-" + Planted
	// HostReason is a decision reason the host's authorizer returns and
	// lists for the telemetry package under test.
	HostReason = "tenant_mismatch"

	issuerURL   = "https://id.example.test/realms/lab"
	resourceURL = "https://notes.example.test/mcp"
	host        = "notes.example.test"
	scope       = "notes:read"
	readPerm    = "notes.read"
	adminPerm   = "notes.admin"
	getNote     = "get_note"
)

// Options are the observers under test.
type Options struct {
	Observer mcpkit.Observer
	Checks   resource.Observer
	Audit    mcpkit.AuditSink
}

type noteInput struct {
	ID string `json:"id"`
}

type noteOutput struct {
	Text string `json:"text"`
}

// authorizer wraps the scope authorizer with two host-specific denials:
// one with a reason the host lists, and one whose reason is free text.
type authorizer struct {
	scopes *mcpkit.ScopeAuthorizer
}

func (a authorizer) Decide(ctx context.Context, req *identity.Request) (identity.Decision, error) {
	switch req.Principal.Subject {
	case "other-tenant":
		return identity.Decision{Reason: HostReason}, nil
	case "free-text":
		return identity.Decision{Reason: "caller " + Planted + " may not read"}, nil
	default:
		return a.scopes.Decide(ctx, req)
	}
}

// Run serves the resource, sends the scenario's requests and returns when
// every one has been answered. The requests are, in order:
//
//  1. a tool call that succeeds
//  2. a tool call whose handler fails with an internal error
//  3. a tool call whose handler reports a dependency as unavailable
//  4. a tool call policy denies for want of a grant
//  5. a tool call the host's authorizer denies with a listed reason
//  6. a tool call the host's authorizer denies with a free-text reason
//  7. a call to a tool nobody registered
//  8. a request with no token
//  9. a request with an expired token
//  10. a request for another host
func Run(t *testing.T, opts *Options) {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC))
	issuer := mcptest.NewIssuer(t, network, issuerURL, clock)

	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        "notes",
		Permissions: []string{readPerm, adminPerm},
		Authorizer: authorizer{scopes: mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{
			issuerURL: {scope: {readPerm}},
		})},
		Audit:    opts.Audit,
		Observer: opts.Observer,
		Now:      clock.Now,
	})
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	addTools(t, registry)

	protection, err := resource.New(&resource.Config{
		Resource:       resourceURL,
		RequiredScopes: []string{scope},
		Issuers: []resource.Issuer{{
			URL:        issuerURL,
			Alias:      IssuerAlias,
			Algorithms: []string{"ES256"},
			Profile:    resource.ProfileRFC9068,
		}},
		Now:        clock.Now,
		HTTPClient: network.Client(),
		Observer:   opts.Checks,
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{Protector: protection, AllowedHosts: []string{host}})
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/mcp", endpoints.MCP)
	network.Serve(t, host, mux)

	token := func(subject string, ttl time.Duration) string {
		return issuer.AccessToken(t, &mcptest.TokenSpec{
			Subject:  subject,
			ClientID: "agent-app",
			Audience: []string{resourceURL},
			Scopes:   []string{scope},
			TTL:      ttl,
		})
	}
	alice := token(Subject, 0)
	client := network.Client()

	requests := []request{
		{token: alice, tool: getNote, id: "n1", want: http.StatusOK},
		{token: alice, tool: getNote, id: "broken", want: http.StatusOK},
		{token: alice, tool: getNote, id: "down", want: http.StatusOK},
		{token: alice, tool: "purge_notes", id: Planted, want: http.StatusOK},
		{token: token("other-tenant", 0), tool: getNote, id: "n1", want: http.StatusOK},
		{token: token("free-text", 0), tool: getNote, id: "n1", want: http.StatusOK},
		{token: alice, tool: Planted + "_tool", id: "n1", want: http.StatusBadRequest},
		{tool: getNote, id: "n1", want: http.StatusUnauthorized},
		{token: token(Subject, -time.Minute), tool: getNote, id: "n1", want: http.StatusUnauthorized},
		{token: alice, tool: getNote, id: "n1", host: Planted + ".example.test", want: http.StatusMisdirectedRequest},
	}
	for i := range requests {
		requests[i].send(t, client, i+1)
	}
}

func addTools(t *testing.T, registry *mcpkit.Registry) {
	t.Helper()

	err := mcpkit.AddTool(registry, &mcpkit.Tool{Name: getNote, Permission: readPerm, Effect: mcpkit.EffectRead},
		func(_ context.Context, in noteInput) (noteOutput, error) {
			switch in.ID {
			case "broken":
				return noteOutput{}, errors.New("row " + Planted + ": password=hunter2")
			case "down":
				return noteOutput{}, mcpkit.Unavailable("search is unavailable", errors.New(Planted))
			default:
				return noteOutput{Text: "hello"}, nil
			}
		})
	if err != nil {
		t.Fatalf("AddTool(get_note) error = %v", err)
	}
	err = mcpkit.AddTool(registry, &mcpkit.Tool{Name: "purge_notes", Permission: adminPerm, Effect: mcpkit.EffectRead},
		func(context.Context, noteInput) (noteOutput, error) {
			return noteOutput{}, errors.New("the handler ran for a denied call")
		})
	if err != nil {
		t.Fatalf("AddTool(purge_notes) error = %v", err)
	}
}

// request is one raw tools/call request.
type request struct {
	token string
	tool  string
	id    string
	host  string
	want  int
}

func (r *request) send(t *testing.T, client *http.Client, number int) {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      number,
		"method":  mcpkit.MethodCallTool,
		"params": map[string]any{
			"name":      r.tool,
			"arguments": map[string]any{"id": r.id},
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    mcpkit.ProtocolVersion,
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			},
		},
	})
	if err != nil {
		t.Fatalf("request %d: encoding: %v", number, err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, resourceURL, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("request %d: NewRequest() error = %v", number, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpkit.ProtocolVersion)
	req.Header.Set("Mcp-Method", mcpkit.MethodCallTool)
	req.Header.Set("Mcp-Name", r.tool)
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	if r.host != "" {
		req.Host = r.host
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request %d: %v", number, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("request %d: Body.Close() error = %v", number, closeErr)
		}
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("request %d: reading the body: %v", number, err)
	}
	if resp.StatusCode != r.want {
		t.Fatalf("request %d: status = %d, want %d: %s", number, resp.StatusCode, r.want, body)
	}
}
