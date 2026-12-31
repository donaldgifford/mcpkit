package resource

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// metadataPrefix is where RFC 9728 puts protected resource metadata.
const metadataPrefix = "/.well-known/oauth-protected-resource"

// Profile names how an issuer marks an access token so that it can be told
// apart from every other JWT the issuer signs. An issuer with no reliable
// marker cannot be configured.
type Profile string

// ProfileRFC9068 is the JWT access token profile of RFC 9068: the JOSE
// "typ" header is "at+jwt", and "sub" and "client_id" are present.
const ProfileRFC9068 Profile = "rfc9068"

// ProfileKeycloak is how Keycloak marks an access token. The "typ" claim is
// "Bearer", where an ID token's is "ID". The client is in "azp". A token a
// client obtained for itself, with the client credentials grant, also
// carries "client_id"; a token issued to a user through the same client
// does not. Keycloak sets the JOSE "typ" header to "JWT" on every token, so
// the header says nothing. Observed with Keycloak 26.7.
//
// The subject of a service token is Keycloak's ID for the client's service
// account, not the client ID.
const ProfileKeycloak Profile = "keycloak-access"

// Issuer is one authorization server whose access tokens are accepted.
type Issuer struct {
	// URL is the issuer identifier. A token's "iss" claim must equal it
	// exactly; no normalization is applied.
	URL string
	// Alias is a short, stable name for the issuer in metrics and logs.
	// It defaults to "issuer-N" by position.
	Alias string
	// Algorithms are the JWS algorithms accepted from this issuer, such as
	// "RS256" or "ES256". Only asymmetric algorithms are allowed.
	Algorithms []string
	// Profile says how this issuer marks an access token.
	Profile Profile
	// JWKSURL is where the issuer's signing keys are fetched. When empty,
	// it is discovered from the issuer's RFC 8414 metadata and must be on
	// the issuer's own host.
	JWKSURL string
	// ServiceClients are the client IDs that act for themselves. A token
	// from one of them is a service principal, and the token must show the
	// client obtained it for itself: with [ProfileRFC9068] its subject is
	// the client ID, and with [ProfileKeycloak] it carries "client_id". A
	// token from any other client is a user principal. A token that fits
	// neither is refused.
	ServiceClients []string
}

// Config configures a [Protection] for one resource.
type Config struct {
	// Resource is the canonical HTTPS URL of the MCP endpoint, such as
	// "https://docs.example.test/mcp". A token's "aud" claim must contain
	// it exactly. Take it from deployment configuration, never from a
	// request.
	Resource string
	// ResourceName is a human-readable name shown to users during consent.
	ResourceName string
	// Issuers are the authorization servers trusted for this resource.
	// Set Issuers or Verifier, not both.
	Issuers []Issuer
	// Verifier replaces the built-in token verification with the host's
	// own. Use it to put an existing issuer and its verification code
	// behind this package's challenge, metadata and scope gate without
	// changing how tokens are checked. AuthorizationServers is then
	// required.
	Verifier Verifier
	// AuthorizationServers are the issuer URLs to advertise in the
	// metadata when Verifier is set. With Issuers they are taken from the
	// issuer configuration and this must be empty.
	AuthorizationServers []string
	// RequiredScopes are the OAuth scopes every caller must hold to reach
	// the endpoint at all. A verified caller missing one gets a 403.
	RequiredScopes []string
	// ScopesSupported are the scopes advertised in the metadata. It
	// defaults to RequiredScopes.
	ScopesSupported []string
	// MetadataAliases are extra paths that serve the same metadata, for a
	// deployment that already published one at another path.
	MetadataAliases []string
	// Now returns the current time. It defaults to time.Now.
	Now func() time.Time
	// HTTPClient fetches issuer metadata and signing keys. It defaults to
	// a client with no proxy configuration of its own. Redirects are never
	// followed, whatever the client is configured to do.
	HTTPClient *http.Client
	// Observer, when set, is told the outcome of every credential check.
	Observer Observer
	// Workload, when set, verifies the certificate a caller presented on
	// its TLS connection and records the workload it proves on the
	// principal. See [WorkloadVerifier] for what follows from it and what
	// does not.
	Workload WorkloadVerifier
}

