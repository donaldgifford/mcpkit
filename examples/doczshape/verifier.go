package doczshape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// The limits Docz's verifier applies.
const (
	clockSkew    = 30 * time.Second
	maxKeysBytes = 1 << 20
	fetchTimeout = 10 * time.Second
)

// claims is what the host's verifier returns for a token it accepts.
type claims struct {
	Issuer   string
	Subject  string
	ClientID string
	Scopes   []string
}

// tokenVerifier stands in for the host's existing token verification. Both
// handlers use the same one, because a migration to mcpkit keeps it: the
// mcpkit handler reaches it through resource.Config.Verifier.
//
// It follows the rules read from Docz's verifier (INV-0002): the issuer is
// matched after trimming a trailing slash, aud must contain the audience,
// exp is required, and exp and nbf allow thirty seconds of skew. Like
// Docz's, it does not tell an access token from an ID token.
//
// It is a fixture. It fetches keys from one fixed URL where Docz discovers
// them, and it does not rate-limit refetches.
type tokenVerifier struct {
	issuer   string
	audience string
	keysURL  string
	client   *http.Client
	now      func() time.Time

	mu   sync.Mutex
	keys *jose.JSONWebKeySet
}

var signatureAlgorithms = []jose.SignatureAlgorithm{jose.ES256, jose.RS256, jose.ES384, jose.PS256}

func (v *tokenVerifier) verify(ctx context.Context, raw string) (claims, error) {
	token, err := jwt.ParseSigned(raw, signatureAlgorithms)
	if err != nil {
		return claims{}, fmt.Errorf("parse token: %w", err)
	}

	// The issuer is read before the signature is checked only to refuse a
	// token from anywhere else without fetching keys for it.
	var unverified jwt.Claims
	if err := token.UnsafeClaimsWithoutVerification(&unverified); err != nil {
		return claims{}, fmt.Errorf("read claims: %w", err)
	}
	if strings.TrimSuffix(unverified.Issuer, "/") != strings.TrimSuffix(v.issuer, "/") {
		return claims{}, errors.New("issuer is not trusted")
	}

	if len(token.Headers) != 1 {
		return claims{}, errors.New("token must have exactly one signature")
	}
	key, err := v.key(ctx, token.Headers[0].KeyID)
	if err != nil {
		return claims{}, err
	}

	var standard jwt.Claims
	var custom struct {
		Scope    string   `json:"scope"`
		Scp      []string `json:"scp"`
		ClientID string   `json:"client_id"`
	}
	if err := token.Claims(key, &standard, &custom); err != nil {
		return claims{}, fmt.Errorf("verify signature: %w", err)
	}

	now := v.now()
	switch {
	case !standard.Audience.Contains(v.audience):
		return claims{}, errors.New("token is for another audience")
	case standard.Expiry == nil:
		return claims{}, errors.New("token has no expiry")
	case now.After(standard.Expiry.Time().Add(clockSkew)):
		return claims{}, errors.New("token is expired")
	case standard.NotBefore != nil && now.Before(standard.NotBefore.Time().Add(-clockSkew)):
		return claims{}, errors.New("token is not valid yet")
	}

	scopes := custom.Scp
	if custom.Scope != "" {
		scopes = strings.Fields(custom.Scope)
	}

	return claims{Issuer: v.issuer, Subject: standard.Subject, ClientID: custom.ClientID, Scopes: scopes}, nil
}

// key returns the public key called id, fetching the key set when it has
// none or does not know the ID.
func (v *tokenVerifier) key(ctx context.Context, id string) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.keys == nil || len(v.keys.Key(id)) == 0 {
		fetched, err := v.fetch(ctx)
		if err != nil {
			return nil, err
		}
		v.keys = fetched
	}
	found := v.keys.Key(id)
	if len(found) != 1 {
		return nil, errors.New("signing key is not known")
	}

	return found[0].Key, nil
}

func (v *tokenVerifier) fetch(ctx context.Context) (*jose.JSONWebKeySet, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.keysURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build key request: %w", err)
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch keys: %w", err)
	}
	// The body was read or abandoned; a close error changes nothing.
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch keys: status %d", resp.StatusCode)
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxKeysBytes)).Decode(&set); err != nil {
		return nil, fmt.Errorf("decode keys: %w", err)
	}

	return &set, nil
}
