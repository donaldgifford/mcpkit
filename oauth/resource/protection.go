package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/internal/authctx"
)

// Protection guards one MCP resource. Build it once at startup with [New];
// it is safe for concurrent use.
type Protection struct {
	settings    *settings
	verifier    verifier
	metadataURL string
	metadata    []byte
}

// New validates cfg and returns the protection for its resource. It makes
// no network request: issuer keys are fetched when the first token from
// that issuer arrives.
func New(cfg *Config) (*Protection, error) {
	s, err := cfg.validate()
	if err != nil {
		return nil, fmt.Errorf("resource config: %w", err)
	}

	metadata, err := json.Marshal(protectedResourceMetadata{
		Resource:               s.resource.String(),
		AuthorizationServers:   s.servers,
		ScopesSupported:        s.scopesSupported,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           s.resourceName,
	})
	if err != nil {
		return nil, fmt.Errorf("encode metadata: %w", err)
	}

	var check verifier = &hostAdapter{host: s.hostVerifier}
	if s.hostVerifier == nil {
		check = newJWTVerifier(s)
	}

	return &Protection{
		settings:    s,
		verifier:    check,
		metadataURL: s.resource.Scheme + "://" + s.resource.Host + s.metadataPaths[0],
		metadata:    metadata,
	}, nil
}

// protectedResourceMetadata is the RFC 9728 document.
type protectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported,omitempty"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name,omitempty"`
}

// Resource returns the canonical resource URL.
func (p *Protection) Resource() string { return p.settings.resource.String() }

// MetadataURL returns the absolute URL of the protected resource metadata,
// as sent in every challenge.
func (p *Protection) MetadataURL() string { return p.metadataURL }

// Protect returns next guarded by bearer token verification.
//
// A request with no valid access token is answered with 401 and a Bearer
// challenge naming the metadata URL, before its body is read. A verified
// caller missing a required scope is answered with 403 and
// insufficient_scope. Otherwise the verified principal is bound to the
// request context and next runs.
//
// With a [WorkloadVerifier], a caller that presented a client certificate
// which does not verify is answered with 403 and no challenge.
func (p *Protection) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		token, ok := bearerToken(r)
		if !ok {
			p.observe(ctx, UnknownIssuer, OutcomeMissing)
			p.challenge(w, http.StatusUnauthorized, "")

			return
		}

		principal, issuer, err := p.verifier.verify(ctx, token)
		if err != nil {
			issuer, outcome := UnknownIssuer, OutcomeInvalid
			var refused *refusal
			if errors.As(err, &refused) {
				issuer, outcome = refused.issuer, refused.outcome
			}
			p.observe(ctx, issuer, outcome)
			// The cause stays out of the response: it would tell a caller
			// which check a forged token failed.
			p.challenge(w, http.StatusUnauthorized, "invalid_token")

			return
		}

		workload, err := p.peerWorkload(ctx, r)
		if err != nil {
			p.observe(ctx, issuer, OutcomeWorkloadRefused)
			// Not a challenge: the token is good, and sending the client
			// back to its authorization server would not help it.
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)

			return
		}
		principal.Workload = workload

		for _, scope := range p.settings.requiredScopes {
			if !principal.HasScope(scope) {
				p.observe(ctx, issuer, OutcomeInsufficientScope)
				p.challenge(w, http.StatusForbidden, "insufficient_scope")

				return
			}
		}

		p.observe(ctx, issuer, OutcomeOK)
		next.ServeHTTP(w, r.WithContext(authctx.With(ctx, principal)))
	})
}

// observe reports one credential check to the configured observer.
// peerWorkload returns the workload the request's TLS peer certificate
// proves, or nil when no certificate was presented or no verifier is
// configured. A certificate that was presented and does not verify is an
// error: the request is refused, not served as if no evidence had been
// offered.
func (p *Protection) peerWorkload(ctx context.Context, r *http.Request) (*identity.VerifiedWorkload, error) {
	if p.settings.workload == nil || r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return nil, nil //nolint:nilnil // no evidence is a valid answer, and not an error
	}

	workload, err := p.settings.workload.VerifyPeer(ctx, r.TLS, p.settings.now())
	if err != nil {
		return nil, err
	}
	if workload == nil || workload.SPIFFEID == "" {
		return nil, errors.New("workload verifier accepted a certificate without naming a workload")
	}
	// The verifier may keep what it returned, so bind a copy.
	verified := *workload

	return &verified, nil
}

func (p *Protection) observe(ctx context.Context, issuer string, outcome Outcome) {
	if p.settings.observer != nil {
		p.settings.observer.TokenVerified(ctx, issuer, outcome)
	}
}

// Metadata returns the handlers that serve the protected resource
// metadata, keyed by URL path. Mount each one on the host router without
// authentication.
func (p *Protection) Metadata() map[string]http.Handler {
	handler := http.HandlerFunc(p.serveMetadata)
	routes := make(map[string]http.Handler, len(p.settings.metadataPaths))
	for _, path := range p.settings.metadataPaths {
		routes[path] = handler
	}

	return routes
}

func (p *Protection) serveMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	header := w.Header()
	header.Set("Content-Type", "application/json")
	header.Set("Cache-Control", "no-store")
	// The document is public discovery data with no credentials in it, so
	// any origin may read it (RFC 9728 section 3.1).
	header.Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodHead {
		return
	}
	// A failed write means the client went away; there is no one to tell.
	_, _ = w.Write(p.metadata) //nolint:errcheck // see above
}

// challenge writes a Bearer challenge. The parameter order is fixed so the
// header is stable for clients and tests.
func (p *Protection) challenge(w http.ResponseWriter, status int, errorCode string) {
	var params []string
	if errorCode != "" {
		params = append(params, fmt.Sprintf("error=%q", errorCode))
	}
	params = append(params, fmt.Sprintf("resource_metadata=%q", p.metadataURL))
	if len(p.settings.requiredScopes) > 0 {
		params = append(params, fmt.Sprintf("scope=%q", strings.Join(p.settings.requiredScopes, " ")))
	}

	w.Header().Set("WWW-Authenticate", "Bearer "+strings.Join(params, ", "))
	http.Error(w, http.StatusText(status), status)
}

// bearerToken returns the token from a single well-formed Authorization
// header. Tokens in a query string or a form body are never accepted.
func bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, found := strings.Cut(values[0], " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}

	return token, true
}