// allowedAlgorithms are the asymmetric JWS algorithms a config may name.
var allowedAlgorithms = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512,
	jose.PS256, jose.PS384, jose.PS512,
	jose.ES256, jose.ES384, jose.ES512,
	jose.EdDSA,
}

// issuerConfig is a validated Issuer.
type issuerConfig struct {
	url            string
	alias          string
	algorithms     []jose.SignatureAlgorithm
	profile        Profile
	jwksURL        string
	serviceClients []string
}

// settings is a validated Config.
type settings struct {
	resource        *url.URL
	resourceName    string
	issuers         []issuerConfig
	servers         []string
	hostVerifier    Verifier
	requiredScopes  []string
	scopesSupported []string
	metadataPaths   []string
	now             func() time.Time
	client          *http.Client
	observer        Observer
	workload        WorkloadVerifier
}

func (c *Config) validate() (*settings, error) {
	resourceURL, err := parseHTTPS(c.Resource)
	if err != nil {
		return nil, fmt.Errorf("resource: %w", err)
	}
	issuers, servers, err := c.validateTrust()
	if err != nil {
		return nil, err
	}
	if err := validateScopes(c.RequiredScopes, c.ScopesSupported); err != nil {
		return nil, err
	}
	paths, err := metadataPaths(resourceURL, c.MetadataAliases)
	if err != nil {
		return nil, err
	}

	supported := c.ScopesSupported
	if len(supported) == 0 {
		supported = c.RequiredScopes
	}
	now := c.Now
	if now == nil {
		now = time.Now
	}

	return &settings{
		resource:        resourceURL,
		resourceName:    c.ResourceName,
		issuers:         issuers,
		servers:         servers,
		hostVerifier:    c.Verifier,
		requiredScopes:  slices.Clone(c.RequiredScopes),
		scopesSupported: slices.Clone(supported),
		metadataPaths:   paths,
		now:             now,
		client:          fetchClient(c.HTTPClient),
		observer:        c.Observer,
		workload:        c.Workload,
	}, nil
}

// validateTrust checks the one way tokens are trusted, configured issuers
// or a host verifier, and returns the issuers and the authorization
// server URLs to advertise.
func (c *Config) validateTrust() (issuers []issuerConfig, servers []string, err error) {
	if c.Verifier == nil {
		if len(c.AuthorizationServers) > 0 {
			return nil, nil, errors.New("authorization servers are taken from the issuers; set them only with a verifier")
		}
		issuers, err = validateIssuers(c.Issuers)
		if err != nil {
			return nil, nil, err
		}
		for i := range issuers {
			servers = append(servers, issuers[i].url)
		}

		return issuers, servers, nil
	}

	if len(c.Issuers) > 0 {
		return nil, nil, errors.New("set issuers or a verifier, not both")
	}
	if len(c.AuthorizationServers) == 0 {
		return nil, nil, errors.New("a verifier needs at least one authorization server to advertise")
	}
	for _, server := range c.AuthorizationServers {
		if _, err := parseHTTPS(server); err != nil {
			return nil, nil, fmt.Errorf("authorization server: %w", err)
		}
	}

	return nil, slices.Clone(c.AuthorizationServers), nil
}

func validateIssuers(configured []Issuer) ([]issuerConfig, error) {
	if len(configured) == 0 {
		return nil, errors.New("at least one issuer is required")
	}

	issuers := make([]issuerConfig, 0, len(configured))
	for i := range configured {
		issuer, err := configured[i].validate(i)
		if err != nil {
			return nil, fmt.Errorf("issuer %d: %w", i, err)
		}
		for j := range issuers {
			if issuers[j].url == issuer.url {
				return nil, fmt.Errorf("issuer %d: %q is configured twice", i, issuer.url)
			}
			if issuers[j].alias == issuer.alias {
				return nil, fmt.Errorf("issuer %d: alias %q is used twice", i, issuer.alias)
			}
		}
		issuers = append(issuers, issuer)
	}

	return issuers, nil
}

