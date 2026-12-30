package resource_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// hostWorld is one resource whose tokens are checked by a host verifier.
type hostWorld struct {
	handler  http.Handler
	metadata http.Handler
	checks   *checkLog
	// verified counts the verifier's calls, reached the guarded handler's.
	verified atomic.Int64
	reached  atomic.Int64
	last     atomic.Pointer[identity.Principal]
}

// newHostWorld protects a resource with verify, which stands in for a
// host's existing token verification.
func newHostWorld(t *testing.T, verify func(token string) (*identity.Principal, error)) *hostWorld {
	t.Helper()

	w := &hostWorld{checks: &checkLog{}}
	protection, err := resource.New(&resource.Config{
		Resource:             docsURL,
		RequiredScopes:       []string{"docs:read"},
		AuthorizationServers: []string{issuerURL},
		Verifier: resource.VerifierFunc(func(_ context.Context, token string) (*identity.Principal, error) {
			w.verified.Add(1)

			return verify(token)
		}),
		Observer: w.checks,
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	w.handler = protection.Protect(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.reached.Add(1)
		if p, ok := identity.FromContext(r.Context()); ok {
			w.last.Store(&p)
		}
		rw.WriteHeader(http.StatusNoContent)
	}))
	for _, handler := range protection.Metadata() {
		w.metadata = handler
	}

	return w
}

func (w *hostWorld) call(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)

	return rec
}

func hostPrincipal() *identity.Principal {
	return &identity.Principal{
		Issuer:   issuerURL,
		Subject:  "user:github:alice",
		ClientID: "agent-app",
		Kind:     identity.KindUser,
		Scopes:   []string{"docs:read"},
	}
}

func TestHostVerifier(t *testing.T) {
	t.Parallel()

	const secretCause = "kid 7 not in keyring /var/lib/keys"

	tests := []struct {
		name string
		// verify is the host's answer for the token "presented".
		verify      func(string) (*identity.Principal, error)
		token       string
		wantStatus  int
		wantError   string
		wantReached int64
		wantCheck   check
	}{
		{
			name:        "accepted",
			verify:      func(string) (*identity.Principal, error) { return hostPrincipal(), nil },
			token:       "presented",
			wantStatus:  http.StatusNoContent,
			wantReached: 1,
			wantCheck:   check{issuer: resource.HostIssuer, outcome: resource.OutcomeOK},
		},
		{
			name:       "refused by the host",
			verify:     func(string) (*identity.Principal, error) { return nil, errors.New(secretCause) },
			token:      "presented",
			wantStatus: http.StatusUnauthorized,
			wantError:  "invalid_token",
			wantCheck:  check{issuer: resource.HostIssuer, outcome: resource.OutcomeInvalid},
		},
		{
			name:       "host returns no principal and no error",
			verify:     func(string) (*identity.Principal, error) { return nil, nil },
			token:      "presented",
			wantStatus: http.StatusUnauthorized,
			wantError:  "invalid_token",
			wantCheck:  check{issuer: resource.HostIssuer, outcome: resource.OutcomeInvalid},
		},
		{
			name: "principal with no subject",
			verify: func(string) (*identity.Principal, error) {
				p := hostPrincipal()
				p.Subject = ""

				return p, nil
			},
			token:      "presented",
			wantStatus: http.StatusUnauthorized,
			wantError:  "invalid_token",
			wantCheck:  check{issuer: resource.HostIssuer, outcome: resource.OutcomeInvalid},
		},
		{
			name: "principal with no issuer",
			verify: func(string) (*identity.Principal, error) {
				p := hostPrincipal()
				p.Issuer = ""

				return p, nil
			},
			token:      "presented",
			wantStatus: http.StatusUnauthorized,
			wantError:  "invalid_token",
			wantCheck:  check{issuer: resource.HostIssuer, outcome: resource.OutcomeInvalid},
		},
		{
			name: "principal with no kind",
			verify: func(string) (*identity.Principal, error) {
				p := hostPrincipal()
				p.Kind = ""

				return p, nil
			},
			token:      "presented",
			wantStatus: http.StatusUnauthorized,
			wantError:  "invalid_token",
			wantCheck:  check{issuer: resource.HostIssuer, outcome: resource.OutcomeInvalid},
		},
		{
			// The scope gate is still this package's, whoever verified.
			name: "accepted without the required scope",
			verify: func(string) (*identity.Principal, error) {
				p := hostPrincipal()
				p.Scopes = []string{"profile:read"}

				return p, nil
			},
			token:      "presented",
			wantStatus: http.StatusForbidden,
			wantError:  "insufficient_scope",
			wantCheck:  check{issuer: resource.HostIssuer, outcome: resource.OutcomeInsufficientScope},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newHostWorld(t, tt.verify)

			rec := w.call(t, tt.token)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			challenge := rec.Header().Get("WWW-Authenticate")
			if tt.wantError != "" && !strings.Contains(challenge, `error="`+tt.wantError+`"`) {
				t.Errorf("challenge = %q, want error %q", challenge, tt.wantError)
			}
			if strings.Contains(challenge+rec.Body.String(), "keyring") {
				t.Errorf("the host verifier's error text reached the client: %q %q", challenge, rec.Body.String())
			}
			if got := w.reached.Load(); got != tt.wantReached {
				t.Errorf("guarded handler calls = %d, want %d", got, tt.wantReached)
			}
			if got := w.checks.all(); len(got) != 1 || got[0] != tt.wantCheck {
				t.Errorf("observed checks = %+v, want exactly %+v", got, tt.wantCheck)
			}
		})
	}
}

