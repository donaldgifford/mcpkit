package resource

import (
	"context"
	"errors"

	"github.com/donaldgifford/mcpkit/identity"
)

// HostIssuer is the issuer label reported to an [Observer] for a
// credential checked by a host [Verifier].
const HostIssuer = "host"

// Verifier is the host's own credential check.
//
// With a Verifier, this package still answers the challenge, serves the
// metadata, enforces the required scopes and binds the principal. What it
// no longer does is look inside the token, so the Verifier must do all of
// what the built-in verification does: check the signature against keys
// it trusts, require that the token was issued for this resource and has
// not expired, and refuse anything that is not an access token, such as an
// ID token. A Verifier that skips one of these makes the resource accept
// tokens it should not.
//
// Implementations must be safe for concurrent use.
type Verifier interface {
	// Verify returns the principal the token proves. Any error refuses
	// the request with 401; its text is never sent to the client.
	Verify(ctx context.Context, token string) (*identity.Principal, error)
}

// VerifierFunc adapts a function to a [Verifier].
type VerifierFunc func(ctx context.Context, token string) (*identity.Principal, error)

// Verify calls f.
func (f VerifierFunc) Verify(ctx context.Context, token string) (*identity.Principal, error) {
	return f(ctx, token)
}

// hostAdapter runs a host Verifier as this package's verifier.
type hostAdapter struct {
	host Verifier
}

func (h *hostAdapter) verify(ctx context.Context, token string) (*identity.Principal, string, error) {
	principal, err := h.host.Verify(ctx, token)
	if err != nil {
		return nil, "", refused(HostIssuer, OutcomeInvalid, err)
	}
	// A principal that does not say who it is, or what kind of caller it
	// is, cannot be authorized or audited. Refuse it instead of passing
	// on a half-identified caller.
	if principal == nil || principal.Issuer == "" || principal.Subject == "" || !principal.Kind.Valid() {
		return nil, "", refused(HostIssuer, OutcomeInvalid, errors.New("host verifier returned an incomplete principal"))
	}

	// The host may keep or reuse what it returned, so bind a copy. A
	// token says nothing about the workload that sent it, so whatever
	// the host put there is dropped: see [WorkloadVerifier].
	bound := *principal
	bound.Scopes = append([]string(nil), principal.Scopes...)
	bound.Workload = nil

	return &bound, HostIssuer, nil
}
