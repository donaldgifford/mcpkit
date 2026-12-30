package resource

import "context"

// Outcome is how checking one request's credential ended.
type Outcome string

// The outcomes. The set is fixed so that an outcome is safe to use as a
// metric label.
const (
	// OutcomeOK means the token was accepted and held the required scopes.
	OutcomeOK Outcome = "ok"
	// OutcomeMissing means the request carried no bearer token.
	OutcomeMissing Outcome = "missing"
	// OutcomeInvalid means the token was refused for a reason that has no
	// outcome of its own: it is malformed, of the wrong type, signed with
	// an unknown key, or meant for another resource.
	OutcomeInvalid Outcome = "invalid"
	// OutcomeExpired means the token was past its expiry.
	OutcomeExpired Outcome = "expired"
	// OutcomeUnknownIssuer means the token named an issuer that is not
	// configured.
	OutcomeUnknownIssuer Outcome = "unknown_issuer"
	// OutcomeKeysUnavailable means the issuer's signing keys could not be
	// fetched, so the token could not be checked.
	OutcomeKeysUnavailable Outcome = "keys_unavailable"
	// OutcomeWorkloadRefused means the token was accepted and the
	// certificate the caller presented on its connection was not: see
	// [WorkloadVerifier].
	OutcomeWorkloadRefused Outcome = "workload_refused"
	// OutcomeInsufficientScope means the token was accepted but lacked a
	// required scope.
	OutcomeInsufficientScope Outcome = "insufficient_scope"
)

// UnknownIssuer is the issuer label for a credential that named no
// configured issuer. The issuer a token claims is caller-chosen text, so
// it is never reported.
const UnknownIssuer = "unknown"

// Observer is told about every credential check. The telemetry packages
// implement it; a host can supply its own.
//
// Implementations must be safe for concurrent use and must not block.
type Observer interface {
	// TokenVerified reports one check. issuer is the [Issuer.Alias] of the
	// configured issuer the token came from, or [UnknownIssuer].
	TokenVerified(ctx context.Context, issuer string, outcome Outcome)
}

// refusal is a verification failure with the labels telemetry needs. The
// cause is for the host's logs.
type refusal struct {
	issuer  string
	outcome Outcome
	cause   error
}

func (r *refusal) Error() string { return r.cause.Error() }

func (r *refusal) Unwrap() error { return r.cause }
