package resource_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

const (
	issuerURL   = "https://id.example.test/realms/lab"
	docsURL     = "https://docs.example.test/mcp"
	guardianURL = "https://guardian.example.test/mcp"

	docsMetadataURL = "https://docs.example.test/.well-known/oauth-protected-resource/mcp"
)

var testEpoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// world is one disposable issuer and two resources that trust it.
type world struct {
	clock    *mcptest.Clock
	issuer   *mcptest.Issuer
	docs     *guarded
	guardian *guarded
	// checks records every credential check either resource made.
	checks *checkLog
}

// guarded is a protected handler that records what reached it.
type guarded struct {
	protection *resource.Protection
	handler    http.Handler
	reached    atomic.Int64

	mu   sync.Mutex
	last identity.Principal
}

func (g *guarded) principal() identity.Principal {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.last
}

func newWorld(t *testing.T) *world {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(testEpoch)
	issuer := mcptest.NewIssuer(t, network, issuerURL, clock)
	checks := &checkLog{}

	newGuarded := func(resourceURL string, scopes []string) *guarded {
		protection, err := resource.New(&resource.Config{
			Resource:       resourceURL,
			RequiredScopes: scopes,
			Issuers: []resource.Issuer{{
				URL:            issuer.URL(),
				Alias:          "lab",
				Algorithms:     []string{"ES256"},
				Profile:        resource.ProfileRFC9068,
				ServiceClients: []string{"docs-reader"},
			}},
			Now:        clock.Now,
			HTTPClient: network.Client(),
			Observer:   checks,
		})
		if err != nil {
			t.Fatalf("resource.New(%s) error = %v", resourceURL, err)
		}

		g := &guarded{protection: protection}
		g.handler = protection.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			g.reached.Add(1)
			if p, ok := identity.FromContext(r.Context()); ok {
				g.mu.Lock()
				g.last = p
				g.mu.Unlock()
			}
			w.WriteHeader(http.StatusNoContent)
		}))

		return g
	}

	return &world{
		clock:    clock,
		issuer:   issuer,
		checks:   checks,
		docs:     newGuarded(docsURL, []string{"docs:read"}),
		guardian: newGuarded(guardianURL, []string{"compliance:read"}),
	}
}

func (w *world) docsToken(t *testing.T, change func(*mcptest.TokenSpec)) string {
	t.Helper()

	spec := &mcptest.TokenSpec{
		Subject:  "alice",
		ClientID: "agent-app",
		Audience: []string{docsURL},
		Scopes:   []string{"docs:read"},
	}
	if change != nil {
		change(spec)
	}

	return w.issuer.AccessToken(t, spec)
}

func call(t *testing.T, g *guarded, token string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{"secret":"body"}`))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	g.handler.ServeHTTP(rec, req)

	return rec
}

// TestOneTokenTwoAudiences is the demonstration RFC-0001 leads with: a token
// issued for one resource works there and is refused by the other, although
// both trust the same issuer and the same signing key.
func TestOneTokenTwoAudiences(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	token := w.docsToken(t, nil)

	if rec := call(t, w.docs, token); rec.Code != http.StatusNoContent {
		t.Fatalf("docs with docs token: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	got := w.docs.principal()
	want := identity.Principal{
		Issuer:   issuerURL,
		Subject:  "alice",
		ClientID: "agent-app",
		Kind:     identity.KindUser,
	}
	if got.Issuer != want.Issuer || got.Subject != want.Subject || got.ClientID != want.ClientID || got.Kind != want.Kind {
		t.Errorf("principal = %+v, want %+v", got, want)
	}
	if !got.HasScope("docs:read") {
		t.Errorf("principal scopes = %v, want docs:read", got.Scopes)
	}

	rec := call(t, w.guardian, token)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("guardian with docs token: status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if got := w.guardian.reached.Load(); got != 0 {
		t.Errorf("guardian handler reached %d times, want 0", got)
	}
}

func TestRejectedCredentials(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		token         func(t *testing.T, w *world) string
		wantStatus    int
		wantChallenge string
	}{
		{
			name:          "no token",
			token:         func(*testing.T, *world) string { return "" },
			wantStatus:    http.StatusUnauthorized,
			wantChallenge: `Bearer resource_metadata="` + docsMetadataURL + `", scope="docs:read"`,
		},
		{
			name:       "not a JWT",
			token:      func(*testing.T, *world) string { return "not-a-token" },
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "ID token with the right audience",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.issuer.IDToken(t, &mcptest.TokenSpec{
					Subject: "alice", ClientID: "agent-app", Audience: []string{docsURL}, Scopes: []string{"docs:read"},
				})
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "audience for the other resource",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Audience = []string{guardianURL} })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "audience that only shares a prefix",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Audience = []string{docsURL + "/"} })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "no audience",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Audience = nil })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "expired",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.TTL = -time.Minute })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "not yet valid",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.NotBefore = testEpoch.Add(time.Hour) })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "issuer that is not configured",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Issuer = "https://evil.example.test" })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "issuer that differs by a trailing slash",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Issuer = issuerURL + "/" })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "key ID the issuer never published",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.KeyID = "unknown-key" })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "no subject",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Subject = "" })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "subject equal to an unlisted client",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Subject = "agent-app" })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "service client carrying a user subject",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.ClientID = "docs-reader" })
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "valid caller with an unrelated scope",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Scopes = []string{"unrelated"} })
			},
			wantStatus:    http.StatusForbidden,
			wantChallenge: `Bearer error="insufficient_scope", resource_metadata="` + docsMetadataURL + `", scope="docs:read"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)

			rec := call(t, w.docs, tt.token(t, w))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			wantChallenge := tt.wantChallenge
			if wantChallenge == "" {
				wantChallenge = `Bearer error="invalid_token", resource_metadata="` + docsMetadataURL + `", scope="docs:read"`
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != wantChallenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, wantChallenge)
			}
			if got := w.docs.reached.Load(); got != 0 {
				t.Errorf("handler reached %d times, want 0", got)
			}
		})
	}
}

