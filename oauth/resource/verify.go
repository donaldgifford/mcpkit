package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/donaldgifford/mcpkit/identity"
)

// clockSkew is the leeway allowed on a token's time claims.
const clockSkew = 30 * time.Second

// ErrInvalidToken is wrapped by every error that means a presented token
// was refused. The wrapped cause is for logs; it is never sent to a client.
var ErrInvalidToken = errors.New("invalid token")

// verifier turns a presented credential into a verified principal. The JWT
// verifier below is the only implementation today.
//
// On success verify also returns the alias of the issuer the credential
// came from. On failure the error is a *refusal.
type verifier interface {
	verify(ctx context.Context, token string) (principal *identity.Principal, issuer string, err error)
}

// jwtVerifier verifies signed JWT access tokens.
type jwtVerifier struct {
	audience   string
	now        func() time.Time
	algorithms []jose.SignatureAlgorithm
	issuers    map[string]*trustedIssuer
}

type trustedIssuer struct {
	config *issuerConfig
	keys   *keySet
}

func newJWTVerifier(s *settings) *jwtVerifier {
	v := &jwtVerifier{
		audience: s.resource.String(),
		now:      s.now,
		issuers:  make(map[string]*trustedIssuer, len(s.issuers)),
	}
	for i := range s.issuers {
		issuer := &s.issuers[i]
		v.issuers[issuer.url] = &trustedIssuer{config: issuer, keys: newKeySet(issuer, s.client, s.now)}
		for _, alg := range issuer.algorithms {
			if !slices.Contains(v.algorithms, alg) {
				v.algorithms = append(v.algorithms, alg)
			}
		}
	}

	return v
}

// accessClaims are the claims read beyond the registered ones.
type accessClaims struct {
	ClientID string   `json:"client_id"`
	Scope    string   `json:"scope"`
	Scp      []string `json:"scp"`
	// AuthorizedParty and Type are read only for [ProfileKeycloak].
	AuthorizedParty string `json:"azp"`
	Type            string `json:"typ"`
}

func (v *jwtVerifier) verify(ctx context.Context, raw string) (*identity.Principal, string, error) {
	token, issuer, err := v.identify(raw)
	if err != nil {
		outcome := OutcomeInvalid
		if errors.Is(err, errUntrustedIssuer) {
			outcome = OutcomeUnknownIssuer
		}

		return nil, "", refused(UnknownIssuer, outcome, err)
	}

	principal, err := v.check(ctx, token, issuer)
	if err != nil {
		outcome := OutcomeInvalid
		switch {
		case errors.Is(err, errKeysUnavailable):
			outcome = OutcomeKeysUnavailable
		case errors.Is(err, errExpired):
			outcome = OutcomeExpired
		}

		return nil, "", refused(issuer.config.alias, outcome, err)
	}

	return principal, issuer.config.alias, nil
}

// refused wraps a verification failure as [ErrInvalidToken] with its
// telemetry labels.
func refused(issuer string, outcome Outcome, cause error) error {
	return &refusal{issuer: issuer, outcome: outcome, cause: fmt.Errorf("%w: %w", ErrInvalidToken, cause)}
}

// Failures that telemetry tells apart from an invalid token.
var (
	errUntrustedIssuer = errors.New("issuer is not trusted")
	errExpired         = errors.New("token has expired")
)

// identify parses the token and finds the configured issuer it claims to
// come from. Nothing in the token is trusted yet.
func (v *jwtVerifier) identify(raw string) (*jwt.JSONWebToken, *trustedIssuer, error) {
	token, err := jwt.ParseSigned(raw, v.algorithms)
	if err != nil {
		return nil, nil, errors.New("not a signed JWT in an accepted algorithm")
	}
	if len(token.Headers) != 1 {
		return nil, nil, errors.New("token must have exactly one signature")
	}

	// The issuer is read before the signature is checked, only to choose
	// which configured issuer's keys to use. Nothing else is trusted yet,
	// and an issuer that is not configured causes no outbound request.
	var unverified jwt.Claims
	if err := token.UnsafeClaimsWithoutVerification(&unverified); err != nil {
		return nil, nil, errors.New("claims are not readable")
	}
	issuer, ok := v.issuers[unverified.Issuer]
	if !ok {
		return nil, nil, errUntrustedIssuer
	}

	return token, issuer, nil
}

// check verifies a token against the issuer it claims.
func (v *jwtVerifier) check(ctx context.Context, token *jwt.JSONWebToken, issuer *trustedIssuer) (*identity.Principal, error) {
	header := token.Headers[0]

	if !slices.Contains(issuer.config.algorithms, jose.SignatureAlgorithm(header.Algorithm)) {
		return nil, errors.New("algorithm is not accepted from this issuer")
	}
	if err := checkHeader(issuer.config.profile, &header); err != nil {
		return nil, err
	}
	if header.KeyID == "" {
		return nil, errors.New("token has no key ID")
	}

	key, err := issuer.keys.key(ctx, header.KeyID)
	if err != nil {
		return nil, err
	}

	var (
		registered jwt.Claims
		access     accessClaims
	)
	if err := token.Claims(key, &registered, &access); err != nil {
		return nil, errors.New("signature does not verify")
	}

	if err := checkMarker(issuer.config.profile, &access); err != nil {
		return nil, err
	}
	if err := v.checkRegistered(&registered); err != nil {
		return nil, err
	}

	kind, clientID, err := caller(issuer.config, registered.Subject, &access)
	if err != nil {
		return nil, err
	}

	return &identity.Principal{
		Issuer:   issuer.config.url,
		Subject:  registered.Subject,
		ClientID: clientID,
		Kind:     kind,
		Scopes:   access.scopes(),
	}, nil
}

