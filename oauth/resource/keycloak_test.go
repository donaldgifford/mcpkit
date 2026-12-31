package resource_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// The tokens here are synthetic. They are shaped like the ones a Keycloak
// 26.7 realm issued in the trial INV-0004 records: a "JWT" header type on
// everything, the kind of token in the "typ" claim and the client in
// "azp".

const (
	keycloakUser    = "42caf9aa-8200-4bc6-8ed7-725bc8d8a784"
	keycloakAccount = "a7f52928-ccee-4bab-a30a-665064895c3e"
)

// keycloakWorld is one resource that trusts the test issuer under the
// Keycloak profile.
type keycloakWorld struct {
	issuer  *mcptest.Issuer
	handler http.Handler
	last    *identity.Principal
}

func newKeycloakWorld(t *testing.T) *keycloakWorld {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(testEpoch)
	w := &keycloakWorld{issuer: mcptest.NewIssuer(t, network, issuerURL, clock)}
	protection, err := resource.New(&resource.Config{
		Resource:       docsURL,
		RequiredScopes: []string{"docs:read"},
		Issuers: []resource.Issuer{{
			URL:            issuerURL,
			Algorithms:     []string{"ES256"},
			Profile:        resource.ProfileKeycloak,
			ServiceClients: []string{"docs-reader"},
		}},
		Now:        clock.Now,
		HTTPClient: network.Client(),
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	w.handler = protection.Protect(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if p, ok := identity.FromContext(r.Context()); ok {
			w.last = &p
		}
		rw.WriteHeader(http.StatusNoContent)
	}))

	return w
}

// userToken is what Keycloak issues to a user through agent-app.
func userToken() *mcptest.TokenSpec {
	return &mcptest.TokenSpec{
		Subject:  keycloakUser,
		Audience: []string{docsURL},
		Scopes:   []string{"docs:read", "profile"},
		Extra:    map[string]any{"typ": "Bearer", "azp": "agent-app"},
	}
}

// serviceToken is what Keycloak issues to docs-reader for itself.
func serviceToken() *mcptest.TokenSpec {
	return &mcptest.TokenSpec{
		Subject:  keycloakAccount,
		ClientID: "docs-reader",
		Audience: []string{docsURL},
		Scopes:   []string{"docs:read"},
		Extra:    map[string]any{"typ": "Bearer", "azp": "docs-reader"},
	}
}

func (w *keycloakWorld) present(t *testing.T, token string) int {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)

	return rec.Code
}

func TestKeycloakProfileAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		spec *mcptest.TokenSpec
		want identity.Principal
	}{
		{
			name: "a user through a client",
			spec: userToken(),
			want: identity.Principal{
				Issuer: issuerURL, Subject: keycloakUser, ClientID: "agent-app",
				Kind: identity.KindUser, Scopes: []string{"docs:read", "profile"},
			},
		},
		{
			name: "a listed service client for itself",
			spec: serviceToken(),
			want: identity.Principal{
				Issuer: issuerURL, Subject: keycloakAccount, ClientID: "docs-reader",
				Kind: identity.KindService, Scopes: []string{"docs:read"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newKeycloakWorld(t)

			// Keycloak sets the header type "JWT" on access tokens too, which
			// is what the test issuer's ID token helper produces.
			if status := w.present(t, w.issuer.IDToken(t, tt.spec)); status != http.StatusNoContent {
				t.Fatalf("status = %d, want 204", status)
			}
			got := w.last
			if got == nil || got.Issuer != tt.want.Issuer || got.Subject != tt.want.Subject || got.ClientID != tt.want.ClientID ||
				got.Kind != tt.want.Kind || !slices.Equal(got.Scopes, tt.want.Scopes) {
				t.Errorf("principal = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestKeycloakProfileRefuses(t *testing.T) {
	t.Parallel()

	change := func(base *mcptest.TokenSpec, edit func(*mcptest.TokenSpec)) *mcptest.TokenSpec {
		edit(base)

		return base
	}
	tests := []struct {
		name string
		spec *mcptest.TokenSpec
		// rfc9068 mints the token with the "at+jwt" header type.
		rfc9068 bool
	}{
		{
			// The audience overlaps on purpose: only the marker refuses it.
			name: "an ID token",
			spec: change(userToken(), func(s *mcptest.TokenSpec) { s.Extra["typ"] = "ID" }),
		},
		{name: "a refresh token", spec: change(userToken(), func(s *mcptest.TokenSpec) { s.Extra["typ"] = "Refresh" })},
		{name: "no typ claim", spec: change(userToken(), func(s *mcptest.TokenSpec) { delete(s.Extra, "typ") })},
		{
			name:    "an RFC 9068 token with no typ claim",
			spec:    change(userToken(), func(s *mcptest.TokenSpec) { delete(s.Extra, "typ") }),
			rfc9068: true,
		},
		{name: "no authorized party", spec: change(userToken(), func(s *mcptest.TokenSpec) { delete(s.Extra, "azp") })},
		{name: "no subject", spec: change(userToken(), func(s *mcptest.TokenSpec) { s.Subject = "" })},
		{name: "another audience", spec: change(userToken(), func(s *mcptest.TokenSpec) { s.Audience = []string{guardianURL} })},
		{name: "no audience", spec: change(userToken(), func(s *mcptest.TokenSpec) { s.Audience = nil })},
		{
			name: "client ID and authorized party differ",
			spec: change(serviceToken(), func(s *mcptest.TokenSpec) { s.Extra["azp"] = "agent-app" }),
		},
		{
			// A user who signed in through a client listed as a service.
			name: "a user's token from a service client",
			spec: change(serviceToken(), func(s *mcptest.TokenSpec) { s.ClientID = "" }),
		},
		{
			name: "an unlisted client acting for itself",
			spec: change(serviceToken(), func(s *mcptest.TokenSpec) { s.ClientID, s.Extra["azp"] = "other-service", "other-service" }),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newKeycloakWorld(t)

			token := w.issuer.IDToken(t, tt.spec)
			if tt.rfc9068 {
				token = w.issuer.AccessToken(t, tt.spec)
			}
			if status := w.present(t, token); status != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", status)
			}
			if w.last != nil {
				t.Errorf("the guarded handler ran as %+v", w.last)
			}
		})
	}
}

// TestRFC9068ProfileRefusesKeycloakTokens checks that the profiles do not
// overlap: what one issuer's profile accepts, the other refuses.
func TestRFC9068ProfileRefusesKeycloakTokens(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	spec := userToken()
	spec.ClientID = "agent-app"
	token := w.issuer.IDToken(t, spec)

	if rec := call(t, w.docs, token); rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}