func TestServiceClientIsAServicePrincipal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	token := w.docsToken(t, func(s *mcptest.TokenSpec) {
		s.Subject = "docs-reader"
		s.ClientID = "docs-reader"
	})
	if rec := call(t, w.docs, token); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := w.docs.principal().Kind; got != identity.KindService {
		t.Errorf("Kind = %q, want %q", got, identity.KindService)
	}
}

func TestUnknownIssuerCausesNoOutboundRequest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	token := w.docsToken(t, func(s *mcptest.TokenSpec) { s.Issuer = "https://evil.example.test" })
	call(t, w.docs, token)

	if got := w.issuer.JWKSRequests(); got != 0 {
		t.Errorf("JWKS requests = %d, want 0 before any trusted token is seen", got)
	}
}

func TestKeyRollover(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	if rec := call(t, w.docs, w.docsToken(t, nil)); rec.Code != http.StatusNoContent {
		t.Fatalf("first key: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := w.issuer.JWKSRequests(); got != 1 {
		t.Fatalf("JWKS requests after first token = %d, want 1", got)
	}

	// A second token under the cached key needs no fetch.
	call(t, w.docs, w.docsToken(t, nil))
	if got := w.issuer.JWKSRequests(); got != 1 {
		t.Errorf("JWKS requests after cached verification = %d, want 1", got)
	}

	// A new key ID inside the refresh interval is refused without a fetch.
	w.issuer.Rotate(t)
	rotated := w.docsToken(t, nil)
	if rec := call(t, w.docs, rotated); rec.Code != http.StatusUnauthorized {
		t.Errorf("new key inside refresh interval: status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if got := w.issuer.JWKSRequests(); got != 1 {
		t.Errorf("JWKS requests inside refresh interval = %d, want 1", got)
	}

	// Once the interval has passed, the unknown key ID triggers one refresh.
	w.clock.Advance(resource.MinKeyRefreshInterval + time.Second)
	rotated = w.docsToken(t, nil)
	if rec := call(t, w.docs, rotated); rec.Code != http.StatusNoContent {
		t.Errorf("new key after refresh interval: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := w.issuer.JWKSRequests(); got != 2 {
		t.Errorf("JWKS requests after rollover = %d, want 2", got)
	}
}

func TestKeysAreNotTrustedPastTheirLifetime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	if rec := call(t, w.docs, w.docsToken(t, nil)); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}

	// The issuer goes down and the cached keys age out.
	w.issuer.FailJWKS(true)
	w.clock.Advance(resource.KeyLifetime + time.Second)
	if rec := call(t, w.docs, w.docsToken(t, nil)); rec.Code != http.StatusUnauthorized {
		t.Errorf("stale keys during outage: status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}

	// It recovers, and verification recovers after the refresh interval.
	w.issuer.FailJWKS(false)
	w.clock.Advance(resource.MinKeyRefreshInterval + time.Second)
	if rec := call(t, w.docs, w.docsToken(t, nil)); rec.Code != http.StatusNoContent {
		t.Errorf("after recovery: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}

func TestConcurrentFirstUseFetchesKeysOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	token := w.docsToken(t, nil)

	const callers = 16
	var wg sync.WaitGroup
	statuses := make([]int, callers)
	for i := range callers {
		wg.Go(func() {
			statuses[i] = call(t, w.docs, token).Code
		})
	}
	wg.Wait()

	for i, status := range statuses {
		if status != http.StatusNoContent {
			t.Errorf("caller %d: status = %d, want %d", i, status, http.StatusNoContent)
		}
	}
	if got := w.issuer.JWKSRequests(); got != 1 {
		t.Errorf("JWKS requests = %d, want 1 for %d concurrent first uses", got, callers)
	}
}

func TestMetadata(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	routes := w.docs.protection.Metadata()
	handler, ok := routes["/.well-known/oauth-protected-resource/mcp"]
	if !ok {
		t.Fatalf("Metadata() paths = %v, want the RFC 9728 path for /mcp", keys(routes))
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var doc struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
		BearerMethods        []string `json:"bearer_methods_supported"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if doc.Resource != docsURL {
		t.Errorf("resource = %q, want %q", doc.Resource, docsURL)
	}
	if len(doc.AuthorizationServers) != 1 || doc.AuthorizationServers[0] != issuerURL {
		t.Errorf("authorization_servers = %v, want [%s]", doc.AuthorizationServers, issuerURL)
	}
	if len(doc.ScopesSupported) != 1 || doc.ScopesSupported[0] != "docs:read" {
		t.Errorf("scopes_supported = %v, want [docs:read]", doc.ScopesSupported)
	}
	if len(doc.BearerMethods) != 1 || doc.BearerMethods[0] != "header" {
		t.Errorf("bearer_methods_supported = %v, want [header]", doc.BearerMethods)
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", http.NoBody))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST metadata: status = %d, want %d", post.Code, http.StatusMethodNotAllowed)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	t.Parallel()

	valid := func() *resource.Config {
		return &resource.Config{
			Resource: docsURL,
			Issuers: []resource.Issuer{{
				URL: issuerURL, Algorithms: []string{"ES256"}, Profile: resource.ProfileRFC9068,
			}},
		}
	}

	tests := []struct {
		name   string
		change func(*resource.Config)
	}{
		{name: "no resource", change: func(c *resource.Config) { c.Resource = "" }},
		{name: "http resource", change: func(c *resource.Config) { c.Resource = "http://docs.example.test/mcp" }},
		{name: "relative resource", change: func(c *resource.Config) { c.Resource = "/mcp" }},
		{name: "resource with a query", change: func(c *resource.Config) { c.Resource = docsURL + "?a=b" }},
		{name: "resource with a fragment", change: func(c *resource.Config) { c.Resource = docsURL + "#x" }},
		{name: "no issuers", change: func(c *resource.Config) { c.Issuers = nil }},
		{name: "http issuer", change: func(c *resource.Config) { c.Issuers[0].URL = "http://id.example.test" }},
		{name: "duplicate issuer", change: func(c *resource.Config) { c.Issuers = append(c.Issuers, c.Issuers[0]) }},
		{name: "no algorithms", change: func(c *resource.Config) { c.Issuers[0].Algorithms = nil }},
		{name: "symmetric algorithm", change: func(c *resource.Config) { c.Issuers[0].Algorithms = []string{"HS256"} }},
		{name: "none algorithm", change: func(c *resource.Config) { c.Issuers[0].Algorithms = []string{"none"} }},
		{name: "no profile", change: func(c *resource.Config) { c.Issuers[0].Profile = "" }},
		{name: "unknown profile", change: func(c *resource.Config) { c.Issuers[0].Profile = "guess" }},
		{name: "http JWKS URL", change: func(c *resource.Config) { c.Issuers[0].JWKSURL = "http://id.example.test/jwks" }},
		{name: "empty scope", change: func(c *resource.Config) { c.RequiredScopes = []string{""} }},
		{name: "scope with a space", change: func(c *resource.Config) { c.RequiredScopes = []string{"a b"} }},
		{name: "relative metadata alias", change: func(c *resource.Config) { c.MetadataAliases = []string{"metadata"} }},
	}

	if _, err := resource.New(valid()); err != nil {
		t.Fatalf("New(valid) error = %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := valid()
			tt.change(cfg)
			if _, err := resource.New(cfg); err == nil {
				t.Error("New() error = nil, want a configuration error")
			}
		})
	}
}

func keys(m map[string]http.Handler) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	return out
}