func TestHostVerifierIsNotAskedWithoutAToken(t *testing.T) {
	t.Parallel()
	w := newHostWorld(t, func(string) (*identity.Principal, error) { return hostPrincipal(), nil })

	if rec := w.call(t, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if got := w.verified.Load(); got != 0 {
		t.Errorf("verifier calls for a request with no token = %d, want 0", got)
	}
}

// TestHostVerifierPrincipalIsCopied checks that the host keeping, and later
// changing, the principal it returned cannot change who a request runs as.
func TestHostVerifierPrincipalIsCopied(t *testing.T) {
	t.Parallel()

	shared := hostPrincipal()
	w := newHostWorld(t, func(string) (*identity.Principal, error) { return shared, nil })

	if rec := w.call(t, "presented"); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	shared.Subject = "user:github:mallory"
	shared.Scopes[0] = "admin"

	bound := w.last.Load()
	if bound == nil || bound.Subject != "user:github:alice" || !slices.Equal(bound.Scopes, []string{"docs:read"}) {
		t.Errorf("bound principal = %+v, want alice with docs:read, unchanged by the host", bound)
	}
}

func TestHostVerifierMetadataAdvertisesTheConfiguredServers(t *testing.T) {
	t.Parallel()
	w := newHostWorld(t, func(string) (*identity.Principal, error) { return hostPrincipal(), nil })

	rec := httptest.NewRecorder()
	w.metadata.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
	var metadata struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &metadata); err != nil {
		t.Fatalf("metadata is not JSON: %v", err)
	}
	if metadata.Resource != docsURL || !slices.Equal(metadata.AuthorizationServers, []string{issuerURL}) {
		t.Errorf("metadata = %+v, want resource %s and server %s", metadata, docsURL, issuerURL)
	}
}

func TestNewRejectsAmbiguousTrust(t *testing.T) {
	t.Parallel()

	verifier := resource.VerifierFunc(func(context.Context, string) (*identity.Principal, error) { return hostPrincipal(), nil })
	issuer := resource.Issuer{URL: issuerURL, Algorithms: []string{"ES256"}, Profile: resource.ProfileRFC9068}

	tests := []struct {
		name string
		cfg  resource.Config
	}{
		{
			name: "issuers and a verifier",
			cfg: resource.Config{
				Resource: docsURL, Issuers: []resource.Issuer{issuer},
				Verifier: verifier, AuthorizationServers: []string{issuerURL},
			},
		},
		{name: "verifier with no server to advertise", cfg: resource.Config{Resource: docsURL, Verifier: verifier}},
		{
			name: "verifier with a server that is not https",
			cfg: resource.Config{
				Resource: docsURL, Verifier: verifier, AuthorizationServers: []string{"http://id.example.test"},
			},
		},
		{
			name: "issuers with separately listed servers",
			cfg: resource.Config{
				Resource: docsURL, Issuers: []resource.Issuer{issuer}, AuthorizationServers: []string{issuerURL},
			},
		},
		{name: "neither", cfg: resource.Config{Resource: docsURL}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := resource.New(&tt.cfg); err == nil {
				t.Error("resource.New() error = nil, want an error")
			}
		})
	}
}
