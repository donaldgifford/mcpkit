package mcpkit

import (
	"context"
	"slices"

	"github.com/donaldgifford/mcpkit/identity"
)

// Reason codes returned by [ScopeAuthorizer].
const (
	// ReasonScopeGrant means a scope the caller holds grants the permission.
	ReasonScopeGrant = "scope_grant"
	// ReasonNoGrant means no scope the caller holds grants the permission.
	ReasonNoGrant = "no_grant"
	// ReasonEffectNotAllowed means the operation's effect is not a read.
	ReasonEffectNotAllowed = "effect_not_allowed"
	// ReasonInvalidPrincipal means the caller's kind is not a defined kind.
	ReasonInvalidPrincipal = "invalid_principal"
)

// ScopeGrants maps an issuer to the permissions each of its OAuth scopes
// grants: issuer URL, then scope, then permissions. Scopes are per issuer
// because the same scope string from two issuers is two different grants.
type ScopeGrants map[string]map[string][]string

// ScopeAuthorizer is a read-only identity.Authorizer that allows a call
// when one of the caller's scopes grants the operation's permission. It
// denies everything else, including every effect other than a read.
type ScopeAuthorizer struct {
	grants ScopeGrants
}

var _ identity.Authorizer = (*ScopeAuthorizer)(nil)

// NewScopeAuthorizer returns an authorizer for grants. The map is copied,
// so later changes to it have no effect.
func NewScopeAuthorizer(grants ScopeGrants) *ScopeAuthorizer {
	copied := make(ScopeGrants, len(grants))
	for issuer, scopes := range grants {
		copied[issuer] = make(map[string][]string, len(scopes))
		for scope, permissions := range scopes {
			copied[issuer][scope] = slices.Clone(permissions)
		}
	}

	return &ScopeAuthorizer{grants: copied}
}

// Permissions returns every permission the grants can confer, sorted and
// without duplicates.
func (a *ScopeAuthorizer) Permissions() []string {
	var out []string
	for _, scopes := range a.grants {
		for _, permissions := range scopes {
			out = append(out, permissions...)
		}
	}
	slices.Sort(out)

	return slices.Compact(out)
}

// Decide implements identity.Authorizer.
func (a *ScopeAuthorizer) Decide(_ context.Context, req *identity.Request) (identity.Decision, error) {
	if req.Effect != EffectRead {
		return identity.Decision{Reason: ReasonEffectNotAllowed}, nil
	}
	if !req.Principal.Kind.Valid() {
		return identity.Decision{Reason: ReasonInvalidPrincipal}, nil
	}

	scopes := a.grants[req.Principal.Issuer]
	for _, scope := range req.Principal.Scopes {
		if slices.Contains(scopes[scope], req.Permission) {
			return identity.Decision{Allowed: true, Reason: ReasonScopeGrant}, nil
		}
	}

	return identity.Decision{Reason: ReasonNoGrant}, nil
}
