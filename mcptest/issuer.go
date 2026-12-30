package mcptest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// AccessTokenType is the JOSE "typ" header of an RFC 9068 access token.
const AccessTokenType = "at+jwt"

// DefaultTokenTTL is the lifetime of a minted token when [TokenSpec.TTL] is
// zero.
const DefaultTokenTTL = 5 * time.Minute

// Issuer is a disposable authorization server. It serves RFC 8414 metadata
// and a JWKS on a [Network] and mints ES256-signed tokens.
type Issuer struct {
	url   string
	clock *Clock

	mu     sync.RWMutex
	keys   []signingKey
	serial int

	jwksRequests atomic.Int64
	failJWKS     atomic.Bool
}

type signingKey struct {
	id  string
	key *ecdsa.PrivateKey
}

// TokenSpec describes a token to mint. Zero fields take the documented
// defaults, so a test states only what it is exercising.
type TokenSpec struct {
	// Subject is the "sub" claim.
	Subject string
	// ClientID is the "client_id" claim.
	ClientID string
	// Audience is the "aud" claim.
	Audience []string
	// Scopes become the space-separated "scope" claim.
	Scopes []string
	// TTL is the lifetime from the issuer clock's current time. Zero means
	// [DefaultTokenTTL]; a negative value mints an already expired token.
	TTL time.Duration
	// NotBefore, when set, becomes the "nbf" claim.
	NotBefore time.Time
	// Issuer overrides the "iss" claim. Empty means the issuer's own URL.
	Issuer string
	// KeyID overrides the "kid" header. Empty means the current key's ID.
	KeyID string
	// Extra adds or replaces claims after the standard ones are set.
	Extra map[string]any
}

// NewIssuer starts an issuer at issuerURL, which must be an https URL whose
// host is free on the network, for example
// "https://id.example.test/realms/lab".
func NewIssuer(tb testing.TB, network *Network, issuerURL string, clock *Clock) *Issuer {
	tb.Helper()

	parsed, err := url.Parse(issuerURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		tb.Fatalf("NewIssuer(%q): want an absolute https URL", issuerURL)
	}

	issuer := &Issuer{url: issuerURL, clock: clock}
	issuer.Rotate(tb)

	path := strings.TrimSuffix(parsed.Path, "/")
	mux := http.NewServeMux()
	// RFC 8414 inserts the well-known segment before the issuer path.
	mux.HandleFunc("GET /.well-known/oauth-authorization-server"+path, issuer.serveMetadata)
	mux.HandleFunc("GET "+path+"/jwks", issuer.serveJWKS)
	network.Serve(tb, parsed.Host, mux)

	return issuer
}

// URL returns the issuer identifier, the value of the "iss" claim.
func (i *Issuer) URL() string { return i.url }

// JWKSURL returns the URL the issuer's signing keys are served from.
func (i *Issuer) JWKSURL() string { return strings.TrimSuffix(i.url, "/") + "/jwks" }

// JWKSRequests returns how many times the JWKS has been fetched.
func (i *Issuer) JWKSRequests() int64 { return i.jwksRequests.Load() }

// FailJWKS makes the JWKS endpoint answer 503 while fail is true, to
// simulate an issuer outage.
func (i *Issuer) FailJWKS(fail bool) { i.failJWKS.Store(fail) }

// Rotate adds a new signing key and makes it the current one. Earlier keys
// stay published, as they would during an overlapping rotation.
func (i *Issuer) Rotate(tb testing.TB) {
	tb.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("generate signing key: %v", err)
	}

	i.mu.Lock()
	defer i.mu.Unlock()

	i.serial++
	i.keys = append(i.keys, signingKey{id: fmt.Sprintf("key-%d", i.serial), key: key})
}

// RetireOldKeys stops publishing every key except the current one.
func (i *Issuer) RetireOldKeys() {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.keys = i.keys[len(i.keys)-1:]
}

// AccessToken mints an RFC 9068 access token: the "typ" header is
// [AccessTokenType].
func (i *Issuer) AccessToken(tb testing.TB, spec *TokenSpec) string {
	tb.Helper()

	return i.mint(tb, spec, AccessTokenType)
}

// IDToken mints an OpenID Connect ID token for the same subject and
// audience. Its "typ" header is "JWT", and a resource server must refuse it.
func (i *Issuer) IDToken(tb testing.TB, spec *TokenSpec) string {
	tb.Helper()

	return i.mint(tb, spec, "JWT")
}

func (i *Issuer) mint(tb testing.TB, spec *TokenSpec, typ string) string {
	tb.Helper()

	i.mu.RLock()
	current := i.keys[len(i.keys)-1]
	i.mu.RUnlock()

	keyID := current.id
	if spec.KeyID != "" {
		keyID = spec.KeyID
	}
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.ES256, Key: current.key},
		(&jose.SignerOptions{}).WithType(jose.ContentType(typ)).WithHeader("kid", keyID),
	)
	if err != nil {
		tb.Fatalf("create signer: %v", err)
	}

	now := i.clock.Now()
	ttl := spec.TTL
	if ttl == 0 {
		ttl = DefaultTokenTTL
	}
	issuer := i.url
	if spec.Issuer != "" {
		issuer = spec.Issuer
	}

	claims := map[string]any{
		"iss": issuer,
		"iat": now.Unix(),
		"exp": now.Add(ttl).Unix(),
	}
	if spec.Subject != "" {
		claims["sub"] = spec.Subject
	}
	if spec.ClientID != "" {
		claims["client_id"] = spec.ClientID
	}
	if len(spec.Audience) > 0 {
		claims["aud"] = spec.Audience
	}
	if len(spec.Scopes) > 0 {
		claims["scope"] = strings.Join(spec.Scopes, " ")
	}
	if !spec.NotBefore.IsZero() {
		claims["nbf"] = spec.NotBefore.Unix()
	}
	for name, value := range spec.Extra {
		claims[name] = value
	}

	token, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		tb.Fatalf("sign token: %v", err)
	}

	return token
}

func (i *Issuer) serveMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"issuer":                   i.url,
		"jwks_uri":                 i.JWKSURL(),
		"response_types_supported": []string{"code"},
	})
}

func (i *Issuer) serveJWKS(w http.ResponseWriter, _ *http.Request) {
	i.jwksRequests.Add(1)
	if i.failJWKS.Load() {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)

		return
	}

	i.mu.RLock()
	set := jose.JSONWebKeySet{Keys: make([]jose.JSONWebKey, 0, len(i.keys))}
	for _, k := range i.keys {
		set.Keys = append(set.Keys, jose.JSONWebKey{
			Key:       &k.key.PublicKey,
			KeyID:     k.id,
			Algorithm: string(jose.ES256),
			Use:       "sig",
		})
	}
	i.mu.RUnlock()

	writeJSON(w, set)
}

func writeJSON(w http.ResponseWriter, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "encode response", http.StatusInternalServerError)

		return
	}
	w.Header().Set("Content-Type", "application/json")
	// A failed write means the client went away; there is no one to tell.
	_, _ = w.Write(body) //nolint:errcheck // see above
}
