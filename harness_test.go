package mcpkit_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/internal/authctx"
)

const (
	testIssuer     = "https://id.example.test"
	permissionRead = "notes.read"
)

var testEpoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// alice is a user whose scope grants permissionRead in defaultGrants.
func alice() *identity.Principal {
	return &identity.Principal{
		Issuer:   testIssuer,
		Subject:  "alice",
		ClientID: "agent-app",
		Kind:     identity.KindUser,
		Scopes:   []string{"notes:read"},
	}
}

func defaultGrants() mcpkit.ScopeGrants {
	return mcpkit.ScopeGrants{testIssuer: {"notes:read": {permissionRead}}}
}

// fakeProtector stands in for token verification. It binds the principal
// returned by pick, or binds nothing when pick returns nil.
type fakeProtector struct {
	pick func(*http.Request) *identity.Principal
}

func (f fakeProtector) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if principal := f.pick(r); principal != nil {
			r = r.WithContext(authctx.With(r.Context(), principal))
		}
		next.ServeHTTP(w, r)
	})
}

func (fakeProtector) Metadata() map[string]http.Handler {
	return map[string]http.Handler{
		"/.well-known/oauth-protected-resource/mcp": http.NotFoundHandler(),
	}
}

func always(p *identity.Principal) func(*http.Request) *identity.Principal {
	return func(*http.Request) *identity.Principal { return p }
}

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

// only returns the single recorded event, failing the test otherwise.
func (a *auditLog) only(t *testing.T) mcpkit.AuditEvent {
	t.Helper()

	events := a.all()
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want 1: %+v", len(events), events)
	}

	return events[0]
}

// harness is a registry served over HTTP with an SDK client attached.
type harness struct {
	registry *mcpkit.Registry
	audit    *auditLog
	url      string
	host     string
	client   *http.Client
}

type harnessOptions struct {
	authorizer identity.Authorizer
	protector  mcpkit.Protector
	origins    []string
	// catalogTTL is the registry's listing freshness hint.
	catalogTTL time.Duration
	observer   mcpkit.Observer
	// preAuth and perPrincipal are the limiters, when a test sets them.
	preAuth      mcpkit.Limiter
	perPrincipal mcpkit.Limiter
	// instructions is the registry's guidance for a client's model.
	instructions string
}

// callerHeader carries the label byCaller chooses a principal from. It
// stands in for a credential: the stand-in protector trusts it, which a
// real one never would.
const callerHeader = "X-Test-Caller"

// byCaller returns a protector that binds the principal registered under
// the request's caller label, or alice when there is none.
func byCaller(principals map[string]*identity.Principal) fakeProtector {
	return fakeProtector{pick: func(r *http.Request) *identity.Principal {
		if principal, ok := principals[r.Header.Get(callerHeader)]; ok {
			return principal
		}

		return alice()
	}}
}

func newRegistry(t *testing.T, opts *harnessOptions) (*mcpkit.Registry, *auditLog) {
	t.Helper()

	authorizer := opts.authorizer
	if authorizer == nil {
		authorizer = mcpkit.NewScopeAuthorizer(defaultGrants())
	}
	audit := &auditLog{}
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:         "harness",
		Version:      "v0.0.0",
		Instructions: opts.instructions,
		Permissions:  []string{permissionRead},
		Authorizer:   authorizer,
		Audit:        audit,
		Now:          func() time.Time { return testEpoch },
		CatalogTTL:   opts.catalogTTL,
		Observer:     opts.observer,
	})
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}

	return registry, audit
}

// newListener returns an unstarted server and the host it will answer on.
func newListener(t *testing.T) (server *httptest.Server, host string) {
	t.Helper()

	server = httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)

	return server, server.Listener.Addr().String()
}

// start mounts endpoints on server and starts it.
func start(t *testing.T, server *httptest.Server, endpoints *mcpkit.Endpoints, registry *mcpkit.Registry, audit *auditLog) *harness {
	t.Helper()

	mux := http.NewServeMux()
	mux.Handle("/mcp", endpoints.MCP)
	server.Config.Handler = mux
	server.Start()

	return &harness{
		registry: registry,
		audit:    audit,
		url:      server.URL + "/mcp",
		host:     server.Listener.Addr().String(),
		client:   server.Client(),
	}
}

// serve builds endpoints for registry and starts an HTTP server for them.
func serve(t *testing.T, registry *mcpkit.Registry, audit *auditLog, opts *harnessOptions) *harness {
	t.Helper()

	protector := opts.protector
	if protector == nil {
		protector = fakeProtector{pick: always(alice())}
	}

	server, host := newListener(t)
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:        protector,
		AllowedHosts:     []string{host},
		AllowedOrigins:   opts.origins,
		PreAuthLimiter:   opts.preAuth,
		PrincipalLimiter: opts.perPrincipal,
	})
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}

	return start(t, server, endpoints, registry, audit)
}

// connect opens an SDK client session to the harness.
func (h *harness) connect(t *testing.T) *sdk.ClientSession {
	t.Helper()

	return h.connectAs(t, "")
}

// connectAs opens an SDK client session whose requests carry a caller
// label for [byCaller].
func (h *harness) connectAs(t *testing.T, label string) *sdk.ClientSession {
	t.Helper()

	client := sdk.NewClient(&sdk.Implementation{Name: "harness-client", Version: "v0.0.0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint:             h.url,
		HTTPClient:           &http.Client{Transport: headerTransport{base: h.client.Transport, name: callerHeader, value: label}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() {
		// Closing after the server has stopped returns an error that says
		// nothing about the test.
		_ = session.Close()
	})

	return session
}

// resultText returns the text of a tool result's first content block.
func resultText(t *testing.T, result *sdk.CallToolResult) string {
	t.Helper()

	if len(result.Content) == 0 {
		t.Fatal("tool result has no content")
	}
	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *TextContent", result.Content[0])
	}

	return text.Text
}

// headerTransport adds one header to every request.
type headerTransport struct {
	base  http.RoundTripper
	name  string
	value string
}

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(h.name, h.value)

	return h.base.RoundTrip(r)
}

// callAs calls get_note on a fresh session and checks that the result
// matches the caller: denied callers must be refused and others served. It
// returns an error instead of failing the test so that it can run on any
// goroutine.
func (h *harness) callAs(ctx context.Context, denied bool) error {
	label := "allowed"
	if denied {
		label = "denied"
	}
	httpClient := &http.Client{Transport: headerTransport{base: h.client.Transport, name: callerHeader, value: label}}

	client := sdk.NewClient(&sdk.Implementation{Name: "harness-client", Version: "v0.0.0"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             h.url,
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return fmt.Errorf("%s caller: Connect() error = %w", label, err)
	}
	defer func() {
		// A close error says nothing about the call that was checked.
		_ = session.Close()
	}()

	result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "get_note", Arguments: map[string]any{"id": "n1"}})
	if err != nil {
		return fmt.Errorf("%s caller: CallTool() error = %w", label, err)
	}
	if result.IsError != denied {
		return fmt.Errorf("%s caller: CallTool() IsError = %v, want %v", label, result.IsError, denied)
	}

	return nil
}
