package identity

import (
	"context"
	"slices"
	"time"

	"github.com/donaldgifford/mcpkit/internal/authctx"
)

// Kind says what sort of caller a principal is. The zero value is invalid,
// so a principal that was never classified cannot be mistaken for a user.
type Kind string

// The caller kinds.
const (
	// KindUser is a person acting through an OAuth client.
	KindUser Kind = "user"
	// KindService is an OAuth client acting for itself, with no human subject.
	KindService Kind = "service"
)

// Valid reports whether k is a defined kind.
func (k Kind) Valid() bool { return k == KindUser || k == KindService }

// Effect is what an operation does to the host's data. The zero value is
// invalid, so an operation must declare its effect.
type Effect string

// The effects. Only reads exist in the first release.
const (
	// EffectRead is an operation that changes nothing.
	EffectRead Effect = "read"
)

// Valid reports whether e is a defined effect.
func (e Effect) Valid() bool { return e == EffectRead }

// VerifiedWorkload is attested evidence about the workload that sent a
// request. It never holds a token, a private key or an SVID.
type VerifiedWorkload struct {
	// SPIFFEID is the attested SPIFFE ID.
	SPIFFEID string
	// TrustDomain is the trust domain the ID belongs to.
	TrustDomain string
	// ProofType names how the identity was proven, such as "x509-svid".
	ProofType string
	// NotAfter is when the evidence stops being valid.
	NotAfter time.Time
}

// Principal is a verified caller. Issuer and Subject together are the
// identity namespace: the same subject string from two issuers is two
// different principals.
type Principal struct {
	// Issuer is the exact issuer that signed the caller's token.
	Issuer string
	// Subject is the issuer's identifier for the caller.
	Subject string
	// ClientID is the OAuth client the token was issued to.
	ClientID string
	// Kind says whether the caller is a person or a service.
	Kind Kind
	// Scopes are the OAuth scopes the token carries.
	Scopes []string
	// Workload is attested workload evidence, or nil when there is none.
	// It is set only from the caller's TLS connection, by the workload
	// verifier a host configures, and never from a token.
	Workload *VerifiedWorkload
	// GrantID identifies the grant the token was issued under, when the
	// issuer supplies one.
	GrantID string
}

// HasScope reports whether the principal's token carries scope.
func (p *Principal) HasScope(scope string) bool {
	return slices.Contains(p.Scopes, scope)
}

// clone returns a copy that shares no mutable state with p.
func (p *Principal) clone() Principal {
	out := *p
	out.Scopes = slices.Clone(p.Scopes)
	if p.Workload != nil {
		workload := *p.Workload
		out.Workload = &workload
	}

	return out
}

// FromContext returns the verified principal bound to ctx. The second
// result is false when no verification middleware ran, and handlers must
// treat that as an unauthenticated request.
//
// The returned value is a copy. Changing it does not change the principal
// seen by other handlers.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := authctx.Value(ctx).(*Principal)
	if !ok || p == nil {
		return Principal{}, false
	}

	return p.clone(), true
}

// Request is one operation a principal is asking to perform.
type Request struct {
	// Principal is the verified caller.
	Principal Principal
	// Tool is the registered tool or resource template name.
	Tool string
	// Permission is the permission the operation was registered with.
	Permission string
	// Resource is the canonical target, when the runtime knows it.
	Resource string
	// Tenant is the tenant the request is scoped to, when there is one.
	Tenant string
	// Effect is the effect the operation was registered with. A tool
	// argument can never change it.
	Effect Effect
}

// Decision is the answer to a [Request]. The zero value denies.
type Decision struct {
	// Allowed is true only when the operation may proceed.
	Allowed bool
	// Reason is a short code from a bounded set, safe to use as a metric
	// label. It must not contain caller data.
	Reason string
	// PolicyRevision identifies the policy that produced the decision, when
	// the authorizer tracks one.
	PolicyRevision string
}

// Authorizer decides whether a principal may perform an operation.
//
// An implementation must deny by default. When Decide returns an error the
// runtime denies the request and never invokes the handler.
type Authorizer interface {
	Decide(ctx context.Context, req *Request) (Decision, error)
}
