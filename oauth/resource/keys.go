package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/sync/singleflight"
)

// Bounds on how issuer keys are fetched and trusted.
const (
	// KeyLifetime is how long a fetched key set is trusted. Once it has
	// passed, tokens are refused until a fresh set is fetched.
	KeyLifetime = time.Hour
	// MinKeyRefreshInterval is the least time between two fetch attempts
	// for one issuer, so a flood of unknown key IDs cannot flood the issuer.
	MinKeyRefreshInterval = time.Minute

	// fetchTimeout bounds one request to an issuer.
	fetchTimeout = 10 * time.Second
	// maxDocumentBytes caps a metadata or JWKS response.
	maxDocumentBytes = 1 << 20
)

var (
	errUnknownKey      = errors.New("no published key matches the key ID")
	errKeysUnavailable = errors.New("issuer keys are unavailable")
)

// keySet is one issuer's cached signing keys.
type keySet struct {
	issuer *issuerConfig
	client *http.Client
	now    func() time.Time

	group singleflight.Group

	mu          sync.Mutex
	jwksURL     string
	keys        []jose.JSONWebKey
	fetchedAt   time.Time
	lastAttempt time.Time
}

func newKeySet(issuer *issuerConfig, client *http.Client, now func() time.Time) *keySet {
	return &keySet{issuer: issuer, client: client, now: now, jwksURL: issuer.jwksURL}
}

// key returns the issuer's public key for kid. It fetches the key set when
// none is cached, when the cached set has aged out, or when kid is unknown,
// and never more often than MinKeyRefreshInterval.
func (k *keySet) key(ctx context.Context, kid string) (*jose.JSONWebKey, error) {
	if key, _ := k.lookup(kid); key != nil {
		return key, nil
	}

	// Concurrent callers share one fetch, and a caller that arrives while
	// one is in flight waits for it. The fetch outlives the caller that
	// started it, so one cancelled request cannot fail the others.
	_, err, _ := k.group.Do("refresh", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
		defer cancel()

		return nil, k.refresh(fetchCtx)
	})

	key, fresh := k.lookup(kid)
	switch {
	case key != nil:
		return key, nil
	case fresh:
		// The set is current and does not hold this key ID.
		return nil, errUnknownKey
	case err != nil:
		return nil, fmt.Errorf("%w: %w", errKeysUnavailable, err)
	default:
		return nil, errKeysUnavailable
	}
}

// lookup finds kid in the cached set. fresh reports whether the cached set
// is still within its lifetime; a set past its lifetime is never searched.
func (k *keySet) lookup(kid string) (key *jose.JSONWebKey, fresh bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if k.fetchedAt.IsZero() || k.now().Sub(k.fetchedAt) >= KeyLifetime {
		return nil, false
	}
	for i := range k.keys {
		if k.keys[i].KeyID == kid {
			return &k.keys[i], true
		}
	}

	return nil, true
}

// errRefreshTooSoon reports that a fetch was skipped to respect
// MinKeyRefreshInterval.
var errRefreshTooSoon = errors.New("key refresh attempted too recently")

func (k *keySet) refresh(ctx context.Context) error {
	k.mu.Lock()
	if !k.lastAttempt.IsZero() && k.now().Sub(k.lastAttempt) < MinKeyRefreshInterval {
		k.mu.Unlock()

		return errRefreshTooSoon
	}
	k.lastAttempt = k.now()
	jwksURL := k.jwksURL
	k.mu.Unlock()

	if jwksURL == "" {
		discovered, err := k.discover(ctx)
		if err != nil {
			return fmt.Errorf("discover jwks_uri: %w", err)
		}
		jwksURL = discovered
	}

	body, err := k.fetch(ctx, jwksURL)
	if err != nil {
		return fmt.Errorf("fetch keys: %w", err)
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(body, &set); err != nil {
		return fmt.Errorf("decode keys: %w", err)
	}

	keys := make([]jose.JSONWebKey, 0, len(set.Keys))
	for i := range set.Keys {
		// Keep only usable public signature keys with an ID.
		key := &set.Keys[i]
		if key.KeyID == "" || !key.IsPublic() || !key.Valid() || (key.Use != "" && key.Use != "sig") {
			continue
		}
		keys = append(keys, *key)
	}
	if len(keys) == 0 {
		return errors.New("issuer published no usable signing keys")
	}

	k.mu.Lock()
	k.jwksURL = jwksURL
	k.keys = keys
	k.fetchedAt = k.now()
	k.mu.Unlock()

	return nil
}

// discover reads the issuer's RFC 8414 metadata and returns its jwks_uri,
// after checking that the document names this issuer and that the keys are
// served from the issuer's own host over HTTPS.
func (k *keySet) discover(ctx context.Context) (string, error) {
	issuerURL, err := url.Parse(k.issuer.url)
	if err != nil {
		return "", fmt.Errorf("parse issuer: %w", err)
	}
	metadataURL := url.URL{
		Scheme: issuerURL.Scheme,
		Host:   issuerURL.Host,
		Path:   "/.well-known/oauth-authorization-server" + strings.TrimSuffix(issuerURL.Path, "/"),
	}

	body, err := k.fetch(ctx, metadataURL.String())
	if err != nil {
		return "", err
	}
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", fmt.Errorf("decode metadata: %w", err)
	}
	if doc.Issuer != k.issuer.url {
		return "", errors.New("metadata names a different issuer")
	}

	jwksURL, err := parseHTTPS(doc.JWKSURI)
	if err != nil {
		return "", fmt.Errorf("jwks_uri: %w", err)
	}
	if jwksURL.Host != issuerURL.Host {
		return "", errors.New("jwks_uri is not on the issuer's host; configure JWKSURL to allow it")
	}

	return jwksURL.String(), nil
}

// fetch performs one bounded GET and returns the body of a 200 response.
//
// target is never caller-controlled: it is the configured JWKS URL, the
// metadata URL derived from the configured issuer, or a discovered jwks_uri
// that was checked to be HTTPS on the issuer's own host. The client follows
// no redirects.
func (k *keySet) fetch(ctx context.Context, target string) ([]byte, error) {
	//nolint:gosec // G704: target is restricted as described above
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := k.client.Do(req) //nolint:gosec // G704: see the function comment
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(body) > maxDocumentBytes {
		return nil, errors.New("response exceeds the size limit")
	}

	return body, nil
}
