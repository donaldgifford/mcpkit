package readers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/readers"
	"github.com/donaldgifford/mcpkit/mcptest"
)

const (
	issuerURL   = "https://id.example.test/realms/lab"
	docsHost    = "docs.example.test"
	guardHost   = "guardian.example.test"
	docsMeta    = "https://docs.example.test/.well-known/oauth-protected-resource/mcp"
	guardMeta   = "https://guardian.example.test/.well-known/oauth-protected-resource/mcp"
	agentClient = "agent-app"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// auditLog is an AuditSink that keeps every event.
type auditLog struct {
	mu     sync.Mutex
	events []mcpkit.AuditEvent
}

func (a *auditLog) Record(_ context.Context, event *mcpkit.AuditEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.events = append(a.events, *event)
}

func (a *auditLog) all() []mcpkit.AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]mcpkit.AuditEvent(nil), a.events...)
}

// by returns the events recorded for one subject, in order.
func (a *auditLog) by(subject string) []mcpkit.AuditEvent {
	var out []mcpkit.AuditEvent
	events := a.all()
	for i := range events {
		if events[i].Actor.Subject == subject {
			out = append(out, events[i])
		}
	}

	return out
}

// fixture is both resources on one listener, with one disposable issuer.
type fixture struct {
	issuer   *mcptest.Issuer
	clock    *mcptest.Clock
	docs     *readers.DocStore
	controls *readers.ControlStore
	audit    *auditLog
	// client is the one HTTP client every caller's requests go through, so
	// callers share its connections.
	client *http.Client
}

// newFixture serves the synthetic data. A test that needs other data
// passes its own stores.
func newFixture(t *testing.T, docs *readers.DocStore, controls *readers.ControlStore) *fixture {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	issuer := mcptest.NewIssuer(t, network, issuerURL, clock)

	syntheticDocs, syntheticControls := readers.SyntheticData(issuerURL)
	if docs == nil {
		docs = syntheticDocs
	}
	if controls == nil {
		controls = syntheticControls
	}

	f := &fixture{
		issuer:   issuer,
		clock:    clock,
		docs:     docs,
		controls: controls,
		audit:    &auditLog{},
		client:   network.Client(),
	}

	mux := http.NewServeMux()
	err := readers.Mount(mux, &readers.Options{
		IssuerURL:  issuerURL,
		HTTPClient: network.Client(),
		Now:        clock.Now,
		Audit:      f.audit,
	}, docs, controls)
	if err != nil {
		t.Fatalf("Mount() error = %v", err)
	}
	// One listener answers for both hosts, as two services behind one
	// ingress would.
	if err := network.Start(t.Context(), mux, docsHost, guardHost); err != nil {
		t.Fatalf("Network.Start() error = %v", err)
	}

	return f
}

func reader(subject string) readers.Reader {
	return readers.Reader{Issuer: issuerURL, Subject: subject}
}

// docsToken returns the access token a Docs reader holds.
func docsToken(subject string) *mcptest.TokenSpec {
	return &mcptest.TokenSpec{
		Subject:  subject,
		ClientID: agentClient,
		Audience: []string{readers.DocsURL},
		Scopes:   []string{readers.DocsScope},
	}
}

// guardianToken returns the access token a Guardian reader holds.
func guardianToken(subject string, scopes ...string) *mcptest.TokenSpec {
	if len(scopes) == 0 {
		scopes = []string{readers.GuardianScope}
	}

	return &mcptest.TokenSpec{
		Subject:  subject,
		ClientID: agentClient,
		Audience: []string{readers.GuardianURL},
		Scopes:   scopes,
	}
}

// connect opens an MCP session to resourceURL as the holder of spec.
func (f *fixture) connect(t *testing.T, resourceURL string, spec *mcptest.TokenSpec) *sdk.ClientSession {
	t.Helper()

	return f.connectWith(t, resourceURL, f.issuer.AccessToken(t, spec))
}

// connectWith opens an MCP session to resourceURL with a bearer token.
func (f *fixture) connectWith(t *testing.T, resourceURL, token string) *sdk.ClientSession {
	t.Helper()

	client := sdk.NewClient(&sdk.Implementation{Name: "matrix", Version: "v0.0.0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint:             resourceURL,
		HTTPClient:           mcptest.WithBearer(f.client, token),
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("Connect(%s) error = %v", resourceURL, err)
	}
	t.Cleanup(func() {
		// Closing after the server has stopped returns an error that says
		// nothing about the test.
		_ = session.Close()
	})

	return session
}

// structured decodes a tool result's structured content into T.
func structured[T any](t *testing.T, result *sdk.CallToolResult) T {
	t.Helper()

	if result.IsError {
		t.Fatalf("tool result is an error: %s", text(t, result))
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("encoding the structured content: %v", err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content %s does not decode into %T: %v", raw, out, err)
	}

	return out
}

// text returns the text of a tool result's first content block.
func text(t *testing.T, result *sdk.CallToolResult) string {
	t.Helper()

	if len(result.Content) == 0 {
		t.Fatal("tool result has no content")
	}
	block, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *TextContent", result.Content[0])
	}

	return block.Text
}
