package mcptest

import (
	"context"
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

	issuer, err := StartIssuer(tb.Context(), network, issuerURL, clock)
	if err != nil {
		tb.Fatalf("StartIssuer(%q) error = %v", issuerURL, err)
	}

	return issuer
}

// StartIssuer is [NewIssuer] for code that is not a test. The issuer stops
// when the network is closed.
func StartIssuer(ctx context.Context, network *Network, issuerURL string, clock *Clock) (*Issuer, error) {
	parsed, err := url.Parse(issuerURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, fmt.Errorf("mcptest: issuer URL %q must be an absolute https URL", issuerURL)
	}

	issuer := &Issuer{url: issuerURL, clock: clock}
	if err := issuer.RotateKey(); err != nil {
		return nil, err
	}

	path := strings.TrimSuffix(parsed.Path, "/")
	mux := http.NewServeMux()
	// RFC 8414 inserts the well-known segment before the issuer path.
	mux.HandleFunc("GET /.well-known/oauth-authorization-server"+path, issuer.serveMetadata)
	mux.HandleFunc("GET "+path+"/jwks", issuer.serveJWKS)
	if err := network.Start(ctx, mux, parsed.Host); err != nil {
		return nil, err
	}

	return issuer, nil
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

	if err := i.RotateKey(); err != nil {
		tb.Fatalf("RotateKey() error = %v", err)
	}
}

// RotateKey is [Issuer.Rotate] for code that is not a test.
func (i *Issuer) RotateKey() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate signing key: %w", err)
	}

	i.mu.Lock()
	defer i.mu.Unlock()

	i.serial++
	i.keys = append(i.keys, signingKey{id: fmt.Sprintf("key-%d", i.serial), key: key})

	return nil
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

	token, err := i.SignAccessToken(spec)
	if err != nil {
		tb.Fatalf("SignAccessToken() error = %v", err)
	}

	return token
}

// IDToken mints an OpenID Connect ID token for the same subject and
// audience. Its "typ" header is "JWT", and a resource server must refuse it.
func (i *Issuer) IDToken(tb testing.TB, spec *TokenSpec) string {
	tb.Helper()

	token, err := i.SignIDToken(spec)
	if err != nil {
		tb.Fatalf("SignIDToken() error = %v", err)
	}

	return token
}

// SignAccessToken is [Issuer.AccessToken] for code that is not a test.
func (i *Issuer) SignAccessToken(spec *TokenSpec) (string, error) {
	return i.mint(spec, AccessTokenType)
}

// SignIDToken is [Issuer.IDToken] for code that is not a test.
func (i *Issuer) SignIDToken(spec *TokenSpec) (string, error) {
	return i.mint(spec, "JWT")
}

func (i *Issuer) mint(spec *TokenSpec, typ string) (string, error) {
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
		return "", fmt.Errorf("create signer: %w", err)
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
		return "", fmt.Errorf("sign token: %w", err)
	}

	return token, nil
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
