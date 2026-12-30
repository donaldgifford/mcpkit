package spiffe_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
	"github.com/donaldgifford/mcpkit/workload/spiffe"
)

const (
	issuerURL   = "https://id.example.test/realms/lab"
	resourceURL = "https://svc.example.test/mcp"
	edgeHost    = "edge.example.test"
	edgeURL     = "https://edge.example.test/mcp"

	idA    = "spiffe://lab.example.test/agent/a"
	idB    = "spiffe://lab.example.test/agent/b"
	idEdge = "spiffe://lab.example.test/edge"

	toolWhoAmI = "who_am_i"
	none       = "none"
)

// whoAmI is what the tool reports: the workload on the principal the
// runtime gave the handler.
type whoAmI struct {
	Workload string `json:"workload"`
}

// auditLog keeps the workload and the reason of every audited call.
type auditLog struct {
	mu        sync.Mutex
	workloads []string
	reasons   []string
}

func (a *auditLog) Record(_ context.Context, event *mcpkit.AuditEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.workloads = append(a.workloads, event.Actor.WorkloadID)
	a.reasons = append(a.reasons, event.Reason)
}

func (a *auditLog) last() string {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(a.workloads) == 0 {
		return "no call was audited"
	}

	return a.workloads[len(a.workloads)-1]
}

// lastReason returns the reason of the newest audited decision.
func (a *auditLog) lastReason() string {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(a.reasons) == 0 {
		return "no call was audited"
	}

	return a.reasons[len(a.reasons)-1]
}

// reasonWrongWorkload is why [onlyFor] denies.
const reasonWrongWorkload = "wrong_workload"

// onlyFor is a host policy of one rule: what next allows is allowed on
// one workload and denied everywhere else. It stands in for a grant
// bound to a workload; examples/lore has a fuller one.
type onlyFor struct {
	workload string
	next     identity.Authorizer
}

func (o onlyFor) Decide(ctx context.Context, req *identity.Request) (identity.Decision, error) {
	if req.Principal.Workload == nil || req.Principal.Workload.SPIFFEID != o.workload {
		return identity.Decision{Reason: reasonWrongWorkload}, nil
	}

	return o.next.Decide(ctx, req)
}

// mounted is an MCP resource behind token verification and this
// package's verifier, with one tool that says who the runtime thinks is
// calling.
type mounted struct {
	network *mcptest.Network
	clock   *mcptest.Clock
	ca      *mcptest.WorkloadCA
	audit   *auditLog
	token   string
	// bound, when set, is the one workload the host's policy serves.
	bound string
}

func mount(t *testing.T) *mounted {
	t.Helper()

	m := &mounted{network: mcptest.NewNetwork(t), clock: mcptest.NewClock(epoch), audit: &auditLog{}}
	m.ca = mcptest.NewWorkloadCA(t, domainLab, m.clock)
	issuer := mcptest.NewIssuer(t, m.network, issuerURL, m.clock)

	mux := http.NewServeMux()
	mux.Handle("/mcp", m.endpoint(t, x509bundle.NewSet(bundleOf(t, m.ca)), m.clock.Now, host))
	m.network.Serve(t, host, mux)

	// One token for every caller: what differs between them is only the
	// certificate, if any, on the connection.
	m.token = oneToken(t, issuer)

	return m
}

// oneToken mints the token every caller in a test uses.
func oneToken(t *testing.T, issuer *mcptest.Issuer) string {
	t.Helper()

	return issuer.AccessToken(t, &mcptest.TokenSpec{
		Subject: "alice", ClientID: "agent-app", Audience: []string{resourceURL}, Scopes: []string{"svc:read"},
	})
}

// endpoint returns the MCP endpoint of a resource that answers to
// allowedHost, verifies tokens of the test issuer, and verifies workloads
// against bundles as of now.
func (m *mounted) endpoint(t *testing.T, bundles x509bundle.Source, now func() time.Time, allowedHost string) http.Handler {
	t.Helper()

	const permission = "whoami.read"
	var policy identity.Authorizer = mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{issuerURL: {"svc:read": {permission}}})
	if m.bound != "" {
		policy = onlyFor{workload: m.bound, next: policy}
	}
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name: "svc", Version: "v0.0.0", Permissions: []string{permission},
		Authorizer: policy, Audit: m.audit, Now: now,
	})
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	err = mcpkit.AddTool(
		registry,
		&mcpkit.Tool{Name: toolWhoAmI, Description: "Say which workload is calling.", Permission: permission, Effect: mcpkit.EffectRead},
		func(ctx context.Context, _ struct{}) (whoAmI, error) {
			principal, _ := identity.FromContext(ctx)
			if principal.Workload == nil {
				return whoAmI{Workload: none}, nil
			}

			return whoAmI{Workload: principal.Workload.SPIFFEID}, nil
		},
	)
	if err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}

	verifier, err := spiffe.NewVerifier(bundles)
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	protection, err := resource.New(&resource.Config{
		Resource:       resourceURL,
		Issuers:        []resource.Issuer{{URL: issuerURL, Algorithms: []string{"ES256"}, Profile: resource.ProfileRFC9068}},
		RequiredScopes: []string{"svc:read"},
		Now:            now,
		HTTPClient:     m.network.Client(),
		Workload:       verifier,
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{Protector: protection, AllowedHosts: []string{allowedHost}})
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}

	return endpoints.MCP
}

// terminate puts a proxy that terminates TLS at edgeHost, in front of
// the resource. It makes its own connection to the resource with
// upstream, and passes on every header the client sent.
func (m *mounted) terminate(t *testing.T, upstream *http.Client) {
	t.Helper()

	target, err := url.Parse("https://" + host)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	m.network.Serve(t, edgeHost, &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = host
		},
		Transport: upstream.Transport,
	})
}

