package mcpkit

import (
	"context"
	"time"

	"github.com/donaldgifford/mcpkit/identity"
)

// UnknownName is recorded as the operation name when a caller asks for a
// tool that is not registered, so caller-chosen strings never become audit
// or metric values.
const UnknownName = "unknown"

// The MCP methods that are audited.
const (
	MethodCallTool     = "tools/call"
	MethodReadResource = "resources/read"
)

// AuditDecision is what the policy check concluded for a call.
type AuditDecision string

// The audit decisions.
const (
	// DecisionNone means the call never reached the policy check.
	DecisionNone AuditDecision = "none"
	// DecisionAllow means the authorizer allowed the call.
	DecisionAllow AuditDecision = "allow"
	// DecisionDeny means the call was denied, by the authorizer or because
	// the authorizer could not answer.
	DecisionDeny AuditDecision = "deny"
)

// Outcome is how a call ended.
type Outcome string

// The outcomes.
const (
	// OutcomeOK means the handler ran and returned a result.
	OutcomeOK Outcome = "ok"
	// OutcomeDenied means policy refused the call. No handler ran.
	OutcomeDenied Outcome = "denied"
	// OutcomeInvalid means the SDK rejected the call before a handler ran:
	// an unknown tool, or arguments that fail the input schema.
	OutcomeInvalid Outcome = "invalid"
	// OutcomeNotFound means the handler reported a missing or hidden object.
	OutcomeNotFound Outcome = "not_found"
	// OutcomeError means the handler failed.
	OutcomeError Outcome = "error"
	// OutcomeUnavailable means the handler reported that something it
	// depends on is not working.
	OutcomeUnavailable Outcome = "unavailable"
	// OutcomeCanceled means the request was canceled before it finished.
	OutcomeCanceled Outcome = "canceled"
)

// Decision reasons set by the runtime itself. An authorizer supplies its
// own reason codes for the decisions it makes.
const (
	// ReasonNoPrincipal means no verified principal was bound to the
	// request.
	ReasonNoPrincipal = "no_principal"
	// ReasonNotInCatalog means the operation is registered but limited to
	// another kind of caller.
	ReasonNotInCatalog = "not_in_catalog"
	// ReasonPolicyUnavailable means the authorizer returned an error.
	ReasonPolicyUnavailable = "policy_unavailable"
)

// Actor is the verified caller of an audited call. It is a reference to an
// identity, never a credential.
type Actor struct {
	Issuer   string
	Subject  string
	ClientID string
	Kind     identity.Kind
	// WorkloadID is the attested workload identity, when there is one.
	WorkloadID string
}

// AuditEvent is the terminal record of one tool call or resource read.
//
// An event never contains a token, a request header, a tool argument,
// document text or an error string. Treat events as restricted data and
// keep them apart from ordinary application logs.
type AuditEvent struct {
	// ID identifies the event. A client that received a failure was given
	// this ID, so an operator can find the event from a user report.
	ID string
	// Time is when the call ended.
	Time time.Time
	// Method is the MCP method, [MethodCallTool] or [MethodReadResource].
	Method string
	// Name is the registered tool or resource template name, or
	// [UnknownName].
	Name string
	// Permission and Effect are what the operation was registered with.
	Permission string
	Effect     Effect
	// Actor is the verified caller. It is the zero value when no principal
	// was bound.
	Actor Actor
	// Target is the resource URI of a resource read. It is empty for a
	// tool call, because tool arguments are not recorded.
	Target string
	// Decision and Reason are the result of the policy check.
	Decision AuditDecision
	Reason   string
	// PolicyRevision is the revision the authorizer reported, if any.
	PolicyRevision string
	// Outcome is how the call ended.
	Outcome Outcome
}

// AuditSink receives one event per audited call. Record is called
// synchronously on the request path and may be called concurrently, so it
// should return promptly.
type AuditSink interface {
	Record(ctx context.Context, event *AuditEvent)
}

// discardAudit is the sink used when none is configured.
type discardAudit struct{}

func (discardAudit) Record(context.Context, *AuditEvent) {}