// validateScopes checks that every scope is a single RFC 6749 scope token
// that is also safe to place inside a quoted challenge parameter.
func validateScopes(lists ...[]string) error {
	for _, scopes := range lists {
		for _, scope := range scopes {
			if scope == "" || strings.ContainsAny(scope, " \t\r\n\"\\") {
				return fmt.Errorf("scope %q is not a valid scope token", scope)
			}
		}
	}

	return nil
}

// metadataPaths returns the RFC 9728 path for the resource, followed by any
// aliases.
func metadataPaths(resourceURL *url.URL, aliases []string) ([]string, error) {
	paths := []string{metadataPrefix + strings.TrimSuffix(resourceURL.Path, "/")}
	for _, alias := range aliases {
		if !strings.HasPrefix(alias, "/") {
			return nil, fmt.Errorf("metadata alias %q must start with a slash", alias)
		}
		if !slices.Contains(paths, alias) {
			paths = append(paths, alias)
		}
	}

	return paths, nil
}

func (i *Issuer) validate(position int) (issuerConfig, error) {
	if _, err := parseHTTPS(i.URL); err != nil {
		return issuerConfig{}, fmt.Errorf("url: %w", err)
	}

	if len(i.Algorithms) == 0 {
		return issuerConfig{}, errors.New("at least one algorithm is required")
	}
	algorithms := make([]jose.SignatureAlgorithm, 0, len(i.Algorithms))
	for _, name := range i.Algorithms {
		alg := jose.SignatureAlgorithm(name)
		if !slices.Contains(allowedAlgorithms, alg) {
			return issuerConfig{}, fmt.Errorf("algorithm %q is not an allowed asymmetric algorithm", name)
		}
		algorithms = append(algorithms, alg)
	}

	if i.Profile != ProfileRFC9068 && i.Profile != ProfileKeycloak {
		return issuerConfig{}, fmt.Errorf("profile %q is not a known access token profile", i.Profile)
	}

	if i.JWKSURL != "" {
		if _, err := parseHTTPS(i.JWKSURL); err != nil {
			return issuerConfig{}, fmt.Errorf("jwks url: %w", err)
		}
	}

	alias := i.Alias
	if alias == "" {
		alias = fmt.Sprintf("issuer-%d", position)
	}

	return issuerConfig{
		url:            i.URL,
		alias:          alias,
		algorithms:     algorithms,
		profile:        i.Profile,
		jwksURL:        i.JWKSURL,
		serviceClients: slices.Clone(i.ServiceClients),
	}, nil
}

// parseHTTPS parses raw as an absolute https URL with no credentials, query
// or fragment, which is what RFC 8707 and RFC 9728 require of a resource or
// issuer identifier.
func parseHTTPS(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("is required")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", raw, err)
	}
	switch {
	case parsed.Scheme != "https":
		return nil, fmt.Errorf("%q must use https", raw)
	case parsed.Host == "":
		return nil, fmt.Errorf("%q has no host", raw)
	case parsed.User != nil:
		return nil, fmt.Errorf("%q must not contain credentials", raw)
	case parsed.RawQuery != "" || parsed.ForceQuery:
		return nil, fmt.Errorf("%q must not have a query", raw)
	case parsed.Fragment != "":
		return nil, fmt.Errorf("%q must not have a fragment", raw)
	}

	return parsed, nil
}

// fetchClient returns a copy of base that never follows a redirect, so an
// issuer cannot steer a key fetch to another destination.
func fetchClient(base *http.Client) *http.Client {
	var client http.Client
	if base != nil {
		client = *base
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	return &client
}
