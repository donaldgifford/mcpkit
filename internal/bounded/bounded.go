// Package bounded keeps telemetry labels within fixed sets.
//
// A metric label or span attribute whose values a caller can choose is a
// cardinality problem and a place for caller data to leak. Everything the
// telemetry packages attach passes through a set defined here or comes
// from the registry.
package bounded

import "github.com/donaldgifford/mcpkit"

// Fallbacks for a value outside its set and for an absent value.
const (
	Other = "other"
	None  = "none"
)

// runtimeReasons are the policy decision reasons the runtime and its own
// authorizer produce.
var runtimeReasons = []string{
	mcpkit.ReasonScopeGrant,
	mcpkit.ReasonNoGrant,
	mcpkit.ReasonEffectNotAllowed,
	mcpkit.ReasonInvalidPrincipal,
	mcpkit.ReasonNoPrincipal,
	mcpkit.ReasonNotInCatalog,
	mcpkit.ReasonPolicyUnavailable,
}

// Reasons is the set of policy decision reasons that may be reported.
type Reasons map[string]struct{}

// NewReasons returns the runtime's reasons plus extra, which a host lists
// for the reasons its own authorizer returns.
func NewReasons(extra []string) Reasons {
	set := make(Reasons, len(runtimeReasons)+len(extra))
	for _, reason := range runtimeReasons {
		set[reason] = struct{}{}
	}
	for _, reason := range extra {
		if reason != "" {
			set[reason] = struct{}{}
		}
	}

	return set
}

// Label returns reason when it is in the set, [None] when it is empty and
// [Other] otherwise. An authorizer's reason is free text until it has
// passed through here.
func (r Reasons) Label(reason string) string {
	if reason == "" {
		return None
	}
	if _, known := r[reason]; known {
		return reason
	}

	return Other
}

// OrNone returns value, or [None] when it is empty.
func OrNone(value string) string {
	if value == "" {
		return None
	}

	return value
}