// Every profile has an access token marker. Without one, an ID token
// signed by the same key for an overlapping audience would be accepted.
// checkHeader requires a marker carried in the JOSE header, which can be
// refused before any key is fetched. checkMarker requires one carried in
// the claims, which are trusted only once the signature has verified.

var errNotAccessToken = errors.New("token is not typed as an access token")

func checkHeader(profile Profile, header *jose.Header) error {
	switch profile {
	case ProfileRFC9068:
		typ, _ := header.ExtraHeaders[jose.HeaderType].(string) //nolint:errcheck // a missing or non-string typ is the empty string
		typ = strings.TrimPrefix(strings.ToLower(typ), "application/")
		if typ != "at+jwt" {
			return errNotAccessToken
		}

		return nil
	case ProfileKeycloak:
		return nil
	default:
		return errors.New("issuer has no access token profile")
	}
}

func checkMarker(profile Profile, access *accessClaims) error {
	if profile == ProfileKeycloak && access.Type != "Bearer" {
		return errNotAccessToken
	}

	return nil
}

// caller classifies the caller under the issuer's profile and returns its
// kind and client ID.
func caller(issuer *issuerConfig, subject string, access *accessClaims) (identity.Kind, string, error) {
	if issuer.profile == ProfileKeycloak {
		return keycloakCaller(issuer, subject, access)
	}
	kind, err := callerKind(issuer, subject, access.ClientID)

	return kind, access.ClientID, err
}

// keycloakCaller classifies a Keycloak caller. The client is the
// authorized party. Keycloak adds "client_id" only to a token a client
// obtained for itself, so that claim, and not the client's name, is what
// separates a service from a user who signed in through the same client.
func keycloakCaller(issuer *issuerConfig, subject string, access *accessClaims) (identity.Kind, string, error) {
	client := access.AuthorizedParty
	switch {
	case subject == "":
		return "", "", errors.New("token has no subject")
	case client == "":
		return "", "", errors.New("token has no authorized party")
	case access.ClientID != "" && access.ClientID != client:
		return "", "", errors.New("client ID and authorized party differ")
	}

	listed := slices.Contains(issuer.serviceClients, client)
	forItself := access.ClientID != ""
	switch {
	case listed && forItself:
		return identity.KindService, client, nil
	case listed:
		return "", "", errors.New("service client presented a user's token")
	case forItself:
		return "", "", errors.New("client acting for itself is not a configured service client")
	default:
		return identity.KindUser, client, nil
	}
}

func (v *jwtVerifier) checkRegistered(claims *jwt.Claims) error {
	if !slices.Contains([]string(claims.Audience), v.audience) {
		return errors.New("audience does not name this resource")
	}
	if claims.Expiry == nil {
		return errors.New("token has no expiry")
	}
	if err := claims.ValidateWithLeeway(jwt.Expected{Time: v.now()}, clockSkew); err != nil {
		switch {
		case errors.Is(err, jwt.ErrExpired):
			return errExpired
		case errors.Is(err, jwt.ErrNotValidYet), errors.Is(err, jwt.ErrIssuedInTheFuture):
			return errors.New("token is not valid yet")
		default:
			return errors.New("time claims are not valid")
		}
	}

	return nil
}

// callerKind classifies the caller and refuses a token whose kind is
// ambiguous. A client ID alone proves neither a person nor a service grant:
// a service is a listed client whose subject is itself, and a user is any
// other subject from a client that is not a listed service.
func callerKind(issuer *issuerConfig, subject, clientID string) (identity.Kind, error) {
	if subject == "" {
		return "", errors.New("token has no subject")
	}
	if clientID == "" {
		return "", errors.New("token has no client ID")
	}

	listed := slices.Contains(issuer.serviceClients, clientID)
	switch {
	case listed && subject == clientID:
		return identity.KindService, nil
	case listed:
		return "", errors.New("service client presented a different subject")
	case subject == clientID:
		return "", errors.New("client acting for itself is not a configured service client")
	default:
		return identity.KindUser, nil
	}
}

// scopes returns the token's scopes from "scope" or, failing that, "scp",
// with empties and duplicates dropped and order kept.
func (c *accessClaims) scopes() []string {
	raw := c.Scp
	if c.Scope != "" {
		raw = strings.Fields(c.Scope)
	}

	out := make([]string, 0, len(raw))
	for _, scope := range raw {
		scope = strings.TrimSpace(scope)
		if scope == "" || slices.Contains(out, scope) {
			continue
		}
		out = append(out, scope)
	}

	return out
}