// claims adds headers in which a client, or a proxy speaking for it,
// says which workload it is. They prove nothing.
type claims struct{ base http.RoundTripper }

func (c claims) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-Client-Cert", "By="+idEdge+";URI="+idA)
	r.Header.Set("X-Spiffe-Id", idA)

	return c.base.RoundTrip(r)
}

// ask calls the tool through the official client at endpoint and returns
// the workload the handler saw.
func (m *mounted) ask(t *testing.T, endpoint string, client *http.Client) string {
	t.Helper()

	seen, refusal := m.try(t, endpoint, client)
	if refusal != "" {
		t.Fatalf("CallTool(%s) was refused: %s", toolWhoAmI, refusal)
	}

	return seen
}

// try is ask for a call that may be denied: it returns the workload the
// handler saw, or the refusal the client was given.
func (m *mounted) try(t *testing.T, endpoint string, client *http.Client) (seen, refusal string) {
	t.Helper()

	withToken := mcptest.WithBearer(client, m.token)
	withToken.Transport = claims{base: withToken.Transport}
	session, err := sdk.NewClient(&sdk.Implementation{Name: "workload-test", Version: "v0.0.0"}, nil).Connect(t.Context(),
		&sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: withToken, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatalf("Connect(%s) error = %v", endpoint, err)
	}
	t.Cleanup(func() {
		// Closing after the server has stopped returns an error that says
		// nothing about the test.
		_ = session.Close()
	})

	// The argument names a workload too. It is refused as an unknown
	// input or ignored; it is never evidence.
	got, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: toolWhoAmI})
	if err != nil {
		return "", err.Error()
	}
	if len(got.Content) != 1 {
		t.Fatalf("CallTool(%s) = %+v, want one result", toolWhoAmI, got)
	}
	text, ok := got.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *sdk.TextContent", got.Content[0])
	}
	if got.IsError {
		return "", text.Text
	}
	var out whoAmI
	if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
		t.Fatalf("result %s does not decode: %v", text.Text, err)
	}

	return out.Workload, ""
}

// TestWhereTLSTerminatesDecidesWhoIsSeen is the evidence behind the
// package's statement of what a verified workload is. One client,
// workload A, with one token, reaches the resource four ways. The
// handler and the audit name whoever completed TLS with the resource:
// the client itself when nothing in between terminates TLS, and never
// the client once something does, whatever headers come with it.
func TestWhereTLSTerminatesDecidesWhoIsSeen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// path prepares the route and returns where the client connects.
		path func(*testing.T, *mounted) string
		want string
	}{
		{name: "directly", path: func(*testing.T, *mounted) string { return resourceURL }, want: idA},
		{
			name: "through a load balancer that passes TCP through",
			path: func(t *testing.T, m *mounted) string {
				t.Helper()
				m.network.Passthrough(t, host)

				return resourceURL
			},
			want: idA,
		},
		{
			name: "through a proxy that terminates TLS and has its own SVID",
			path: func(t *testing.T, m *mounted) string {
				t.Helper()
				m.terminate(t, m.network.ClientWithCertificate(m.ca.SVID(t, "/edge", time.Hour)))

				return edgeURL
			},
			want: idEdge,
		},
		{
			name: "through a proxy that terminates TLS and presents nothing",
			path: func(t *testing.T, m *mounted) string {
				t.Helper()
				m.terminate(t, m.network.Client())

				return edgeURL
			},
			want: none,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := mount(t)
			endpoint := tt.path(t, m)
			client := m.network.ClientWithCertificate(m.ca.SVID(t, pathA, time.Hour))

			if got := m.ask(t, endpoint, client); got != tt.want {
				t.Errorf("the handler saw %q, want %q", got, tt.want)
			}
			wantAudit := tt.want
			if wantAudit == none {
				wantAudit = ""
			}
			if got := m.audit.last(); got != wantAudit {
				t.Errorf("the audit names workload %q, want %q", got, wantAudit)
			}
		})
	}
}

// TestTwoWorkloadsOneToken checks the runtime end to end: the same
// token on two connections is two workloads, and on a third connection
// with no certificate it is none.
func TestTwoWorkloadsOneToken(t *testing.T) {
	t.Parallel()
	m := mount(t)

	for want, client := range map[string]*http.Client{
		idA:  m.network.ClientWithCertificate(m.ca.SVID(t, pathA, time.Hour)),
		idB:  m.network.ClientWithCertificate(m.ca.SVID(t, pathB, time.Hour)),
		none: m.network.Client(),
	} {
		if got := m.ask(t, resourceURL, client); got != want {
			t.Errorf("the handler saw %q, want %q", got, want)
		}
	}
}

// TestACertificateThatDoesNotVerifyIsNotServed checks the other half of
// failing closed: a caller with a good token and a certificate from an
// authority the host does not accept is turned away, not served as a
// caller with no workload.
func TestACertificateThatDoesNotVerifyIsNotServed(t *testing.T) {
	t.Parallel()
	m := mount(t)
	stranger := mcptest.NewWorkloadCA(t, domainOther, m.clock)

	client := mcptest.WithBearer(m.network.ClientWithCertificate(stranger.SVID(t, pathA, time.Hour)), m.token)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, resourceURL, http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" {
		t.Errorf(
			"status = %d with challenge %q, want %d and no challenge",
			resp.StatusCode,
			resp.Header.Get("WWW-Authenticate"),
			http.StatusForbidden,
		)
	}
	if got := m.audit.last(); got != "no call was audited" {
		t.Errorf("a call was audited for workload %q, want the request refused before the runtime", got)
	}
}
